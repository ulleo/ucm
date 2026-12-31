package pagecodec

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"
)

// ViewerPage describes display-space pixels. ZIP header reads do not decode
// full pages or animations. An unknown dimension keeps its place in the book.
type ViewerPage struct {
	Width       int  `json:"width"`
	Height      int  `json:"height"`
	Parts       int  `json:"parts"`
	APNG        bool `json:"apng,omitempty"` // old cached PNGs may only contain one static slice
	orientation int
	ext         string
	animated    bool
}

func ViewerDimensions(src io.Reader) (page ViewerPage) {
	page.Parts = 1
	defer func() {
		if recover() != nil {
			page = ViewerPage{Parts: 1}
		}
	}()
	r := bufio.NewReader(io.LimitReader(src, 256<<10))
	head, _ := r.Peek(32)
	page.ext = Extension(head)
	header := readHeader[page.ext]
	var prefix bytes.Buffer
	var input io.Reader = r
	switch page.ext {
	case ".webp":
		header = webp.DecodeConfig
		page.animated = len(head) >= 30 && string(head[12:16]) == "VP8X" && head[20]&2 != 0
	case ".gif":
		page.animated = true
	case ".jpg", ".tiff", ".png":
		input = io.TeeReader(r, &prefix)
	case ".bmp":
	default:
		return page
	}
	cfg, err := header(input)
	if err != nil || !readerCanvas(cfg.Width, cfg.Height) {
		return page
	}
	var m metadata
	if page.ext == ".jpg" {
		_ = m.jpeg(prefix.Bytes())
	}
	if page.ext == ".tiff" {
		_ = m.tiff(prefix.Bytes(), true)
	}
	if page.ext == ".png" {
		// DecodeConfig consumes different chunks for indexed and true-color
		// images. Replay its prefix inside the same bounded header read.
		page.APNG = m.viewerPNG(io.MultiReader(bytes.NewReader(prefix.Bytes()), r))
		page.animated = page.APNG
	}
	page.orientation = m.orientation
	page.Width, page.Height = cfg.Width, cfg.Height
	if m.orientation >= 5 {
		page.Width, page.Height = page.Height, page.Width
	}
	if !page.animated {
		rows := max(1, min(4096, (4<<20)/page.Width))
		page.Parts = (page.Height + rows - 1) / rows
	}
	return page
}

func (m *metadata) viewerPNG(r io.Reader) (animated bool) {
	var h [8]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return
	}
	for {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return
		}
		n := int64(binary.BigEndian.Uint32(h[:]))
		switch string(h[4:]) {
		case "acTL":
			animated = true
		case "eXIf":
			body, err := io.ReadAll(io.LimitReader(r, n+4))
			if err == nil && int64(len(body)) == n+4 && binary.BigEndian.Uint32(body[n:]) == crc32.Update(crc32.ChecksumIEEE(h[4:]), crc32.IEEETable, body[:n]) {
				_ = m.tiff(body[:n], false)
			}
			continue
		case "IEND":
			return
		}
		if _, err := io.CopyN(io.Discard, r, n+4); err != nil {
			return
		}
	}
}

// Validate frame boundaries before passing through the complete animation.
func (p ViewerPage) Part(data []byte, part int) (out *Display) {
	if p.Width <= 0 || part < 0 || part >= p.Parts || p != ViewerDimensions(bytes.NewReader(data)) {
		return nil
	}
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	if p.animated {
		switch p.ext {
		case ".gif":
			if _, err := gifFrames(data, nil); err == nil {
				return &Display{Data: data, Type: "image/gif"}
			}
		case ".webp":
			if _, ok := webpFrames(data, image.Rect(0, 0, p.Width, p.Height)); ok {
				return &Display{Data: data, Type: "image/webp"}
			}
		case ".png":
			// Android already plays animated WebP. Convert just this response
			// under the encoder's existing canvas, input and concurrency limits.
			if result, err := Convert(data); err == nil && result.Extension == ".webp" {
				return &Display{Data: result.Data, Type: "image/webp"}
			}
		}
		// Only a verified first frame may replace a failed animation. In
		// particular the default PNG image can be a separate APNG poster.
		return preview(data, ReaderSide, 92, false, p.orientation, readerCanvas)
	}
	// Map the display interval back to source coordinates before any
	// orientation conversion so rotation never needs a second full canvas.
	start, end := p.Height*part/p.Parts, p.Height*(part+1)/p.Parts
	if p.orientation == 3 || p.orientation == 4 || p.orientation == 7 || p.orientation == 8 {
		start, end = p.Height-end, p.Height-start
	}
	rect := image.Rect(0, start, p.Width, end)
	if p.orientation >= 5 {
		rect = image.Rect(start, 0, end, p.Width)
	}
	var src image.Image
	var err error
	r := bytes.NewReader(data)
	switch p.ext {
	case ".jpg":
		if p.orientation <= 1 && p.Parts == 1 {
			return &Display{Data: data, Type: "image/jpeg"}
		}
		src, err = jpeg.Decode(r)
	case ".png":
		if p.orientation <= 1 && p.Parts == 1 {
			// Some Android decoders return a blank bitmap for truncated IDAT.
			if _, err := CopyPNG(io.Discard, bytes.NewReader(data)); err != nil {
				return nil
			}
			return &Display{Data: data, Type: "image/png"}
		}
		src, err = viewerPNGSection(data, rect)
	case ".webp":
		if p.Parts == 1 {
			return &Display{Data: data, Type: "image/webp"}
		}
		src, err = decodeWebP(r)
	case ".bmp":
		src, err = bmp.Decode(r)
	case ".tiff":
		src, err = tiff.Decode(r)
	default:
		return nil
	}
	if err != nil {
		return nil
	}
	if !rect.In(src.Bounds()) {
		return nil
	}
	section, ok := src.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil
	}
	src = section.SubImage(rect)
	if p.orientation >= 2 {
		src = (&metadata{orientation: p.orientation}).image(src)
	}
	var buf bytes.Buffer
	if png.Encode(&buf, src) != nil {
		return nil
	}
	return &Display{Data: buf.Bytes(), Type: "image/png"}
}
