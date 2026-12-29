package pagecodec

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/png"
	"io"
)

// Decode ordinary 8-bit strip PNGs using two scanlines and the requested
// rectangle. Leave interlacing, palette and transparency chunks, animation
// and unusual bit depths to the full standard decoder.
func viewerPNGSection(data []byte, area image.Rectangle) (image.Image, error) {
	full := func() (image.Image, error) { return png.Decode(bytes.NewReader(data)) }
	w := int(binary.BigEndian.Uint32(data[16:]))
	h := int(binary.BigEndian.Uint32(data[20:]))
	channels := [7]int{1, 0, 3, 0, 2, 0, 4}[data[25]]
	if data[24] != 8 || data[28] != 0 || channels == 0 || area == image.Rect(0, 0, w, h) {
		return full()
	}
	// Verify chunk boundaries and CRCs all the way through IEND. Read the
	// compressed stream directly from the original bytes, without joining it.
	if _, err := CopyPNG(io.Discard, bytes.NewReader(data)); err != nil {
		return nil, err
	}
	var chunks []io.Reader
	for b := data[33:]; ; {
		n := int(binary.BigEndian.Uint32(b))
		kind := string(b[4:8])
		if kind == "IEND" {
			break
		}
		switch kind {
		case "IDAT":
			if len(chunks) == 4096 {
				return full()
			}
			chunks = append(chunks, bytes.NewReader(b[8:n+8]))
		case "IHDR", "PLTE", "tRNS", "acTL":
			return full()
		default:
			if len(chunks) > 0 {
				return full()
			}
		}
		b = b[12+n:]
	}
	compressed := bufio.NewReader(io.MultiReader(chunks...))
	in, err := zlib.NewReader(compressed)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	prev, row := make([]byte, 1+w*channels), make([]byte, 1+w*channels)
	dst := image.NewNRGBA(area)
	for y := range h {
		if _, err := io.ReadFull(in, row); err != nil || row[0] > 4 {
			return nil, errInvalidPNG
		}
		// Later rows still count toward length and checksum validation.
		if y >= area.Max.Y {
			continue
		}
		unfilterPNGRow(row[0], row[1:], prev[1:], channels)
		if y >= area.Min.Y {
			src := row[1+area.Min.X*channels : 1+area.Max.X*channels]
			pixels := dst.Pix[(y-area.Min.Y)*dst.Stride:][:dst.Stride]
			if channels == 4 {
				copy(pixels, src)
			} else {
				for len(src) > 0 {
					pixels[0], pixels[1], pixels[2], pixels[3] = src[0], src[0], src[0], 255
					if channels == 3 {
						pixels[1], pixels[2] = src[1], src[2]
					} else if channels == 2 {
						pixels[3] = src[1]
					}
					src, pixels = src[channels:], pixels[4:]
				}
			}
		}
		prev, row = row, prev
	}
	if _, err := io.ReadFull(in, row[:1]); err != io.EOF {
		return nil, errInvalidPNG
	}
	if _, err := compressed.ReadByte(); err != io.EOF {
		return nil, errInvalidPNG
	}
	return dst, nil
}

// PNG filters operate on bytes. Even a narrow vertical crop can depend on
// every preceding column and row in the same zlib stream.
func unfilterPNGRow(filter byte, row, prev []byte, stride int) {
	if filter == 0 {
		return
	}
	for i := range row {
		var left, diagonal byte
		if i >= stride {
			left, diagonal = row[i-stride], prev[i-stride]
		}
		up := prev[i]
		switch filter {
		case 1:
			row[i] += left
		case 2:
			row[i] += up
		case 3:
			row[i] += byte((int(left) + int(up)) / 2)
		case 4:
			p := int(left) + int(up) - int(diagonal)
			a, b, c := paethDistance(p, left), paethDistance(p, up), paethDistance(p, diagonal)
			switch min(a, b, c) {
			case a:
				row[i] += left
			case b:
				row[i] += up
			default:
				row[i] += diagonal
			}
		}
	}
}

func paethDistance(a int, b byte) int {
	return max(a-int(b), int(b)-a)
}
