package library

import (
	"path"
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

// Without the original rule, a renamed merged directory looks like several
// unrelated books. Try only roots consistent with the first page's directory,
// then require a complete scan and a match of the entire ordered image set.
func (scan *localScan) findMergedMoves(inv *local.Inventory, merges map[string]string, eligible map[string][]string, originals map[string]localBook, ignored map[local.Ignored]bool) {
	blocked := make(map[string]bool)
	block := func(dir string) {
		// A merge at the source root also owns every child directory.
		for ; !blocked[dir]; dir = path.Dir(dir) {
			blocked[dir] = true
		}
	}
	for _, gap := range inv.Gaps {
		block(gap)
	}
	for dir, b := range originals {
		if b.Record.Kind != "zip" {
			block(dir)
		}
	}
	anchors := make(map[string]bool)
	for _, anchor := range merges {
		anchors[anchor] = true
	}
	var roots []string
	for _, item := range inv.Items {
		if item.Kind == "zip" {
			continue
		}
		if item.Kind == "merge" || ignored[local.Ignored{Path: item.Path, Hash: item.Hash}] {
			block(item.Path)
			continue
		}
		for anchor := range anchors {
			if anchor == "." {
				roots = append(roots, item.Path)
			} else if item.Path == anchor {
				roots = append(roots, ".")
			} else if root, ok := strings.CutSuffix(item.Path, "/"+anchor); ok {
				roots = append(roots, root)
			}
		}
	}
	slices.Sort(roots)
	for _, dir := range slices.Compact(roots) {
		if blocked[dir] || originals[dir].GID != "" {
			continue
		}
		book, err := local.Stream(scan.src, local.Record{Path: dir, Kind: "merge"}, nil)
		if err != nil || !slices.ContainsFunc(eligible[book.Hash], func(gid string) bool {
			return merges[gid] == book.MergeAnchor
		}) {
			continue
		}
		inv.Items = slices.DeleteFunc(inv.Items, func(item local.Item) bool {
			if !underLocalPath(dir, item.Path) {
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
