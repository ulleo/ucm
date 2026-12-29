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

const maxAnimationFrames = 1024

func checkAnimation(w, h, count, plays int) error {
	if err := checkSize(w, h); err != nil {
		return err
	}
	// A tiny canvas can still contain an excessive number of tiny frames.
	if !withinFrameBudget(w, h, count) || plays < 0 || plays > 65535 {
		return errAnimationLimit
	}
	return nil
}

func withinFrameBudget(w, h, count int) bool {
	return count >= 1 && count <= maxAnimationFrames && w*h <= (64<<20)/count
}

// Composite one frame at a time. Writing independent, full-canvas ANMF
// chunks avoids frame merging and duration rounding in animation encoders.
type animation struct {
	meta   metadata
	canvas *image.NRGBA
	data   []byte
	count  int
}

func (m metadata) animation(w, h, count, plays int) (*animation, error) {
	if err := checkAnimation(w, h, count, plays); err != nil {
		return nil, err
	}
	rect := image.Rect(0, 0, w, h)
	a := &animation{meta: m, canvas: image.NewNRGBA(rect), count: count}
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
	encoded, err := a.meta.encode(a.canvas, true)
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
	if len(a.data)+len(encoded) > MaxBytes {
		return errAnimationLimit
	}
	w, h := a.canvas.Rect.Dx(), a.canvas.Rect.Dy()
	if a.meta.orientation >= 5 {
		w, h = h, w
	}
	b := binary.LittleEndian.AppendUint32(append(a.data, "ANMF"...), uint32(16+len(encoded)-12))
	b = append(b, 0, 0, 0, 0, 0, 0)
	b = append24(b, w-1)
	b = append24(b, h-1)
	b = append24(b, ms)
	a.data = append(append(b, 2), encoded[12:]...) // replace the whole canvas
	switch dispose {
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
