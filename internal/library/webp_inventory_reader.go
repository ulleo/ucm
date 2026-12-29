package library

import (
	"archive/zip"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"math"
	"os"

	"github.com/ulleo/ucm/internal/local"
)

// The ZIP directory and ComicInfo can be anywhere. Read them normally
// before starting the sequential pass over the entries.
func (old *webPArchive) inspectInventory() error {
	f, err := os.Open(old.file.dest)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := old.file.checkArchiveFile(f); err != nil {
		return err
	}
	if err := old.readInventory(f, old.file.info.Size()); err != nil {
		return err
	}
	if !old.file.unchanged() {
		return errors.New("盘点时 CBZ 已变化，请重新盘点。")
	}
	return nil
}

func (old *webPArchive) readInventory(src io.ReaderAt, size int64) error {
	r := inventoryReader{src: src, size: size}
	z, err := zip.NewReader(&r, size)
	if err != nil {
		return err
	}
	if err := checkWebPDescription(z, old.file, old.book); err != nil {
		return err
	}
	// A well-named WebP book usually needs no conversion checksum. Actual
	// bytes still decide eligibility, including misleading .webp suffixes.
	needsChecksum := false
	number := 0
	for _, entry := range z.File {
		if local.ArchiveImage(entry) {
			number++
			if entry.Name != webPPageName(number) {
				needsChecksum = true
				break
			}
		}
	}
	r.start(needsChecksum)
	old.info, err = inspectWebP(z, old.book, old.registered)
	if err != nil || old.info.Ready {
		return err
	}
	old.checksum, err = r.checksum()
	return err
}

// archive/zip reads local headers, skips names and extra fields, then
// requests compressed data. Serve forward reads from one buffered stream.
// Backward reads never change that stream's order or skip bytes in the hash.
type inventoryReader struct {
	src       io.ReaderAt
	size, pos int64
	stream    *bufio.Reader
	sum       hash.Hash
}

func (r *inventoryReader) start(checksum bool) {
	r.pos = 0
	var raw io.Reader = io.NewSectionReader(r.src, 0, r.size)
	if checksum {
		r.sum = sha256.New()
		raw = io.TeeReader(raw, r.sum)
	}
	r.stream = bufio.NewReaderSize(raw, 128<<10)
}

func (r *inventoryReader) ReadAt(p []byte, off int64) (int, error) {
	if r.stream == nil || off < r.pos || off > r.size {
		return r.src.ReadAt(p, off)
	}
	// Jump over large gaps only when their bytes aren't needed for SHA-256.
	if r.sum == nil && off-r.pos > int64(r.stream.Size()) {
		r.stream.Reset(io.NewSectionReader(r.src, off, r.size-off))
		r.pos = off
	}
	for r.pos < off {
		skipped, err := r.stream.Discard(int(min(off-r.pos, math.MaxInt)))
		r.pos += int64(skipped)
		if err != nil {
			return 0, err
		}
	}
	n, err := io.ReadFull(r.stream, p)
	r.pos += int64(n)
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	return n, err
}

func (r *inventoryReader) checksum() (string, error) {
	if r.sum == nil {
		// The page headers disagreed with otherwise canonical WebP names.
		r.start(true)
	}
	n, err := io.Copy(io.Discard, r.stream)
	if err != nil {
		return "", err
	}
	if r.pos+n != r.size {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(r.sum.Sum(nil)), nil
}
