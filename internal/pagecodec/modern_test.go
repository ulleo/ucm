package pagecodec_test

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"github.com/gen2brain/avif"
	"github.com/gen2brain/h265/heic"
	"github.com/gen2brain/jxl"
)

func TestModernStills(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 24, 16))
	for x := range 24 {
		for y := range 16 {
			src.SetNRGBA(x, y, color.NRGBA{90, 160, 110, 128})
		}
	}
	var in bytes.Buffer
	for ext, encode := range map[string]func() error{
		".avif": func() error { return avif.Encode(&in, src, avif.Options{Lossless: true}) },
		".heic": func() error { return heic.Encode(&in, src, heic.EncodeOptions{Lossless: true}) },
		".jxl":  func() error { return jxl.Encode(&in, src, jxl.EncodeOptions{Lossless: true}) },
	} {
		t.Run(ext, func(t *testing.T) {
			in.Reset()
			if err := encode(); err != nil {
				t.Fatal(err)
			}
			img := convert(t, in.Bytes())
			got := color.NRGBAModel.Convert(img.At(3, 5)).(color.NRGBA)
			if img.Bounds() != src.Bounds() || got.A != 128 || got.R < 78 || got.R > 102 || got.G < 148 || got.G > 172 || got.B < 98 || got.B > 122 {
				t.Fatalf("尺寸或透明度、色彩变化过大 %v %v", img.Bounds(), got)
			}
		})
	}
	in.Reset()
	if err := avif.EncodeAll(&in, &avif.AVIF{Image: []image.Image{src, src}, Delay: []float64{.2, .1}}); err != nil {
		t.Fatal(err)
	}
	keep(t, in.Bytes(), ".avif")
}

func TestHEIFPrimaryItem(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 16, 8))
	var in bytes.Buffer
	if err := avif.Encode(&in, src); err != nil {
		t.Fatal(err)
	}
	copy(in.Bytes()[8:], "mif1")
	if got := convert(t, in.Bytes()); got.Bounds() != src.Bounds() {
		t.Fatal(got.Bounds())
	}
	in.Reset()
	exif := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	if err := heic.Encode(&in, src, heic.EncodeOptions{Exif: exif}); err != nil {
		t.Fatal(err)
	}
	if got := convert(t, in.Bytes()); got.Bounds() != image.Rect(0, 0, 8, 16) {
		t.Fatal(got.Bounds())
	}
}
