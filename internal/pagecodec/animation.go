package pagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
)

var errAnimationLimit = errors.New("动画超出安全转码范围")

func checkAnimation(w, h, count, plays int) error {
	if err := checkSize(w, h); err != nil {
		return err
	}
	// Only one frame is decoded at a time. Each WebP frame needs at least
	// an ANMF header (24 bytes) and a VP8L chunk (8 bytes plus payload).
	if count < 1 || count > MaxBytes/32 || plays < 0 || plays > 65535 {
		return errAnimationLimit
	}
	return nil
}

// Composite in source coordinates. Keep one ANMF per source frame, including
// repeated frames, to preserve the original delays and loop count.
type animation struct {
	meta   metadata
	canvas *image.NRGBA
	redraw image.Rectangle // previous disposal, or the full canvas for the first frame
	data   []byte
	count  int
}

func (m metadata) animation(w, h, count, plays int) (*animation, error) {
	if err := checkAnimation(w, h, count, plays); err != nil {
		return nil, err
	}
	rect := image.Rect(0, 0, w, h)
	a := &animation{meta: m, canvas: image.NewNRGBA(rect), redraw: rect, count: count}
	if count == 1 {
		return a, nil
	}
	if m.orientation >= 5 {
		rect = image.Rect(0, 0, h, w)
	}
	b, err := extendedWebP(rect, 0x12, m.icc) // animation and alpha
	if err != nil {
		return nil, err
	}
	b = append(b, "ANIM\x06\x00\x00\x00\x00\x00\x00\x00"...)
	a.meta.icc = nil
	a.data = binary.LittleEndian.AppendUint16(b, uint16(plays))
	return a, nil
}

type disposal int

const (
	retain disposal = iota
	clearArea
	restore
)

// WebP stores offsets in units of two pixels. Expand toward the displayed
// origin before rotating the crop, keeping the neighbouring pixels intact.
func (a *animation) patch(area image.Rectangle) (*image.NRGBA, image.Rectangle) {
	r := area.Union(a.redraw)
	o := a.meta.orientation
	align := func(lo, hi, size int, flipped bool) (start, end, offset int) {
		if flipped {
			offset = (size - hi) &^ 1
			return lo, size - offset, offset
		}
		return lo &^ 1, hi, lo &^ 1
	}
	var x, y int
	r.Min.X, r.Max.X, x = align(r.Min.X, r.Max.X, a.canvas.Rect.Dx(), o == 2 || o == 3 || o == 7 || o == 8)
	r.Min.Y, r.Max.Y, y = align(r.Min.Y, r.Max.Y, a.canvas.Rect.Dy(), o == 3 || o == 4 || o == 6 || o == 7)
	w, h := r.Dx(), r.Dy()
	if o >= 5 {
		x, y, w, h = y, x, h, w
	}
	img := a.canvas
	if r != img.Rect {
		// The portable encoder expects packed rows, unlike a SubImage view.
		img = image.NewNRGBA(r)
		draw.Draw(img, r, a.canvas, r.Min, draw.Src)
	}
	return img, image.Rect(x, y, x+w, y+h)
}

func (a *animation) frame(src image.Image, area image.Rectangle, op draw.Op, dispose disposal, ms int) error {
	if area.Empty() || !area.In(a.canvas.Rect) || ms < 0 || ms > 0xffffff {
		return errFrames
	}
	var before []byte
	if dispose == restore {
		before = bytes.Clone(a.canvas.Pix)
	}
	if rgba, ok := src.(*image.NRGBA); ok && op == draw.Over {
		blendFrame(a.canvas, area, rgba)
	} else {
		draw.Draw(a.canvas, area, src, src.Bounds().Min, op)
	}
	img, rect := a.patch(area)
	encoded, err := a.meta.encode(img, true)
	if err != nil {
		return err
	}
	if a.count == 1 {
		a.data = encoded
		return nil
	}
	// ICC belongs to VP8X, only the VP8L bitstream belongs to the frame.
	if len(encoded) < 20 || string(encoded[12:16]) != "VP8L" {
		return errFrames
	}
	// Replace the 12-byte RIFF header with a 24-byte ANMF header.
	if len(a.data)+len(encoded)+12 > MaxBytes {
		return errAnimationLimit
	}
	b := binary.LittleEndian.AppendUint32(append(a.data, "ANMF"...), uint32(16+len(encoded)-12))
	b = append24(b, rect.Min.X/2)
	b = append24(b, rect.Min.Y/2)
	b = append24(b, rect.Dx()-1)
	b = append24(b, rect.Dy()-1)
	b = append24(b, ms)
	// Replace the entire patch, including transparent pixels. WebP keeps it
	// on screen until the next patch also repaints any cleared/restored area.
	a.data = append(append(b, 2), encoded[12:]...)
	a.redraw = area
	switch dispose {
	case retain:
		a.redraw = image.Rectangle{}
	case clearArea:
		draw.Draw(a.canvas, area, image.Transparent, image.Point{}, draw.Src)
	case restore:
		a.canvas.Pix = before
	}
	return nil
}

// PNG stores straight alpha. A round-trip through draw.Over's premultiplied
// samples can change even a pixel placed over an entirely empty canvas.
func blendFrame(dst *image.NRGBA, area image.Rectangle, src *image.NRGBA) {
	for y := range area.Dy() {
		for x := range area.Dx() {
			sx, sy := x+src.Bounds().Min.X, y+src.Bounds().Min.Y
			dx, dy := x+area.Min.X, y+area.Min.Y
			c := src.NRGBAAt(sx, sy)
			if c.A == 0 {
				continue
			}
			old := dst.NRGBAAt(dx, dy)
			if c.A < 255 && old.A != 0 {
				a := uint32(c.A) * 255
				b := uint32(old.A) * uint32(255-c.A)
				mix := func(v, w uint8) uint8 { return uint8((a*uint32(v) + b*uint32(w) + (a+b)/2) / (a + b)) }
				c = color.NRGBA{R: mix(c.R, old.R), G: mix(c.G, old.G), B: mix(c.B, old.B), A: uint8((a + b + 127) / 255)}
			}
			dst.SetNRGBA(dx, dy, c)
		}
	}
}
