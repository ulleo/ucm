package local

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
)

type scanner struct {
	root  *os.Root
	rules rules
	Inventory
}

func Scan(src Source) (Inventory, error) {
	root, err := os.OpenRoot(src.Root)
	if err != nil {
		return Inventory{}, err
	}
	defer root.Close()
	s := scanner{root: root, rules: indexRules(src)}
	_, err = s.walk(".", s.rules.at(Rule{}, "."), nil)
	slices.SortFunc(s.Items, func(a, b Item) int { return strings.Compare(a.Path, b.Path) })
	slices.Sort(s.Gaps)
	slices.Sort(s.Warnings)
	return s.Inventory, err
}

func (s *scanner) gap(name string, err error) {
	s.Gaps = append(s.Gaps, name)
	if err != nil {
		s.Warnings = append(s.Warnings, fmt.Sprintf("%s 未能完整读取：%v", name, err))
	}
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
		s.gap(dir, nil)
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
			child, err := s.walk(rel, s.rules.at(r, rel), merged)
			if err != nil {
				s.gap(rel, err)
				if merged != nil {
					merged.incomplete = true
				}
			}
			childImages = childImages || child
		case !entry.Type().IsRegular():
			s.gap(rel, nil)
		case strings.EqualFold(name, "ComicInfo.xml") && owner:
			metadata = append(metadata, file{name: rel})
		case cbz.ImageName(name) && r.Mode != "zip":
			book.pages = append(book.pages, file{name: rel})
			images = true
		case strings.EqualFold(path.Ext(name), ".zip") && r.Mode != "images":
			item, err := s.archive(rel, r)
			if err != nil || item.Pages == 0 {
				s.gap(rel, err)
				continue
			}
			archives = append(archives, item)
		}
	}
	for _, archive := range archives {
		archive.Mixed = images
		s.Items = append(s.Items, archive)
	}
	book.mixed = book.mixed || (images && len(archives) > 0)
	if owner && book.incomplete {
		s.gap(dir, nil)
	} else if owner && len(book.pages) > 0 {
		kind := "dir"
		if r.Merge {
			kind = "merge"
		}
		item, err := s.book(dir, kind, book.pages, metadata, r)
		if err != nil {
			s.gap(dir, err)
		} else {
			item.Mixed = book.mixed || (!r.Merge && childImages)
			s.Items = append(s.Items, item)
		}
	}
	return childImages || images, nil
}
