package pagecodec_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/pagecodec"
)

func webpRIFF(chunks ...[]byte) []byte {
	data := append([]byte("RIFF....WEBP"), bytes.Join(chunks, nil)...)
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	return data
}

func TestCheckWebPHeader(t *testing.T) {
	valid, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	canvas := []byte("VP8X\x0a\x00\x00\x00" + "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	withAlpha := bytes.Clone(canvas)
	withAlpha[8] = 0x10
	alpha := []byte("ALPH\x02\x00\x00\x00\x00\x80")
	optional := append([]byte("TEST\x41\x00\x00\x00"), make([]byte, 66)...)
	for _, data := range [][]byte{
		valid, append(bytes.Clone(valid), []byte("trailing")...),
		webpRIFF(canvas, optional, valid[12:]), webpRIFF(valid[12:], optional),
		webpRIFF(withAlpha, alpha, valid[12:]),
	} {
		if err := pagecodec.CheckWebPHeader(data[:min(64, len(data))], uint64(len(data))); err != nil {
			t.Error("应保留可读的扩展和附加数据", err)
		}
		if warning, err := pagecodec.CheckWebP(data); warning != "" || err != nil {
			t.Error("静态 WebP 应通过", warning, err)
		}
	}
	wrongSize := bytes.Clone(canvas)
	wrongSize[12] = 1 // 2x1 canvas around a 1x1 bitstream
	badMarker := bytes.Clone(valid)
	badMarker[23] ^= 1
	for _, data := range [][]byte{
		webpRIFF(), webpRIFF(wrongSize, valid[12:]), valid[:len(valid)-1], webpRIFF(canvas), webpRIFF(optional),
		webpRIFF([]byte("VP8 \xff\xff\xff\xff.......")), badMarker,
		webpRIFF([]byte("VP8L\x05\x00\x00\x00\x2f\x00\x00\x00\x00\x00")),
		webpRIFF([]byte("ANMF\x1e\x00\x00\x00"), make([]byte, 30)),
	} {
		if err := pagecodec.CheckWebPHeader(data[:min(64, len(data))], uint64(len(data))); err == nil {
			t.Errorf("未拦截损坏的 WebP 头 %x", data)
		}
	}

	// The prefix looks fine. Only a complete check sees the bad chunk after
	// the pixels or attempts to decode the short but correctly sized stream.
	short := bytes.Clone(valid[12:32])
	binary.LittleEndian.PutUint32(short[4:], uint32(len(short)-8))
	for _, data := range [][]byte{
		webpRIFF(short), webpRIFF(valid[12:], []byte("TEST")),
		webpRIFF(valid[12:], valid[12:]), webpRIFF(withAlpha, valid[12:]),
	} {
		if err := pagecodec.CheckWebPHeader(data, uint64(len(data))); err != nil {
			t.Fatal("轻检不应解码像素或遍历后续块", err)
		}
		if _, err := pagecodec.CheckWebP(data); err == nil {
			t.Fatal("深检应检查完整块和像素")
		}
	}
}

func TestCheckWebPFrames(t *testing.T) {
	data := convertedWebP(t, apng(true))
	if warning, err := pagecodec.CheckWebP(data); err != nil || warning != "" {
		t.Fatal("正常动图应通过", warning, err)
	}
	last := bytes.LastIndex(data, []byte("ANMF"))
	// Leave the fourth frame's VP8L dimensions intact and make all three
	// container lengths agree with its incomplete payload.
	short := bytes.Clone(data[:last+32+6])
	binary.LittleEndian.PutUint32(short[4:], uint32(len(short)-8))
	binary.LittleEndian.PutUint32(short[last+4:], 16+8+6)
	binary.LittleEndian.PutUint32(short[last+28:], 6)
	if page := pagecodec.Preview(short, 3840, 92, true); page == nil || page.FirstFrame {
		t.Fatal("此例的帧头应通过播放检查")
	}
	if _, err := pagecodec.CheckWebP(short); err == nil || !strings.Contains(err.Error(), "第 4 帧") {
		t.Fatal("应解码并定位末帧损坏", err)
	}
	first := bytes.Index(data, []byte("ANMF"))
	n := int(binary.LittleEndian.Uint32(data[first+4:]))
	still := webpRIFF(data[first+24 : first+8+n])
	if warning, err := pagecodec.CheckWebP(still); err != nil || warning != "" {
		t.Fatal("无损静图应通过", warning, err)
	}
	// An unknown subchunk at the end of a frame is legal, although this
	// reader cannot play such a frame.
	extended := webpRIFF(data[12:], []byte("TEST\x00\x00\x00\x00"))
	binary.LittleEndian.PutUint32(extended[last+4:], uint32(len(extended)-last-8))
	if warning, err := pagecodec.CheckWebP(extended); err != nil || warning == "" {
		t.Fatal("合法帧扩展应保留并提示播放限制", warning, err)
	}
	large := bytes.Clone(data)
	binary.LittleEndian.PutUint16(large[24:], 3840)
	many := webpRIFF(data[12:first], bytes.Repeat(data[first:], 257))
	// 68 small updates on a 1024×1024 canvas exceed the WebP playback
	// budget independently of the frame count and GIF allowance.
	pixels := webpRIFF(data[12:first], bytes.Repeat(data[first:], 17))
	binary.LittleEndian.PutUint16(pixels[24:], 1023)
	binary.LittleEndian.PutUint16(pixels[27:], 1023)
	for _, limited := range [][]byte{large, many, pixels} {
		firstFrame(t, limited, true)
		if warning, err := pagecodec.CheckWebP(limited); err != nil || !strings.Contains(warning, "首帧") {
			t.Fatal("超出播放限制应提示首帧", warning, err)
		}
	}
	// Check rectangles even when the reader would stop after the budget.
	many[bytes.LastIndex(many, []byte("ANMF"))+8] = 5
	if _, err := pagecodec.CheckWebP(many); err == nil {
		t.Fatal("超过播放限制后仍应核对帧范围")
	}
	binary.LittleEndian.PutUint16(large[27:], 6400)
	if warning, err := pagecodec.CheckWebP(large); err != nil || !strings.Contains(warning, "像素") {
		t.Fatal("超出像素限制不可判为损坏", warning, err)
	}
	if warning, err := pagecodec.CheckWebP(append(bytes.Clone(data), 1)); err != nil || warning == "" {
		t.Fatal("动图有附加尾数据时应提示阅读限制", warning, err)
	}
}
