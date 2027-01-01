package local

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
)

type scanner struct {
	root        *os.Root
	selected    bool
	out         PageWriter
	index       *Pages
	rules       RuleIndex
	progress    scanProgress
	save, reuse *PreviewCache
	Inventory
}

func Scan(src Source) (Inventory, error) {
	return ScanWithProgress(src, nil)
}

// ScanWithProgress reports completed root-level units, not a percentage of
// books or bytes. The total comes from the root listing already used by walk.
func ScanWithProgress(src Source, report func(current, total int, message string)) (Inventory, error) {
	var s scanner
	return s.scan(src, report)
}

func (s *scanner) scan(src Source, report func(int, int, string)) (Inventory, error) {
	root, err := os.OpenRoot(src.Root)
	if err != nil {
		return Inventory{}, err
	}
	defer root.Close()
	s.root, s.rules = root, IndexRules(src)
	s.bindCache(src)
	s.progress.report = report
	_, err = s.walk(".", s.rules.at(Rule{}, "."), nil)
	slices.SortFunc(s.Items, func(a, b Item) int { return strings.Compare(a.Path, b.Path) })
	slices.SortFunc(s.Gaps, func(a, b Gap) int { return strings.Compare(a.Path, b.Path) })
	slices.Sort(s.Warnings)
	if err == nil && report != nil {
		s.progress.current = s.progress.total
		s.progress.emit(true)
	}
	return s.Inventory, err
}

func (s *scanner) gap(g Gap, err error) {
	if err != nil {
		g.Reason = fmt.Sprintf("%s 未能完整读取：%v", g.Path, err)
		s.Warnings = append(s.Warnings, g.Reason)
	}
	s.Gaps = append(s.Gaps, g)
}

type group struct {
	pages      []file
	incomplete bool
	mixed      bool
}

// walk reports whether a directory has images, so a possible cover beside
// chapters is left for the user to confirm. A merged book owns its descendant
// images, while ZIPs are always handled in their own directories.
func (s *scanner) walk(dir string, r Rule, merged *group) (bool, error) {
	if r.Mode == "ignore" {
		s.gap(Gap{Path: dir}, nil)
		return false, nil
	}
	f, err := s.root.Open(filepath.FromSlash(dir))
	if err != nil {
		return false, err
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return false, err
	}
	if s.progress.report != nil {
		s.progress.directories++
		if dir == "." {
			s.progress.total = rootUnits(entries, r, s.rules)
		}
		if s.progress.total > 0 {
			s.progress.emit(false)
		}
	}
	owner := merged == nil
	book := merged
	if owner {
		book = &group{}
		if r.Merge {
			merged = book
		}
	}
	var archives []Item
	var metadata []file
	var childImages, images bool
	for _, entry := range entries {
		name := entry.Name()
		if hidden(name) {
			continue
		}
		rel := path.Join(dir, name)
		switch {
		case entry.IsDir():
			if s.selected && merged == nil {
				continue
			}
			childRule := s.rules.at(r, rel)
			child, err := s.walk(rel, childRule, merged)
			if err != nil {
				s.gap(Gap{Path: rel}, err)
				if merged != nil {
					merged.incomplete = true
				}
			}
			childImages = childImages || child
			if childRule.Mode != "ignore" {
				s.progress.finishEntry(dir, r)
			}
		case !entry.Type().IsRegular():
			s.gap(Gap{Path: rel}, nil)
		case strings.EqualFold(name, "ComicInfo.xml") && owner:
			metadata = append(metadata, file{name: rel})
		case cbz.ImageName(name) && r.Mode != "zip":
			book.pages = append(book.pages, file{name: rel})
			images = true
		case !s.selected && strings.EqualFold(path.Ext(name), ".zip") && r.Mode != "images":
			item, err := s.archive(rel, r)
			if err != nil {
				s.gap(Gap{Path: rel, ZIP: true}, err)
			} else if item.Pages > 0 {
				archives = append(archives, item)
			}
			s.progress.finishEntry(dir, r)
		}
	}
	for _, archive := range archives {
		archive.Mixed = images
		s.Items = append(s.Items, archive)
	}
	book.mixed = book.mixed || (images && len(archives) > 0)
	if owner && book.incomplete {
		s.gap(Gap{Path: dir}, nil)
	} else if owner && len(book.pages) > 0 {
		if s.index != nil {
			s.index.files = book.pages
			return true, nil
		}
		kind := "dir"
		if r.Merge {
			kind = "merge"
		}
		item := s.describe(dir, kind, book.pages, metadata, r)
		if err := s.fingerprint(&item, book.pages); err != nil {
			s.gap(Gap{Path: dir}, err)
		} else {
			item.Mixed = book.mixed || (!r.Merge && childImages)
			s.Items = append(s.Items, item)
		}
	}
	return childImages || images, nil
}

// PageWriter consumes the complete original under its projected archive name.
type PageWriter func(name string, info os.FileInfo, src io.Reader) error

// Stream reads just one accepted original, using the same projection as the
// preview. With a nil output it checks the current pages for removal review.
// An empty result means the original was missing before copying any pages.
func Stream(src Source, rec Record, out PageWriter) (Item, error) {
	s := scanner{out: out}
	return s.stream(src, rec)
}

func (s *scanner) stream(src Source, rec Record) (Item, error) {
	root, err := os.OpenRoot(src.Root)
	if os.IsNotExist(err) {
		return Item{}, nil
	}
	if err != nil {
		return Item{}, err
	}
	if s.index != nil && rec.Kind != "zip" {
		s.index.root = root
	} else {
		defer root.Close()
	}
	info, err := root.Lstat(filepath.FromSlash(rec.Path))
	if os.IsNotExist(err) {
		return Item{}, nil
	}
	if err != nil {
		return Item{}, err
	}
	s.root, s.rules, s.selected = root, IndexRules(src), true
	if s.index != nil {
		if err := checkPageParents(root, filepath.FromSlash(rec.Path)); err != nil {
			return Item{}, err
		}
	}
	if rec.Kind == "zip" && info.Mode().IsRegular() {
		return s.archive(rec.Path, Rule{})
	}
	if !info.IsDir() || rec.Kind != "dir" && rec.Kind != "merge" {
		return Item{}, fmt.Errorf("原件类型变化，请重新预览：%s", rec.Path)
	}
	r := s.rules.resolve(rec.Path)
	r.Merge = rec.Kind == "merge"
	if !r.Merge {
		r.Mode = "images"
	}
	if _, err = s.walk(rec.Path, r, nil); err != nil {
		return Item{}, err
	}
	if len(s.Warnings) > 0 {
		return Item{}, fmt.Errorf("无法完整读取原件：%s", s.Warnings[0])
	}
	if len(s.Items) == 0 {
		return Item{}, nil
	}
	return s.Items[0], nil
}
