package pagecodec_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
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

func TestReaderUsesStripDetectionOrientation(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 100, 40))
	for y := range 40 {
		for x := range 50 {
			src.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, src, nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	data := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(2+len(exif)))
	data = append(append(data, exif...), encoded.Bytes()[2:]...)
	size := pagecodec.ViewerDimensions(bytes.NewReader(data))
	page := pagecodec.Preview(data, pagecodec.ReaderSide, 92, true)
	if size.Width != 40 || size.Height != 100 || page == nil {
		t.Fatal("应按显示方向识别纵向长图", size)
	}
	img, err := jpeg.Decode(bytes.NewReader(page.Data))
	if err != nil || img.Bounds() != image.Rect(0, 0, size.Width, size.Height) ||
		color.GrayModel.Convert(img.At(20, 10)).(color.Gray).Y < 230 || color.GrayModel.Convert(img.At(20, 90)).(color.Gray).Y > 25 {
		t.Fatal("阅读页应按条漫识别所用的方向顺时针旋转", err)
	}
}

func TestLongStillFitsJPEGDecoders(t *testing.T) {
	var input bytes.Buffer
	if err := png.Encode(&input, image.NewGray(image.Rect(0, 0, 12, 70000))); err != nil {
		t.Fatal(err)
	}
	page := pagecodec.Preview(input.Bytes(), pagecodec.ReaderSide, 92, true)
	if page == nil || page.Type != "image/jpeg" {
		t.Fatal("长图未生成静态预览")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(page.Data))
	if err != nil || cfg.Width != 11 || cfg.Height != 65500 {
		t.Fatal("长图应等比缩放至 JPEG 解码器可显示的尺寸", cfg, err)
	}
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
	// Offset the first update, then repeat the same valid frames.
	p := bytes.Index(data, []byte("ANMF"))
	data[24] = 4
	data[p+8] = 1
	offset := firstFrame(t, data, false)
	if offset.Bounds().Dx() != 5 || color.GrayModel.Convert(offset.At(0, 0)).(color.Gray).Y < 220 || color.GrayModel.Convert(offset.At(2, 0)).(color.Gray).Y > 120 {
		t.Fatal("WebP 局部首帧未按偏移合成")
	}
	many := append(bytes.Clone(data[:p]), bytes.Repeat(data[p:], 257)...)
	binary.LittleEndian.PutUint32(many[4:], uint32(len(many)-8))
	checkAnimationPlayback(t, many, "image/webp")
	// A second, inconsistent canvas must not get through the playback checks.
	secondCanvas := append(bytes.Clone(data), data[12:30]...)
	binary.LittleEndian.PutUint32(secondCanvas[4:], uint32(len(secondCanvas)-8))
	secondCanvas[len(secondCanvas)-6] = 255
	firstFrame(t, secondCanvas, true)
	still := pagecodec.ViewerDimensions(bytes.NewReader(secondCanvas)).Part(secondCanvas, 0)
	if still == nil || !still.FirstFrame || still.Type != "image/jpeg" {
		t.Fatal("Viewer 应在 WebP 动画校验失败时尝试安全首帧")
	}
	// A nested VP8L must not override a safe ANMF's dimensions.
	data[p+33] = 255
	if page := pagecodec.Preview(data, 3840, 92, true); page != nil {
		t.Fatal("不得下发伪造画布内的越界帧")
	}
	if page := pagecodec.ViewerDimensions(bytes.NewReader(data)).Part(data, 0); page != nil {
		t.Fatal("Viewer 也不得下发越界的首帧")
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
	if pagecodec.ViewerDimensions(bytes.NewReader(huge)).Width == 0 {
		if p := pagecodec.Preview(huge, pagecodec.ReaderSide, 92, true); p != nil {
			t.Error("必须在解码前拒绝超出内存预算的画布")
		}
	} else {
		checkAnimationPlayback(t, huge, "image/gif")
	}
}

func checkAnimationPlayback(t *testing.T, data []byte, mime string) {
	t.Helper()
	page := pagecodec.ViewerDimensions(bytes.NewReader(data))
	for _, p := range []*pagecodec.Display{pagecodec.Preview(data, pagecodec.ReaderSide, 92, true), page.Part(data, 0)} {
		if p == nil || p.Type != mime || p.FirstFrame || !bytes.Equal(p.Data, data) {
			t.Fatalf("桌面阅读和 Viewer 都应返回完整的 %s", mime)
		}
	}
}

func TestGIFPlaybackKeepsEveryFrame(t *testing.T) {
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
		animation(image.Pt(1920, 1080), image.Pt(1920, 1080), 60),
		animation(image.Pt(448, 1024), image.Pt(97, 1024), 1024), // update pixels
		animation(image.Pt(449, 1024), image.Pt(1, 1), 1024),     // full canvases
		animation(image.Pt(1025, 1024), image.Pt(1, 1), 97),      // large canvas
		animation(image.Pt(4, 4), image.Pt(1, 1), 1025),          // frame count
		animation(image.Pt(3841, 4), image.Pt(1, 1), 2),          // reader side
	} {
		checkAnimationPlayback(t, data, "image/gif")
		firstFrame(t, data, false)
	}
}
