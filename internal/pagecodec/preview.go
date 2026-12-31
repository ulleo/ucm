package pagecodec

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"
)

// Covers and background inspections run independently of reading.
const (
	PreviewBytes  = 24 << 20
	previewPixels = 24_000_000
	ReaderSide    = 65500 // JPEG_MAX_DIMENSION in libjpeg-turbo
)

// Allow concurrent local and remote reads. Reserve room for the encoded
// input, copies during transport, and several working buffers per canvas.
// Playback passes the original animation through without decoding all frames.
func readerCanvas(w, h int) bool {
	return w > 0 && h > 0 && int64(w) <= systemMemory/8/16/int64(h)
}

type Display struct {
	Data       []byte
	Type       string
	FirstFrame bool
}

// Cover retains the fixed thumbnail budget even if the reader budget changes.
func Cover(data []byte, maxSide, quality int) *Display {
	return preview(data, maxSide, quality, false, 0, func(w, h int) bool {
		return w > 0 && h > 0 && w <= previewPixels/h
	})
}

func Preview(data []byte, maxSide, quality int, play bool) *Display {
	// Re-encoding as JPEG strips EXIF. Match the orientation used to decide
	// the reading mode without depending on the webview to restore it.
	page := ViewerDimensions(bytes.NewReader(data))
	return preview(data, maxSide, quality, play, page.orientation, readerCanvas)
}

// Never use image.Decode here: registered codecs may allocate all frames at once.
func preview(data []byte, maxSide, quality int, play bool, orientation int, fits func(int, int) bool) (result *Display) {
	defer func() {
		if recover() != nil {
			result = nil
		}
	}()
	ext := Extension(data)
	header := readHeader[ext]
	switch ext {
	case ".webp":
		header = webp.DecodeConfig
	case ".gif", ".jpg", ".png", ".bmp", ".tiff":
	default:
		return nil
	}
	cfg, err := header(bytes.NewReader(data))
	w, h := cfg.Width, cfg.Height
	if err != nil || !fits(w, h) {
		return nil
	}
	r := bytes.NewReader(data)
	canvas := image.Rect(0, 0, w, h)
	var src image.Image
	var firstFrame bool
	var stillPNG *pngFile
	switch ext {
	case ".jpg":
		src, err = decodeJPEG(data, nil, false)
	case ".bmp":
		src, err = bmp.Decode(r)
	case ".tiff":
		src, err = tiff.Decode(r)
	case ".png":
		p, e := readPNG(data, w, h, nil)
		if e != nil {
			return nil
		}
		if p.count == 0 {
			stillPNG = p
			src, err = png.Decode(r)
			break
		}
		if play {
			return &Display{Data: data, Type: "image/png"}
		}
		firstFrame = true
		first := p.frames[0]
		src, err = first.decode(data, p.palette)
		if err == nil {
			src = onCanvas(src, canvas, first.area)
		}
	case ".webp":
		if len(data) >= 30 && string(data[12:16]) == "VP8X" && data[20]&2 != 0 {
			first, ok := webpFrames(data, canvas)
			if ok && play {
				return &Display{Data: data, Type: "image/webp"}
			}
			firstFrame = true
			src, err = first.decode()
			if err == nil {
				src = onCanvas(src, canvas, first.area)
			}
		} else {
			src, err = decodeWebP(r)
		}
	case ".gif":
		count, parseErr := gifFrames(data, nil)
		firstFrame = count > 1 || parseErr != nil
		if firstFrame && play && parseErr == nil {
			return &Display{Data: data, Type: "image/gif"}
		}
		src, err = gif.Decode(r)
		if err == nil {
			src = onCanvas(src, canvas, src.Bounds())
		}
	}
	if err != nil || src == nil {
		return nil
	}
	if _, gray := src.(*image.Gray); gray && !firstFrame {
		// Use the same tone curve as conversion. Unsupported metadata must
		// not prevent reading an otherwise decodable original.
		var m metadata
		switch ext {
		case ".jpg":
			err = m.jpeg(data)
		case ".tiff":
			err = m.tiff(data, true)
		case ".png":
			err = m.png(stillPNG)
		}
		if err == nil {
			_ = m.applyGrayICC(src)
		}
	}
	if orientation >= 2 {
		src = (&metadata{orientation: orientation}).image(src)
	}
	return displayJPEG(src, maxSide, quality, firstFrame)
}

func onCanvas(img image.Image, canvas, area image.Rectangle) image.Image {
	if img.Bounds() == canvas && area == canvas {
		return img
	}
	dst := image.NewRGBA(canvas)
	draw.Draw(dst, area, img, img.Bounds().Min, draw.Src)
	return dst
}

func displayJPEG(src image.Image, maxSide, quality int, firstFrame bool) *Display {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if side := max(w, h); side > maxSide {
		w, h = max(1, w*maxSide/side), max(1, h*maxSide/side)
	}
	if _, isYCbCr := src.(*image.YCbCr); !isYCbCr || w != src.Bounds().Dx() || h != src.Bounds().Dy() {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
		src = dst
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: quality}); err != nil {
		return nil
	}
	return &Display{Data: buf.Bytes(), Type: "image/jpeg", FirstFrame: firstFrame}
}
