package pagecodec

import (
	"bytes"
	"encoding/binary"
	"image"

	"github.com/gen2brain/avif"
	"github.com/gen2brain/h265/heic"
	"github.com/gen2brain/jxl"
)

// Keep samples in their declared color space, with the matching ICC profile.
// CICP 1/13 is sRGB, 2 means unspecified. WebP cannot label other primaries
// or HDR transfer functions without a corresponding profile.
func (m *metadata) color(primaries, transfer uint16, icc []byte) error {
	if len(icc) > 0 {
		m.icc = icc
	} else if primaries > 2 || (transfer > 2 && transfer != 13) {
		return errColor
	}
	return nil
}

func (m *metadata) modern(data []byte, ext string) (image.Image, error) {
	r := bytes.NewReader(data)
	if ext != ".jxl" {
		if err := m.heif(data, ext == ".avif"); err != nil {
			return nil, err
		}
	}
	switch ext {
	case ".jxl":
		j, err := jxl.DecodeAll(r, jxl.Options{Threads: 1, MaxFrames: 1, FrameSizeLimit: maxPixels})
		if err != nil {
			return nil, err
		}
		if len(j.Image) != 1 {
			return nil, errFrames
		}
		return j.Image[0], m.color(j.Color.Primaries, j.Color.Transfer, j.Color.ICCP)
	case ".heic", ".heif":
		h, err := heic.DecodeAll(r, heic.Options{Threads: 1, MaxFrames: 1, FrameSizeLimit: maxPixels, AutoRotate: true})
		if err != nil {
			return nil, err
		}
		if len(h.Image) != 1 {
			return nil, errFrames
		}
		return h.Image[0], m.color(h.Color.Primaries, h.Color.Transfer, h.Color.ICCP)
	default:
		return avif.Decode(r, avif.Options{AutoRotate: true})
	}
}

// Inspect image collections and timed tracks without decoding the sequence.
// AVIF's decoder applies rotation but does not expose the color profile.
func (m *metadata) heif(data []byte, isAVIF bool) error {
	var transformed, hasExif, auxiliary bool
	var visible int
	var primaries, transfer uint16
	var icc []byte
	be := binary.BigEndian
	var boxes func([]byte, int) error
	boxes = func(b []byte, depth int) error {
		if depth > 3 {
			return errMetadata
		}
		for len(b) > 0 {
			if len(b) < 8 {
				return errMetadata
			}
			n := int(be.Uint32(b))
			if n == 0 {
				n = len(b)
			}
			if n < 8 || n > len(b) {
				return errMetadata
			}
			p := b[8:n]
			switch string(b[4:8]) {
			case "moov":
				return errFrames
			case "ispe":
				if len(p) < 12 {
					return errMetadata
				}
				if err := checkSize(int(be.Uint32(p[4:])), int(be.Uint32(p[8:]))); err != nil {
					return err
				}
			case "irot", "imir":
				transformed = true
			case "clap":
				if isAVIF {
					return errMetadata
				}
			case "iinf", "iref":
				if len(p) < 4 {
					return errMetadata
				}
				skip := 4
				if string(b[4:8]) == "iinf" {
					skip += 2
					if p[0] != 0 {
						skip += 2
					}
				}
				if len(p) < skip {
					return errMetadata
				}
				if err := boxes(p[skip:], depth+1); err != nil {
					return err
				}
			case "auxl":
				auxiliary = true
			case "infe":
				if len(p) < 12 || p[0] < 2 || p[0] > 3 {
					return errMetadata
				}
				off := 8
				if p[0] == 3 {
					off += 2
				}
				if len(p) < off+4 {
					return errMetadata
				}
				switch string(p[off : off+4]) {
				case "Exif":
					hasExif = true
				case "tmap":
					return errColor
				case "av01", "hvc1", "grid", "iden", "iovl":
					if p[3]&1 == 0 {
						visible++
					}
				}
			case "meta", "iprp", "ipco":
				if string(b[4:8]) == "meta" {
					if len(p) < 4 {
						return errMetadata
					}
					p = p[4:]
				}
				if err := boxes(p, depth+1); err != nil {
					return err
				}
			case "colr":
				if !isAVIF {
					break
				}
				if len(p) < 4 {
					return errColor
				}
				switch string(p[:4]) {
				case "prof", "rICC":
					if len(icc) != 0 || len(p) == 4 {
						return errColor
					}
					icc = p[4:]
				case "nclx":
					if len(p) < 11 {
						return errColor
					}
					primaries, transfer = be.Uint16(p[4:]), be.Uint16(p[6:])
				default:
					return errColor
				}
			}
			b = b[n:]
		}
		return nil
	}
	if brand := string(data[8:12]); brand == "avis" || brand == "msf1" || brand == "hevc" || brand == "hevx" {
		return errFrames
	}
	if err := boxes(data, 0); err != nil {
		return err
	}
	if visible > 1 && !(visible == 2 && auxiliary) {
		return errFrames
	}
	if hasExif && !transformed {
		// Container transforms take precedence over legacy EXIF orientation.
		exif, err := heic.DecodeExif(bytes.NewReader(data))
		if err != nil || exif.Orientation < 1 || exif.Orientation > 8 {
			return errMetadata
		}
		m.orientation = exif.Orientation
	}
	return m.color(primaries, transfer, icc)
}
