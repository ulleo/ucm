package pagecodec

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/draw"
	"image/png"
	"io"
)

var errInvalidPNG = errors.New("PNG 数据不完整或校验失败")

// DecodeConfig may reject a bad IHDR before readPNG sees the remaining
// chunks. Unsupported color, timing and resource limits are still warnings.
func corruptPNG(err error) bool {
	return errors.Is(err, errInvalidPNG) || errors.As(err, new(png.FormatError)) || errors.Is(err, zlib.ErrChecksum)
}

// CopyPNG checks chunk boundaries and CRCs through IEND without allocating
// a frame or buffering a full chunk. Preserve any bytes following the image.
func CopyPNG(dst io.Writer, src io.Reader) (int64, error) {
	r := io.TeeReader(src, dst)
	read := func(p []byte) error {
		_, err := io.ReadFull(r, p)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return errInvalidPNG
		}
		return err
	}
	var header [8]byte
	if err := read(header[:]); err != nil {
		return 0, err
	}
	if Extension(header[:]) != ".png" {
		return 0, errInvalidPNG
	}
	total := int64(len(header))
	buf := make([]byte, 32<<10)
	var idat, awaitingData bool
	var declared, frames uint32
	for {
		if err := read(header[:]); err != nil {
			return 0, err
		}
		n := int64(binary.BigEndian.Uint32(header[:]))
		if total == 8 && (string(header[4:]) != "IHDR" || n != 13) {
			return 0, errInvalidPNG
		}
		crc := crc32.ChecksumIEEE(header[4:])
		for left := n; left > 0; {
			p := buf[:min(left, int64(len(buf)))]
			if err := read(p); err != nil {
				return 0, err
			}
			crc = crc32.Update(crc, crc32.IEEETable, p)
			left -= int64(len(p))
		}
		if err := read(header[:4]); err != nil {
			return 0, err
		}
		if crc != binary.BigEndian.Uint32(header[:]) {
			return 0, errInvalidPNG
		}
		total += 12 + n
		switch string(header[4:]) {
		case "acTL":
			if n == 8 {
				declared = binary.BigEndian.Uint32(buf)
			}
		case "fcTL":
			if awaitingData {
				return 0, errInvalidPNG
			}
			frames++
			awaitingData = true
		case "IDAT":
			if n > 0 {
				idat, awaitingData = true, false
			}
		case "fdAT":
			if n > 4 {
				awaitingData = false
			}
		case "IEND":
			if n != 0 || !idat || awaitingData || frames != declared {
				return 0, errInvalidPNG
			}
			tail, err := io.Copy(dst, src)
			return total + tail, err
		}
	}
}

type pngFrame struct {
	area    image.Rectangle
	delay   int
	dispose disposal
	blend   draw.Op
	pixels  []byte
}

// Keep a single-chunk frame in the input buffer. Clip the capacity so
// joining a later chunk cannot overwrite the original on fallback.
func (f *pngFrame) addPixels(p []byte) {
	if f.pixels == nil {
		f.pixels = p[:len(p):len(p)]
	} else {
		f.pixels = append(f.pixels, p...)
	}
}

type pngFile struct {
	frames        []pngFrame
	palette       []byte
	count, plays  int
	exif, profile []byte
}

// Defer decompression until the converter or a grayscale preview needs it.
// Both must honor a profile in EXIF and reject ambiguous profile sources.
func (m *metadata) png(file *pngFile) error {
	if file.exif != nil {
		if err := m.tiff(file.exif, false); err != nil {
			return err
		}
	}
	p := file.profile
	if p == nil {
		return nil
	}
	i := bytes.IndexByte(p, 0)
	if i <= 0 || i+2 >= len(p) || p[i+1] != 0 || m.icc != nil {
		return errColor
	}
	r, err := zlib.NewReader(bytes.NewReader(p[i+2:]))
	if err != nil {
		return errColor
	}
	defer r.Close()
	icc, err := io.ReadAll(io.LimitReader(r, maxICC+1))
	if err != nil || len(icc) == 0 || len(icc) > maxICC {
		return errColor
	}
	m.icc = icc
	return nil
}

// For previews (m == nil), count and check all frames but only collect the
// first. Reading the original does not require WebP-compatible metadata or timing.
func readPNG(data []byte, w, h int, m *metadata) (*pngFile, error) {
	var frames []pngFrame
	var palette []byte
	var exif, profile []byte
	var count, plays, seq, seen int
	var idat, ended, nonSRGB bool
	be := binary.BigEndian
chunks:
	for b := data[8:]; len(b) > 0; {
		if len(b) < 12 {
			return nil, errInvalidPNG
		}
		n := int(be.Uint32(b))
		if n > len(b)-12 || be.Uint32(b[n+8:]) != crc32.ChecksumIEEE(b[4:n+8]) {
			return nil, errInvalidPNG
		}
		p := b[8 : n+8]
		name := string(b[4:8])
		if m == nil {
			switch name {
			case "gAMA", "cHRM", "cICP":
				b = b[12+n:]
				continue
			}
		}
		switch name {
		case "eXIf", "iCCP":
			dst := &profile
			if name == "eXIf" {
				dst = &exif
			}
			if *dst != nil {
				// An empty chunk will fail metadata validation, but does not
				// block a preview of the uncorrected image.
				*dst = []byte{}
			} else {
				*dst = p
			}
		case "gAMA":
			if n != 4 || be.Uint32(p) != 45455 {
				nonSRGB = true
			}
		case "cHRM":
			if n != 32 {
				return nil, errColor
			}
			for i, v := range []uint32{31270, 32900, 64000, 33000, 30000, 60000, 15000, 6000} {
				if be.Uint32(p[i*4:]) != v {
					nonSRGB = true
				}
			}
		case "cICP":
			if !bytes.Equal(p, []byte{1, 13, 0, 1}) {
				return nil, errColor
			}
		case "PLTE", "tRNS":
			if len(palette)+n > 2048 {
				return nil, errColor
			}
			palette = append(palette, b[:12+n]...)
		case "acTL":
			if n != 8 || idat || count != 0 {
				return nil, errFrames
			}
			count, plays = int(be.Uint32(p)), int(be.Uint32(p[4:]))
			if count == 0 {
				return nil, errFrames
			}
			if m != nil {
				if err := checkAnimation(w, h, count, plays); err != nil {
					return nil, err
				}
			}
		case "fcTL":
			if seen >= count || n != 26 || int(be.Uint32(p)) != seq || p[24] > 2 || p[25] > 1 {
				return nil, errFrames
			}
			seq++
			x, y := int(be.Uint32(p[12:])), int(be.Uint32(p[16:]))
			r := image.Rect(x, y, x+int(be.Uint32(p[4:])), y+int(be.Uint32(p[8:])))
			canvas := image.Rect(0, 0, w, h)
			if r.Empty() || !r.In(canvas) || (!idat && r != canvas) {
				return nil, errFrames
			}
			seen++
			if m == nil && seen > 1 {
				break
			}
			num, den := int(be.Uint16(p[20:]))*1000, int(be.Uint16(p[22:]))
			if den == 0 {
				den = 100
			}
			if m != nil && num%den != 0 {
				return nil, errors.New("WebP 无法精确表示此动画帧时长")
			}
			blend := draw.Src
			if p[25] == 1 {
				blend = draw.Over
			}
			frames = append(frames, pngFrame{area: r, dispose: disposal(p[24]), delay: num / den, blend: blend})
		case "IDAT":
			idat = true
			// IDAT is a separate poster if the first fcTL has not arrived.
			if seen == 1 {
				frames[0].addPixels(p)
			} else if seen > 1 {
				return nil, errFrames
			}
		case "fdAT":
			if !idat || len(frames) == 0 || n < 4 || int(be.Uint32(p)) != seq {
				return nil, errFrames
			}
			seq++
			if m == nil && seen > 1 {
				break
			}
			frames[len(frames)-1].addPixels(p[4:])
		case "IEND":
			if n != 0 {
				return nil, errInvalidPNG
			}
			// Only static previews return freshly decoded pixels. Re-encoding
			// would drop the tail, and animated previews send the original file.
			if len(b) > 12 && (m != nil || count != 0) {
				return nil, errors.New("PNG 末尾含附加数据")
			}
			ended = true
			break chunks
		}
		b = b[12+n:]
	}
	if !ended || !idat || seen != count {
		return nil, errInvalidPNG
	}
	file := &pngFile{frames, palette, count, plays, exif, profile}
	if m != nil {
		if err := m.png(file); err != nil {
			return nil, err
		}
		if nonSRGB && len(m.icc) == 0 {
			return nil, errColor
		}
	}
	return file, nil
}

func (m *metadata) convertPNG(data []byte, w, h int) ([]byte, error) {
	p, err := readPNG(data, w, h, m)
	if err != nil {
		return nil, err
	}
	if p.count == 0 {
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return m.encode(img, true)
	}
	a, err := m.animation(w, h, p.count, p.plays)
	if err != nil {
		return nil, err
	}
	for _, f := range p.frames {
		img, err := f.decode(data, p.palette)
		if err != nil {
			return nil, err
		}
		if _, paletted := img.(*image.Paletted); paletted {
			img = (&metadata{}).image(img)
		}
		if err := a.frame(img, f.area, f.blend, f.dispose, f.delay); err != nil {
			return nil, err
		}
	}
	return finishWebP(a.data), nil
}

func (f pngFrame) decode(data, palette []byte) (image.Image, error) {
	// Each frame uses PNG filters and its own zlib stream. Give the standard
	// decoder a frame-sized IHDR with the original palette/transparency.
	b := bytes.Clone(data[:33])
	be := binary.BigEndian
	be.PutUint32(b[16:], uint32(f.area.Dx()))
	be.PutUint32(b[20:], uint32(f.area.Dy()))
	be.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	b = append(b, palette...)
	b = be.AppendUint32(b, uint32(len(f.pixels)))
	crc := crc32.Update(crc32.ChecksumIEEE([]byte("IDAT")), crc32.IEEETable, f.pixels)
	b = append(b, "IDAT"...)
	tail := append(be.AppendUint32(nil, crc), data[len(data)-12:]...)
	return png.Decode(io.MultiReader(bytes.NewReader(b), bytes.NewReader(f.pixels), bytes.NewReader(tail)))
}
