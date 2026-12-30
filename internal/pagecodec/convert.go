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
	"math"
	"runtime"
	"runtime/debug"
	"sync"

	"github.com/gen2brain/avif"
	"github.com/gen2brain/h265/heic"
	"github.com/gen2brain/jxl"
	"github.com/pbnjay/memory"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

// Respect an explicit process memory limit on smaller installations.
var systemMemory = func() int64 {
	ram := memory.TotalMemory()
	if ram == 0 {
		ram = 4 << 30
	}
	return int64(min(ram, uint64(debug.SetMemoryLimit(-1))))
}()

// MaxBytes bounds a single buffered input and the assembled animation.
// Keep the queue for ordinary parallel work small even on a large host.
var MaxBytes = int(min(systemMemory/32, math.MaxUint32))

const QueueBytes = 64 << 20

const maxParallelPages = 6

// The embedded lossless encoder peaked at 89 bytes/pixel on high-noise
// samples. Allow an isolated large page a third of host memory including
// source and working surfaces, independent of the normal parallel budget.
var maxPixels = int(min(systemMemory/(3*112), 16383*16383))

// Parallelism bounds queued inputs and completed pages across all CBZ writers.
func Parallelism() int {
	cpus := runtime.GOMAXPROCS(0)
	if cpus < 4 {
		return 1
	}
	// Allow room for a typical two-megapixel page in each slot.
	return min(cpus, maxParallelPages, max(1, encoders.limit/(2<<20)))
}

type pixelBudget struct {
	cond        *sync.Cond
	limit, used int
}

var encoders = pixelBudget{cond: sync.NewCond(&sync.Mutex{}), limit: min(maxPixels/4, 12<<20)}

// A full-budget request runs alone. Hold this only while encoding or
// inspecting pixels, never while waiting for an earlier page to be written.
func (b *pixelBudget) reserve(pixels int) func() {
	pixels = min(pixels, b.limit)
	b.cond.L.Lock()
	for b.used+pixels > b.limit {
		b.cond.Wait()
	}
	b.used += pixels
	b.cond.L.Unlock()
	return func() {
		b.cond.L.Lock()
		b.used -= pixels
		b.cond.Broadcast()
		b.cond.L.Unlock()
	}
}

type Conversion struct {
	Data        []byte
	Extension   string
	Warning     string
	ForcedColor bool
}

// Convert keeps the original bytes with a warning if a complete page cannot
// be encoded safely. An integrity error leaves no usable output.
func Convert(data []byte) (Conversion, error) {
	return convertPage(data, false)
}

func convertPage(data []byte, forceColor bool) (out Conversion, err error) {
	if len(data) == 0 {
		return Conversion{}, errors.New("图片文件为空")
	}
	ext, err := CheckedExtension(data, uint64(len(data)))
	if err != nil {
		return Conversion{}, err
	}
	if ext == "" {
		var page unknownPage
		page.Write(data)
		if err := page.check(); err != nil {
			return Conversion{}, err
		}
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
	encoded, encodeErr := convert(data, out.Extension)
	forced := forceColor && errors.Is(encodeErr, errColor)
	if forced {
		encoded, encodeErr = retryColor(data, out.Extension)
	}
	if encodeErr != nil {
		if errors.Is(encodeErr, io.ErrUnexpectedEOF) || errors.Is(encodeErr, io.EOF) || errors.As(encodeErr, new(jpeg.FormatError)) {
			return Conversion{}, errors.New("图片数据不完整或损坏")
		}
		if out.Extension == ".png" && corruptPNG(encodeErr) {
			return Conversion{}, errInvalidPNG
		}
		out.Warning = encodeErr.Error()
		return out, nil
	}
	return Conversion{Data: encoded, Extension: ".webp", ForcedColor: forced}, nil
}

var readHeader = map[string]func(io.Reader) (image.Config, error){
	".avif": avif.DecodeConfig, ".heic": heic.DecodeConfig, ".heif": heic.DecodeConfig,
	".jxl": jxl.DecodeConfig, ".gif": gif.DecodeConfig, ".jpg": jpeg.DecodeConfig,
	".bmp": bmp.DecodeConfig, ".tiff": tiff.DecodeConfig, ".png": png.DecodeConfig,
}

func convert(data []byte, ext string) ([]byte, error) {
	// Some header decoders may buffer the input, so reserve large files
	// before inspecting dimensions. Animations also own the whole budget.
	exclusive := runtime.GOMAXPROCS(0) < 4 || len(data) > QueueBytes/2 ||
		ext == ".gif" || ext == ".png" && bytes.Contains(data, []byte("acTL"))
	if exclusive {
		release := encoders.reserve(encoders.limit)
		defer release()
	}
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
	if !exclusive {
		units := cfg.Width * cfg.Height
		if ext == ".jpg" {
			units = (units + jpegPixelsPerUnit - 1) / jpegPixelsPerUnit
		}
		release := encoders.reserve(units)
		defer release()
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
		img, err = decodeJPEG(data, &meta, false)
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
