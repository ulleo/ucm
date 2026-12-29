//go:build !nativewebp

package pagecodec

import (
	"bytes"
	"image"

	"github.com/gen2brain/webp"
)

const jpegPixelsPerUnit = 1

func encodeWebP(img *image.NRGBA, lossless bool) ([]byte, error) {
	var out bytes.Buffer
	err := webp.Encode(&out, img, webp.Options{Lossless: lossless, Quality: webPQuality, Exact: true, Method: webPMethod})
	return out.Bytes(), err
}
