package pagecodec_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"slices"
	"testing"

	libwebp "github.com/gen2brain/webp"
	"github.com/ulleo/ucm/internal/pagecodec"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"
)

func TestAlreadyWebP(t *testing.T) {
	src, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := webp.Decode(bytes.NewReader(src)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src, convertedWebP(t, src)) {
		t.Fatal("已有 WebP 被改写")
	}
	out, err := pagecodec.Convert(src[:len(src)-1])
	if err == nil || out.Data != nil {
		t.Fatal("放行了字节数不足的 WebP")
	}
	if err.Error() != "WebP 数据不完整（文件头声明 42 字节，实际 41 字节）" {
		t.Fatalf("WebP 长度提示不符：%v", err)
	}
}

func TestActualImageExtension(t *testing.T) {
	for magic, want := range map[string]string{
		"RIFF....WEBP":      ".webp",
		"RIFF....WAVE":      "",
		"\xff\xd8\xff":      ".jpg",
		"\x89PNG\r\n\x1a\n": ".png",
		"GIF89a":            ".gif", "GIF87a": ".gif",
		"BM....\x00\x00\x00\x00": ".bmp",
		"II*\x00":                ".tiff", "MM\x00*": ".tiff",
		"....ftypavif": ".avif", "....ftypavis": ".avif",
		"....ftypheic": ".heic", "....ftypmif1": ".heif",
		"\xff\x0a": ".jxl", "\x00\x00\x00\x0cJXL \r\n\x87\n": ".jxl",
		"BM notes": "", "": "",
	} {
		if got := pagecodec.Extension([]byte(magic)); got != want {
			t.Errorf("%q: %s want %s", magic, got, want)
		}
	}
}

func TestStaticPage(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 24, 11))
	for y := range 11 {
		for x := range 24 {
			src.SetNRGBA(x, y, color.NRGBA{R: 120, G: 140, B: 154, A: uint8(x * 11)})
		}
	}
	var in bytes.Buffer
	if err := png.Encode(&in, src); err != nil {
		t.Fatal(err)
	}
	got := convert(t, in.Bytes())
	for y := range 11 {
		for x := range 24 {
			if color.NRGBAModel.Convert(got.At(x, y)) != src.NRGBAAt(x, y) {
				t.Errorf("(%d,%d) %v want %v", x, y, got.At(x, y), src.NRGBAAt(x, y))
				return
			}
		}
	}
	in.Reset()
	if err := jpeg.Encode(&in, src, nil); err != nil {
		t.Fatal(err)
	}
	converted := convertedWebP(t, in.Bytes())
	if !bytes.Contains(converted, []byte("VP8 ")) || convert(t, in.Bytes()).Bounds() != src.Bounds() {
		t.Fatal("JPEG 应按原尺寸有损转换")
	}
}

func convertedWebP(t *testing.T, in []byte) []byte {
	t.Helper()
	out, err := pagecodec.Convert(in)
	if err != nil || out.Extension != ".webp" || out.Warning != "" {
		t.Fatalf("转换失败 %q %q %v", out.Extension, out.Warning, err)
	}
	return out.Data
}

func convert(t *testing.T, in []byte) image.Image {
	t.Helper()
	img, err := webp.Decode(bytes.NewReader(convertedWebP(t, in)))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestBitmapAndTIFF(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 4, 3))
	src.SetGray(1, 2, color.Gray{Y: 47})
	for _, encode := range []func(io.Writer, image.Image) error{bmp.Encode, func(w io.Writer, m image.Image) error { return tiff.Encode(w, m, nil) }} {
		var in bytes.Buffer
		if err := encode(&in, src); err != nil {
			t.Fatal(err)
		}
		img := convert(t, in.Bytes())
		if img.Bounds() != src.Bounds() || color.GrayModel.Convert(img.At(1, 2)) != (color.Gray{Y: 47}) {
			t.Fatal("BMP/TIFF 无损转换失败")
		}
	}
}

func TestJPEGOrientationColorAndPrivacy(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 16 {
			src.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	var in bytes.Buffer
	if err := jpeg.Encode(&in, src, nil); err != nil {
		t.Fatal(err)
	}
	app := func(tag byte, payload []byte) {
		raw := in.Bytes()
		chunk := binary.BigEndian.AppendUint16([]byte{255, tag}, uint16(2+len(payload)))
		var next bytes.Buffer
		next.Write(raw[:2])
		next.Write(chunk)
		next.Write(payload)
		next.Write(raw[2:])
		in = next
	}
	app(0xe1, []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00private-gps"))
	icc := make([]byte, 132)
	binary.BigEndian.PutUint32(icc, 132)
	copy(icc[16:], "RGB ")
	copy(icc[36:], "acsp")
	app(0xe2, append([]byte("ICC_PROFILE\x00\x02\x02"), icc[64:]...))
	app(0xe2, append([]byte("ICC_PROFILE\x00\x01\x02"), icc[:64]...))
	out := convertedWebP(t, in.Bytes())
	img := convert(t, in.Bytes())
	if img.Bounds() != image.Rect(0, 0, 16, 32) || color.GrayModel.Convert(img.At(4, 4)).(color.Gray).Y < 230 || color.GrayModel.Convert(img.At(4, 28)).(color.Gray).Y > 25 {
		t.Fatal("未按 EXIF 方向顺时针旋转")
	}
	if bytes.Contains(out, []byte("private-gps")) || !bytes.Contains(out, append([]byte("ICCP\x84\x00\x00\x00"), icc...)) {
		t.Fatal("设备信息未清除或 ICC 丢失")
	}
}

func TestZeroEXIFOrientationPreservesStoredPixels(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 24, 12))
	for i := range src.Pix {
		src.Pix[i] = byte(i)
	}
	var jpg, still bytes.Buffer
	if err := jpeg.Encode(&jpg, src, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&still, src); err != nil {
		t.Fatal(err)
	}
	withJPEG := func(data, exif []byte) []byte {
		b := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(8+len(exif)))
		b = append(b, "Exif\x00\x00"...)
		return append(append(b, exif...), data[2:]...)
	}
	withPNG := func(data, exif []byte) []byte {
		b := append(bytes.Clone(data[:33]), chunk("eXIf", exif)...)
		return append(b, data[33:]...)
	}
	// Single IFD0 orientation, including nonzero padding after a SHORT.
	short := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x00\x00\xab\xcd\x00\x00\x00\x00")
	long := []byte("MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x04\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00")
	for _, data := range [][]byte{jpg.Bytes(), still.Bytes(), apng(false)} {
		add := withPNG
		if data[0] == 0xff {
			add = withJPEG
		}
		want := convertedWebP(t, data)
		for _, exif := range [][]byte{short, long} {
			if got := convertedWebP(t, add(data, exif)); !bytes.Equal(got, want) {
				t.Fatal("方向 0 应与无方向标签的编码完全一致")
			}
		}
	}
	for offset, value := range map[int]byte{13: 1, 17: 2, 18: 1, 21: 1} {
		invalid := bytes.Clone(long)
		invalid[offset] = value // wrong type, multiple values or a nonzero LONG
		keep(t, withJPEG(jpg.Bytes(), invalid), ".jpg")
	}
	bad := bytes.Clone(short)
	bad[18] = 9
	keep(t, withPNG(still.Bytes(), bad), ".png")
	rotated := bytes.Clone(short)
	rotated[18] = 6
	keep(t, withJPEG(withJPEG(jpg.Bytes(), short), rotated), ".jpg")
	keep(t, withJPEG(withJPEG(jpg.Bytes(), rotated), short), ".jpg")
}

func TestFallbackKeepsEveryByte(t *testing.T) {
	for _, src := range []image.Image{image.NewGray16(image.Rect(0, 0, 2, 2)), image.NewGray(image.Rect(0, 0, 2, 16384))} {
		var in bytes.Buffer
		if err := png.Encode(&in, src); err != nil {
			t.Fatal(err)
		}
		keep(t, in.Bytes(), ".png")
		// A size or color limit must not hide a missing IEND or bad IDAT CRC.
		data := in.Bytes()
		if out, err := pagecodec.Convert(data[:len(data)-12]); err == nil || out.Data != nil {
			t.Errorf("放行了缺少结尾的 %T %v", src, src.Bounds())
		}
		data[len(data)-13] ^= 1
		if out, err := pagecodec.Convert(data); err == nil || out.Data != nil {
			t.Errorf("放行了校验失败的 %T %v", src, src.Bounds())
		}
	}
	keep(t, []byte("RIFFabcdWAVE"), "")
}

func TestTruncatedImageCannotBeUsedAsFallback(t *testing.T) {
	var in bytes.Buffer
	src := image.NewGray(image.Rect(0, 0, 16, 8))
	for format, encode := range map[string]func() error{
		"gif": func() error { return gif.Encode(&in, src, nil) },
		"jpg": func() error { return jpeg.Encode(&in, src, nil) },
		"bmp": func() error { return bmp.Encode(&in, src) },
	} {
		in.Reset()
		if err := encode(); err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{10, in.Len() - 3, in.Len() - 1} {
			if out, err := pagecodec.Convert(in.Bytes()[:n]); err == nil || out.Data != nil {
				t.Errorf("截断的 %s（%d/%d）被放行：%s", format, n, in.Len(), out.Warning)
			}
		}
	}
}

func TestDamagedHeaderCannotBeUsedAsFallback(t *testing.T) {
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"overwritten": append(make([]byte, 128), jpg.Bytes()[128:]...),
		"missing":     jpg.Bytes()[50:],
		"blank":       make([]byte, 512),
	} {
		t.Run(name, func(t *testing.T) {
			if out, err := pagecodec.Convert(data); err == nil || out.Data != nil || out.Warning != "" {
				t.Fatalf("损坏页被保留：%q %v", out.Warning, err)
			}
		})
	}
}

func TestCopyUnknownChecksAcrossReads(t *testing.T) {
	for _, data := range [][]byte{[]byte("\x00unknown"), make([]byte, 128), []byte("broken\xff\xd9")} {
		// The end marker can span two reads. The first byte alone may be zero.
		var dst bytes.Buffer
		n, err := pagecodec.CopyUnknown(&dst, io.MultiReader(
			bytes.NewReader(data[:1]), bytes.NewReader(data[1:len(data)-1]), bytes.NewReader(data[len(data)-1:]),
		))
		_, want := pagecodec.Convert(data)
		if (err == nil) != (want == nil) || n != int64(len(data)) || !bytes.Equal(dst.Bytes(), data) {
			t.Fatalf("流式复制和整页检查不一致：%d %v %v", n, err, want)
		}
	}
}

func keep(t *testing.T, in []byte, ext string) {
	t.Helper()
	out, err := pagecodec.Convert(in)
	if err != nil || out.Warning == "" || ext != out.Extension || !bytes.Equal(in, out.Data) {
		t.Fatalf("应原样保留 %s，实际返回 %q %q %v", ext, out.Extension, out.Warning, err)
	}
}

func TestGIFBackground(t *testing.T) {
	palette := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	config := image.Config{ColorModel: palette, Width: 3, Height: 1}
	frame := func(x, end int, index uint8) *image.Paletted {
		img := image.NewPaletted(image.Rect(x, 0, end, 1), palette)
		for ; x < end; x++ {
			img.SetColorIndex(x, 0, index)
		}
		return img
	}
	encode := func(first, second *image.Paletted, disposal byte) []byte {
		t.Helper()
		var in bytes.Buffer
		err := gif.EncodeAll(&in, &gif.GIF{
			Config: config, BackgroundIndex: 2,
			Image: []*image.Paletted{first, second}, Disposal: []byte{disposal, gif.DisposalNone},
			LoopCount: -1, Delay: []int{40, 60},
		})
		if err != nil {
			t.Fatal(err)
		}
		return in.Bytes()
	}
	full, patch, last := frame(0, 3, 0), frame(1, 2, 0), frame(2, 3, 1)
	// A partial first frame or incomplete repaint can expose the blue background.
	keep(t, encode(patch, last, gif.DisposalNone), ".gif")
	keep(t, encode(full, last, gif.DisposalBackground), ".gif")
	keep(t, encode(full, last, gif.DisposalPrevious), ".gif")
	checkAnimation(t, encode(full, last, gif.DisposalNone), 1, []int{400, 600}, []string{"RRR", "RRG"})
	checkAnimation(t, encode(full, frame(0, 3, 1), gif.DisposalBackground), 1, []int{400, 600}, []string{"RRR", "GGG"})

	// No control extension for the third frame. It must not inherit the
	// preceding frame's restore operation and lose its green pixel.
	var in bytes.Buffer
	if err := gif.EncodeAll(&in, &gif.GIF{
		Config: config, Image: []*image.Paletted{full, frame(0, 1, 1), frame(1, 2, 1), last},
		Delay: []int{40, 40, 0, 40}, Disposal: []byte{1, 3, 0, 1}, LoopCount: -1,
	}); err != nil {
		t.Fatal(err)
	}
	checkAnimation(t, in.Bytes(), 1, []int{400, 400, 0, 400}, []string{"RRR", "GRR", "RGR", "RGG"})

	palette = append(palette, color.Transparent)
	hole := frame(0, 3, 1)
	hole.SetColorIndex(1, 0, 3)
	keep(t, encode(full, hole, gif.DisposalBackground), ".gif")
	checkAnimation(t, encode(frame(1, 2, 0), frame(2, 3, 1), gif.DisposalBackground), 1, []int{400, 600}, []string{".R.", "..G"})

	// Without a global palette, decoders also disagree between black and transparent.
	config.ColorModel = nil
	keep(t, encode(full, last, gif.DisposalBackground), ".gif")
}

func TestGIFCompositionAndLoop(t *testing.T) {
	palette := color.Palette{color.Transparent, color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}}
	frames := []*image.Paletted{
		image.NewPaletted(image.Rect(0, 0, 3, 1), palette),
		image.NewPaletted(image.Rect(0, 0, 1, 1), palette),
		image.NewPaletted(image.Rect(1, 0, 2, 1), palette),
		image.NewPaletted(image.Rect(2, 0, 3, 1), palette),
	}
	frames[0].SetColorIndex(0, 0, 1)
	frames[1].SetColorIndex(0, 0, 2)
	frames[2].SetColorIndex(1, 0, 2)
	frames[3].SetColorIndex(2, 0, 1)
	for _, loop := range []int{-1, 0, 2, 65535} {
		var in bytes.Buffer
		err := gif.EncodeAll(&in, &gif.GIF{Image: frames, Delay: []int{5, 10, 20, 40}, Disposal: []byte{1, 3, 2, 1}, LoopCount: loop})
		if err != nil {
			t.Fatal(err)
		}
		if loop == 65535 {
			keep(t, in.Bytes(), ".gif")
			continue
		}
		checkAnimation(t, in.Bytes(), map[int]int{-1: 1, 0: 0, 2: 3}[loop], []int{50, 100, 200, 400}, []string{"R..", "G..", "RG.", "R.R"})
	}
}

func TestGIFFrameRectangles(t *testing.T) {
	palette := color.Palette{color.Transparent, color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}}
	full := image.Rect(0, 0, 13, 9)
	frame := func(rect image.Rectangle, index byte) *image.Paletted {
		f := image.NewPaletted(rect, palette)
		for i := range f.Pix {
			f.Pix[i] = index
		}
		return f
	}
	patch := frame(image.Rect(3, 3, 6, 5), 2)
	patch.SetColorIndex(4, 4, 0)
	point := frame(image.Rect(10, 6, 11, 7), 2)
	var src bytes.Buffer
	if err := gif.EncodeAll(&src, &gif.GIF{
		Image: []*image.Paletted{frame(full, 1), patch, point, point, frame(full, 1)},
		Delay: []int{10, 0, 5, 6, 7}, Disposal: []byte{1, 3, 2, 1, 1}, LoopCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	data := convertedWebP(t, src.Bytes())
	if warning, err := pagecodec.CheckWebP(data); err != nil || warning != "" {
		t.Fatal(warning, err)
	}
	// Restore the patch before drawing the point, then repaint the same point.
	want := []image.Rectangle{full, image.Rect(2, 2, 6, 5), image.Rect(2, 2, 11, 7), point.Rect, full}
	for b := data[12:]; len(b) >= 8; {
		n := int(binary.LittleEndian.Uint32(b[4:]))
		if string(b[:4]) == "ANMF" {
			word := func(i int) int { return int(binary.LittleEndian.Uint32(b[i:]) & 0xffffff) }
			x, y := word(8)*2, word(11)*2
			got := image.Rect(x, y, x+word(14)+1, y+word(17)+1)
			if len(want) == 0 || got != want[0] || b[23] != 2 {
				t.Fatalf("差分区域或替换方式不符：%v，剩余 %v", got, want)
			}
			want = want[1:]
		}
		b = b[8+n+n%2:]
	}
	anim, err := libwebp.DecodeAll(bytes.NewReader(data))
	if err != nil || len(want) != 0 || !slices.Equal(anim.Delay, []int{100, 0, 50, 60, 70}) {
		t.Fatal("帧数或时长不符", err)
	}
	for i, img := range anim.Image {
		for y := range full.Dy() {
			for x := range full.Dx() {
				wantColor := palette[1]
				if i == 1 && patch.ColorIndexAt(x, y) == 2 || (i == 2 || i == 3) && image.Pt(x, y).In(point.Rect) {
					wantColor = palette[2]
				}
				if color.RGBAModel.Convert(img.At(x, y)) != wantColor {
					t.Fatalf("第 %d 帧像素 (%d,%d) 错位", i, x, y)
				}
			}
		}
	}
}

func TestGIFLongAnimationKeepsEachFrame(t *testing.T) {
	palette := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}}
	red := image.NewPaletted(image.Rect(0, 0, 1, 1), palette)
	green := image.NewPaletted(red.Rect, palette)
	green.SetColorIndex(0, 0, 1)
	const count = 1025
	anim := gif.GIF{Image: make([]*image.Paletted, count), Delay: make([]int, count), LoopCount: 2}
	want := make([]string, count)
	ms := make([]int, count)
	for i := range count {
		anim.Image[i], want[i] = red, "R"
		if i%2 == 0 {
			anim.Image[i], want[i] = green, "G"
		}
		anim.Delay[i] = 1 + i%7
		ms[i] = 10 * anim.Delay[i]
	}
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, &anim); err != nil {
		t.Fatal(err)
	}
	checkAnimation(t, data.Bytes(), 3, ms, want)
	if out, err := pagecodec.Convert(data.Bytes()[:data.Len()-1]); err == nil || out.Data != nil {
		t.Fatal("未拒绝缺少结尾的长动图")
	}
}

func checkAnimation(t *testing.T, src []byte, plays int, ms []int, want []string) {
	t.Helper()
	out := convertedWebP(t, src)
	anim, err := libwebp.DecodeAll(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(out, []byte("ANIM"))
	if i < 0 || int(binary.LittleEndian.Uint16(out[i+12:])) != plays || !slices.Equal(anim.Delay, ms) || len(anim.Image) != len(want) {
		t.Fatalf("循环或时长不符，帧数 %d 耗时 %v", len(anim.Image), anim.Delay)
	}
	for i, img := range anim.Image {
		got := ""
		for x := range img.Bounds().Dx() {
			r, g, _, a := img.At(x, 0).RGBA()
			switch {
			case a == 0:
				got += "."
			case r == 65535 && g == 0:
				got += "R"
			case g == 65535 && r == 0:
				got += "G"
			default:
				got += "?"
			}
		}
		if got != want[i] {
			t.Fatalf("第 %d 帧得到 %s，预期 %s", i, got, want[i])
		}
	}
	if !bytes.Equal(convertedWebP(t, out), out) {
		t.Fatal("动态 WebP 被改写")
	}
}

func TestAmbiguousAndMultipleImagesKeepOriginal(t *testing.T) {
	var in bytes.Buffer
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	src.SetNRGBA(1, 0, color.NRGBA{A: 100})
	if err := bmp.Encode(&in, src); err != nil {
		t.Fatal(err)
	}
	keep(t, in.Bytes(), ".bmp") // RGBX or RGBA, with no alpha mask
	in.Reset()
	if err := tiff.Encode(&in, src, nil); err != nil {
		t.Fatal(err)
	}
	data := in.Bytes()
	start := binary.LittleEndian.Uint32(data[4:])
	end := start + 2 + 12*uint32(binary.LittleEndian.Uint16(data[start:]))
	binary.LittleEndian.PutUint32(data[end:], uint32(len(data)))
	keep(t, append(bytes.Clone(data), data[start:]...), ".tiff")
}
