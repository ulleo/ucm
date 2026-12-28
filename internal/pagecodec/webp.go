package pagecodec

import (
	"bytes"
	"encoding/binary"
	"image"

	"github.com/gen2brain/webp"
)

func (m *metadata) encode(src image.Image, lossless bool) ([]byte, error) {
	img := m.image(src)
	var out bytes.Buffer
	if err := webp.Encode(&out, img, webp.Options{Lossless: lossless, Quality: 90, Exact: true, Method: 0}); err != nil {
		return nil, err
	}
	data := out.Bytes()
	if len(data) < 20 || Extension(data) != ".webp" {
		return nil, webp.ErrEncode
	}
	if len(m.icc) == 0 {
		return data, nil
	}
	var flags byte
	if !img.Opaque() {
		flags = 0x10
	}
	header, err := extendedWebP(img.Rect, flags, m.icc)
	if err != nil {
		return nil, err
	}
	payload := data[12:]
	if string(payload[:4]) == "VP8X" {
		payload = payload[18:]
	}
	return finishWebP(append(header, payload...)), nil
}

func extendedWebP(rect image.Rectangle, flags byte, icc []byte) ([]byte, error) {
	b := []byte("RIFF....WEBPVP8X\x0a\x00\x00\x00")
	if len(icc) > 0 {
		if len(icc) < 128 || len(icc) > maxICC || int(binary.BigEndian.Uint32(icc)) != len(icc) || string(icc[16:20]) != "RGB " || string(icc[36:40]) != "acsp" {
			return nil, errColor
		}
		flags |= 0x20
	}
	b = append(b, flags, 0, 0, 0)
	b = append24(b, rect.Dx()-1)
	b = append24(b, rect.Dy()-1)
	if len(icc) > 0 {
		b = binary.LittleEndian.AppendUint32(append(b, "ICCP"...), uint32(len(icc)))
		b = append(b, icc...)
		if len(icc)%2 != 0 {
			b = append(b, 0)
		}
	}
	return b, nil
}

func append24(b []byte, n int) []byte {
	return append(b, byte(n), byte(n>>8), byte(n>>16))
}

func finishWebP(b []byte) []byte {
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	return b
}
