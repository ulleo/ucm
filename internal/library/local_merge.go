package library

import (
	"path"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/safepath"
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
func (scan *localScan) findMergedMoves(inv *local.Inventory, merges map[string]string, eligible map[string][]string, originals map[string]localBook, books []localBook, ignored func(local.Item) bool) {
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
	anchors := make(map[string]bool)
	for _, anchor := range merges {
		anchors[safepath.Key(anchor)] = true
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
		for dir := item.Path; ; dir = path.Dir(dir) {
			anchor := "."
			if dir != item.Path {
				anchor = strings.TrimPrefix(item.Path, dir+"/")
			}
			if anchors[safepath.Key(anchor)] {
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
		book, err := local.Stream(scan.src, local.Record{Path: dir, Kind: "merge"}, nil)
		if err != nil || !slices.ContainsFunc(eligible[book.Hash], func(gid string) bool {
			anchor, ok := merges[gid]
			return ok && scan.src.SamePath(path.Join(dir, anchor), path.Join(dir, book.MergeAnchor))
		}) {
			continue
		}
		// A missing chapter may still have an accessible parent under a
		// different spelling. Check the proposed rule just like a manual edit.
		proposed := scan.src
		proposed.Rules = slices.Clone(proposed.Rules)
		keepLocalMerge(&proposed, dir)
		if err := checkLocalBoundaries(proposed, books); err != nil {
			scan.Warnings = append(scan.Warnings, err.Error())
			continue
		}
		inv.Items = slices.DeleteFunc(inv.Items, func(item local.Item) bool {
			if !underLocalPath(scan.src, dir, item.Path) {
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
