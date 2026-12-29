//go:build nativewebp && cgo

package pagecodec

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/gen2brain/webp"
)

// Include transparent RGB, soft edges and an odd image width. Compare the
// actual bitstream, so a change of method or quality cannot pass unnoticed.
func TestNativeMatchesEmbeddedWebP(t *testing.T) {
	if err := prepareWebP(); err != nil {
		t.Fatal(err)
	}
	src := image.NewNRGBA(image.Rect(0, 0, 257, 129))
	for y := range src.Rect.Dy() {
		for x := range src.Rect.Dx() {
			src.SetNRGBA(x, y, color.NRGBA{uint8(x * y), uint8(y * 2), uint8(255 - x), uint8(x)})
		}
	}
	for _, lossless := range []bool{true, false} {
		var want bytes.Buffer
		if err := webp.Encode(&want, src, webp.Options{Quality: 90, Method: 0, Lossless: lossless, Exact: true}); err != nil {
			t.Fatal(err)
		}
		got, err := encodeWebP(src, lossless)
		if err != nil || !bytes.Equal(got, want.Bytes()) {
			t.Fatalf("原生与内置编码结果不一致，lossless=%v：%v", lossless, err)
		}
	}
}

func TestNativeWebPStride(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 23, 25))
	draw.Draw(src, src.Rect, image.White, image.Point{}, draw.Src)
	sub := src.SubImage(image.Rect(4, 5, 21, 20)).(*image.NRGBA)
	want, err := encodeWebP(sub, true)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := webp.Decode(bytes.NewReader(want))
	if err != nil || decoded.Bounds().Size() != sub.Rect.Size() {
		t.Fatal("子图尺寸错误", err)
	}
	sub.Pix = sub.Pix[:sub.Stride]
	if _, err := encodeWebP(sub, true); err == nil {
		t.Fatal("像素不足时不应进入原生编码")
	}
}
