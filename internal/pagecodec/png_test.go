package pagecodec_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/ulleo/ucm/internal/pagecodec"
	"golang.org/x/image/vp8l"
)

func chunk(name string, p []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(p)))
	b = append(append(b, name...), p...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

func scanline(pixels string) []byte {
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	w.Write([]byte{0})
	for _, p := range pixels {
		switch p {
		case 'T':
			w.Write([]byte{15, 92, 131, 1})
		case 'R':
			w.Write([]byte{255, 0, 0, 255})
		case 'G':
			w.Write([]byte{0, 255, 0, 255})
		case '.':
			w.Write([]byte{0, 0, 0, 0})
		}
	}
	w.Close()
	return out.Bytes()
}

func apng(separatePoster bool) []byte {
	b := []byte("\x89PNG\r\n\x1a\n")
	add := func(name string, p []byte) { b = append(b, chunk(name, p)...) }
	add("IHDR", []byte{0, 0, 0, 3, 0, 0, 0, 1, 8, 6, 0, 0, 0})
	add("acTL", []byte{0, 0, 0, 4, 0, 0, 0, 1})
	var seq byte
	if separatePoster {
		add("IDAT", scanline("GGG"))
	}
	frame := func(pixels string, x, delay, dispose, blend byte) {
		add("fcTL", []byte{0, 0, 0, seq, 0, 0, 0, byte(len(pixels)), 0, 0, 0, 1, 0, 0, 0, x, 0, 0, 0, 0, 0, delay, 0, 0, dispose, blend})
		seq++
		if seq == 1 && !separatePoster {
			add("IDAT", scanline(pixels))
		} else {
			add("fdAT", append([]byte{0, 0, 0, seq}, scanline(pixels)...))
			seq++
		}
	}
	frame("RR.", 0, 2, 0, 0)
	frame(".G", 0, 3, 2, 1)
	frame(".", 0, 4, 1, 0)
	frame("G", 2, 5, 0, 1)
	add("IEND", nil)
	return b
}

func TestAPNGCompositionAndPoster(t *testing.T) {
	for _, poster := range []bool{false, true} {
		src := apng(poster)
		checkAnimation(t, src, 1, []int{20, 30, 40, 50}, []string{"RR.", "RG.", ".R.", ".RG"})
		checkAnimation(t, withOrientation(src, 2), 1, []int{20, 30, 40, 50}, []string{".RR", ".GR", ".R.", "GR."})
		src[bytes.LastIndex(src, []byte("fdAT"))+9] ^= 0x20
		if out, err := pagecodec.Convert(src); err == nil || out.Data != nil {
			t.Fatal("不得保留 CRC 错误的动画帧")
		}
	}
}

func TestAPNGLongAnimationKeepsEveryFrameAndSource(t *testing.T) {
	const count = 1025
	b := []byte("\x89PNG\r\n\x1a\n")
	add := func(name string, p []byte) { b = append(b, chunk(name, p)...) }
	add("IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0})
	add("acTL", binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, count), 2))
	add("IDAT", scanline("."))
	var seq uint32
	numbered := func(name string, data []byte) {
		add(name, append(binary.BigEndian.AppendUint32(nil, seq), data...))
		seq++
	}
	want := make([]string, count)
	ms := make([]int, count)
	red, green := scanline("R"), scanline("G")
	for i := range count {
		numbered("fcTL", []byte{0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 100, 0, 0})
		ms[i], want[i] = 20, "R"
		if i == count-1 {
			numbered("fdAT", green[:3])
			numbered("fdAT", green[3:])
			want[i] = "G"
		} else {
			numbered("fdAT", red)
		}
	}
	add("IEND", nil)
	original := bytes.Clone(b)
	checkAnimation(t, b, 2, ms, want)
	if !bytes.Equal(b, original) {
		t.Fatal("拼接 APNG 分块改动了原件")
	}
}

func TestAPNGPlaybackKeepsEveryFrame(t *testing.T) {
	// One transparent poster and tiny updates on a one-megapixel canvas.
	var poster bytes.Buffer
	w := zlib.NewWriter(&poster)
	w.Write(make([]byte, (1+4*1024)*1024))
	w.Close()
	pixel := scanline("R")
	for _, count := range []byte{64, 65} {
		data := []byte("\x89PNG\r\n\x1a\n")
		add := func(name string, p []byte) { data = append(data, chunk(name, p)...) }
		add("IHDR", []byte{0, 0, 4, 0, 0, 0, 4, 0, 8, 6, 0, 0, 0})
		add("acTL", []byte{0, 0, 0, count, 0, 0, 0, 0})
		add("IDAT", poster.Bytes())
		for i := range count {
			add("fcTL", []byte{0, 0, 0, 2 * i, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 10, 0, 0})
			add("fdAT", append([]byte{0, 0, 0, 2*i + 1}, pixel...))
		}
		add("IEND", nil)
		if p := pagecodec.Preview(data, pagecodec.ReaderSide, 92, true); p == nil || p.Type != "image/png" || !bytes.Equal(p.Data, data) {
			t.Fatal("APNG 应保留完整原始动画")
		}
	}
}

func TestPNGIntegrityErrors(t *testing.T) {
	src := apng(false)
	header := bytes.Clone(src)
	header[29] ^= 1
	for _, broken := range [][]byte{header, src[:16], src[:len(src)-12], src[:len(src)-13]} {
		if out, err := pagecodec.Convert(broken); err == nil || out.Data != nil {
			t.Fatal("PNG 块损坏或不全时不应返回可打包的数据")
		}
	}
}

func TestAPNGFallbackChecksAllFrames(t *testing.T) {
	src := apng(false)
	first := bytes.Index(src, []byte("fcTL"))
	control := src[first+4 : first+30]
	control[23] = 3 // 2/3 s cannot be represented in whole milliseconds.
	copy(src[first-4:], chunk("fcTL", control))
	keep(t, src, ".png")
	for _, name := range []string{"fcTL", "fdAT"} {
		last := bytes.LastIndex(src, []byte(name))
		incomplete := append(bytes.Clone(src[:last-4]), chunk("IEND", nil)...)
		if out, err := pagecodec.Convert(incomplete); err == nil || out.Data != nil {
			t.Errorf("放行了缺少最后一帧 %s 的动画", name)
		}
	}
	src[len(src)-13] ^= 1
	if out, err := pagecodec.Convert(src); err == nil || out.Data != nil {
		t.Fatal("动画时长回退掩盖了最后一帧校验失败")
	}
}

func TestPNGPaletteRetainsUnassociatedAlpha(t *testing.T) {
	colors := color.Palette{color.NRGBA{15, 92, 131, 1}, color.NRGBA{7, 90, 12, 71}, color.NRGBA{210, 180, 120, 255}}
	src := image.NewPaletted(image.Rect(0, 0, len(colors), 1), colors)
	for i := range colors {
		src.SetColorIndex(i, 0, uint8(i))
	}
	var in bytes.Buffer
	if err := png.Encode(&in, src); err != nil {
		t.Fatal(err)
	}
	img := convert(t, in.Bytes())
	for i, want := range colors {
		if got := color.NRGBAModel.Convert(img.At(i, 0)); got != want {
			t.Errorf("透明调色板 %v 应为 %v", got, want)
		}
	}
}

func TestAPNGTransparentBlend(t *testing.T) {
	b := []byte("\x89PNG\r\n\x1a\n")
	add := func(name string, p []byte) { b = append(b, chunk(name, p)...) }
	add("IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0})
	add("acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0})
	control := []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 10, 0, 1}
	add("fcTL", control)
	add("IDAT", scanline("T"))
	control[3] = 1
	add("fcTL", control)
	add("fdAT", append([]byte{0, 0, 0, 2}, scanline("G")...))
	add("IEND", nil)
	out := convertedWebP(t, b)
	pos := bytes.Index(out, []byte("ANMF"))
	if pos < 0 {
		t.Fatal("缺少动画帧")
	}
	img, err := vp8l.Decode(bytes.NewReader(out[pos+32:]))
	if err != nil {
		t.Fatal(err)
	}
	if got := img.At(0, 0); got != (color.NRGBA{15, 92, 131, 1}) {
		t.Fatalf("与透明画布合成改变了像素 %v", got)
	}
}

func TestPNGTrailingData(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	original := buf.Bytes()
	for _, tail := range [][]byte{{0}, []byte("auxiliary data with acTL and IEND\x00")} {
		src := append(bytes.Clone(original), tail...)
		for _, play := range []bool{false, true} {
			want := pagecodec.Preview(original, 3840, 92, play)
			got := pagecodec.Preview(src, 3840, 92, play)
			if want == nil || got == nil || got.Type != "image/jpeg" || got.FirstFrame || !bytes.Equal(got.Data, want.Data) {
				t.Errorf("带尾部数据的静态 PNG 预览不一致，播放=%v", play)
			}
		}
		keep(t, src, ".png")
		var copy bytes.Buffer
		if n, err := pagecodec.CopyPNG(&copy, bytes.NewReader(src)); err != nil || int(n) != len(src) || !bytes.Equal(src, copy.Bytes()) {
			t.Fatal("流式复制丢失了尾部数据")
		}
		src[len(original)-1] ^= 1
		if pagecodec.Preview(src, 3840, 92, true) != nil {
			t.Fatal("接受了 IEND 校验失败的图片")
		}
		if out, err := pagecodec.Convert(src); err == nil || out.Data != nil {
			t.Fatal("尾部数据掩盖了损坏")
		}
	}
	anim := append(apng(false), 0)
	if pagecodec.Preview(anim, 3840, 92, true) != nil {
		t.Fatal("不能直接向阅读窗口传输有附加数据的 APNG")
	}
	keep(t, anim, ".png")
}

func TestViewerOrientsPNGBeforeSlicing(t *testing.T) {
	for width, parts := range map[int]int{4: 1, 8193: 3} {
		src := image.NewGray(image.Rect(0, 0, width, 2))
		for x := range width {
			src.SetGray(x, 1, color.Gray{Y: uint8(x%255 + 1)})
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, src); err != nil {
			t.Fatal(err)
		}
		exif := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
		data := append(bytes.Clone(buf.Bytes()[:33]), chunk("eXIf", exif)...)
		data = append(data, buf.Bytes()[33:]...)
		page := pagecodec.ViewerDimensions(bytes.NewReader(data))
		if page.Width != 2 || page.Height != width || page.Parts != parts {
			t.Fatal("旋转后的显示尺寸或分段错误", page)
		}
		rows := 0
		for part := range parts {
			segment := page.Part(data, part)
			if segment == nil {
				t.Fatal("无法取段", part)
			}
			img, err := png.Decode(bytes.NewReader(segment.Data))
			if err != nil || img.Bounds().Dx() != 2 {
				t.Fatal("输出图段未旋转", err)
			}
			for y := range img.Bounds().Dy() {
				if r, _, _, _ := img.At(0, y).RGBA(); r != uint32(rows%255+1)*257 {
					t.Fatal("旋转后行错位", rows)
				}
				rows++
			}
		}
		if rows != width {
			t.Fatal("缺行", rows)
		}
	}
}
