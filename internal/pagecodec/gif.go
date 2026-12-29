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

// gif.DecodeAll allocates all frame rectangles. Inspect their size and
// count before conversion or playback without decoding any pixels.
// Conversion also needs the disposal for each image: DecodeAll can carry
// the preceding value into a frame with no graphic control extension.
func gifFrames(b []byte, disposals []byte) (count int, updatePixels int64, err error) {
	if len(b) < 13 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	table := func(flags byte) int {
		if flags&128 == 0 {
			return 0
		}
		return 6 << (flags & 7)
	}
	word := func(pos int) int { return int(binary.LittleEndian.Uint16(b[pos:])) }
	width, height := word(6), word(8)
	var disposal byte
	for pos := 13 + table(b[10]); pos < len(b); {
		switch b[pos] {
		case 0x3b:
			if count == 0 {
				return 0, 0, io.ErrUnexpectedEOF
			}
			return count, updatePixels, nil
		case 0x2c:
			if pos+10 > len(b) {
				return 0, 0, io.ErrUnexpectedEOF
			}
			w, h := word(pos+5), word(pos+7)
			if w == 0 || h == 0 || word(pos+1)+w > width || word(pos+3)+h > height {
				return 0, 0, errFrames
			}
			if disposals != nil {
				if count == len(disposals) {
					return 0, 0, errAnimationLimit
				}
				disposals[count], disposal = disposal, 0
			}
			count++
			updatePixels += int64(w) * int64(h)
			pos += 11 + table(b[pos+9]) // descriptor, local palette and LZW width
			if pos >= len(b) || b[pos] == 0 {
				return 0, 0, io.ErrUnexpectedEOF
			}
		case 0x21:
			if disposals != nil {
				switch {
				case bytes.HasPrefix(b[pos:], []byte("\x21\xff\x0bICCRGBG1012")):
					return 0, 0, errColor
				case bytes.HasPrefix(b[pos:], []byte("\x21\x01")):
					return 0, 0, errors.New("无法可靠保留 GIF 文本绘制块")
				case pos+4 <= len(b) && bytes.HasPrefix(b[pos:], []byte("\x21\xf9\x04")):
					disposal = b[pos+3] >> 2 & 7
				}
			}
			pos += 2
		default:
			return 0, 0, errFrames
		}
		for pos < len(b) {
			n := int(b[pos])
			pos += n + 1
			if n == 0 {
				break
			}
		}
	}
	return 0, 0, io.ErrUnexpectedEOF
}

func convertGIF(data []byte, w, h int) ([]byte, error) {
	var disposals [maxConversionFrames]byte
	count, _, err := gifFrames(data, disposals[:])
	if err != nil {
		return nil, err
	}
	if err := checkAnimation(w, h, count, 0); err != nil {
		return nil, err
	}
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if len(g.Image) != count {
		return nil, errFrames
	}
	// GIF counts restarts, WebP counts plays. Zero means forever in both.
	plays := g.LoopCount
	if plays < 0 {
		plays = 1
	} else if plays > 0 {
		plays++
	}
	a, err := (metadata{}).animation(w, h, count, plays)
	if err != nil {
		return nil, err
	}
	background := gifBackground(a.canvas.Rect, g.Image[0].Palette)
	for i, img := range g.Image {
		// Only a visible background is ambiguous. A full opaque repaint hides it.
		if !background.Empty() && (!background.In(img.Rect) || !img.SubImage(background).(*image.Paletted).Opaque()) {
			return nil, errors.New("无法可靠保留 GIF 背景色")
		}
		d := retain
		switch disposals[i] {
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
		if err := a.frame(img, img.Rect, draw.Over, d, g.Delay[i]*10); err != nil {
			return nil, err
		}
	}
	return finishWebP(a.data), nil
}
