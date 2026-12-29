package pagecodec

import (
	"encoding/binary"
	"image"
	"math"
)

// Only a decoded single gray channel can be interpreted as a GRAY profile.
// Convert in place on decoder-owned pixels, before rotation or preview scaling.
// The output uses WebP's default sRGB, so it must not carry the gray ICC.
func (m *metadata) applyGrayICC(src image.Image) error {
	if len(m.icc) < 20 || string(m.icc[16:20]) != "GRAY" {
		return nil
	}
	gray, ok := src.(*image.Gray)
	if !ok {
		return errColor
	}
	curve, err := grayCurve(grayTRC(m.icc), m.icc[8])
	if err != nil {
		return err
	}
	for y := range gray.Rect.Dy() {
		row := gray.Pix[y*gray.Stride:][:gray.Rect.Dx()]
		for x, v := range row {
			row[x] = curve[v]
		}
	}
	m.icc = nil
	return nil
}

// Accept only matrix-free monochrome profiles with one unambiguous kTRC.
// Bound the tag table independently of the size of sampled curves.
func grayTRC(icc []byte) []byte {
	be := binary.BigEndian
	if len(icc) < 132 || len(icc) > maxICC || int(be.Uint32(icc)) != len(icc) ||
		icc[8] != 2 && icc[8] != 4 || string(icc[20:24]) != "XYZ " || string(icc[36:40]) != "acsp" ||
		be.Uint32(icc[68:]) != 0xf6d6 || be.Uint32(icc[72:]) != 0x10000 || be.Uint32(icc[76:]) != 0xd32d {
		return nil
	}
	switch string(icc[12:16]) {
	case "scnr", "mntr", "prtr":
	default:
		return nil
	}
	count := int(be.Uint32(icc[128:]))
	if count < 2 || count > 64 || count > (len(icc)-132)/12 {
		return nil
	}
	var trc []byte
	var white bool
	for i := range count {
		entry := icc[132+i*12:]
		start, size := int(be.Uint32(entry[4:])), int(be.Uint32(entry[8:]))
		if start < 132+12*count || start%4 != 0 || size < 8 || start > len(icc)-size {
			return nil
		}
		for j := range i {
			prev := icc[132+j*12:]
			off, n := int(be.Uint32(prev[4:])), int(be.Uint32(prev[8:]))
			if be.Uint32(prev) == be.Uint32(entry) || start < off+n && off < start+size {
				return nil
			}
		}
		data := icc[start : start+size]
		switch string(entry[:4]) {
		case "wtpt":
			if size != 20 || string(data[:8]) != "XYZ \x00\x00\x00\x00" ||
				int32(be.Uint32(data[8:])) <= 0 || be.Uint32(data[12:]) != 0x10000 || int32(be.Uint32(data[16:])) <= 0 {
				return nil
			}
			white = true
		case "kTRC":
			trc = data
		case "desc", "cprt", "bkpt", "chad", "dmnd", "dmdd", "tech", "view", "vued", "meas", "lumi":
			// Descriptive tags and media data do not change relative gray.
		default:
			// An alternate transform could take precedence over kTRC.
			return nil
		}
	}
	if !white {
		return nil
	}
	return trc
}

// Build a single sRGB lookup table per page, independent of its pixel count.
func grayCurve(trc []byte, version byte) ([256]byte, error) {
	var lut [256]byte
	be := binary.BigEndian
	if len(trc) < 12 || be.Uint32(trc[4:]) != 0 {
		return lut, errColor
	}
	var gamma float64
	var samples int
	switch string(trc[:4]) {
	case "curv":
		samples = int(be.Uint32(trc[8:]))
		if len(trc)-12 != 2*samples {
			return lut, errColor
		}
		switch samples {
		case 0:
			gamma = 1
		case 1:
			gamma = float64(be.Uint16(trc[12:])) / 256
		default:
			if be.Uint16(trc[12:]) == be.Uint16(trc[len(trc)-2:]) {
				return lut, errColor
			}
			for i := 14; i < len(trc); i += 2 {
				if be.Uint16(trc[i:]) < be.Uint16(trc[i-2:]) {
					return lut, errColor
				}
			}
		}
	case "para":
		// ICC v4 parametricCurveType, function 0 (pure gamma).
		if version != 4 || len(trc) != 16 || be.Uint32(trc[8:]) != 0 {
			return lut, errColor
		}
		gamma = float64(int32(be.Uint32(trc[12:]))) / 65536
	default:
		return lut, errColor
	}
	if samples < 2 && gamma <= 0 {
		return lut, errColor
	}
	for i := range lut {
		var linear float64
		if samples < 2 {
			linear = math.Pow(float64(i)/255, gamma)
		} else {
			// Interpolate in linear light between adjacent 16-bit Y samples.
			pos := i * (samples - 1)
			j, rem := pos/255, pos%255
			y := int(be.Uint16(trc[12+2*j:])) * (255 - rem)
			if rem != 0 {
				y += int(be.Uint16(trc[14+2*j:])) * rem
			}
			linear = float64(y) / (65535 * 255)
		}
		srgb := 12.92 * linear
		if linear > 0.0031308 {
			srgb = 1.055*math.Pow(linear, 1/2.4) - 0.055
		}
		lut[i] = byte(math.Round(255 * srgb))
	}
	return lut, nil
}
