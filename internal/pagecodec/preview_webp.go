package pagecodec

import (
	"bytes"
	"encoding/binary"
	"image"
	"io"

	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"
	"golang.org/x/image/webp"
)

// Check both the ANMF rectangle and the embedded bitstream header. The
// global VP8X dimensions alone do not bound an animation decoder.
type webpFrame struct {
	area   image.Rectangle
	pixels []byte
}

func webpChunk(b []byte) (name string, body, rest []byte) {
	if len(b) < 8 {
		return "", nil, nil
	}
	n := int(binary.LittleEndian.Uint32(b[4:]))
	end := 8 + n + n%2
	if end > len(b) {
		return "", nil, nil
	}
	return string(b[:4]), b[8 : 8+n], b[end:]
}

func (f webpFrame) valid() bool {
	name, p, rest := webpChunk(f.pixels)
	if name == "ALPH" {
		name, p, rest = webpChunk(rest)
	}
	if len(rest) != 0 {
		return false
	}
	return webpImageSize(name, p) == f.area.Size()
}

func webpImageSize(name string, p []byte) image.Point {
	switch name {
	case "VP8L":
		cfg, err := vp8l.DecodeConfig(bytes.NewReader(p))
		if err == nil {
			return image.Pt(cfg.Width, cfg.Height)
		}
	case "VP8 ":
		d := vp8.NewDecoder()
		d.Init(bytes.NewReader(p), len(p))
		header, err := d.DecodeFrameHeader()
		if err == nil {
			return image.Pt(header.Width, header.Height)
		}
	}
	return image.Point{}
}

func webpUint24(p []byte) int {
	return int(p[0]) | int(p[1])<<8 | int(p[2])<<16
}

func readWebPFrame(p []byte) webpFrame {
	x, y := 2*webpUint24(p), 2*webpUint24(p[3:])
	return webpFrame{image.Rect(x, y, x+1+webpUint24(p[6:]), y+1+webpUint24(p[9:])), p[16:]}
}

func webpFrames(data []byte, canvas image.Rectangle) (first webpFrame, playable bool) {
	if len(data) < 30 || int(binary.LittleEndian.Uint32(data[4:])) != len(data)-8 {
		return first, false
	}
	count := 0
	var animationHeader bool
	for b := data[30:]; len(b) > 0; {
		name, p, rest := webpChunk(b)
		b = rest
		switch name {
		case "", "VP8X", "VP8 ", "VP8L", "ALPH":
			return first, false
		case "ANIM":
			if animationHeader || len(p) != 6 || count != 0 {
				return first, false
			}
			animationHeader = true
			continue
		case "ANMF":
		default:
			continue
		}
		if len(p) < 16 {
			return first, false
		}
		frame := readWebPFrame(p)
		if !frame.area.In(canvas) || !frame.valid() {
			return first, false
		}
		count++
		if count == 1 {
			first = frame
		}
		if !withinPlaybackBudget(canvas.Dx(), canvas.Dy(), count, playbackPixels) {
			return first, false
		}
	}
	return first, animationHeader && count > 0
}

// Decode one frame as an independent WebP, including ALPH.
func (f webpFrame) decode() (image.Image, error) {
	if len(f.pixels) == 0 {
		return nil, errFrames
	}
	var flags byte
	if bytes.HasPrefix(f.pixels, []byte("ALPH")) {
		flags = 0x10
	}
	head, err := extendedWebP(f.area, flags, nil)
	if err != nil {
		return nil, err
	}
	binary.LittleEndian.PutUint32(head[4:], uint32(len(head)+len(f.pixels)-8))
	return decodeWebP(io.MultiReader(bytes.NewReader(head), bytes.NewReader(f.pixels)))
}

// VP8 uses studio-range YCbCr. Go's image and JPEG packages assume full
// range. Expand the planes in place before scaling, blending or re-encoding.
func decodeWebP(r io.Reader) (image.Image, error) {
	img, err := webp.Decode(r)
	var planes *image.YCbCr
	switch c := img.(type) {
	case *image.YCbCr:
		planes = c
	case *image.NYCbCrA:
		planes = &c.YCbCr
	default:
		return img, err // VP8L is already full-range RGBA.
	}
	for i, v := range planes.Y {
		planes.Y[i] = uint8(max(0, min(255, ((int(v)-16)*255+109)/219)))
	}
	for _, p := range [][]byte{planes.Cb, planes.Cr} {
		for i, v := range p {
			p[i] = uint8(max(0, min(255, ((int(v)-16)*255+112)/224)))
		}
	}
	return img, err
}
