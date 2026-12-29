package pagecodec_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"testing"

	"github.com/gen2brain/webp"
	"github.com/ulleo/ucm/internal/pagecodec"
)

func firstFrame(t *testing.T, data []byte, play bool) image.Image {
	t.Helper()
	page := pagecodec.Preview(data, 3840, 92, play)
	if page == nil || !page.FirstFrame || page.Type != "image/jpeg" {
		t.Fatal("应返回有静态提示的 JPEG 首帧")
	}
	img, err := jpeg.Decode(bytes.NewReader(page.Data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestPreviewAPNG(t *testing.T) {
	for _, poster := range []bool{false, true} {
		data := apng(poster)
		page := pagecodec.Preview(data, 3840, 92, true)
		if page == nil || page.FirstFrame || page.Type != "image/png" || !bytes.Equal(page.Data, data) {
			t.Fatal("应保留原始 APNG 的帧和时序")
		}
		img := firstFrame(t, data, false)
		if r, g, _, _ := img.At(0, 0).RGBA(); r < 50000 || g > 10000 {
			t.Fatal("独立封面图不能替代动画的红色首帧")
		}
		if y := color.GrayModel.Convert(img.At(2, 0)).(color.Gray).Y; y < 220 {
			t.Fatal("透明区域应显示为白色")
		}
	}
}

func TestPreviewAnimatedWebP(t *testing.T) {
	data := convertedWebP(t, apng(true))
	page := pagecodec.Preview(data, 3840, 92, true)
	if page == nil || page.FirstFrame || page.Type != "image/webp" || !bytes.Equal(page.Data, data) {
		t.Fatal("转码的动态 WebP 应播放")
	}
	img := firstFrame(t, data, false)
	if r, g, _, _ := img.At(0, 0).RGBA(); r < 50000 || g > 10000 {
		t.Fatal("WebP 静态封面丢失红色首帧")
	}
	// Offset the first update, then exceed the frame budget with tiny updates.
	p := bytes.Index(data, []byte("ANMF"))
	data[24] = 4
	data[p+8] = 1
	offset := firstFrame(t, data, false)
	if offset.Bounds().Dx() != 5 || color.GrayModel.Convert(offset.At(0, 0)).(color.Gray).Y < 220 || color.GrayModel.Convert(offset.At(2, 0)).(color.Gray).Y > 120 {
		t.Fatal("WebP 局部首帧未按偏移合成")
	}
	many := append(bytes.Clone(data[:p]), bytes.Repeat(data[p:], 257)...)
	binary.LittleEndian.PutUint32(many[4:], uint32(len(many)-8))
	firstFrame(t, many, true)
	// A second, inconsistent canvas must not get through the playback checks.
	secondCanvas := append(bytes.Clone(data), data[12:30]...)
	binary.LittleEndian.PutUint32(secondCanvas[4:], uint32(len(secondCanvas)-8))
	secondCanvas[len(secondCanvas)-6] = 255
	firstFrame(t, secondCanvas, true)
	// A nested VP8L must not override a safe ANMF's dimensions.
	data[p+33] = 255
	if page := pagecodec.Preview(data, 3840, 92, true); page != nil {
		t.Fatal("不得下发伪造画布内的越界帧")
	}
}

func TestPreviewStaticWebPCanvas(t *testing.T) {
	for _, lossless := range []bool{false, true} {
		var encoded bytes.Buffer
		if err := webp.Encode(&encoded, image.NewGray(image.Rect(0, 0, 2, 1)), webp.Options{Lossless: lossless}); err != nil {
			t.Fatal(err)
		}
		// Wrap the 2×1 VP8 or VP8L bitstream in a static VP8X container.
		header := make([]byte, 30)
		copy(header, "RIFF....WEBPVP8X\x0a")
		data := append(header, encoded.Bytes()[12:]...)
		binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
		for _, side := range []int{480, 3840} {
			data[24] = 1 // canvas width minus one
			if p := pagecodec.Preview(data, side, 92, side == 3840); p == nil || p.Type != "image/jpeg" {
				t.Fatalf("静态 %.4s 无法预览，长边限制 %d", data[30:], side)
			}
			data[24] = 0
			if pagecodec.Preview(data, side, 92, side == 3840) != nil {
				t.Errorf("画布小于 %.4s 实际尺寸时应拒绝预览，长边限制 %d", data[30:], side)
			}
		}
	}
}

func TestPreviewLossyWebPRange(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 32 {
			src.SetGray(32+x, y, color.Gray{Y: 255})
		}
	}
	var in bytes.Buffer
	if err := jpeg.Encode(&in, src, nil); err != nil {
		t.Fatal(err)
	}
	data := convertedWebP(t, in.Bytes())
	for _, size := range []int{3840, 32} {
		p := pagecodec.Preview(data, size, 92, true)
		if p == nil || p.FirstFrame || p.Type != "image/jpeg" {
			t.Fatal("静态 WebP 应返回单页 JPEG")
		}
		got, err := jpeg.Decode(bytes.NewReader(p.Data))
		if err != nil {
			t.Fatal(err)
		}
		black := color.GrayModel.Convert(got.At(4, 4)).(color.Gray).Y
		white := color.GrayModel.Convert(got.At(got.Bounds().Dx()-5, 4)).(color.Gray).Y
		if black > 4 || white < 251 {
			t.Errorf("VP8 黑白应正常显示，实际 %d 和 %d", black, white)
		}
	}
}

func TestPreviewGIFBounds(t *testing.T) {
	palette := color.Palette{color.Black, color.White}
	patch := image.NewPaletted(image.Rect(0, 0, 4, 4), palette)
	var out bytes.Buffer
	if err := gif.EncodeAll(&out, &gif.GIF{
		Image: []*image.Paletted{patch, patch}, Delay: []int{50, 50}, LoopCount: 0,
		Config: image.Config{Width: 16, Height: 16, ColorModel: palette},
	}); err != nil {
		t.Fatal(err)
	}
	original := out.Bytes()
	// The WebView can keep a GIF colour profile even when the converter cannot.
	icc := []byte("\x21\xff\x0bICCRGBG1012\x01\x01\x00")
	tagged := append(append(bytes.Clone(original[:19]), icc...), original[19:]...)
	if p := pagecodec.Preview(tagged, 3840, 92, true); p == nil || p.Type != "image/gif" || !bytes.Equal(p.Data, tagged) {
		t.Error("有色彩扩展的 GIF 应保留原始动图")
	}
	bad := bytes.Clone(original)
	frame := bytes.LastIndex(bad, []byte{0x2c, 0, 0, 0, 0, 4, 0, 4, 0})
	if frame < 0 {
		t.Fatal("无 GIF 局部帧")
	}
	binary.LittleEndian.PutUint16(bad[frame+5:], 65535)
	firstFrame(t, bad, true)
	huge := bytes.Clone(original)
	binary.LittleEndian.PutUint16(huge[6:], 65535)
	binary.LittleEndian.PutUint16(huge[8:], 65535)
	if p := pagecodec.Preview(huge, 3840, 92, true); p != nil {
		t.Error("必须先拒绝超出 2400 万像素的画布")
	}
}

func TestGIFPlaybackBudget(t *testing.T) {
	// Repeat one encoded image block so large logical animations stay cheap.
	animation := func(canvas, update image.Point, count int) []byte {
		t.Helper()
		palette := color.Palette{color.Black, color.White}
		frame := image.NewPaletted(image.Rectangle{Max: update}, palette)
		var out bytes.Buffer
		if err := gif.EncodeAll(&out, &gif.GIF{
			Config: image.Config{Width: canvas.X, Height: canvas.Y, ColorModel: palette},
			Image:  []*image.Paletted{frame}, Delay: []int{5}, LoopCount: -1,
		}); err != nil {
			t.Fatal(err)
		}
		data := out.Bytes()
		const header = 13 + 2*3 // logical screen and two palette entries
		blocks := bytes.Repeat(data[header:len(data)-1], count)
		return append(append(bytes.Clone(data[:header]), blocks...), 0x3b)
	}
	for _, data := range [][]byte{
		animation(image.Pt(900, 1500), image.Pt(900, 1500), 60),
		animation(image.Pt(720, 650), image.Pt(224, 192), 933),
		animation(image.Pt(448, 1024), image.Pt(96, 1024), 1024),
		animation(image.Pt(1024, 1024), image.Pt(1, 1), 97),
	} {
		p := pagecodec.Preview(data, pagecodec.ReaderSide, 92, true)
		if p == nil || p.Type != "image/gif" || p.FirstFrame || !bytes.Equal(p.Data, data) {
			t.Fatal("播放范围内的 GIF 应原样返回")
		}
		firstFrame(t, data, false)
		out, err := pagecodec.Convert(data)
		if err != nil || out.Extension != ".gif" || out.Warning != "动画超出安全转码范围" || !bytes.Equal(out.Data, data) {
			t.Fatalf("超出转码范围时应保留 GIF 和警告，得到 %q %v", out.Warning, err)
		}
	}
	for _, data := range [][]byte{
		animation(image.Pt(448, 1024), image.Pt(97, 1024), 1024), // update pixels
		animation(image.Pt(449, 1024), image.Pt(1, 1), 1024),     // full canvases
		animation(image.Pt(1025, 1024), image.Pt(1, 1), 97),      // large canvas
		animation(image.Pt(4, 4), image.Pt(1, 1), 1025),          // frame count
		animation(image.Pt(3841, 4), image.Pt(1, 1), 2),          // reader side
	} {
		firstFrame(t, data, true)
	}
}
