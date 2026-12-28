package local

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"io"
	"os"
	"path/filepath"
	"time"
)

// PreviewCache holds no open files or image data. Only the scanner building
// a preview writes it. All confirmation attempts read the same snapshot.
type PreviewCache struct {
	source, path string
	root         os.FileInfo
	before       int64
	images       map[string]cachedImage
	archives     map[string]cachedArchive
}

type cachedImage struct {
	version fileVersion
	digest  [sha256.Size]byte
}

// A ZIP is one original. Reuse its two final fingerprints only after also
// checking the full directory in its original order. ComicInfo is always read separately.
type cachedArchive struct {
	version       fileVersion
	hash, payload string
	directory     [sha256.Size]byte
}

// Include all entries, even attachments and hidden files. Only save a
// fixed-size digest, without keeping ZIP file handles or entry lists alive.
func directoryDigest(z *zip.Reader) [sha256.Size]byte {
	h := sha256.New()
	var buf [48]byte
	for _, e := range z.File {
		b := binary.LittleEndian.AppendUint16(buf[:0], e.CreatorVersion)
		b = binary.LittleEndian.AppendUint16(b, e.ReaderVersion)
		b = binary.LittleEndian.AppendUint16(b, e.Flags)
		b = binary.LittleEndian.AppendUint16(b, e.Method)
		b = binary.LittleEndian.AppendUint16(b, e.ModifiedDate)
		b = binary.LittleEndian.AppendUint16(b, e.ModifiedTime)
		b = binary.LittleEndian.AppendUint32(b, e.CRC32)
		b = binary.LittleEndian.AppendUint64(b, e.CompressedSize64)
		b = binary.LittleEndian.AppendUint64(b, e.UncompressedSize64)
		b = binary.LittleEndian.AppendUint32(b, e.ExternalAttrs)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(e.Name)))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(e.Extra)))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(e.Comment)))
		h.Write(b)
		h.Write([]byte(e.Name))
		h.Write(e.Extra)
		h.Write([]byte(e.Comment))
	}
	return [sha256.Size]byte(h.Sum(nil))
}

func ScanForPreview(src Source, report func(int, int, string)) (Inventory, *PreviewCache, error) {
	s := scanner{save: &PreviewCache{
		source: src.ID, path: src.Root, before: time.Now().Unix(),
		images: make(map[string]cachedImage), archives: make(map[string]cachedArchive),
	}}
	inv, err := s.scan(src, report)
	if err != nil {
		return Inventory{}, nil, err
	}
	return inv, s.save, nil
}

// Recheck always inventories the source again. Missing or inapplicable caches
// fall back to a complete read, just like ScanWithProgress.
func (c *PreviewCache) Recheck(src Source, report func(int, int, string)) (Inventory, error) {
	s := scanner{reuse: c}
	return s.scan(src, report)
}

func (s *scanner) bindCache(src Source) {
	if s.save == nil && s.reuse == nil {
		return
	}
	root, err := s.root.Stat(".")
	if err != nil {
		s.save, s.reuse = nil, nil
		return
	}
	if s.save != nil {
		s.save.root = root
	}
	if c := s.reuse; c != nil && (c.source != src.ID || c.path != src.Root ||
		!os.SameFile(c.root, root) || time.Now().Unix() < c.before) {
		s.reuse = nil
	}
}

func (s *scanner) version(f *os.File) (fileVersion, bool) {
	if s.save != nil {
		return versionOf(f, s.save.before)
	}
	if s.reuse != nil {
		return versionOf(f, s.reuse.before)
	}
	return fileVersion{}, false
}

func (s *scanner) unchanged(f *os.File, initial fileVersion) bool {
	after, ok := s.version(f)
	return ok && initial == after
}

func (s *scanner) readImage(name string, h hash.Hash, read func(io.Reader, uint64) error) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	f, err := s.root.Open(filepath.FromSlash(name))
	if err != nil {
		return digest, err
	}
	defer f.Close()
	v, ok := s.version(f)
	if ok && s.reuse != nil {
		if saved, found := s.reuse.images[name]; found && saved.version == v {
			s.progress.reused++
			return saved.digest, nil
		}
	}
	var size uint64
	if s.out != nil {
		info, err := f.Stat()
		if err != nil {
			return digest, err
		}
		size = uint64(info.Size())
	}
	if err := read(f, size); err != nil {
		return digest, err
	}
	h.Sum(digest[:0])
	if ok && s.save != nil && s.unchanged(f, v) {
		s.save.images[name] = cachedImage{v, digest}
	}
	return digest, nil
}
