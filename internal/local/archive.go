package local

import (
	"archive/zip"
	"crypto/sha256"
	"errors"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
)

// Local archives produced by ucm always contain flat image entries in
// reading order, plus a single root ComicInfo checked by the caller.
func CheckArchive(z *zip.Reader) error {
	seen := map[string]bool{}
	var previous string
	for _, entry := range z.File {
		name := entry.Name
		if name == "ComicInfo.xml" {
			continue
		}
		key := strings.ToLower(name)
		if !entry.Mode().IsRegular() || !cbz.ImageName(name) || hidden(name) || strings.ContainsAny(name, "/\\:") || seen[key] || cbz.Natural(previous, name) > 0 {
			return errors.New("本地 CBZ 的内容、文件名或页序不符合打包规则")
		}
		seen[key] = true
		previous = name
	}
	if len(seen) == 0 {
		return errors.New("本地 CBZ 中没有图片")
	}
	return nil
}

// Recover both fingerprints from the same verified stream. A disconnected
// book may reconnect to the same pages under different filenames.
func Fingerprints(z *zip.Reader) (hash, payload string, err error) {
	var content, files cbz.Payload
	page := sha256.New()
	var digest [sha256.Size]byte
	for _, entry := range z.File {
		if entry.Name == "ComicInfo.xml" {
			continue
		}
		page.Reset()
		if err = cbz.CopyVerifiedEntry(page, entry); err != nil {
			return "", "", err
		}
		page.Sum(digest[:0])
		content.AddDigest("", digest)
		files.AddDigest(entry.Name, digest)
	}
	proof, err := cbz.CheckOrigin(z, files.Fingerprint())
	if err != nil {
		return "", "", err
	}
	if proof.Source != "" {
		return proof.Source, proof.Payload, nil
	}
	return content.Fingerprint(), proof.Payload, nil
}
