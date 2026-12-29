package pagecodec_test

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"testing"

	"github.com/gen2brain/webp"
	"github.com/ulleo/ucm/internal/pagecodec"
)

// Fine lines and halftones over a grayscale or color gradient.
func samplePage(w, h int, gray bool) *image.RGBA {
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{byte(255 * x / w), byte(255 * y / h), byte(255 * (w - x) / w), 255}
			if gray {
				c.G, c.B = c.R, c.R
			}
			switch {
			case x%300 < 3 || y%400 < 3 || x%300 == 155 && y%400 < 200 || y%400 == 104 && x%300 < 200:
				c = color.RGBA{0, 0, 0, 255}
			case x%300 < 150 && y%400 > 200 && (x+y)%4 == 0:
				c = color.RGBA{255, 255, 255, 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	return src
}

func BenchmarkSamplePages(b *testing.B) {
	for _, kind := range []string{"MonoJPEG", "ColorJPEG", "MonoPNG", "Animation", "LargePNG"} {
		b.Run(kind, func(b *testing.B) {
			var in bytes.Buffer
			var original image.Image
			var err error
			switch kind {
			case "MonoJPEG", "ColorJPEG":
				err = jpeg.Encode(&in, samplePage(1200, 1600, kind == "MonoJPEG"), &jpeg.Options{Quality: 95})
				if err == nil {
					original, err = jpeg.Decode(bytes.NewReader(in.Bytes()))
				}
			case "MonoPNG":
				err = png.Encode(&in, samplePage(1200, 1600, true))
			case "LargePNG":
				err = png.Encode(&in, samplePage(4096, 6144, true))
			case "Animation":
				g := &gif.GIF{LoopCount: -1}
				for i := range 12 {
					f := image.NewPaletted(image.Rect(0, 0, 480, 640), color.Palette{color.Transparent, color.Black})
					for y := range 640 {
						for x := range 480 {
							if (x+i+y)%5 == 0 {
								f.SetColorIndex(x, y, 1)
							}
						}
					}
					g.Image = append(g.Image, f)
					g.Delay = append(g.Delay, 10)
					g.Disposal = append(g.Disposal, gif.DisposalBackground)
				}
				err = gif.EncodeAll(&in, g)
			}
			if err != nil {
				b.Fatal(err)
			}
			var out []byte
			b.ResetTimer()
			for range b.N {
				result, err := pagecodec.Convert(in.Bytes())
				if err != nil {
					b.Fatal(err)
				}
				out = result.Data
				if result.Warning != "" {
					if kind == "LargePNG" {
						b.Skip(result.Warning)
					}
					b.Fatal(result.Warning)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(in.Len()), "bytes/in")
			b.ReportMetric(float64(len(out)), "bytes/out")
			if original != nil {
				// DecodeAll yields RGB, avoiding the limited-range VP8 YCbCr
				// planes returned by the Go image decoder for lossy WebP.
				anim, err := webp.DecodeAll(bytes.NewReader(out))
				if err != nil {
					b.Fatal(err)
				}
				img := anim.Image[0]
				var sum float64
				for y := range 1600 {
					for x := range 1200 {
						a := color.RGBAModel.Convert(original.At(x, y)).(color.RGBA)
						z := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
						for _, d := range []int{int(a.R) - int(z.R), int(a.G) - int(z.G), int(a.B) - int(z.B)} {
							sum += float64(d * d)
						}
					}
				}
				b.ReportMetric(10*math.Log10(255*255*3*1200*1600/sum), "dB/PSNR")
			}
		})
	}
}
