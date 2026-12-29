package library

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/pagecodec"
)

type webPInspection struct {
	cbz.Contents
	Ready      bool
	comparable string
}

func webPPageName(number int) string { return fmt.Sprintf("%04d.webp", number) }

// The caller verifies ownership and ComicInfo. Never infer an already
// converted page from its suffix, or an intact original from a ZIP comment.
func inspectWebP(z *zip.Reader, b cbz.Book, expected string) (webPInspection, error) {
	number := 0
	ready := true
	info, err := readWebPArchive(z, b, func(entry *zip.File, page bool, src io.Reader) error {
		if page {
			number++
			var head [12]byte
			if _, err := io.ReadFull(src, head[:min(entry.UncompressedSize64, 12)]); err != nil {
				return err
			}
			ext, err := pagecodec.CheckedExtension(head[:], entry.UncompressedSize64)
			if err != nil {
				return fmt.Errorf("第 %d 页 %w", number, err)
			}
			ready = ready && entry.Name == webPPageName(number) && ext == ".webp"
		}
		_, err := io.Copy(io.Discard, src)
		return err
	})
	info.Ready = ready
	if err == nil && expected != "" && info.Payload != expected {
		return info, errPayloadChanged
	}
	return info, err
}

func readWebPArchive(z *zip.Reader, b cbz.Book, consume func(*zip.File, bool, io.Reader) error) (webPInspection, error) {
	var info webPInspection
	var files, images cbz.Payload
	isLocal := strings.HasPrefix(b.GID, "local:")
	content := sha256.New()
	var digest [sha256.Size]byte
	hasImage := false
	attachments := map[string]bool{}
	for _, entry := range z.File {
		name := entry.Name
		if entry.Mode().IsDir() || strings.EqualFold(name, "ComicInfo.xml") {
			continue
		}
		if !entry.Mode().IsRegular() {
			return info, errors.New("CBZ 包含非普通文件条目")
		}
		page := local.ArchiveImage(entry)
		if page {
			hasImage = true
		} else {
			key := strings.ToLower(name)
			if attachments[key] {
				return info, fmt.Errorf("CBZ 附件重名：%s", name)
			}
			attachments[key] = true
		}
		content.Reset()
		if err := cbz.ReadVerifiedEntry(entry, func(src io.Reader) error {
			return consume(entry, page, io.TeeReader(src, content))
		}); err != nil {
			return info, err
		}
		content.Sum(digest[:0])
		files.AddDigest(name, digest)
		if isLocal {
			images.AddDigest("", digest)
		}
	}
	if !hasImage {
		return info, errors.New("CBZ 中没有图片")
	}
	proof, err := cbz.CheckOrigin(z, files.Fingerprint())
	if err != nil {
		return info, err
	}
	info.Contents = proof
	info.comparable = proof.Actual
	if isLocal {
		info.comparable = images.Fingerprint()
	}
	if info.Source == "" {
		info.Source = info.comparable
	}
	return info, nil
}

// The original must independently match every page in this exact package.
// Previously converted bytes can differ even with matching provenance. In
// that case keep a backup, since we cannot prove this edition is reproducible.
func webPOriginalMatches(db sqliteReader, b cbz.Book, info webPInspection) (bool, error) {
	if b.SourcePath == "" || info.comparable == "" || info.comparable != info.Source {
		return false, nil
	}
	input, err := localOriginal(db, b.GID)
	if err != nil {
		return false, err
	}
	if input == nil {
		digest, err := sourceFingerprint(b.SourcePath)
		return err == nil && digest == info.comparable, nil
	}
	if input.record.SourceID == "" || input.record.Hash != info.comparable {
		return false, nil
	}
	item, err := local.Stream(input.src, input.record, nil)
	return err == nil && item.Pages > 0 && item.Hash == info.comparable, nil
}

// Confirm the exact ZIP before encoding. Verify the entries and compute
// the fingerprint for publication in the same pass that writes the pages.
func (j *packJob) convertWebP(ctx context.Context, old *webPArchive, item WebPItem) (bool, error) {
	f, z, err := old.file.openArchive()
	if err != nil {
		return false, err
	}
	defer f.Close()
	if err := checkWebPDescription(z, old.file, old.book); err != nil {
		return false, err
	}
	old.checksum, err = archiveChecksum(f)
	if err != nil {
		return false, err
	}
	if old.checksum != item.checksum {
		return false, errors.New("盘点后 CBZ 已变化，请重新盘点。")
	}

	out := zip.NewWriter(j.file)
	for _, entry := range z.File {
		if entry.Mode().IsDir() || strings.EqualFold(entry.Name, "ComicInfo.xml") {
			if err := out.Copy(entry); err != nil {
				return false, err
			}
		}
	}
	pages := pageWriter{job: j, zip: out, packedAt: time.Now()}
	info, err := readWebPArchive(z, j.book, func(entry *zip.File, page bool, src io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return pages.writeFile(entry.Name, entry.FileInfo(), src, page)
	})
	if err := pages.finish(err); err != nil {
		return false, err
	}
	if info.Payload != item.payload {
		return false, errPayloadChanged
	}
	old.info = info
	j.result.Pages = pages.number
	actual := j.payload.Fingerprint()
	j.source = info.Source
	j.digest, err = cbz.SetOrigin(out, j.source, actual, j.book.ComicInfo)
	if err != nil {
		return false, err
	}
	return actual != info.Actual, out.Close()
}
