package local

import (
	"archive/zip"
	"bytes"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
)

// Cover selects the first page as Stream would, without reading metadata or
// hashing the other pages. A missing or oversized cover returns no bytes.
func Cover(src Source, rec Record, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, nil
	}
	if _, err := filepath.Localize(rec.Path); err != nil {
		return nil, err
	}
	s := scanner{coverLimit: limit}
	if _, err := s.stream(src, rec); err != nil {
		return nil, err
	}
	return s.cover, nil
}

func (s *scanner) readCover(pages []file) error {
	first := slices.MinFunc(pages, pageOrder)
	if first.entry != nil {
		var err error
		s.cover, err = readCoverEntry(first.entry, s.coverLimit)
		return err
	}
	f, err := s.root.Open(filepath.FromSlash(first.name))
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > s.coverLimit {
		return nil
	}
	s.cover, err = io.ReadAll(io.LimitReader(f, info.Size()))
	return err
}

// ArchiveCover reads a previously identified CBZ in stored page order.
func ArchiveCover(z *zip.Reader, limit int64) ([]byte, error) {
	for _, entry := range z.File {
		name := archiveName(entry)
		if cbz.ImageName(name) && !strings.ContainsAny(name, ":\x00") {
			return readCoverEntry(entry, limit)
		}
	}
	return nil, nil
}

func readCoverEntry(entry *zip.File, limit int64) ([]byte, error) {
	if limit <= 0 || entry.UncompressedSize64 > uint64(limit) {
		return nil, nil
	}
	var data bytes.Buffer
	if err := cbz.CopyVerifiedEntry(&data, entry); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}
