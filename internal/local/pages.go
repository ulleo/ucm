package local

import (
	"archive/zip"
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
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

func hidden(name string) bool {
	return strings.HasPrefix(name, ".") || strings.EqualFold(name, "__MACOSX")
}

func archiveName(entry *zip.File) string {
	if !entry.Mode().IsRegular() {
		return ""
	}
	name := strings.ReplaceAll(entry.Name, "\\", "/")
	// Reject hidden components (including "..") before cleaning away
	// harmless "." components in both image and ComicInfo paths.
	if slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool {
		return part == "" || part != "." && hidden(part)
	}) {
		return ""
	}
	name = path.Clean(name)
	if !fs.ValidPath(name) || len(name) >= 3 && name[1:3] == ":/" {
		return ""
	}
	return name
}

func (s *scanner) archive(rel string, r Rule) (Item, error) {
	f, err := s.root.Open(filepath.FromSlash(rel))
	if err != nil {
		return Item{}, err
	}
	if s.index != nil {
		// The zip.File entries need the same open ReaderAt for later reads.
		s.index.archive = f
	} else {
		defer f.Close()
	}
	version, cacheable := s.version(f)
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
		name := archiveName(entry)
		if cbz.ImageName(name) {
			pages = append(pages, file{name, entry})
		} else if strings.EqualFold(path.Base(name), "ComicInfo.xml") {
			metadata = append(metadata, file{name, entry})
		}
	}
	if len(pages) == 0 {
		return Item{}, nil
	}
	if s.index != nil {
		s.index.files = pages
		return Item{}, nil
	}
	item := s.describe(rel, "zip", pages, metadata, r)
	if cacheable && s.reuse != nil {
		if a, ok := s.reuse.archives[rel]; ok && a.version == version && a.directory == directoryDigest(z) && s.unchanged(f, version) {
			item.Hash, item.Payload = a.hash, a.payload
			s.progress.reused += len(pages)
			s.progress.pages += len(pages)
			s.progress.books++
			s.progress.emit(false)
			return item, nil
		}
	}
	if err := s.fingerprint(&item, pages); err != nil {
		return Item{}, err
	}
	if cacheable && s.save != nil && s.unchanged(f, version) {
		s.save.archives[rel] = cachedArchive{version: version, hash: item.Hash, payload: item.Payload, directory: directoryDigest(z)}
	}
	return item, nil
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

func (s *scanner) describe(rel, kind string, pages, metadata []file, r Rule) Item {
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
	return item
}

// The original and projected names differ, but both fingerprints frame
// exactly the same per-page content digest.
func (s *scanner) fingerprint(item *Item, pages []file) error {
	page := sha256.New()
	var digest [sha256.Size]byte
	number := flatten(pages)
	var content, payload cbz.Payload
	for i, p := range pages {
		name := path.Base(p.name)
		if number {
			name = fmt.Sprintf("%04d%s", i+1, path.Ext(name))
		}
		page.Reset()
		read := func(src io.Reader, size uint64) error {
			if s.out == nil {
				_, err := io.Copy(page, src)
				return err
			}
			return s.out(name, size, io.TeeReader(src, page))
		}
		if p.entry != nil {
			if err := cbz.ReadVerifiedEntry(p.entry, func(src io.Reader) error {
				return read(src, p.entry.UncompressedSize64)
			}); err != nil {
				return err
			}
			page.Sum(digest[:0])
		} else {
			var err error
			digest, err = s.readImage(p.name, page, read)
			if err != nil {
				return err
			}
		}
		content.AddDigest("", digest)
		payload.AddDigest(name, digest)
		s.progress.pages++
		s.progress.emit(s.progress.pages == 1)
	}
	item.Hash = content.Fingerprint()
	item.Payload = payload.Fingerprint()
	s.progress.books++
	return nil
}
