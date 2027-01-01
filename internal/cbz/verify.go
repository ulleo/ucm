package cbz

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/safepath"
)

// Verify includes every page's CRC. Use this before granting packed status,
// transferring ownership or skipping a pack.
func (l *Library) Verify(b Book) error {
	return l.verify(b, true, nil)
}

// VerifyMetadata checks the path, ZIP directory and ComicInfo (including its
// CRC), without opening the page entries of an already packed book.
func (l *Library) VerifyMetadata(b Book) error {
	return l.verify(b, false, nil)
}

func (b Book) MatchesPath(path string) bool {
	recorded := safepath.Key(slash(path))
	return slices.ContainsFunc(b.Candidates, func(candidate string) bool { return safepath.Key(candidate) == recorded })
}

// VerifiedFingerprint retains evidence for later checks while reading the
// same stream used for CRC verification.
func (l *Library) VerifiedFingerprint(b Book) (string, error) {
	var payload string
	if err := l.verify(b, true, &payload); err != nil {
		return "", err
	}
	return payload, nil
}

func (l *Library) verify(b Book, checkPages bool, payload *string) error {
	missing := errors.New("CBZ 不存在")
	if b.PackedPath == "" {
		return missing
	}
	dest, err := l.Resolve(b.GID, b.PackedPath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dest); err != nil {
		if os.IsNotExist(err) {
			return missing
		}
		return err
	}
	if !b.MatchesPath(b.PackedPath) {
		return errors.New("CBZ 路径与当前整理结果不一致")
	}
	z, err := zip.OpenReader(dest)
	if err != nil {
		return fmt.Errorf("CBZ 元数据无法读取：%w", err)
	}
	defer z.Close()
	if err := b.CheckMetadata(&z.Reader); err != nil || !checkPages {
		return err
	}
	digest, err := EhViewerFingerprint(&z.Reader)
	if payload != nil {
		*payload = digest
	}
	return err
}

// ErrMetadataChanged also occurs when an edit is waiting to be repacked.
var ErrMetadataChanged = errors.New("ComicInfo 与当前数据库不一致")

// CheckMetadata verifies the ZIP directory and description without opening
// image entries. A full scan can continue on the same open archive.
func (b Book) CheckMetadata(z *zip.Reader) error {
	var metadata *zip.File
	hasPayload := false
	for _, entry := range z.File {
		if strings.EqualFold(entry.Name, "ComicInfo.xml") {
			if metadata != nil {
				return errors.New("ComicInfo 元数据存在多个同名条目")
			}
			metadata = entry
		} else if entry.Mode().IsRegular() {
			hasPayload = true
		}
	}
	if metadata == nil {
		return errors.New("ComicInfo 元数据缺失")
	}
	if !metadata.Mode().IsRegular() {
		return errors.New("ComicInfo.xml 必须是普通文件")
	}
	if !hasPayload {
		return errors.New("CBZ 缺少元数据以外的内容")
	}
	if metadata.UncompressedSize64 != uint64(len(b.ComicInfo)) {
		return ErrMetadataChanged
	}
	var data bytes.Buffer
	if err := CopyVerifiedEntry(&data, metadata); err != nil {
		return fmt.Errorf("CBZ 元数据无法读取：%w", err)
	}
	if !bytes.Equal(data.Bytes(), b.ComicInfo) {
		return ErrMetadataChanged
	}
	return nil
}

// CopyVerifiedEntry verifies the unpacked bytes as they are written.
// archive/zip treats a zero CRC as unspecified in ZIPs without a
// data descriptor, including Python's output.
func CopyVerifiedEntry(dst io.Writer, entry *zip.File) error {
	return ReadVerifiedEntry(entry, func(r io.Reader) error {
		_, err := io.Copy(dst, r)
		return err
	})
}

// ReadVerifiedEntry streams a ZIP entry to a page consumer. A successful
// consumer must read the entire entry, including the CRC check at EOF.
func ReadVerifiedEntry(entry *zip.File, read func(io.Reader) error) error {
	r, err := entry.Open()
	if err != nil {
		return fmt.Errorf("无法打开 CBZ 条目 %s：%w", entry.Name, err)
	}
	defer r.Close()
	if entry.CRC32 == 0 {
		h := crc32.NewIEEE()
		err = read(io.TeeReader(r, h))
		if err == nil && h.Sum32() != 0 {
			err = zip.ErrChecksum
		}
	} else {
		err = read(r)
	}
	if errors.Is(err, zip.ErrChecksum) {
		return fmt.Errorf("CBZ 条目 %s 的 CRC 校验失败：%w", entry.Name, err)
	}
	if err != nil {
		return fmt.Errorf("CBZ 条目 %s 读写失败：%w", entry.Name, err)
	}
	return nil
}
