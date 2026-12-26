package library

import (
	"errors"
	"os"
	"path/filepath"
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
	scan.match(inv, books)
	current := make(map[string]*local.Metadata, len(books))
	for i := range books {
		current[books[i].GID] = &books[i].Current
	}
	for i, c := range scan.Items {
		scan.Items[i].Current = current[c.GID]
		if c.State == "missing" {
			scan.Items[i].Item.Metadata = *current[c.GID]
		}
	}
	scan.Token, err = localToken(database, src, books, inv.Gaps, scan.LocalPreview)
	return scan, err
}

func (scan *localScan) match(inv local.Inventory, books []localBook) {
	present := make(map[string]bool)
	copies := make(map[string]int)
	for _, item := range inv.Items {
		present[item.Path] = true
		copies[item.Hash]++
	}
	originals := make(map[string]localBook)
	byHash := make(map[string][]string)
	eligible := make(map[string][]string)
	recovered := make(map[string][]string)
	missing := make(map[string]bool)
	for _, b := range books {
		r := b.Record
		byHash[r.Hash] = append(byHash[r.Hash], b.GID)
		if r.SourceID == scan.src.ID {
			originals[r.Path] = b
			if !present[r.Path] && local.Covers(scan.src, r.Path, r.Kind) && !slices.ContainsFunc(inv.Gaps, func(gap string) bool {
				return underLocalPath(gap, r.Path) || r.Kind == "merge" && underLocalPath(r.Path, gap)
			}) {
				missing[b.GID] = true
			}
		}
		if missing[b.GID] || r.SourceID == "" && b.SourcePath == "" {
			if r.Hash != "" {
				eligible[r.Hash] = append(eligible[r.Hash], b.GID)
			} else if b.ArchivePayload != "" {
				recovered[b.ArchivePayload] = append(recovered[b.ArchivePayload], b.GID)
			}
		}
	}
	scan.Items = []LocalCandidate{}
	ignored := make(map[local.Ignored]bool)
	for _, skip := range scan.src.Ignored {
		ignored[skip] = true
	}
	matched := make(map[string]bool)
	for _, item := range inv.Items {
		b, known := originals[item.Path]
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
		} else if ids := slices.Concat(eligible[item.Hash], recovered[item.Payload]); len(ids) > 0 {
			c.State, c.Matches = "reconnect", ids
			for _, gid := range ids {
				matched[gid] = true
			}
			if len(ids) == 1 && copies[item.Hash] == 1 {
				c.GID = ids[0]
				if missing[c.GID] {
					c.State = "moved"
				}
			}
		} else if ids := byHash[item.Hash]; len(ids) > 0 || copies[item.Hash] > 1 {
			c.State, c.Matches = "duplicate", ids
		}
		scan.Items = append(scan.Items, c)
	}
	for _, b := range books {
		r := b.Record
		if !missing[b.GID] || matched[b.GID] {
			continue
		}
		// An empty directory, a replaced file or an inaccessible path is not
		// evidence that the original location has disappeared.
		if _, err := os.Lstat(filepath.Join(scan.src.Root, filepath.FromSlash(r.Path))); !os.IsNotExist(err) {
			scan.Warnings = append(scan.Warnings, r.Path+" 未找到可用图片，已保留记录："+b.GID)
			continue
		}
		if b.PackedPath != "" {
			scan.Warnings = append(scan.Warnings, r.Path+" 原件缺失，保留入库登记："+b.GID)
			continue
		}
		scan.Items = append(scan.Items, LocalCandidate{State: "missing", GID: b.GID, Item: local.Item{Path: r.Path, Kind: r.Kind, Metadata: r.Metadata}})
	}
}
