package library

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/safepath"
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

type localScanInput struct {
	database string
	src      local.Source
	books    []localBook
}

func (s *Service) PreviewLocal(id string) (LocalPreview, error) {
	input, err := readSnapshot(s, func(db sqliteReader) (localScanInput, error) {
		return readLocalScanInput(db, s.path, id)
	})
	if err != nil {
		return LocalPreview{}, err
	}
	scan, err := scanLocal(input)
	return scan.LocalPreview, err
}

func readLocalScanInput(db sqliteReader, database, id string) (localScanInput, error) {
	src, err := readLocalSource(db, id)
	if err != nil {
		return localScanInput{}, err
	}
	if src.Disabled {
		return localScanInput{}, errors.New("该本地来源已停用，请先启用。")
	}
	books, err := readLocalBooks(db)
	return localScanInput{database: database, src: src, books: books}, err
}

func scanLocal(input localScanInput) (localScan, error) {
	var scan localScan
	src, books := input.src, input.books
	root, err := os.Stat(src.Root)
	if err != nil {
		return scan, err
	}
	inv, err := local.Scan(src)
	if err != nil {
		return scan, err
	}
	// An offline drive may have hidden aliases when its rules were saved.
	if err := checkLocalBoundaries(src, books); err != nil {
		return scan, err
	}
	scan.src = src
	scan.Warnings = inv.Warnings
	scan.match(inv, books)
	if after, err := os.Stat(src.Root); err != nil || !os.SameFile(root, after) {
		return scan, errLocalExpired
	}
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
	scan.Token, err = localToken(input.database, src, books, inv.Gaps, scan.LocalPreview)
	return scan, err
}

func (scan *localScan) match(inv local.Inventory, books []localBook) {
	present := make(map[string][]string)
	for _, item := range inv.Items {
		key := safepath.Key(item.Path)
		present[key] = append(present[key], item.Path)
	}
	originals := make(map[string]localBook)
	byHash := make(map[string][]string)
	eligible := make(map[string][]string)
	recovered := make(map[string][]string)
	missing := make(map[string]bool)
	merges := make(map[string]string)
	for _, b := range books {
		r := b.Record
		byHash[r.Hash] = append(byHash[r.Hash], b.GID)
		if r.SourceID == scan.src.ID {
			originals[r.Path] = b
			// Gaps prevent inferring absence, not recognizing an observed book.
			if rel := scannedLocalPath(scan.src, r.Path, present); rel != "" {
				if originals[rel].GID == "" {
					originals[rel] = b
				}
			} else if local.Covers(scan.src, r.Path, r.Kind) && !slices.ContainsFunc(inv.Gaps, func(gap local.Gap) bool {
				return underLocalPath(scan.src, gap.Path, r.Path) || r.Kind == "merge" && !gap.ZIP && underLocalPath(scan.src, r.Path, gap.Path)
			}) {
				// An empty or unreadable original cannot move or be cleaned up.
				if _, err := os.Lstat(filepath.Join(scan.src.Root, filepath.FromSlash(r.Path))); os.IsNotExist(err) {
					missing[b.GID] = true
				} else {
					scan.Warnings = append(scan.Warnings, r.Path+" 未找到可用图片，已保留记录："+b.GID)
				}
			}
		}
		if missing[b.GID] || r.SourceID == "" && b.SourcePath == "" {
			if r.Kind == "merge" && r.MergeAnchor != "" {
				merges[b.GID] = r.MergeAnchor
			}
			if r.Hash != "" {
				eligible[r.Hash] = append(eligible[r.Hash], b.GID)
			} else if b.ArchivePayload != "" {
				recovered[b.ArchivePayload] = append(recovered[b.ArchivePayload], b.GID)
			}
		}
	}
	scan.Items = []LocalCandidate{}
	ignoredPaths := make(map[string][]string)
	for _, skip := range scan.src.Ignored {
		ignoredPaths[skip.Hash] = append(ignoredPaths[skip.Hash], skip.Path)
	}
	ignored := func(item local.Item) bool {
		return slices.ContainsFunc(ignoredPaths[item.Hash], func(rel string) bool {
			return scan.src.SamePath(rel, item.Path)
		})
	}
	if len(merges) > 0 {
		scan.findMergedMoves(&inv, merges, eligible, originals, books, ignored)
	}
	copies := make(map[string]int)
	for _, item := range inv.Items {
		copies[item.Hash]++
	}
	matched := make(map[string]bool)
	for _, item := range inv.Items {
		b, known := originals[item.Path]
		if !known && ignored(item) {
			continue
		}
		c := LocalCandidate{Item: item, State: "new"}
		if known {
			c.GID = b.GID
			c.State = "same"
			if b.Record.Kind != item.Kind || b.Record.Hash != item.Hash {
				c.State = "changed"
			} else if b.Record.Path != item.Path {
				c.State = "moved"
			}
		} else if ids := slices.DeleteFunc(slices.Concat(eligible[item.Hash], recovered[item.Payload]), func(gid string) bool {
			return item.Kind == "dir" && merges[gid] != ""
		}); len(ids) > 0 {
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
		if b.PackedPath != "" {
			scan.Warnings = append(scan.Warnings, r.Path+" 原件缺失，保留入库登记："+b.GID)
			continue
		}
		scan.Items = append(scan.Items, LocalCandidate{State: "missing", GID: b.GID, Item: local.Item{Path: r.Path, Kind: r.Kind, Metadata: r.Metadata}})
	}
}

// A case or Unicode spelling change can leave the old path accessible. Only use the
// spelling returned by the scan if both names still identify the same entry.
func scannedLocalPath(src local.Source, old string, present map[string][]string) string {
	paths := present[safepath.Key(old)]
	if slices.Contains(paths, old) {
		return old
	}
	for _, rel := range paths {
		if src.SamePath(old, rel) {
			return rel
		}
	}
	return ""
}
