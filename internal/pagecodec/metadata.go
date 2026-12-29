package pagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
)

const maxICC = 4 << 20

var (
	errMetadata = errors.New("无法安全读取图像方向或色彩配置")
	errFrames   = errors.New("无法完整保留多帧内容")
	errColor    = errors.New("无法可靠保留色彩或位深")
)

type metadata struct {
	orientation     int
	zeroOrientation bool
	icc             []byte
}

func (m *metadata) jpeg(data []byte) error {
	var parts [][]byte
	for b := data[2:]; len(b) > 1; {
		if b[0] != 255 {
			return errMetadata
		}
		if b[1] == 255 {
			b = b[1:]
			continue
		}
		if b[1] == 0xda || b[1] == 0xd9 {
			break
		}
		if len(b) < 4 {
			return errMetadata
		}
		n := int(binary.BigEndian.Uint16(b[2:])) + 2
		if n < 4 || n > len(b) {
			return errMetadata
		}
		p := b[4:n]
		switch {
		case b[1] == 0xe1 && bytes.HasPrefix(p, []byte("Exif\x00\x00")):
			if err := m.tiff(p[6:], false); err != nil {
				return err
			}
		case b[1] == 0xe2 && bytes.HasPrefix(p, []byte("MPF\x00")):
			return errFrames
		case b[1] == 0xe2 && bytes.HasPrefix(p, []byte("ICC_PROFILE\x00")):
			if len(p) < 15 {
				return errMetadata
			}
			idx, total := int(p[12])-1, int(p[13])
			if parts == nil {
				parts = make([][]byte, total)
			}
			if len(parts) != total || idx < 0 || idx >= total || parts[idx] != nil {
				return errMetadata
			}
			parts[idx] = p[14:]
		}
		b = b[n:]
	}
	if len(parts) > 0 && m.icc != nil {
		return errMetadata
	}
	for _, p := range parts {
		if p == nil || len(m.icc)+len(p) > maxICC {
			return errMetadata
		}
		m.icc = append(m.icc, p...)
	}
	return nil
}

// EXIF is a TIFF directory. Its next directory is commonly a thumbnail,
// whereas a second top-level directory in a TIFF file can be another page.
func (m *metadata) tiff(b []byte, standalone bool) error {
	if len(b) < 8 || Extension(b) != ".tiff" {
		return errMetadata
	}
	var order binary.ByteOrder = binary.LittleEndian
	if b[0] == 'M' {
		order = binary.BigEndian
	}
	start := int(order.Uint32(b[4:]))
	if start > len(b)-2 {
		return errMetadata
	}
	end := start + 2 + 12*int(order.Uint16(b[start:]))
	if end > len(b)-4 {
		return errMetadata
	}
	if standalone && order.Uint32(b[end:]) != 0 {
		return errFrames
	}
	for i := start + 2; i < end; i += 12 {
		field := b[i : i+12]
		tag, typ, n := order.Uint16(field), order.Uint16(field[2:]), int(order.Uint32(field[4:]))
		switch tag {
		case 274:
			if n != 1 || m.zeroOrientation {
				return errMetadata
			}
			// Some EXIF writers use a single SHORT or LONG zero for unset.
			// Check the full LONG and never let zero override another tag.
			value := order.Uint16(field[8:])
			if !standalone && m.orientation == 0 && (typ == 3 && value == 0 || typ == 4 && order.Uint32(field[8:]) == 0) {
				m.zeroOrientation = true
				continue
			}
			if typ != 3 || value < 1 || value > 8 {
				return errMetadata
			}
			m.orientation = int(value)
		case 34675:
			offset := int(order.Uint32(field[8:]))
			if m.icc != nil || n == 0 || n > maxICC || offset > len(b)-n {
				return errMetadata
			}
			m.icc = b[offset : offset+n]
		case 330:
			if standalone {
				return errFrames
			}
		}
	}
	return nil
}

func (m *metadata) image(src image.Image) *image.NRGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if m.orientation < 2 {
		if v, ok := src.(*image.NRGBA); ok {
			return v
		}
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		switch src.(type) {
		case *image.Gray, *image.YCbCr:
			// Opaque pixels have identical RGBA and NRGBA bytes. Use draw's
			// specialized JPEG paths directly on the encoder input buffer.
			rgba := &image.RGBA{Pix: dst.Pix, Stride: dst.Stride, Rect: dst.Rect}
			draw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, draw.Src)
			return dst
		}
		if p, ok := src.(*image.Paletted); ok {
			for y := range h {
				for x := range w {
					dst.Set(x, y, p.At(x+p.Rect.Min.X, y+p.Rect.Min.Y))
				}
			}
			return dst
		}
		draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
		return dst
	}
	rect := image.Rect(0, 0, w, h)
	if m.orientation >= 5 {
		rect = image.Rect(0, 0, h, w)
	}
	dst := image.NewNRGBA(rect)
	origin := src.Bounds().Min
	pixels, _ := src.(*image.NRGBA)
	for y := range h {
		for x := range w {
			dx, dy := x, y
			switch m.orientation {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			if pixels != nil {
				dst.SetNRGBA(dx, dy, pixels.NRGBAAt(origin.X+x, origin.Y+y))
			} else {
				dst.SetNRGBA(dx, dy, color.NRGBAModel.Convert(src.At(origin.X+x, origin.Y+y)).(color.NRGBA))
			}
		}
	}
	return dst
}

func (m *metadata) bmp(data []byte) error {
	if binary.LittleEndian.Uint32(data[14:]) < 108 {
		// The 40-byte DIB has no alpha mask. Varying or partial fourth
		// bytes may carry transparency, which bmp.Decode would discard.
		if binary.LittleEndian.Uint16(data[28:]) == 32 && len(data) >= 58 {
			for i := 57; i < len(data); i += 4 {
				if data[i] != data[57] || data[i] != 0 && data[i] != 255 {
					return errColor
				}
			}
		}
		return nil
	}
	// BITMAPV4HEADER and later specify the color space, little-endian.
	switch string(data[70:74]) {
	case "BGRs", " niW":
		return nil
	case "DEBM":
		if len(data) < 138 {
			return errMetadata
		}
		offset, n := 14+int(binary.LittleEndian.Uint32(data[126:])), int(binary.LittleEndian.Uint32(data[130:]))
		if n <= 0 || offset > len(data)-n {
			return errMetadata
		}
		m.icc = data[offset : offset+n]
		return nil
	default:
		return errColor
	}
}
