package pagecodec_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/ulleo/ucm/internal/pagecodec"
)

func stripPNG(t testing.TB, w, h int) []byte {
	t.Helper()
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			src.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(x + y), uint8(128 + (x+y)%128)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func withOrientation(data []byte, orientation byte) []byte {
	exif := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00")
	exif[18] = orientation
	return append(append(bytes.Clone(data[:33]), chunk("eXIf", exif)...), data[33:]...)
}

func TestViewerRejectsTruncatedPNGWithValidDimensions(t *testing.T) {
	data := stripPNG(t, 100, 100)[:50]
	page := pagecodec.ViewerDimensions(bytes.NewReader(data))
	if page.Width != 100 || page.Part(data, 0) != nil {
		t.Fatal("截断的 PNG 应保留尺寸且报告坏页")
	}
}

func TestViewerAPNGPlaysFromMemoryAndFallsBackToTheAnimationFrame(t *testing.T) {
	for _, poster := range []bool{false, true} {
		data := withOrientation(apng(poster), 6)
		original := bytes.Clone(data)
		page := pagecodec.ViewerDimensions(bytes.NewReader(data))
		if !page.APNG || page.Parts != 1 || page.Width != 1 || page.Height != 3 {
			t.Fatalf("APNG 应按显示方向整页播放 %+v", page)
		}
		got := page.Part(data, 0)
		if got == nil || got.Type != "image/webp" || got.FirstFrame ||
			bytes.Count(got.Data, []byte("ANMF")) != 4 || !bytes.Equal(data, original) {
			t.Fatal("读取时应保留全部动画帧和原始数据")
		}
	}
	data := apng(true)
	// A loop count beyond WebP's 16-bit range cannot be represented.
	start := bytes.Index(data, []byte("acTL"))
	copy(data[start-4:], chunk("acTL", []byte{0, 0, 0, 4, 0, 1, 0, 0}))
	page := pagecodec.ViewerDimensions(bytes.NewReader(data))
	still := page.Part(data, 0)
	if still == nil || !still.FirstFrame || still.Type != "image/jpeg" {
		t.Fatal("超出转码能力时应回退到静态首帧")
	}
	img, err := jpeg.Decode(bytes.NewReader(still.Data))
	if err != nil {
		t.Fatal(err)
	}
	r, g, _, _ := img.At(0, 0).RGBA()
	if r <= g {
		t.Fatal("显示了绿色的独立海报，应显示红色的动画首帧")
	}
	rotated := withOrientation(data, 6)
	oriented := pagecodec.ViewerDimensions(bytes.NewReader(rotated))
	still = oriented.Part(rotated, 0)
	if still == nil || !still.FirstFrame {
		t.Fatal("带方向的 APNG 未回退到首帧")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(still.Data))
	if err != nil || cfg.Width != oriented.Width || cfg.Height != oriented.Height {
		t.Fatal("回退时应保留阅读器显示方向", cfg, err)
	}
	if page.Part(data[:len(data)-12], 0) != nil {
		t.Fatal("不能安全读取首帧的 APNG 应报告坏页")
	}
}

func BenchmarkViewerPNGPart(b *testing.B) {
	for _, orientation := range []byte{1, 6} {
		w, h, label := 1000, 24000, "portrait"
		if orientation == 6 {
			w, h, label = h, w, "rotated"
		}
		b.Run(label, func(b *testing.B) {
			data := withOrientation(stripPNG(b, w, h), orientation)
			page := pagecodec.ViewerDimensions(bytes.NewReader(data))
			b.ReportAllocs()
			for b.Loop() {
				if page.Part(data, 3) == nil {
					b.Fatal("无法读取中段")
				}
			}
		})
	}
}

func TestViewerPNGSlicesMatchEveryOrientedPixel(t *testing.T) {
	for orientation := byte(1); orientation <= 8; orientation++ {
		w, h := 7, 8203
		if orientation >= 5 {
			w, h = h, w
		}
		data := withOrientation(stripPNG(t, w, h), orientation)
		page := pagecodec.ViewerDimensions(bytes.NewReader(data))
		if page.Height != 8203 || page.Width != 7 || page.Parts != 3 {
			t.Fatal("图段尺寸错误", orientation, page)
		}
		row := 0
		for part := range page.Parts {
			segment := page.Part(data, part)
			if segment == nil {
				t.Fatal("无法取段", orientation, part)
			}
			img, err := png.Decode(bytes.NewReader(segment.Data))
			if err != nil || img.Bounds().Dx() != 7 {
				t.Fatal("无法显示图段", orientation, part, err)
			}
			for y := range img.Bounds().Dy() {
				for x := range 7 {
					left, top := x, row
					if orientation == 2 || orientation == 3 || orientation == 6 || orientation == 7 {
						left = 6 - x
					}
					if orientation == 3 || orientation == 4 || orientation == 7 || orientation == 8 {
						top = 8202 - row
					}
					if orientation >= 5 {
						left, top = top, left
					}
					want := color.NRGBA{uint8(left), uint8(top), uint8(left + top), uint8(128 + (left+top)%128)}
					if got := img.At(x, y); got != want {
						t.Fatal("方向或行错位", orientation, x, row, got, want)
					}
				}
				row++
			}
		}
		if row != 8203 {
			t.Fatal("缺行", orientation, row)
		}
		data[len(data)-1] ^= 1
		if page.Part(data, 0) != nil {
			t.Fatal("图段之后损坏也不能展示")
		}
	}
}

// Compare all five scanline filters across IDAT and section boundaries
// against Go's PNG decoder, including grayscale and both alpha formats.
func TestViewerPNGFiltersAndStreamIntegrity(t *testing.T) {
	for kind, channels := range map[byte]int{0: 1, 2: 3, 4: 2, 6: 4} {
		const width, height = 9, 4097
		header := binary.BigEndian.AppendUint32(nil, width)
		header = binary.BigEndian.AppendUint32(header, height)
		header = append(header, 8, kind, 0, 0, 0)
		raw := make([]byte, (1+width*channels)*height)
		for i := range raw {
			raw[i] = byte(i * 61)
		}
		for y := range height {
			raw[y*(1+width*channels)] = byte(y % 5)
		}
		encode := func(rows []byte, badChecksum bool) []byte {
			var b bytes.Buffer
			z := zlib.NewWriter(&b)
			z.Write(rows)
			z.Close()
			idat := b.Bytes()
			if badChecksum {
				idat[len(idat)-1] ^= 1
			}
			data := append([]byte("\x89PNG\r\n\x1a\n"), chunk("IHDR", header)...)
			data = append(data, chunk("IDAT", idat[:13])...)
			data = append(data, chunk("IDAT", idat[13:])...)
			return append(data, chunk("IEND", nil)...)
		}
		data := encode(raw, false)
		full, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		page := pagecodec.ViewerDimensions(bytes.NewReader(data))
		segment := page.Part(data, 1)
		if segment == nil {
			t.Fatal("无法读取第二段", kind)
		}
		part, err := png.Decode(bytes.NewReader(segment.Data))
		if err != nil {
			t.Fatal(err)
		}
		for y := range height - height/2 {
			for x := range width {
				if rgbaValues(full.At(x, y+height/2)) != rgbaValues(part.At(x, y)) {
					t.Fatal("滤波行与完整解码不一致", kind, x, y)
				}
			}
		}
		for _, broken := range [][]byte{encode(raw, true), encode(raw[:len(raw)-1], false), encode(append(raw, 0), false)} {
			if page.Part(broken, 0) != nil {
				t.Fatal("第一段未拒绝末尾损坏或尺寸不符", kind)
			}
		}
	}
}

func rgbaValues(c color.Color) [4]uint32 {
	r, g, b, a := c.RGBA()
	return [4]uint32{r, g, b, a}
}
