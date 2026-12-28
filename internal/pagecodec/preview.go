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

type Display struct {
	Data       []byte
	Type       string
	FirstFrame bool
}

// Preview bounds a single reader page or cover before decoding. Never use
// image.Decode here: registered codecs may allocate all frames at once.
func Preview(data []byte, maxSide, quality int, play bool) (result *Display) {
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
	if err != nil || w <= 0 || h <= 0 || w > 24_000_000/h {
		return nil
	}
	r := bytes.NewReader(data)
	play = play && max(w, h) <= maxSide
	canvas := image.Rect(0, 0, w, h)
	var src image.Image
	var firstFrame bool
	switch ext {
	case ".jpg":
		src, err = jpeg.Decode(r)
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
			src, err = png.Decode(r)
			break
		}
		if play && withinFrameBudget(w, h, p.count) {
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
		count, parseErr := gifFrames(data, false)
		firstFrame = count > 1 || parseErr != nil
		if firstFrame && play && parseErr == nil && withinFrameBudget(w, h, count) {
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
