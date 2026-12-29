package local

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
)

// Pages holds a fixed reading order, without loading any page contents.
// Reads can run concurrently. Close after the last read.
type Pages struct {
	files   []file
	root    *os.Root
	archive *os.File
}

// OpenPages enumerates the same original as Stream, without hashing it.
func OpenPages(src Source, rec Record) (*Pages, error) {
	p, err := listPages(src, rec)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(p.files, pageOrder)
	return p, nil
}

func listPages(src Source, rec Record) (*Pages, error) {
	if _, err := filepath.Localize(rec.Path); err != nil {
		return nil, err
	}
	p := &Pages{}
	s := scanner{index: p}
	if _, err := s.stream(src, rec); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

// ArchivePages keeps stored order. The caller owns the verified CBZ and
// must keep its underlying reader open for the lifetime of the index.
func ArchivePages(z *zip.Reader) *Pages {
	p := &Pages{}
	for _, entry := range z.File {
		if ArchiveImage(entry) {
			p.files = append(p.files, file{entry: entry})
		}
	}
	return p
}

// ArchiveImage reports whether the CBZ entry is visible in the reader.
// Hidden files and unsafe paths remain attachments during conversion.
func ArchiveImage(entry *zip.File) bool {
	name := archiveName(entry)
	return cbz.ImageName(name) && !strings.ContainsAny(name, ":\x00")
}

func (p *Pages) Close() error {
	if p.root != nil {
		return p.root.Close()
	}
	if p.archive != nil {
		return p.archive.Close()
	}
	return nil
}

func (p *Pages) Len() int { return len(p.files) }

// Read returns one zero-based page, bounded by its uncompressed byte count.
func (p *Pages) Read(index int, limit int64) ([]byte, error) {
	if index < 0 || index >= p.Len() {
		return nil, errors.New("页码超出范围")
	}
	data, err := p.read(p.files[index], limit)
	if err == nil && len(data) == 0 {
		return nil, errors.New("图片为空或超过大小限制")
	}
	return data, err
}

// os.Root confines access to the source but allows links within it. A link
// introduced since scanning can redirect a registered path to another book.
func checkPageParents(root *os.Root, name string) error {
	for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
		parent, err := root.Lstat(dir)
		if err != nil || !parent.IsDir() {
			return errors.New("图片所在目录不可用或已更换")
		}
	}
	return nil
}

func (p *Pages) read(page file, limit int64) ([]byte, error) {
	if page.entry != nil {
		return readPageEntry(page.entry, limit)
	}
	// A file may have been replaced by a link since enumeration.
	name := filepath.FromSlash(page.name)
	if err := checkPageParents(p.root, name); err != nil {
		return nil, err
	}
	before, err := p.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("图片不是普通文件")
	}
	f, err := p.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, info) {
		return nil, errors.New("图片已更换")
	}
	if info.Size() <= 0 || info.Size() > limit {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, info.Size()))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Size() {
		return nil, io.ErrUnexpectedEOF
	}
	return data, nil
}

func readPageEntry(entry *zip.File, limit int64) ([]byte, error) {
	if limit <= 0 || entry.UncompressedSize64 > uint64(limit) {
		return nil, nil
	}
	var data bytes.Buffer
	if err := cbz.CopyVerifiedEntry(&data, entry); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}
