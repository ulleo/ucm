package pagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"io"
)

// A GIF can declare a transparent index even when no pixel uses it.
// Without that index, decoders expose black, the global background color,
// or transparency. Track just the region where that difference can show.
func gifBackground(area image.Rectangle, palette color.Palette) image.Rectangle {
	for _, c := range palette {
		if _, _, _, a := c.RGBA(); a == 0 {
			return image.Rectangle{}
		}
	}
	return area
}

type gifSequence struct {
	offsets []int // frame boundaries after the shared header and palette
	plays   int
}

// Inspect the entire stream before decoding pixels. Only conversion needs
// the frame boundaries. A control extension belongs to the following image.
func gifFrames(b []byte, seq *gifSequence) (count int, err error) {
	if len(b) < 13 {
		return 0, io.ErrUnexpectedEOF
	}
	table := func(flags byte) int {
		if flags&128 == 0 {
			return 0
		}
		return 6 << (flags & 7)
	}
	word := func(pos int) int { return int(binary.LittleEndian.Uint16(b[pos:])) }
	width, height := word(6), word(8)
	pos := 13 + table(b[10])
	if seq != nil {
		seq.offsets = []int{pos}
		seq.plays = 1
	}
	for pos < len(b) {
		block := b[pos]
		switch block {
		case 0x3b:
			if count == 0 {
				return 0, io.ErrUnexpectedEOF
			}
			if seq != nil {
				seq.offsets[count] = pos // include trailing extensions
			}
			return count, nil
		case 0x2c:
			if pos+10 > len(b) {
				return 0, io.ErrUnexpectedEOF
			}
			w, h := word(pos+5), word(pos+7)
			if w == 0 || h == 0 || word(pos+1)+w > width || word(pos+3)+h > height {
				return 0, errFrames
			}
			count++
			pos += 11 + table(b[pos+9]) // descriptor, local palette and LZW width
			if pos >= len(b) || b[pos] == 0 {
				return 0, io.ErrUnexpectedEOF
			}
		case 0x21:
			if seq != nil {
				switch {
				case bytes.HasPrefix(b[pos:], []byte("\x21\xff\x0bICCRGBG1012")):
					return 0, errColor
				case bytes.HasPrefix(b[pos:], []byte("\x21\x01")):
					return 0, errors.New("无法可靠保留 GIF 文本绘制块")
				case pos+18 <= len(b) && bytes.HasPrefix(b[pos:], []byte("\x21\xff\x0bNETSCAPE2.0\x03\x01")):
					// GIF counts restarts, WebP counts plays. Zero loops forever.
					seq.plays = word(pos + 16)
					if seq.plays > 0 {
						seq.plays++
					}
				}
			}
			pos += 2
		default:
			return 0, errFrames
		}
		for pos < len(b) {
			n := int(b[pos])
			pos += n + 1
			if n == 0 {
				break
			}
		}
		if seq != nil && block == 0x2c {
			seq.offsets = append(seq.offsets, pos)
		}
	}
	return 0, io.ErrUnexpectedEOF
}

func convertGIF(data []byte, w, h int) ([]byte, error) {
	var seq gifSequence
	count, err := gifFrames(data, &seq)
	if err != nil {
		return nil, err
	}
	a, err := (metadata{}).animation(w, h, count, seq.plays)
	if err != nil {
		return nil, err
	}
	header := data[:seq.offsets[0]]
	var background image.Rectangle
	for i := range count {
		// Give DecodeAll a single frame so it returns the delay and disposal
		// without retaining all previously decoded rectangles.
		body := data[seq.offsets[i]:seq.offsets[i+1]]
		g, err := gif.DecodeAll(io.MultiReader(bytes.NewReader(header), bytes.NewReader(body), bytes.NewReader([]byte{0x3b})))
		if err != nil {
			return nil, err
		}
		if len(g.Image) != 1 {
			return nil, errFrames
		}
		img := g.Image[0]
		if i == 0 {
			background = gifBackground(a.canvas.Rect, img.Palette)
		}
		// Only a visible background is ambiguous. A full opaque repaint hides it.
		if !background.Empty() && (!background.In(img.Rect) || !img.SubImage(background).(*image.Paletted).Opaque()) {
			return nil, errors.New("无法可靠保留 GIF 背景色")
		}
		d := retain
		switch g.Disposal[0] {
		case 0, gif.DisposalNone:
			background = image.Rectangle{}
		case gif.DisposalBackground:
			d = clearArea
			background = gifBackground(img.Rect, img.Palette)
		case gif.DisposalPrevious:
			d = restore
		default:
			return nil, errFrames
		}
		if err := a.frame(img, img.Rect, draw.Over, d, g.Delay[0]*10); err != nil {
			return nil, err
		}
	}
	return finishWebP(a.data), nil
}
