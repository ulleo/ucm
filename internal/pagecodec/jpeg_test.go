package pagecodec

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"golang.org/x/image/webp"
)

// Synthetic 35x27 progressive JPEGs with hand-coded DC levels and a
// fourth harmonic on the full-resolution axis of Cr. The final block
// tests the padding at the edge of a non-MCU-aligned image.
const (
	cr12 = "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAj/wgARCAAbACMDASIAAhEAAxIA/8QAMAAAAAAJAAAAAAAAAAAAAAAAAAECAwQFBgcIEAADAAAAAAAAAAAAAAAAAAAAldX/2gAMAwEAAgADAAAAAGfSASGPY9sASASGgU7YAkAkNAp2wZ9IBIY8HbgkAkNAp2wBIBIaBTth/9oACAEBAAE/AAAAAAAA/9oACAECAAE/AAAP/9oACAEDAAE/AHA4HA4HA4HA4HA4HA4P/9k="
	cr21 = "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAj/wgARCAAbACMDASIAAhEAAyEA/8QAMAAAAAAJAAAAAAAAAAAAAAAAAAECAwQFBgcIEAADAAAAAAAAAAAAAAAAAAAAldX/2gAMAwEAAgADAAAAAGfSASGPY9cAkAkNAuFwCQCQ0C4c+z6QCQx7YLgEgEhoFw58EgEhoFwuP//aAAgBAQABPwAAAAAAAP/aAAgBAgABPwAAD//aAAgBAwABPwCwWCwWCwWCwWCwWD//2Q=="
)

func jpegSample(t *testing.T, sample string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(sample)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAsymmetricJPEG(t *testing.T) {
	for _, tc := range []struct {
		name, sample          string
		alternating, constant image.Point
		corner                color.RGBA
	}{
		{"Cr1x2", cr12, image.Pt(4, 5), image.Pt(5, 4), color.RGBA{152, 141, 209, 255}},
		{"Cr2x1", cr21, image.Pt(5, 4), image.Pt(4, 5), color.RGBA{85, 175, 209, 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := jpegSample(t, tc.sample)
			src, err := decodeJPEG(data, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			for p, want := range map[image.Point]color.RGBA{
				{4, 4}: {62, 130, 11, 255}, tc.alternating: {0, 164, 11, 255},
				tc.constant: {62, 130, 11, 255}, {34, 26}: tc.corner,
			} {
				got := color.RGBAModel.Convert(src.At(p.X, p.Y)).(color.RGBA)
				delta := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
				if max(delta(got.R, want.R), delta(got.G, want.G), delta(got.B, want.B)) > 3 || got.A != 255 {
					t.Fatalf("pixel %v = %v, want %v", p, got, want)
				}
			}
			for _, side := range []int{ReaderSide, 16} {
				p := Preview(data, side, 92, side == ReaderSide)
				if p == nil || p.Type != "image/jpeg" || p.FirstFrame {
					t.Fatal("无法生成阅读页或封面")
				}
				img, err := jpeg.Decode(bytes.NewReader(p.Data))
				if err != nil || img.Bounds().Dx() != min(side, 35) {
					t.Fatal("预览尺寸错误", err)
				}
			}
			// A 90-degree rotation must be applied exactly once, in the
			// same metadata path as a standard JPEG.
			exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
			withEXIF := binary.BigEndian.AppendUint16([]byte{255, 216, 255, 225}, uint16(len(exif)+2))
			withEXIF = append(append(withEXIF, exif...), data[2:]...)
			out, err := Convert(withEXIF)
			if err != nil || out.Extension != ".webp" || out.Warning != "" {
				t.Fatal(out.Warning, err)
			}
			img, err := webp.Decode(bytes.NewReader(out.Data))
			if err != nil || img.Bounds() != image.Rect(0, 0, 27, 35) {
				t.Fatal("EXIF 方向处理失败", err)
			}
		})
	}
}

func TestAsymmetricJPEGDamageAndLimits(t *testing.T) {
	data := jpegSample(t, cr12)
	sof := bytes.Index(data, []byte{255, 194})
	sos := bytes.LastIndex(data, []byte{255, 218})
	dc := bytes.Index(data, []byte{255, 218}) + 14
	next := dc + bytes.IndexByte(data[dc:], 255)
	shortDC := append(bytes.Clone(data[:dc+7]), data[next:]...)
	shortAC := append(bytes.Clone(data[:sos+11]), 255, 217)
	repeated := append(bytes.Clone(data[:sos]), data[sos:]...)
	repeated = append(repeated[:len(repeated)-2], data[sos:]...)
	noDC := append(bytes.Clone(data[:dc-14]), data[next:]...)
	empty := append(bytes.Clone(data[:sos+10]), 255, 217)
	thumbnail := append([]byte{255, 216, 255, 225, 0, 4, 255, 217}, data[2:len(data)-2]...)
	for _, bad := range [][]byte{data[:len(data)-2], empty, shortDC, shortAC, repeated, noDC, thumbnail, append(bytes.Clone(data[:sos+2]), 255, 255, 255, 217)} {
		if out, err := Convert(bad); err == nil || out.Data != nil {
			t.Fatal("不应转换截断的 JPEG")
		}
		if Preview(bad, ReaderSide, 92, true) != nil {
			t.Fatal("不应显示截断的 JPEG")
		}
	}
	dqt := bytes.Index(data, []byte{255, 219})
	missing := append(bytes.Clone(data[:dqt]), data[dqt+69:]...)
	zero := bytes.Clone(data)
	zero[dqt+5] = 0
	undefined := bytes.Clone(data)
	undefined[sof+12] = 1
	for _, bad := range [][]byte{missing, zero, undefined} {
		if out, err := Convert(bad); err == nil || out.Data != nil || Preview(bad, ReaderSide, 92, true) != nil {
			t.Fatal("无有效量化表时不能把图片当成灰色页面")
		}
	}
	oversized := bytes.Clone(data)
	binary.BigEndian.PutUint16(oversized[sof+5:], 60000)
	binary.BigEndian.PutUint16(oversized[sof+7:], 60000)
	other := bytes.Clone(data)
	other[sof+17] = 0x31
	for _, original := range [][]byte{oversized, other, append(bytes.Clone(data), 42)} {
		out, err := Convert(original)
		if err != nil || out.Warning == "" || out.Extension != ".jpg" || !bytes.Equal(out.Data, original) {
			t.Fatal("未完整保留原件", err)
		}
	}
	if Preview(append(bytes.Clone(data), 42), ReaderSide, 92, true) == nil {
		t.Fatal("附加数据不应妨碍阅读")
	}
	if Preview(oversized, ReaderSide, 92, true) != nil {
		t.Fatal("不应绕过阅读像素限制")
	}
}

func TestAsymmetricJPEGProgressiveRestart(t *testing.T) {
	// Introduce a restart interval of one block for just the Y AC scan.
	// Its 5x4 blocks are all EOB (00), padded with ones before each RST.
	data := jpegSample(t, cr12)
	start := bytes.Index(data, []byte{255, 218, 0, 8, 1, 1})
	next := start + 10 + bytes.Index(data[start+10:], []byte{255, 218})
	withRestart := append(bytes.Clone(data[:start]), 255, 221, 0, 4, 0, 1)
	withRestart = append(withRestart, data[start:start+10]...)
	for i := range 20 {
		if i > 0 {
			withRestart = append(withRestart, 255, 0xd0+byte((i-1)%8))
		}
		withRestart = append(withRestart, 0x3f)
	}
	withRestart = append(withRestart, 255, 221, 0, 4, 0, 0)
	withRestart = append(withRestart, data[next:]...)
	rst := bytes.Index(withRestart, []byte{255, 0xd0})
	padded := append(bytes.Clone(withRestart[:rst]), 255)
	padded = append(padded, withRestart[rst:]...)
	for _, b := range [][]byte{withRestart, padded} {
		for _, convert := range []func([]byte) (Conversion, error){Convert, ConvertForceColor} {
			out, err := convert(b)
			if err != nil || out.ForcedColor || out.Warning != "暂不支持带重启标记的非对称采样渐进式 JPEG" || !bytes.Equal(out.Data, b) {
				t.Fatal("不能准确解码的重启间隔应保留原件", err, out.Warning)
			}
		}
	}
}

func TestAsymmetricJPEGLateQuantizer(t *testing.T) {
	data := jpegSample(t, cr12)
	redefine := func(value byte) []byte {
		b := append(bytes.Clone(data[:len(data)-2]), 255, 219, 0, 67, 0)
		b = append(b, bytes.Repeat([]byte{value}, 64)...)
		return append(b, 255, 217)
	}
	for _, convert := range []func([]byte) (Conversion, error){Convert, ConvertForceColor} {
		if out, err := convert(redefine(0)); err == nil || out.Data != nil {
			t.Fatal("不应使用末尾的全零量化表")
		}
		changed := redefine(63)
		if out, err := convert(changed); err != nil || out.Warning == "" || !bytes.Equal(out.Data, changed) {
			t.Fatal("量化表重定义应保留原图", err)
		}
		if out, err := convert(redefine(8)); err != nil || out.Extension != ".webp" {
			t.Fatal("重复相同量化表应可解码", err, out.Warning)
		}
	}
}

func TestOrdinaryJPEGKeepsHeaderTolerance(t *testing.T) {
	var enc bytes.Buffer
	if err := jpeg.Encode(&enc, image.NewGray(image.Rect(0, 0, 10, 10)), nil); err != nil {
		t.Fatal(err)
	}
	src := enc.Bytes()
	sof := bytes.Index(src, []byte{255, 192})
	for _, extra := range [][]byte{{0}, {255, 0}, {255, 208}} {
		data := append(bytes.Clone(src[:sof]), extra...)
		data = append(data, src[sof:]...)
		if Preview(data, ReaderSide, 92, true) == nil {
			t.Fatalf("预览应沿用常规解码器的容错 %x", extra)
		}
		for _, convert := range []func([]byte) (Conversion, error){Convert, ConvertForceColor} {
			out, err := convert(data)
			if err != nil || out.Warning != errMetadata.Error() || !bytes.Equal(out.Data, data) || out.ForcedColor {
				t.Fatal("无法核对元数据时应按原规则保留", err, out.Warning)
			}
		}
	}
}
