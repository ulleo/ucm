package pagecodec

import (
	"bytes"
	"encoding/binary"
	"image/draw"
	"image/gif"
)

// gif.DecodeAll allocates all frame rectangles. Count their enclosing
// blocks first so even a GIF made entirely of tiny updates is bounded.
func gifFrames(b []byte, checkColor bool) (int, error) {
	if len(b) < 13 {
		return 0, errFrames
	}
	table := func(flags byte) int {
		if flags&128 == 0 {
			return 0
		}
		return 6 << (flags & 7)
	}
	word := func(pos int) int { return int(binary.LittleEndian.Uint16(b[pos:])) }
	width, height := word(6), word(8)
	count := 0
	for pos := 13 + table(b[10]); pos < len(b); {
		switch b[pos] {
		case 0x3b:
			return count, nil
		case 0x2c:
			if pos+10 > len(b) {
				return 0, errFrames
			}
			w, h := word(pos+5), word(pos+7)
			if w == 0 || h == 0 || word(pos+1)+w > width || word(pos+3)+h > height {
				return 0, errFrames
			}
			count++
			pos += 11 + table(b[pos+9]) // descriptor, local palette and LZW width
		case 0x21:
			if checkColor && bytes.HasPrefix(b[pos:], []byte("\x21\xff\x0bICCRGBG1012")) {
				return 0, errColor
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
	}
	return 0, errFrames
}

func convertGIF(data []byte, w, h int) ([]byte, error) {
	count, err := gifFrames(data, true)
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
	for i, img := range g.Image {
		d := retain
		switch g.Disposal[i] {
		case 0, gif.DisposalNone:
		case gif.DisposalBackground:
			d = clearArea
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
