package local

import (
	"archive/zip"
	"bytes"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/pagecodec"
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

// Dimensions reads a bounded header using the same index and directory
// confinement as Read. Full verification still happens on the page request.
func (p *Pages) Dimensions(index int) pagecodec.ViewerPage {
	if index < 0 || index >= p.Len() {
		return pagecodec.ViewerPage{}
	}
	page := p.files[index]
	var r io.ReadCloser
	var err error
	if page.entry != nil {
		r, err = page.entry.Open()
	} else {
		r, _, err = p.openPageFile(page.name)
	}
	if err != nil {
		return pagecodec.ViewerPage{}
	}
	defer r.Close()
	return pagecodec.ViewerDimensions(r)
}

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

// InspectPage reads up to 64 bytes of the original page. It continues on the
// same stream only when want accepts the prefix and the page fits the limit.
// The name and uncompressed size remain available on read failures.
func (p *Pages) InspectPage(index int, limit int64, want func(prefix []byte) bool) (name string, data []byte, size int64, err error) {
	if index < 0 || index >= p.Len() {
		return "", nil, 0, errors.New("页码超出范围")
	}
	page := p.files[index]
	name = page.name
	var r io.ReadCloser
	if entry := page.entry; entry != nil {
		if name == "" {
			name = entry.Name
		}
		if entry.UncompressedSize64 > math.MaxInt64 {
			return name, nil, 0, zip.ErrFormat
		}
		size = int64(entry.UncompressedSize64)
		r, err = entry.Open()
	} else {
		r, size, err = p.openPageFile(name)
	}
	if err != nil {
		return name, nil, size, err
	}
	defer r.Close()
	data = make([]byte, min(size, 64))
	if _, err := io.ReadFull(r, data); err != nil {
		return name, nil, size, err
	}
	full := want(data) && size <= limit
	if int64(len(data)) < size {
		if !full {
			return name, data, size, nil
		}
		prefix := data
		data = make([]byte, size)
		copy(data, prefix)
		if _, err := io.ReadFull(r, data[len(prefix):]); err != nil {
			return name, nil, size, err
		}
	}
	// ReadFull can hide a ZIP checksum error returned with the last bytes.
	// Require EOF even for short prefixes and detect growing directory pages.
	var extra [1]byte
	if n, err := r.Read(extra[:]); n != 0 || err != io.EOF {
		if err == nil || err == io.EOF {
			err = errors.New("图片大小已变化")
		}
		return name, nil, size, err
	}
	// Like cbz.ReadVerifiedEntry, enforce a zero CRC even without a descriptor.
	if page.entry != nil && page.entry.CRC32 == 0 && crc32.ChecksumIEEE(data) != 0 {
		return name, nil, size, zip.ErrChecksum
	}
	return name, data, size, nil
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
	f, size, err := p.openPageFile(page.name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if size <= 0 || size > limit {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, size))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != size {
		return nil, io.ErrUnexpectedEOF
	}
	return data, nil
}

func (p *Pages) openPageFile(rel string) (*os.File, int64, error) {
	// A file may have been replaced by a link since enumeration.
	name := filepath.FromSlash(rel)
	if err := checkPageParents(p.root, name); err != nil {
		return nil, 0, err
	}
	before, err := p.root.Lstat(name)
	if err != nil {
		return nil, 0, err
	}
	if !before.Mode().IsRegular() {
		return nil, 0, errors.New("图片不是普通文件")
	}
	f, err := p.root.Open(name)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	if !os.SameFile(before, info) {
		f.Close()
		return nil, 0, errors.New("图片已更换")
	}
	return f, info.Size(), nil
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
