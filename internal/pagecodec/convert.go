// Package pagecodec converts a complete comic page to WebP without resizing.
package pagecodec

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"runtime"
	"sync"

	"github.com/gen2brain/avif"
	"github.com/gen2brain/h265/heic"
	"github.com/gen2brain/jxl"
	"github.com/pbnjay/memory"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

// MaxBytes caps the input buffer. Callers stream larger entries unchanged.
const MaxBytes = 64 << 20

// Two pack writers can run together. Admit large or animated pages alone.
// The embedded lossless encoder peaked at 89 bytes/pixel on high-noise
// samples. Allow headroom for the decoded image and keep most RAM free.
var encoders sync.RWMutex
var maxPixels = func() int {
	ram := memory.TotalMemory()
	if ram == 0 {
		return 8 << 20
	}
	return int(min(ram/(6*112), 32<<20))
}()

type Conversion struct {
	Data      []byte
	Extension string
	Warning   string
}

// Convert keeps the original bytes with a warning if a complete page cannot
// be encoded safely. An integrity error leaves no usable output.
func Convert(data []byte) (out Conversion, err error) {
	if len(data) == 0 {
		return Conversion{}, errors.New("图片文件为空")
	}
	ext, err := CheckedExtension(data, uint64(len(data)))
	if err != nil {
		return Conversion{}, err
	}
	out = Conversion{Data: data, Extension: ext}
	// Metadata, dimensions or timing can rule out PNG conversion before the
	// decoder has seen all the chunks. Only recheck the original on fallback.
	defer func() {
		if recover() != nil {
			out.Warning = "图片解码或编码异常"
		}
		if out.Extension == ".png" && out.Warning != "" {
			if _, check := CopyPNG(io.Discard, bytes.NewReader(data)); check != nil {
				out, err = Conversion{}, errInvalidPNG
			}
		}
	}()
	switch {
	case out.Extension == ".webp":
		return out, nil
	case len(data) > MaxBytes:
		out.Warning = "超过安全转码大小"
		return out, nil
	case out.Extension == "":
		out.Warning = "无法识别图片格式"
		return out, nil
	}
	encoded, err := convert(data, out.Extension)
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.As(err, new(jpeg.FormatError)) {
			return Conversion{}, errors.New("图片数据不完整或损坏")
		}
		if out.Extension == ".png" && corruptPNG(err) {
			return Conversion{}, errInvalidPNG
		}
		out.Warning = err.Error()
		return out, nil
	}
	return Conversion{Data: encoded, Extension: ".webp"}, nil
}

var readHeader = map[string]func(io.Reader) (image.Config, error){
	".avif": avif.DecodeConfig, ".heic": heic.DecodeConfig, ".heif": heic.DecodeConfig,
	".jxl": jxl.DecodeConfig, ".gif": gif.DecodeConfig, ".jpg": jpeg.DecodeConfig,
	".bmp": bmp.DecodeConfig, ".tiff": tiff.DecodeConfig, ".png": png.DecodeConfig,
}

func convert(data []byte, ext string) ([]byte, error) {
	cfg, err := readHeader[ext](bytes.NewReader(data))
	if err != nil {
		// After the GIF signature has matched, DecodeConfig only reads
		// the header and global palette. Its short reads do not wrap EOF.
		if ext == ".gif" {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	if err := checkSize(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	switch cfg.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model, color.CMYKModel:
		return nil, errColor
	}
	anim := ext == ".gif" || (ext == ".png" && bytes.Contains(data, []byte("acTL")))
	if runtime.GOMAXPROCS(0) < 4 || cfg.Width*cfg.Height > maxPixels/2 || len(data) > MaxBytes/2 || anim {
		encoders.Lock()
		defer encoders.Unlock()
	} else {
		encoders.RLock()
		defer encoders.RUnlock()
	}
	var meta metadata
	var img image.Image
	r := bytes.NewReader(data)
	switch ext {
	case ".png":
		return meta.convertPNG(data, cfg.Width, cfg.Height)
	case ".gif":
		return convertGIF(data, cfg.Width, cfg.Height)
	case ".jpg":
		if err := meta.jpeg(data); err != nil {
			return nil, err
		}
		img, err = jpeg.Decode(r)
	case ".tiff":
		if err := meta.tiff(data, true); err != nil {
			return nil, err
		}
		img, err = tiff.Decode(r)
	case ".bmp":
		if err := meta.bmp(data); err != nil {
			return nil, err
		}
		img, err = bmp.Decode(r)
	default:
		img, err = meta.modern(data, ext)
	}
	if err != nil {
		return nil, err
	}
	if err := checkSize(img.Bounds().Dx(), img.Bounds().Dy()); err != nil {
		return nil, err
	}
	switch img.(type) {
	case *image.NRGBA64, *image.RGBA64, *image.Gray16:
		return nil, errColor
	}
	return meta.encode(img, ext == ".tiff" || ext == ".bmp")
}

func checkSize(w, h int) error {
	if w <= 0 || h <= 0 || w > 16383 || h > 16383 {
		return errors.New("超出 WebP 尺寸限制")
	}
	if w*h > maxPixels {
		return errors.New("超出安全转码像素数")
	}
	return nil
}
