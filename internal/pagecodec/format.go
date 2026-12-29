package pagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// CheckedExtension also checks the RIFF extent before copying or skipping
// a WebP. RIFF counts bytes after its first 8 and may omit trailing data.
func CheckedExtension(prefix []byte, size uint64) (string, error) {
	ext := Extension(prefix)
	if ext == ".webp" {
		declared := uint64(binary.LittleEndian.Uint32(prefix[4:])) + 8
		if declared > size {
			return "", fmt.Errorf("WebP 数据不完整（文件头声明 %d 字节，实际 %d 字节）", declared, size)
		}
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

// Only inspect unrecognized pages. An unsupported format alone is not
// evidence of damage. Keep the same small sample for buffered and streamed pages.
type unknownPage struct {
	head [64]byte
	used int
	tail [2]byte
}

func (p *unknownPage) Write(data []byte) (int, error) {
	p.used += copy(p.head[p.used:], data)
	if n := len(data); n >= 2 {
		copy(p.tail[:], data[n-2:])
	} else if n == 1 {
		p.tail[0], p.tail[1] = p.tail[1], data[0]
	}
	return len(data), nil
}

func (p *unknownPage) check() error {
	if p.tail == [2]byte{0xff, 0xd9} {
		return errors.New("无法识别图片格式，疑似 JPEG 文件头损坏")
	}
	if p.head == [64]byte{} {
		return errors.New("图片文件头全为零，无法识别图片格式")
	}
	return nil
}

// CopyUnknown checks oversized unrecognized pages during the original copy.
func CopyUnknown(dst io.Writer, src io.Reader) (int64, error) {
	var page unknownPage
	n, err := io.Copy(io.MultiWriter(dst, &page), src)
	if err != nil {
		return n, err
	}
	return n, page.check()
}
