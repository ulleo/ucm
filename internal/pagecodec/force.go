package pagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"

	"golang.org/x/image/tiff"
)

// ConvertForceColor retries a color fallback on supported still images.
// Only a successful retry sets ForcedColor. All other pages follow Convert.
func ConvertForceColor(data []byte) (Conversion, error) {
	return convertPage(data, true)
}

func retryColor(data []byte, ext string) ([]byte, error) {
	switch ext {
	case ".jpg", ".png", ".tiff":
	default:
		// Ambiguous BMP alpha, HDR auxiliary images and other containers
		// cannot safely be reduced to a single RGB image.
		return nil, errColor
	}

	// The first attempt released its reservation. Four-channel JPEG and
	// 16-bit samples need more memory than a regular JPEG.
	release := encoders.reserve(encoders.limit)
	defer release()
	cfg, err := readHeader[ext](bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if err := checkSize(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	var m metadata
	var img image.Image
	switch ext {
	case ".jpg":
		img, err = decodeJPEG(data, &m, true)
	case ".png":
		// Use the preview parser to continue past unsupported color chunks.
		// It still validates frame structure and CRCs through the first IEND.
		file, e := readPNG(data, cfg.Width, cfg.Height, nil)
		if e != nil {
			return nil, e
		}
		if file.count != 0 {
			return nil, errFrames
		}
		if err := m.png(file); err != nil {
			if !errors.Is(err, errColor) {
				return nil, err
			}
			m.icc = nil
		}
		r := bytes.NewReader(data)
		img, err = png.Decode(r)
		if err == nil && r.Len() != 0 {
			return nil, errors.New("PNG 末尾含附加数据")
		}
	case ".tiff":
		img, err = m.forceTIFF(data)
	}
	if err != nil {
		return nil, err
	}
	if img.Bounds().Size() != image.Pt(cfg.Width, cfg.Height) {
		return nil, errMetadata
	}
	switch src := img.(type) {
	case *image.Gray16:
		img = &image.Gray{Pix: highBytes(src.Pix), Stride: src.Stride / 2, Rect: src.Rect}
	case *image.NRGBA64:
		// Keep straight alpha, including RGB values at zero opacity.
		img = &image.NRGBA{Pix: highBytes(src.Pix), Stride: src.Stride / 2, Rect: src.Rect}
	case *image.CMYK:
		// image/jpeg accounts for Adobe CMYK and YCCK. After conversion
		// to RGB the original four-channel profile no longer applies.
		m.icc = nil
	}
	if !validRGBICC(m.icc) {
		// Apply a supported grayscale curve where possible. Discard only
		// the unsupported profile, keeping orientation for the final encode.
		_ = m.applyGrayICC(img)
		m.icc = nil
	}
	return m.encode(img, ext != ".jpg")
}

// Gray16 and NRGBA64 store big-endian samples in decoder-owned buffers.
func highBytes(pix []byte) []byte {
	out := pix[:len(pix)/2]
	for i := range out {
		out[i] = pix[2*i]
	}
	return out
}

// TIFF has no end marker. Include all referenced IFD data as well as the
// strips or tiles read by the decoder when checking for trailing bytes.
type tiffReader struct {
	*bytes.Reader
	end int64
}

func (r *tiffReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.Reader.ReadAt(p, off)
	r.end = max(r.end, off+int64(n))
	return n, err
}

func (m *metadata) forceTIFF(data []byte) (image.Image, error) {
	if err := m.tiff(data, true); err != nil {
		return nil, err
	}
	// m.tiff validated the single directory and its bounds.
	var order binary.ByteOrder = binary.LittleEndian
	if data[0] == 'M' {
		order = binary.BigEndian
	}
	start := int(order.Uint32(data[4:]))
	end := start + 2 + 12*int(order.Uint16(data[start:]))
	r := &tiffReader{bytes.NewReader(data), int64(end + 4)}
	widths := [...]int64{0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8}
	for i := start + 2; i < end; i += 12 {
		typ := int(order.Uint16(data[i+2:]))
		if typ == 0 || typ >= len(widths) {
			return nil, errMetadata
		}
		if n := widths[typ] * int64(order.Uint32(data[i+4:])); n > 4 {
			r.end = max(r.end, int64(order.Uint32(data[i+8:]))+n)
		}
	}
	if r.end > r.Size() {
		return nil, io.ErrUnexpectedEOF
	}
	img, err := tiff.Decode(r)
	if err == nil && r.end < r.Size() {
		return nil, errors.New("TIFF 末尾含附加数据")
	}
	return img, err
}
