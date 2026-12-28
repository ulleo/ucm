package cbz

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// Actual covers the ordered files in this archive. Source, when present,
// identifies the edition before conversion. Payload is the catalog evidence
// for both and remains stable when only ComicInfo is updated.
type Contents struct {
	Actual, Source, Payload string
}

// Keep the origin in the ZIP comment so ordinary readers see no new files.
// The checksum binds it to both the verified pages and this exact description.
// It is not an authentication token or independent evidence of a backup.
const originPrefix = "ucm:webp:1:"

func checksum(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func originComment(source, actual, metadata string) (comment, digest string) {
	digest = checksum(originPrefix + source + actual)
	return originPrefix + source + ":" + checksum(digest+metadata), digest
}

func SetOrigin(z *zip.Writer, source, actual string, metadata []byte) (string, error) {
	if source == "" {
		return actual, nil
	}
	comment, digest := originComment(source, actual, checksum(string(metadata)))
	return digest, z.SetComment(comment)
}

func CheckOrigin(z *zip.Reader, actual string) (Contents, error) {
	if !strings.HasPrefix(z.Comment, "ucm:webp:") {
		return Contents{Actual: actual, Payload: actual}, nil
	}
	invalid := errors.New("CBZ 原件指纹与图片、附件或描述不匹配")
	source, _, _ := strings.Cut(strings.TrimPrefix(z.Comment, originPrefix), ":")
	if len(source) != sha256.Size*2 {
		return Contents{}, invalid
	}
	if _, err := hex.DecodeString(source); err != nil {
		return Contents{}, invalid
	}
	var metadata string
	for _, f := range z.File {
		if !strings.EqualFold(f.Name, "ComicInfo.xml") {
			continue
		}
		if metadata != "" || !f.Mode().IsRegular() || f.UncompressedSize64 > 8<<20 {
			return Contents{}, invalid
		}
		hash := sha256.New()
		if err := CopyVerifiedEntry(hash, f); err != nil {
			return Contents{}, err
		}
		metadata = hex.EncodeToString(hash.Sum(nil))
	}
	comment, digest := originComment(source, actual, metadata)
	if metadata == "" || comment != z.Comment {
		return Contents{}, invalid
	}
	return Contents{Source: source, Actual: actual, Payload: digest}, nil
}
