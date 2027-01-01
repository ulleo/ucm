package library

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/safepath"
	"github.com/ulleo/ucm/internal/tasks"
)

type LocalCandidate struct {
	Item    local.Item      `json:"item"`
	State   string          `json:"state"`
	GID     string          `json:"gid"`
	Matches []string        `json:"matches"`
	Current *local.Metadata `json:"current"`

	// Filled only for display, after the confirmation token is computed.
	NumberRank *int `json:"number_rank,omitempty"`
	VolumeRank *int `json:"volume_rank,omitempty"`
}

type LocalPreview struct {
	Source   local.Source     `json:"source"`
	Token    string           `json:"token"`
	Items    []LocalCandidate `json:"items"`
	Warnings []string         `json:"warnings"`
}

type localScanInput struct {
	database string
	src      local.Source
	books    []localBook
}

type localInventoryReader func(local.Source, func(int, int, string)) (local.Inventory, error)

func (s *Service) PreviewLocal(id string) (LocalPreview, error) {
	report := func(int, int, string) {}
	input, err := readSnapshot(s, func(db sqliteReader) (localScanInput, error) {
		return readLocalScanInput(db, s.path, id, report)
	})
	if err != nil {
		return LocalPreview{}, err
	}
	preview, err := input.scan(nil, "扫描", report, local.ScanWithProgress)
	if err == nil {
		preview.rankChapters()
	}
	return preview, err
}

func (scan *LocalPreview) rankChapters() {
	// The two ComicInfo hints are independent. A blank has no rank so it
	// stays last in either direction, even when the first real rank is 0.
	rank := func(value func(*local.Metadata) string, key func(string) chapterKey, set func(*LocalCandidate, *int)) {
		var keys []chapterKey
		var rows []*LocalCandidate
		for i := range scan.Items {
			c := &scan.Items[i]
			if text := strings.TrimSpace(value(&c.Item.Metadata)); text != "" {
				keys = append(keys, key(text))
				rows = append(rows, c)
			}
		}
		ranks := chapterRanks(keys)
		for i, c := range rows {
			set(c, &ranks[i])
		}
	}
	rank(func(m *local.Metadata) string { return m.Number },
		func(s string) chapterKey { return newChapterKey(s, false, "") },
		func(c *LocalCandidate, r *int) { c.NumberRank = r })
	rank(func(m *local.Metadata) string { return m.Volume },
		func(s string) chapterKey { return regularNumberKey(normalizedNumber(s)) },
		func(c *LocalCandidate, r *int) { c.VolumeRank = r })
}

func localScanSource(db sqliteReader, id string) (local.Source, error) {
	src, err := readLocalSource(db, id)
	if err == nil && src.Disabled {
		return local.Source{}, errors.New("该本地来源已停用，请先启用。")
	}
	return src, err
}

func readLocalScanInput(db sqliteReader, database, id string, report tasks.Report) (localScanInput, error) {
	src, err := localScanSource(db, id)
	if err != nil {
		return localScanInput{}, err
	}
	report(0, 0, src.Name+" · 正在读取工作库")
	books, err := readLocalBooks(db)
	return localScanInput{database: database, src: src, books: books}, err
}

func (input localScanInput) scan(tx *sql.Tx, stage string, report tasks.Report, read localInventoryReader) (LocalPreview, error) {
	inv, root, err := readLocalInventory(input.src, stage, report, read)
	if err != nil {
		return LocalPreview{}, err
	}
	return input.preview(tx, inv, root)
}

func readLocalInventory(src local.Source, stage string, report tasks.Report, read localInventoryReader) (local.Inventory, os.FileInfo, error) {
	root, err := os.Stat(src.Root)
	if err != nil {
		return local.Inventory{}, nil, err
	}
	prefix := src.Name + " · " + stage + " · "
	inv, err := read(src, func(current, total int, message string) {
		report(current, total, prefix+message)
	})
	if err == nil {
		report(0, 0, prefix+"正在比对工作库记录")
	}
	return inv, root, err
}

func (input localScanInput) preview(tx *sql.Tx, inv local.Inventory, root os.FileInfo) (LocalPreview, error) {
	var scan LocalPreview
	src, books := input.src, input.books
	// An offline drive may have hidden aliases when its rules were saved.
	if err := checkLocalBoundaries(src, books); err != nil {
		return scan, err
	}
	scan.Source = src
	scan.Warnings = inv.Warnings
	observed := scan.match(inv, books)
	if after, err := os.Stat(src.Root); err != nil || !os.SameFile(root, after) {
		return scan, errLocalExpired
	}
	if tx != nil && len(observed) != 0 {
		marked, err := issueGIDs(tx, issueLocal)
		if err != nil {
			return scan, err
		}
		for gid, reason := range observed {
			if reason == "" && !marked[gid] {
				continue
			}
			if err := setBookIssue(tx, gid, issueLocal, reason); err != nil {
				return scan, err
			}
		}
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
	token, err := localToken(input.database, books, inv.Gaps, scan)
	scan.Token = token
	return scan, err
}

// Only reads of the registered original establish success or failure. An
// inferred move or reconnection still needs the user's confirmation.
func (scan *LocalPreview) match(inv local.Inventory, books []localBook) map[string]string {
	observed := make(map[string]string)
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
		if r.SourceID == scan.Source.ID {
			originals[r.Path] = b
			// Gaps prevent inferring absence, not recognizing an observed book.
			if rel := scannedLocalPath(scan.Source, r.Path, present); rel != "" {
				observed[b.GID] = ""
				if originals[rel].GID == "" {
					originals[rel] = b
				}
			} else if local.Covers(scan.Source, r.Path, r.Kind) {
				if blocked, reason := localScanGap(scan.Source, r, inv.Gaps); blocked {
					if reason != "" {
						observed[b.GID] = reason
					}
					continue
				}
				// An empty or unreadable original cannot move or be cleaned up.
				if _, err := os.Lstat(filepath.Join(scan.Source.Root, filepath.FromSlash(r.Path))); os.IsNotExist(err) {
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
	for _, skip := range scan.Source.Ignored {
		ignoredPaths[skip.Hash] = append(ignoredPaths[skip.Hash], skip.Path)
	}
	ignored := func(item local.Item) bool {
		return slices.ContainsFunc(ignoredPaths[item.Hash], func(rel string) bool {
			return scan.Source.SamePath(rel, item.Path)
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
	return observed
}

// An unreadable ancestor prevents cleanup, but does not mean each book below
// it failed. A merged book owns its subdirectories, never the ZIPs inside.
func localScanGap(src local.Source, r local.Record, gaps []local.Gap) (blocked bool, reason string) {
	for _, gap := range gaps {
		merged := r.Kind == "merge" && !gap.ZIP && underLocalPath(src, r.Path, gap.Path)
		if !merged && !underLocalPath(src, gap.Path, r.Path) {
			continue
		}
		blocked = true
		if gap.Reason != "" && (merged || gap.ZIP == (r.Kind == "zip") && src.SamePath(gap.Path, r.Path)) {
			return true, gap.Reason
		}
	}
	return blocked, ""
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
