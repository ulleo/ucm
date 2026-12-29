package library

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/safepath"
)

type archivePath struct {
	rel, dest string
	info      os.FileInfo
}

func sameVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (p *archivePath) openOwned(gid string, registered bool) (*os.File, *zip.Reader, error) {
	f, z, err := p.openArchive()
	if err != nil {
		return nil, nil, err
	}
	if err := checkOwnership(z, gid, registered); err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, z, nil
}

func (p *archivePath) openArchive() (*os.File, *zip.Reader, error) {
	if p.info == nil || !p.info.Mode().IsRegular() {
		return nil, nil, errors.New("旧件不是普通文件")
	}
	f, err := os.Open(p.dest)
	if err != nil {
		return nil, nil, err
	}
	z, err := p.archiveReader(f)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, z, nil
}

func (p *archivePath) archiveReader(f *os.File) (*zip.Reader, error) {
	if err := p.checkArchiveFile(f); err != nil {
		return nil, err
	}
	return zip.NewReader(f, p.info.Size())
}

func (p *archivePath) checkArchiveFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil || !sameVersion(info, p.info) || !singleLink(p.dest, info) {
		return errors.New("CBZ 已变化或存在硬链接")
	}
	p.info = info // Windows resolves the file ID lazily for path-based FileInfo.
	return nil
}

var errUnknownArchive = errors.New("CBZ 归属不明")

// Even a registered path can belong to another work. Every Gid in every
// root metadata entry must agree. An unregistered copy needs a positive ID.
func checkOwnership(z *zip.Reader, gid string, known bool) error {
	if strings.HasPrefix(gid, "local:") {
		doc, _, err := readTargetDescription(z)
		if err != nil {
			return err
		}
		if doc.IDs[0] != gid {
			return errors.New("GID 不一致")
		}
		return nil
	}
	for _, entry := range z.File {
		if !strings.EqualFold(entry.Name, "ComicInfo.xml") {
			continue
		}
		const limit = 8 << 20
		if entry.UncompressedSize64 > limit {
			return errors.New("ComicInfo 文件过大")
		}
		var metadata bytes.Buffer
		if err := cbz.CopyVerifiedEntry(&metadata, entry); err != nil {
			return err
		}
		var doc struct {
			IDs []string `xml:"Gid"`
		}
		if err := cbz.DecodeMetadata(&metadata, &doc); err != nil {
			return err
		}
		for _, id := range doc.IDs {
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			if id != gid {
				return errors.New("GID 不一致")
			}
			known = true
		}
	}
	if !known {
		return errUnknownArchive
	}
	return nil
}

func previousArchive(db sqliteReader, lib *cbz.Library, book cbz.Book, root string) (archivePath, error) {
	if book.PackedPath == "" {
		return archivePath{}, nil
	}
	dest, err := lib.Previous(book.GID, book.PackedPath)
	if dest == "" || err != nil {
		return archivePath{}, err
	}
	info, err := os.Lstat(dest)
	old := archivePath{book.PackedPath, dest, info}
	if err != nil {
		return archivePath{}, err
	}
	f, _, err := old.openOwned(book.GID, root == lib.Root())
	if errors.Is(err, errUnknownArchive) && matchesOriginal(db, root, book, old.dest) {
		f, _, err = old.openOwned(book.GID, true)
	}
	if err != nil {
		if root != lib.Root() {
			// The same name in a different library is just an occupied
			// candidate. Do not read its payload or schedule its cleanup.
			return archivePath{}, nil
		}
		return archivePath{}, err
	}
	f.Close()
	return old, nil
}

// A byte-for-byte copy of a registered legacy CBZ may predate Gid.
// Never write to or clean up the original library during the comparison.
func matchesOriginal(db sqliteReader, root string, book cbz.Book, dest string) bool {
	if root == "" {
		return false
	}
	original, err := cbz.NewLibrary(db, root)
	if err != nil || original.Root() != root {
		return false
	}
	path, err := original.Resolve(book.GID, book.PackedPath)
	if err != nil {
		return false
	}
	return sameContents(path, dest)
}

func chooseArchive(lib *cbz.Library, book cbz.Book, previous archivePath) (archivePath, error) {
	names := slices.Clone(book.Candidates)
	old := safepath.Key(strings.ReplaceAll(book.PackedPath, "\\", "/"))
	if len(names) == 2 && safepath.Key(names[1]) == old {
		names[0], names[1] = names[1], names[0]
	}
	for _, rel := range names {
		dest, err := lib.Resolve(book.GID, rel)
		if err != nil {
			continue
		}
		info, err := os.Lstat(dest)
		path := archivePath{rel, dest, info}
		if os.IsNotExist(err) {
			return path, nil
		}
		if err == nil {
			if sameVersion(info, previous.info) {
				path.info = previous.info
				return path, nil
			}
			f, _, err := path.openOwned(book.GID, false)
			if err == nil {
				f.Close()
				return path, nil
			}
		}
	}
	return archivePath{}, errors.New("名称冲突或路径不安全，请检查书库和同名作品")
}

// Paths from Resolve are physical. Use the verified parent handle for each
// mkdir, and retain the leaf handle for every publication and rollback.
func openOutputDir(path string, prefetch bool) (*os.Root, error) {
	dir, err := os.OpenRoot(path)
	if os.IsNotExist(err) && filepath.Dir(path) != path {
		// A previous book can still need a new title or its fallback
		// name after a trigger or a conflict. Never reserve a potential
		// archive filename by creating a directory ahead of its turn.
		if prefetch && strings.EqualFold(filepath.Ext(path), ".cbz") {
			return nil, errors.New("请按入库顺序创建与 CBZ 同名的目录")
		}
		parent, err := openOutputDir(filepath.Dir(path), prefetch)
		if err != nil {
			return nil, err
		}
		defer parent.Close()
		name := filepath.Base(path)
		if err := parent.Mkdir(name, 0755); err != nil {
			return nil, err
		}
		return parent.OpenRoot(name)
	}
	if err != nil {
		return nil, err
	}
	if !sameDirectory(dir, path) {
		dir.Close()
		return nil, errors.New("书库目录已变化")
	}
	return dir, nil
}

func sameDirectory(dir *os.Root, path string) bool {
	held, err := dir.Stat(".")
	if err != nil {
		return false
	}
	actual, err := os.Lstat(path)
	if err != nil || !actual.IsDir() || !os.SameFile(held, actual) {
		return false
	}
	resolved, err := safepath.Physical(path)
	return err == nil && resolved == path
}
