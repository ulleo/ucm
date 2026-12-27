package library

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/local"
)

func keepLocalMerge(src *local.Source, dir string) {
	for i, r := range src.Rules {
		if src.SamePath(r.Path, dir) {
			src.Rules[i].Path = dir
			src.Rules[i].Merge = true
			return
		}
	}
	src.Rules = append(src.Rules, local.Rule{Path: dir, Merge: true})
}

func mergeDepth(anchor string) int {
	if anchor == "." {
		return 0
	}
	return strings.Count(anchor, "/") + 1
}

func canMoveMergeAnchor(src local.Source, dir, old, current string) bool {
	if mergeDepth(old) != mergeDepth(current) {
		return false
	}
	// A missing leaf can still have a distinct parent under its old spelling.
	// Accept a rename only if the first differing directory is actually gone.
	for old != current {
		var before, after string
		before, old, _ = strings.Cut(old, "/")
		after, current, _ = strings.Cut(current, "/")
		previous := path.Join(dir, before)
		dir = path.Join(dir, after)
		if !src.SamePath(previous, dir) {
			_, err := os.Lstat(filepath.Join(src.Root, filepath.FromSlash(previous)))
			return os.IsNotExist(err)
		}
	}
	return true
}

// A chapter may have been renamed along with its parent. Use its depth to
// select possible roots, then compare all images in reading order.
func (scan *LocalPreview) findMergedMoves(inv *local.Inventory, merges map[string]string, eligible map[string][]string, originals map[string]localBook, books []localBook, ignored func(local.Item) bool) {
	blocked := make(map[string]bool)
	block := func(dir string) {
		// A merge at the source root also owns every child directory.
		for ; !blocked[dir]; dir = path.Dir(dir) {
			blocked[dir] = true
		}
	}
	for _, gap := range inv.Gaps {
		if !gap.ZIP {
			block(gap.Path)
		}
	}
	for dir, b := range originals {
		if b.Record.Kind != "zip" {
			block(dir)
		}
	}
	depths := make(map[int]bool)
	for _, anchor := range merges {
		depths[mergeDepth(anchor)] = true
	}
	var roots []string
	for _, item := range inv.Items {
		if item.Kind == "zip" {
			continue
		}
		if item.Kind == "merge" || ignored(item) {
			block(item.Path)
			continue
		}
		// Try each possible parent, keeping the spelling returned by the scan.
		for dir, depth := item.Path, 0; ; dir, depth = path.Dir(dir), depth+1 {
			if depths[depth] {
				roots = append(roots, dir)
			}
			if dir == "." {
				break
			}
		}
	}
	slices.Sort(roots)
	for _, dir := range slices.Compact(roots) {
		if blocked[dir] || originals[dir].GID != "" {
			continue
		}
		book, err := local.Stream(scan.Source, local.Record{Path: dir, Kind: "merge"}, nil)
		if err != nil || !slices.ContainsFunc(eligible[book.Hash], func(gid string) bool {
			anchor, ok := merges[gid]
			return ok && canMoveMergeAnchor(scan.Source, dir, anchor, book.MergeAnchor)
		}) {
			continue
		}
		// A missing chapter may still have an accessible parent under a
		// different spelling. Check the proposed rule just like a manual edit.
		proposed := scan.Source
		proposed.Rules = slices.Clone(proposed.Rules)
		keepLocalMerge(&proposed, dir)
		if err := checkLocalBoundaries(proposed, books); err != nil {
			scan.Warnings = append(scan.Warnings, err.Error())
			continue
		}
		inv.Items = slices.DeleteFunc(inv.Items, func(item local.Item) bool {
			if !underLocalPath(scan.Source, dir, item.Path) {
				return false
			}
			if item.Kind == "zip" {
				book.Mixed = book.Mixed || item.Mixed
				return false
			}
			block(item.Path)
			return true
		})
		inv.Items = append(inv.Items, book)
	}
	slices.SortFunc(inv.Items, func(a, b local.Item) int { return strings.Compare(a.Path, b.Path) })
}
