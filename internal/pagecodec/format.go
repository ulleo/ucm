package pagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// CheckedExtension also checks the RIFF extent before copying or skipping
// a WebP. RIFF counts bytes after its first 8 and may omit trailing data.
func CheckedExtension(prefix []byte, size uint64) (string, error) {
	ext := Extension(prefix)
	if ext == ".webp" && uint64(binary.LittleEndian.Uint32(prefix[4:]))+8 > size {
		return "", errors.New("WebP 数据不完整")
	}
	return ext, nil
}

// Extension identifies the encoded format from a prefix (12 bytes for WebP).
// APNG uses the PNG signature. Unknown content has no inferred extension.
func Extension(prefix []byte) string {
	switch {
	case len(prefix) >= 12 && string(prefix[:4]) == "RIFF" && string(prefix[8:12]) == "WEBP":
		return ".webp"
	case bytes.HasPrefix(prefix, []byte("\xff\xd8\xff")):
		return ".jpg"
	case bytes.HasPrefix(prefix, []byte("\x89PNG\r\n\x1a\n")):
		return ".png"
	case bytes.HasPrefix(prefix, []byte("GIF89a")), bytes.HasPrefix(prefix, []byte("GIF87a")):
		return ".gif"
	case len(prefix) >= 10 && string(prefix[:2]) == "BM" && binary.LittleEndian.Uint32(prefix[6:10]) == 0:
		return ".bmp"
	case bytes.HasPrefix(prefix, []byte("II*\x00")), bytes.HasPrefix(prefix, []byte("MM\x00*")):
		return ".tiff"
	case bytes.HasPrefix(prefix, []byte("\xff\x0a")), bytes.HasPrefix(prefix, []byte("\x00\x00\x00\x0cJXL \r\n\x87\n")):
		return ".jxl"
	case len(prefix) >= 12 && string(prefix[4:8]) == "ftyp":
		switch string(prefix[8:12]) {
		case "avif", "avis":
			return ".avif"
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs":
			return ".heic"
		case "mif1", "msf1":
			// Generic HEIF can declare AV1 only in the compatible brands.
			n := min(int(binary.BigEndian.Uint32(prefix)), len(prefix))
			for i := 16; i+4 <= n; i += 4 {
				if brand := string(prefix[i : i+4]); brand == "avif" || brand == "avis" {
					return ".avif"
				}
			}
			return ".heif"
		}
	}
	return ""
}
