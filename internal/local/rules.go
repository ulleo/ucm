package local

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// SamePath accepts two spellings only when the volume itself resolves both
// to the same entry. Distinct files on case-sensitive volumes stay distinct.
func (src Source) SamePath(a, b string) bool {
	if a == b {
		return true
	}
	if !strings.EqualFold(a, b) {
		return false
	}
	left, err := os.Lstat(filepath.Join(src.Root, filepath.FromSlash(a)))
	if err != nil {
		return false
	}
	right, err := os.Lstat(filepath.Join(src.Root, filepath.FromSlash(b)))
	return err == nil && os.SameFile(left, right)
}

type RuleIndex struct {
	src    Source
	byName map[string][]Rule
}

func IndexRules(src Source) RuleIndex {
	index := RuleIndex{src: src, byName: make(map[string][]Rule, len(src.Rules))}
	for _, r := range src.Rules {
		key := strings.ToLower(r.Path)
		index.byName[key] = append(index.byName[key], r)
	}
	return index
}

func (index RuleIndex) lookup(dir string) (rule Rule, duplicate bool) {
	for _, candidate := range index.byName[strings.ToLower(dir)] {
		if index.src.SamePath(candidate.Path, dir) {
			if rule.Path != "" {
				return rule, true
			}
			rule = candidate
		}
	}
	return rule, false
}

func (index RuleIndex) DuplicatePath() string {
	for _, r := range index.src.Rules {
		if _, duplicate := index.lookup(r.Path); duplicate {
			return r.Path
		}
	}
	return ""
}

// A merge owns all image directories below it. Even a temporarily ignored
// book must retain its boundary when the user resumes scanning it.
func (index RuleIndex) PreservesBoundary(rec Record) bool {
	if rec.Kind == "zip" {
		return true
	}
	for dir := rec.Path; ; dir = path.Dir(dir) {
		r, duplicate := index.lookup(dir)
		// Once the original moves, the volume can no longer confirm an
		// old spelling. Recheck that alias if the directory reappears.
		if dir == rec.Path && rec.Kind == "merge" && r.Path == "" {
			if _, err := os.Lstat(filepath.Join(index.src.Root, filepath.FromSlash(dir))); os.IsNotExist(err) {
				r.Merge = slices.ContainsFunc(index.byName[strings.ToLower(dir)], func(candidate Rule) bool {
					return candidate.Merge && strings.EqualFold(candidate.Path, dir)
				})
			}
		}
		if duplicate || r.Merge != (dir == rec.Path && rec.Kind == "merge") {
			return false
		}
		if dir == path.Dir(dir) {
			return true
		}
	}
}

// A child-name convention applies at one level. Its resulting value can
// still be inherited by the books beneath that child.
func (index RuleIndex) at(parent Rule, dir string) Rule {
	r, _ := index.lookup(dir)
	name := path.Base(dir)
	switch parent.Children {
	case "artist":
		parent.Artist = name
	case "group":
		parent.Group = name
	case "folder":
		parent.Folder = name
	case "series":
		parent.Series = name
	}
	inherit := func(value, fallback string) string {
		switch value {
		case "":
			return fallback
		case "-":
			return ""
		}
		return value
	}
	r.Mode = inherit(r.Mode, parent.Mode)
	r.Artist = inherit(r.Artist, parent.Artist)
	r.Group = inherit(r.Group, parent.Group)
	r.Language = inherit(r.Language, parent.Language)
	r.Folder = inherit(r.Folder, parent.Folder)
	r.Series = inherit(r.Series, parent.Series)
	return r
}

func (index RuleIndex) resolve(dir string) Rule {
	r := index.at(Rule{}, ".")
	if dir == "." {
		return r
	}
	prefix := ""
	for name := range strings.SplitSeq(dir, "/") {
		if r.Mode == "ignore" {
			break
		}
		prefix = path.Join(prefix, name)
		r = index.at(r, prefix)
	}
	return r
}

// Covers checks whether this kind of original was included by the rules.
// A filtered-out record must never become eligible for missing-book cleanup.
func Covers(src Source, rel, kind string) bool {
	if kind == "zip" {
		rel = path.Dir(rel)
	}
	mode := IndexRules(src).resolve(rel).Mode
	return mode != "ignore" && (kind == "zip" && mode != "images" || kind != "zip" && mode != "zip")
}
