package library

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/pagecodec"
)

type webPInspection struct {
	cbz.Contents
	Ready      bool
	comparable string
}

// The caller verifies ownership and ComicInfo. Never infer an already
// converted page from its suffix, or an intact original from a ZIP comment.
func inspectWebP(z *zip.Reader, b cbz.Book) (webPInspection, error) {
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
				return err
			}
			ready = ready && entry.Name == fmt.Sprintf("%04d.webp", number) && ext == ".webp"
		}
		_, err := io.Copy(io.Discard, src)
		return err
	})
	info.Ready = ready
	return info, err
}

func readWebPArchive(z *zip.Reader, b cbz.Book, consume func(*zip.File, bool, io.Reader) error) (webPInspection, error) {
	var info webPInspection
	var files, images cbz.Payload
	isLocal := strings.HasPrefix(b.GID, "local:")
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
		if err := cbz.ReadVerifiedEntry(entry, func(src io.Reader) error {
			src = io.TeeReader(src, files.Entry(name))
			if isLocal {
				src = io.TeeReader(src, images.Entry(""))
			}
			return consume(entry, page, src)
		}); err != nil {
			return info, err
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

// Convert directly from the registered files, preserving the original
// description and edition even on a later retry of a mixed-format archive.
func (j *packJob) convertWebP(z *zip.Reader, expectedPayload string) (bool, error) {
	out := zip.NewWriter(j.file)
	for _, entry := range z.File {
		if entry.Mode().IsDir() || strings.EqualFold(entry.Name, "ComicInfo.xml") {
			if err := out.Copy(entry); err != nil {
				return false, err
			}
		}
	}
	info, err := readWebPArchive(z, j.book, func(entry *zip.File, page bool, src io.Reader) error {
		return j.writeFile(out, entry.Name, entry.UncompressedSize64, src, page)
	})
	if err != nil {
		return false, err
	}
	if info.Payload != expectedPayload {
		return false, errPayloadChanged
	}
	j.result.Pages = j.number
	actual := j.payload.Fingerprint()
	j.source = info.Source
	j.digest, err = cbz.SetOrigin(out, j.source, actual, j.book.ComicInfo)
	if err != nil {
		return false, err
	}
	return actual != info.Actual, out.Close()
}
