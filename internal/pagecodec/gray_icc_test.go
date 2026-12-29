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

// Construct monochrome profiles without shipping any source page or device data.
func grayProfile(samples ...uint16) []byte {
	be := binary.BigEndian
	b := make([]byte, 188+2*len(samples))
	b = append(b, make([]byte, -len(b)&3)...)
	be.PutUint32(b, uint32(len(b)))
	b[8] = 2
	copy(b[12:], "mntrGRAYXYZ ")
	copy(b[36:], "acsp")
	copy(b[68:], "\x00\x00\xf6\xd6\x00\x01\x00\x00\x00\x00\xd3\x2d")
	be.PutUint32(b[128:], 2)
	copy(b[132:], "wtpt")
	be.PutUint32(b[136:], 156)
	be.PutUint32(b[140:], 20)
	copy(b[144:], "kTRC")
	be.PutUint32(b[148:], 176)
	be.PutUint32(b[152:], uint32(12+2*len(samples)))
	copy(b[156:], "XYZ ")
	copy(b[164:], b[68:80])
	copy(b[176:], "curv")
	be.PutUint32(b[184:], uint32(len(samples)))
	for i, v := range samples {
		be.PutUint16(b[188+2*i:], v)
	}
	return b
}

func profiledJPEG(t *testing.T, src image.Image, profile []byte) []byte {
	t.Helper()
	var in bytes.Buffer
	if err := jpeg.Encode(&in, src, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	app := binary.BigEndian.AppendUint16([]byte{255, 216, 255, 226}, uint16(len(profile)+16))
	app = append(app, "ICC_PROFILE\x00\x01\x01"...)
	return append(append(app, profile...), in.Bytes()[2:]...)
}

func grayPreview(t *testing.T, b []byte) int {
	t.Helper()
	p := pagecodec.Preview(b, 3840, 92, true)
	if p == nil {
		t.Fatal("灰度预览失败")
	}
	img, err := jpeg.Decode(bytes.NewReader(p.Data))
	if err != nil {
		t.Fatal(err)
	}
	return int(color.GrayModel.Convert(img.At(0, 0)).(color.Gray).Y)
}

func TestGrayICCJPEG(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 16, 16))
	for i := range src.Pix {
		src.Pix[i] = 64
	}
	param := grayProfile(0, 0)
	param[8] = 4
	copy(param[176:], "para")
	binary.BigEndian.PutUint32(param[184:], 0)
	binary.BigEndian.PutUint32(param[188:], 2<<16)
	for _, tc := range []struct {
		icc  []byte
		want int
	}{
		{grayProfile(), 137}, {grayProfile(563), 62}, {grayProfile(0, 16384, 65535), 99}, {param, 71},
	} {
		input := profiledJPEG(t, src, tc.icc)
		before := bytes.Clone(input)
		out := convertedWebP(t, input)
		if !bytes.Equal(input, before) || bytes.Contains(out, []byte("ICCP")) || !bytes.Contains(out, []byte("VP8 ")) {
			t.Fatal("不应改写原图、重复应用灰度配置或改变 JPEG 编码策略")
		}
		if a, b := grayPreview(t, input), grayPreview(t, out); a != tc.want || b < tc.want-2 || b > tc.want+2 {
			t.Errorf("原图 %d，WebP %d，预期 sRGB 灰度 %d", a, b, tc.want)
		}
	}
}

func TestGrayICCSampledPNG(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 3, 1))
	src.Pix = []byte{128, 0, 255}
	var b, profile bytes.Buffer
	if err := png.Encode(&b, src); err != nil {
		t.Fatal(err)
	}
	profile.WriteString("gray\x00\x00")
	z := zlib.NewWriter(&profile)
	table := make([]uint16, 256)
	for i := range table {
		table[i] = uint16(i * 257)
	}
	icc := grayProfile(table...)
	copy(icc[12:], "prtr")
	z.Write(icc)
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	with := func(chunks ...[]byte) []byte {
		in := bytes.Clone(b.Bytes()[:33])
		for _, c := range chunks {
			in = append(in, c...)
		}
		return append(in, b.Bytes()[33:]...)
	}
	// One little-endian TIFF entry, tag 34675 (ICC profile).
	exif := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x73\x87\x07\x00")
	exif = binary.LittleEndian.AppendUint32(exif, uint32(len(icc)))
	exif = binary.LittleEndian.AppendUint32(exif, 26)
	exif = binary.LittleEndian.AppendUint32(exif, 0)
	eXIf, iCCP := chunk("eXIf", append(exif, icc...)), chunk("iCCP", profile.Bytes())
	for _, in := range [][]byte{with(iCCP), with(eXIf)} {
		got := convert(t, in)
		for i, y := range []byte{188, 0, 255} {
			if color.NRGBAModel.Convert(got.At(i, 0)) != (color.NRGBA{R: y, G: y, B: y, A: 255}) {
				t.Fatalf("第 %d 个灰阶应为 %d，实际 %v", i, y, got.At(i, 0))
			}
		}
		if grayPreview(t, in) != grayPreview(t, convertedWebP(t, in)) {
			t.Error("原图与 WebP 预览灰度不同")
		}
	}
	for _, in := range [][]byte{with(eXIf, iCCP), with(iCCP, eXIf), with(iCCP, iCCP)} {
		keep(t, in, ".png")
		if grayPreview(t, in) != grayPreview(t, b.Bytes()) {
			t.Error("预览不应擅自选择冲突的 ICC")
		}
	}
}

func TestGrayICCFallback(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 8, 8))
	keep(t, profiledJPEG(t, image.NewRGBA(src.Rect), grayProfile(563)), ".jpg")
	for _, profile := range [][]byte{grayProfile(0), grayProfile(0, 660, 650, 65535), grayProfile(563)[:190]} {
		keep(t, profiledJPEG(t, src, profile), ".jpg")
	}
	for offset, bad := range map[int]string{
		8: "\x05", 12: "link", 20: "Lab ", 36: "oops", 128: "\xff", 132: "kTRC", 136: "\xff", 148: "\x00\x00\x00\xa0",
		152: "\xff", 176: "oops", 184: "\xff",
	} {
		p := grayProfile(563)
		copy(p[offset:], bad)
		in := profiledJPEG(t, src, p)
		keep(t, in, ".jpg")
		grayPreview(t, in)
	}
}
