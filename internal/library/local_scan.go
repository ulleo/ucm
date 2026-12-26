package library

import (
	"errors"
	"os"
	"slices"

	"github.com/ulleo/ucm/internal/local"
)

type LocalCandidate struct {
	Item    local.Item      `json:"item"`
	State   string          `json:"state"`
	GID     string          `json:"gid"`
	Matches []string        `json:"matches"`
	Current *local.Metadata `json:"current"`
}

type LocalPreview struct {
	Token    string           `json:"token"`
	Items    []LocalCandidate `json:"items"`
	Warnings []string         `json:"warnings"`
}

type localScan struct {
	src local.Source
	LocalPreview
}

func (s *Service) PreviewLocal(id string) (LocalPreview, error) {
	return readSnapshot(s, func(db sqliteReader) (LocalPreview, error) {
		scan, err := scanLocal(db, s.path, id)
		return scan.LocalPreview, err
	})
}

func scanLocal(db sqliteReader, database, id string) (localScan, error) {
	var scan localScan
	src, err := readLocalSource(db, id)
	if err != nil {
		return scan, err
	}
	if src.Disabled {
		return scan, errors.New("该本地来源已停用，请先启用。")
	}
	root, err := os.Stat(src.Root)
	if err != nil {
		return scan, err
	}
	inv, err := local.Scan(src)
	if err != nil {
		return scan, err
	}
	if after, err := os.Stat(src.Root); err != nil || !os.SameFile(root, after) {
		return scan, errLocalExpired
	}
	books, err := readLocalBooks(db)
	if err != nil {
		return scan, err
	}
	scan.src = src
	scan.Warnings = inv.Warnings
	originals := make(map[string]localBook)
	for _, b := range books {
		if b.Record.SourceID == id {
			originals[b.Record.Path] = b
		}
	}
	scan.Items = []LocalCandidate{}
	ignored := make(map[local.Ignored]bool)
	for _, skip := range src.Ignored {
		ignored[skip] = true
	}
	for _, item := range inv.Items {
		b, known := originals[item.Path]
		delete(originals, item.Path)
		if ignored[local.Ignored{Path: item.Path, Hash: item.Hash}] {
			continue
		}
		c := LocalCandidate{Item: item, State: "new"}
		if known {
			c.GID = b.GID
			c.State = "same"
			if b.Record.Hash != item.Hash {
				c.State = "changed"
			}
		}
		scan.Items = append(scan.Items, c)
	}
	for _, b := range books {
		r := b.Record
		if r.SourceID != id || originals[r.Path].GID != b.GID || !local.Covers(src, r.Path, r.Kind) {
			continue
		}
		if slices.ContainsFunc(inv.Gaps, func(gap string) bool {
			return underLocalPath(gap, r.Path) || r.Kind == "merge" && underLocalPath(r.Path, gap)
		}) {
			continue
		}
		if b.PackedPath != "" {
			scan.Warnings = append(scan.Warnings, r.Path+" 原件缺失，保留入库登记："+b.GID)
			continue
		}
		scan.Items = append(scan.Items, LocalCandidate{State: "missing", GID: b.GID, Item: local.Item{Path: r.Path, Kind: r.Kind, Metadata: r.Metadata}})
	}
	scan.Token, err = localToken(database, src, books, inv)
	return scan, err
}
