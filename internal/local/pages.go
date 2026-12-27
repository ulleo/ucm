package local

import (
	"archive/zip"
	"cmp"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
)

type file struct {
	name  string
	entry *zip.File
}

func (f file) copy(root *os.Root, w io.Writer) error {
	if f.entry != nil {
		return cbz.CopyVerifiedEntry(w, f.entry)
	}
	in, err := root.Open(filepath.FromSlash(f.name))
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.Copy(w, in)
	return err
}

func hidden(name string) bool {
	return strings.HasPrefix(name, ".") || strings.EqualFold(name, "__MACOSX")
}

func (s *scanner) archive(rel string, r Rule) (Item, error) {
	f, err := s.root.Open(filepath.FromSlash(rel))
	if err != nil {
		return Item{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Item{}, err
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return Item{}, err
	}
	var pages, metadata []file
	for _, entry := range z.File {
		name := strings.ReplaceAll(entry.Name, "\\", "/")
		if !entry.Mode().IsRegular() {
			continue
		}
		// Reject hidden components (including "..") before cleaning away
		// harmless "." components in both image and ComicInfo paths.
		if slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool {
			return part == "" || part != "." && hidden(part)
		}) {
			continue
		}
		name = path.Clean(name)
		if !fs.ValidPath(name) || len(name) >= 3 && name[1:3] == ":/" {
			continue
		}
		if cbz.ImageName(name) {
			pages = append(pages, file{name, entry})
		} else if strings.EqualFold(path.Base(name), "ComicInfo.xml") {
			metadata = append(metadata, file{name, entry})
		}
	}
	if len(pages) == 0 {
		return Item{}, nil
	}
	return s.book(rel, "zip", pages, metadata, r)
}

func pageOrder(a, b file) int {
	aDir, bDir := path.Dir(a.name), path.Dir(b.name)
	if aDir == "." && bDir != "." {
		return -1
	}
	if aDir != "." && bDir == "." {
		return 1
	}
	return cmp.Or(cbz.Natural(aDir, bDir), strings.Compare(aDir, bDir), cbz.Natural(path.Base(a.name), path.Base(b.name)), strings.Compare(a.name, b.name))
}

// A single directory keeps its names unless multiple entries collide.
// Flatten the entire book together so every page has a unique sortable name.
func flatten(pages []file) bool {
	dir := path.Dir(pages[0].name)
	seen := map[string]bool{}
	for _, p := range pages {
		name := strings.ToLower(path.Base(p.name))
		if path.Dir(p.name) != dir || seen[name] || strings.ContainsAny(name, "\\:") {
			return true
		}
		seen[name] = true
	}
	return false
}

func (s *scanner) book(rel, kind string, pages, metadata []file, r Rule) (Item, error) {
	title := filepath.Base(filepath.Join(s.root.Name(), filepath.FromSlash(rel)))
	if kind == "zip" {
		title = strings.TrimSuffix(title, path.Ext(title))
	}
	item := Item{Path: rel, Kind: kind, Pages: len(pages), Metadata: Metadata{Title: title}}
	if s.out == nil {
		item.metadata(s.root, metadata, pages, r)
	}
	slices.SortStableFunc(pages, pageOrder)
	if kind == "merge" {
		// Locate the original boundary even when all pages share a single child.
		item.MergeAnchor = path.Dir(strings.TrimPrefix(pages[0].name, rel+"/"))
	}
	number := flatten(pages)
	var content, payload cbz.Payload
	for i, p := range pages {
		name := path.Base(p.name)
		if number {
			name = fmt.Sprintf("%04d%s", i+1, path.Ext(name))
		}
		dest := io.MultiWriter(content.Entry(""), payload.Entry(name))
		if s.out != nil {
			w, err := s.out.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
			if err != nil {
				return Item{}, err
			}
			dest = io.MultiWriter(dest, w)
		}
		if err := p.copy(s.root, dest); err != nil {
			return Item{}, err
		}
		s.progress.pages++
		s.progress.emit(s.progress.pages == 1)
	}
	item.Hash = content.Fingerprint()
	item.Payload = payload.Fingerprint()
	s.progress.books++
	return item, nil
}
