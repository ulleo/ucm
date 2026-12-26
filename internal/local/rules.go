package local

import (
	"path"
	"strings"
)

type rules map[string]Rule

func indexRules(src Source) rules {
	index := make(rules, len(src.Rules))
	for _, r := range src.Rules {
		index[r.Path] = r
	}
	return index
}

// A child-name convention applies at one level. Its resulting value can
// still be inherited by the books beneath that child.
func (index rules) at(parent Rule, dir string) Rule {
	r := index[dir]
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

func (index rules) resolve(dir string) Rule {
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
	mode := indexRules(src).resolve(rel).Mode
	return mode != "ignore" && (kind == "zip" && mode != "images" || kind != "zip" && mode != "zip")
}
