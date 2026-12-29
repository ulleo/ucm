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
		src[bytes.LastIndex(src, []byte("fdAT"))+9] ^= 0x20
		if out, err := pagecodec.Convert(src); err == nil || out.Data != nil {
			t.Fatal("不得保留 CRC 错误的动画帧")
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
