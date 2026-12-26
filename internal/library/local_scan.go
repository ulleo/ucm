package library

import (
	"errors"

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
	inv, err := local.Scan(src)
	if err != nil {
		return scan, err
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
		if ignored[local.Ignored{Path: item.Path, Hash: item.Hash}] {
			continue
		}
		c := LocalCandidate{Item: item, State: "new"}
		if b, ok := originals[item.Path]; ok {
			c.GID = b.GID
			c.State = "same"
			if b.Record.Hash != item.Hash {
				c.State = "changed"
			}
		}
		scan.Items = append(scan.Items, c)
	}
	scan.Token, err = localToken(database, src, books, inv)
	return scan, err
}
