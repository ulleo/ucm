package pagecodec

import (
	"bytes"
	"image"
	"image/draw"
	"testing"
)

func TestOpaqueConversionPreservesDecodedSamples(t *testing.T) {
	rect := image.Rect(1, 3, 70, 72)
	g := image.NewGray(rect)
	c := image.NewYCbCr(rect, image.YCbCrSubsampleRatio420)
	for _, data := range [][]byte{g.Pix, c.Y, c.Cb, c.Cr} {
		for i := range data {
			data[i] = byte(i * 37)
		}
	}
	for _, src := range []image.Image{g, c} {
		var meta metadata
		want := image.NewNRGBA(image.Rectangle{Max: rect.Size()})
		draw.Draw(want, want.Rect, src, rect.Min, draw.Src)
		if got := meta.image(src); !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("%T 的像素发生变化", src)
		}
	}
}
