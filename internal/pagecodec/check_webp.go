package pagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"

	"golang.org/x/image/webp"
)

var (
	errWebPChunk  = errors.New("WebP 数据块长度或顺序异常")
	errWebPPixels = errors.New("WebP 图像数据缺失或损坏")
)

// CheckWebPHeader checks only the first 64 bytes of a recognized WebP.
// Skip optional chunks if their ends are visible, never guessing at bytes
// beyond the prefix. A VP8X canvas alone does not supply any pixels.
func CheckWebPHeader(prefix []byte, size uint64) error {
	ext, err := CheckedExtension(prefix, size)
	if err != nil {
		return err
	}
	if ext != ".webp" {
		return errors.New("WebP 文件头缺失或损坏")
	}
	end := uint64(binary.LittleEndian.Uint32(prefix[4:])) + 8
	prefix = prefix[:min(len(prefix), 64)]
	var canvas image.Point
	var animated, animationHeader bool
	for offset := uint64(12); ; {
		// Even a VP8L needs an 8-byte chunk header, a 5-byte image
		// header and some compressed data.
		if offset+14 > end {
			return errWebPPixels
		}
		if offset+8 > uint64(len(prefix)) {
			return nil
		}
		chunk := prefix[offset:]
		n := uint64(binary.LittleEndian.Uint32(chunk[4:]))
		offset += 8 + n + n%2
		if offset > end {
			return errWebPChunk
		}
		name := string(chunk[:4])
		switch name {
		case "VP8 ", "VP8L":
			header := 5
			if name == "VP8 " {
				header = 10
			}
			if animated || n <= uint64(header) {
				return errWebPPixels
			}
			if len(chunk) >= 8+header {
				d := webpImageSize(name, chunk[8:])
				if !validWebPSize(d, canvas) {
					return errWebPPixels
				}
			}
			return nil
		case "VP8X":
			if n != 10 || canvas.X != 0 {
				return errWebPChunk
			}
			if len(chunk) >= 18 {
				canvas = webpCanvas(chunk[8:])
				animated = chunk[8]&2 != 0
			}
		case "ANIM":
			if !animated || animationHeader || n != 6 {
				return errWebPChunk
			}
			animationHeader = true
		case "ANMF":
			if !animationHeader || n < 16+14 {
				return errWebPPixels
			}
			return nil
		}
	}
}

// CheckWebP validates a complete original without re-encoding. A reader
// limit leaves a warning even if the container is structurally sound.
func CheckWebP(data []byte) (warning string, err error) {
	defer func() {
		if recover() != nil {
			warning, err = "WebP 解码异常，无法安全核验", nil
		}
	}()
	if err := CheckWebPHeader(data, uint64(len(data))); err != nil {
		return "", err
	}
	end := uint64(binary.LittleEndian.Uint32(data[4:])) + 8
	var canvas image.Point
	var animated, animationHeader, alpha, pixels bool
	var count int
	for b := data[12:end]; len(b) > 0; {
		name, p, rest := webpChunk(b)
		b = rest
		switch name {
		case "":
			return "", errWebPChunk
		case "VP8X":
			if len(p) != 10 || canvas != (image.Point{}) {
				return "", errWebPChunk
			}
			canvas = webpCanvas(p)
			animated = p[0]&2 != 0
		case "ALPH":
			if animated || alpha || pixels || canvas.X == 0 || len(p) < 2 {
				return "", errWebPChunk
			}
			alpha = true
		case "VP8 ", "VP8L":
			if animated || pixels || alpha && name != "VP8 " {
				return "", errWebPChunk
			}
			d := webpImageSize(name, p)
			if !validWebPSize(d, canvas) {
				return "", errWebPPixels
			}
			canvas, pixels = d, true
		case "ANIM":
			if !animated || animationHeader || len(p) != 6 {
				return "", errWebPChunk
			}
			animationHeader = true
		case "ANMF":
			if !animationHeader || len(p) < 16 {
				return "", errWebPChunk
			}
			count++
			frame := readWebPFrame(p)
			if !frame.area.In(image.Rectangle{Max: canvas}) {
				return "", fmt.Errorf("WebP 第 %d 帧超出画布", count)
			}
			// The reader can fall back to the first frame for oversized
			// animations. Keep inspecting later headers after the budget
			// is exhausted, without retaining any decoded frame.
			play := max(canvas.X, canvas.Y) <= ReaderSide && withinPlaybackBudget(canvas.X, canvas.Y, count, playbackPixels)
			if !play && warning == "" {
				warning = "WebP 动图超过播放限制，阅读器只能显示首帧"
			}
			decode := (count == 1 || play) && webpPreviewLimit(len(data), canvas) == ""
			extra, err := checkWebPFrame(frame, decode)
			if err != nil {
				return "", fmt.Errorf("第 %d 帧：%w", count, err)
			}
			if extra {
				warning = "WebP 动图含阅读器不支持的帧扩展，无法完整播放"
			}
		}
	}
	if !pixels && count == 0 {
		return "", errWebPPixels
	}
	if limit := webpPreviewLimit(len(data), canvas); limit != "" {
		return limit, nil
	}
	if animated {
		if end != uint64(len(data)) || string(data[12:16]) != "VP8X" {
			return "WebP 动图含额外数据，阅读器无法预览", nil
		}
		return warning, nil
	}
	defer encoders.reserve(canvas.X * canvas.Y)()
	if _, err := webp.Decode(bytes.NewReader(data)); err != nil {
		return "", errWebPPixels
	}
	return "", nil
}

func validWebPSize(d, canvas image.Point) bool {
	return d.X > 0 && d.Y > 0 && (canvas.X == 0 || d == canvas)
}

func webpCanvas(p []byte) image.Point {
	return image.Pt(webpUint24(p[4:])+1, webpUint24(p[7:])+1)
}

func webpPreviewLimit(size int, canvas image.Point) string {
	if size > PreviewBytes {
		return "WebP 超过阅读器的 24 MiB 限制，未解码像素"
	}
	if canvas.X > previewPixels/canvas.Y {
		return "WebP 超过阅读器的 2400 万像素限制，未解码像素"
	}
	return ""
}

// A frame can carry optional extensions after its image. Check their
// boundaries separately because the reader accepts only ALPH + VP8 or VP8L.
func checkWebPFrame(frame webpFrame, decode bool) (extra bool, err error) {
	name, p, rest := webpChunk(frame.pixels)
	if name == "ALPH" {
		if len(p) < 2 {
			return false, errWebPChunk
		}
		name, p, rest = webpChunk(rest)
		if name != "VP8 " {
			return false, errWebPChunk
		}
	}
	if webpImageSize(name, p) != frame.area.Size() {
		return false, errWebPPixels
	}
	extra = len(rest) > 0
	for len(rest) > 0 {
		name, _, rest = webpChunk(rest)
		switch name {
		case "", "ALPH", "VP8 ", "VP8L", "VP8X", "ANIM", "ANMF":
			return false, errWebPChunk
		}
	}
	if decode {
		defer encoders.reserve(frame.area.Dx() * frame.area.Dy())()
		if _, err := frame.decode(); err != nil {
			return false, errWebPPixels
		}
	}
	return extra, nil
}
