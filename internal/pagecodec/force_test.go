package pagecodec_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"testing"

	"github.com/ulleo/ucm/internal/pagecodec"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"
)

func forcedWebP(t *testing.T, src []byte) []byte {
	t.Helper()
	before := bytes.Clone(src)
	plain, err := pagecodec.Convert(src)
	if err != nil || plain.ForcedColor || plain.Warning != "无法可靠保留色彩或位深" || !bytes.Equal(plain.Data, before) {
		t.Fatalf("普通转换应保留原件并提示色彩限制，得到 %q %v", plain.Warning, err)
	}
	out, err := pagecodec.ConvertForceColor(src)
	if err != nil || !out.ForcedColor || out.Warning != "" || out.Extension != ".webp" || !bytes.Equal(src, before) {
		t.Fatalf("强制转换失败 %q %q %v", out.Extension, out.Warning, err)
	}
	return out.Data
}

func jpegAPP(src []byte, tag byte, body []byte) []byte {
	b := binary.BigEndian.AppendUint16([]byte{255, 216, 255, tag}, uint16(len(body)+2))
	return append(append(b, body...), src[2:]...)
}

// One 8×4 MCU with DC levels 192, 128, 128, 128. Adobe transforms 0 and
// 2 must produce different colors from exactly the same four channels.
func fourChannelJPEG(transform byte) []byte {
	data := []byte{255, 216}
	segment := func(tag byte, body []byte) {
		data = binary.BigEndian.AppendUint16(append(data, 255, tag), uint16(len(body)+2))
		data = append(data, body...)
	}
	segment(0xee, append([]byte("Adobe\x00\x64\x00\x00\x00\x00"), transform))
	segment(0xdb, append([]byte{0}, bytes.Repeat([]byte{64}, 64)...))
	segment(0xc0, []byte{8, 0, 4, 0, 8, 4, 1, 17, 0, 2, 17, 0, 3, 17, 0, 4, 17, 0})
	dc, ac := make([]byte, 19), make([]byte, 18)
	dc[1], dc[2], dc[18] = 1, 1, 4 // DC 0 and 4-bit differences
	ac[0], ac[1] = 16, 1           // EOB
	segment(0xc4, append(dc, ac...))
	segment(0xda, []byte{4, 1, 0, 2, 0, 3, 0, 4, 0, 0, 63, 0})
	return append(data, 0xa0, 0x07, 255, 217)
}

func TestForceCMYKAndYCCK(t *testing.T) {
	exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00private-gps")
	icc := grayProfile()
	copy(icc[16:], "CMYK")
	// x/image/webp exposes VP8's limited-range YCbCr samples. The expected
	// RGB values (96,64,64) and (31,31,31) correspond to these triplets.
	for transform, want := range map[byte]color.YCbCr{0: {79, 123, 142}, 2: {43, 128, 128}} {
		in := jpegAPP(fourChannelJPEG(transform), 0xe1, exif)
		out := forcedWebP(t, jpegAPP(in, 0xe2, append([]byte("ICC_PROFILE\x00\x01\x01"), icc...)))
		if bytes.Contains(out, []byte("private-gps")) || bytes.Contains(out, []byte("ICCP")) || !bytes.Contains(out, []byte("VP8 ")) {
			t.Fatal("四通道转换不应沿用原配置或泄漏 EXIF，应按 JPEG 策略编码")
		}
		img, err := webp.Decode(bytes.NewReader(out))
		if err != nil || img.Bounds() != image.Rect(0, 0, 4, 8) {
			t.Fatal("四通道图像方向错误", err)
		}
		got := img.At(0, 0).(color.YCbCr)
		delta := func(x, y byte) int { return max(int(x)-int(y), int(y)-int(x)) }
		if max(delta(got.Y, want.Y), delta(got.Cb, want.Cb), delta(got.Cr, want.Cr)) > 3 {
			t.Errorf("Adobe 变换 %d 得到 %v，预期接近 %v", transform, got, want)
		}
	}
}

func TestForceJPEGProfile(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, 9, 5))
	for i := range gray.Pix {
		gray.Pix[i] = 70
	}
	rgb := image.NewRGBA(gray.Rect)
	rgb.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	for _, in := range [][]byte{profiledJPEG(t, gray, grayProfile(0)), profiledJPEG(t, rgb, grayProfile(563))} {
		// Removing the conflicting profile must leave the decoded pixels intact.
		plain := append([]byte{255, 216}, in[4+int(binary.BigEndian.Uint16(in[4:])):]...)
		if !bytes.Equal(forcedWebP(t, in), convertedWebP(t, plain)) {
			t.Fatal("忽略冲突或不支持的配置时改变了像素")
		}
	}
}

func withPNGICC(in, icc []byte) []byte {
	var profile bytes.Buffer
	profile.WriteString("profile\x00\x00")
	z := zlib.NewWriter(&profile)
	z.Write(icc)
	z.Close()
	return append(append(bytes.Clone(in[:33]), chunk("iCCP", profile.Bytes())...), in[33:]...)
}

func TestForce16Bit(t *testing.T) {
	src := image.NewNRGBA64(image.Rect(0, 0, 3, 1))
	for i, a := range []uint16{0, 0x0100, 0xffff} {
		src.SetNRGBA64(i, 0, color.NRGBA64{R: 0x1122, G: 0x3344, B: 0x5566, A: a})
	}
	var p, tif bytes.Buffer
	if err := png.Encode(&p, src); err != nil {
		t.Fatal(err)
	}
	if err := tiff.Encode(&tif, src, nil); err != nil {
		t.Fatal(err)
	}
	icc := grayProfile()
	copy(icc[16:], "RGB ")
	withICC := forcedWebP(t, withPNGICC(p.Bytes(), icc))
	if !bytes.Contains(withICC, icc) {
		t.Fatal("降位深时丢失了 RGB ICC")
	}
	for _, data := range [][]byte{withICC, forcedWebP(t, tif.Bytes())} {
		got, err := webp.Decode(bytes.NewReader(data))
		if err != nil || got.Bounds() != src.Bounds() {
			t.Fatal("16 位静态图片转换失败", err)
		}
		for i, a := range []byte{0, 1, 255} {
			if got.At(i, 0) != (color.NRGBA{R: 17, G: 51, B: 85, A: a}) {
				t.Fatalf("透明度 %d 的像素错误，得到 %v", a, got.At(i, 0))
			}
		}
	}
	gray := image.NewGray16(src.Rect)
	gray.SetGray16(0, 0, color.Gray16{Y: 0x8080})
	p.Reset()
	if err := png.Encode(&p, gray); err != nil {
		t.Fatal(err)
	}
	out := forcedWebP(t, withPNGICC(p.Bytes(), grayProfile()))
	got, err := webp.Decode(bytes.NewReader(out))
	if err != nil || color.GrayModel.Convert(got.At(0, 0)) != (color.Gray{Y: 188}) || bytes.Contains(out, []byte("ICCP")) {
		t.Fatal("16 位灰度图应沿用支持的灰度曲线", err)
	}
}

func TestForceColorGuards(t *testing.T) {
	var p, tif, huge, bitmap bytes.Buffer
	gray := image.NewGray16(image.Rect(0, 0, 3, 1))
	if err := png.Encode(&p, gray); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&huge, image.NewGray16(image.Rect(0, 0, 1, 16384))); err != nil {
		t.Fatal(err)
	}
	if err := tiff.Encode(&tif, gray, nil); err != nil {
		t.Fatal(err)
	}
	ambiguous := image.NewNRGBA(gray.Rect)
	ambiguous.SetNRGBA(0, 0, color.NRGBA{A: 100})
	if err := bmp.Encode(&bitmap, ambiguous); err != nil {
		t.Fatal(err)
	}
	jpg := fourChannelJPEG(0)
	noAdobe := append([]byte{255, 216}, jpg[18:]...)
	multi := bytes.Clone(tif.Bytes())
	ifd := binary.LittleEndian.Uint32(multi[4:])
	end := ifd + 2 + 12*uint32(binary.LittleEndian.Uint16(multi[ifd:]))
	binary.LittleEndian.PutUint32(multi[end:], ifd)
	for _, input := range [][]byte{
		append(bytes.Clone(jpg), jpg...), append(bytes.Clone(p.Bytes()), p.Bytes()...), append(bytes.Clone(tif.Bytes()), 0),
		multi, jpegAPP(jpg, 0xe2, []byte("MPF\x00")), jpegAPP(jpg, 0xe1, []byte("Exif\x00\x00broken")),
		withPNGICC(apng(false), grayProfile()), noAdobe, bitmap.Bytes(),
	} {
		out, err := pagecodec.ConvertForceColor(input)
		if err != nil || out.ForcedColor || out.Warning == "" || !bytes.Equal(out.Data, input) {
			t.Errorf("不得丢弃 %s 的额外内容或绕过方向检查 %v", pagecodec.Extension(input), err)
		}
	}
	dqt := bytes.Index(jpg, []byte{255, 219})
	missingDQT := append(bytes.Clone(jpg[:dqt]), jpg[dqt+69:]...)
	for _, input := range [][]byte{missingDQT, jpg[:len(jpg)-2], p.Bytes()[:p.Len()-1], tif.Bytes()[:tif.Len()-1]} {
		if out, err := pagecodec.ConvertForceColor(input); err == nil || out.Data != nil || out.ForcedColor {
			t.Errorf("不应放行数据不完整的 %s", pagecodec.Extension(input))
		}
	}
	valid := profiledJPEG(t, image.NewGray(gray.Rect), grayProfile(563))
	for _, input := range [][]byte{valid, convertedWebP(t, valid), apng(false), huge.Bytes(), []byte("unknown"), []byte("bad\xff\xd9")} {
		want, e := pagecodec.Convert(input)
		got, err := pagecodec.ConvertForceColor(input)
		if !reflect.DeepEqual(want, got) || !reflect.DeepEqual(err, e) {
			t.Errorf("强制开关改变了非色彩回退的 %s", pagecodec.Extension(input))
		}
	}
}
