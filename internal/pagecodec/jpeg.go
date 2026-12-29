package pagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"io"
)

// Go 1.27 expands Cb and Cr independently and checks the entropy data.
// Only walk all markers for asymmetric sampling and explicit color retries.
func decodeJPEG(data []byte, meta *metadata, forceColor bool) (image.Image, error) {
	trailing, err := checkJPEGScans(data, forceColor)
	if err != nil {
		return nil, err
	}
	if meta != nil {
		if trailing != 0 {
			return nil, errFrames
		}
		if err := meta.jpeg(data); err != nil {
			return nil, err
		}
	}
	return jpeg.Decode(bytes.NewReader(data[:len(data)-trailing]))
}

type jpegScans struct {
	tableID     [4]byte
	tables      [4][]byte
	used        [4]bool
	ids         []byte
	progressive bool
	level       [4][64]byte // last successive approximation low bit + 1
}

// image/jpeg otherwise treats an omitted quantizer as a table full of
// zeros and returns flat gray pixels without an error.
func (s *jpegScans) quantizers(p []byte) error {
	for len(p) > 0 {
		id, precision := p[0]&15, p[0]>>4
		step := 1 + int(precision)
		if id >= 4 || precision > 1 || len(p) < 1+64*step {
			return jpeg.FormatError("bad DQT")
		}
		values := p[1 : 1+64*step]
		p = p[1+64*step:]
		for i := 0; i < len(values); i += step {
			if values[i] == 0 && (step == 1 || values[i+1] == 0) {
				values = nil
				break
			}
		}
		// Progressive decoding applies the final table at EOI, even
		// when a later DQT appears after the last scan using this table.
		if s.progressive && s.used[id] {
			if values == nil {
				return jpeg.FormatError("invalid quantization table")
			}
			if !bytes.Equal(values, s.tables[id]) {
				return errors.New("渐进式 JPEG 中途改变了已使用的量化表")
			}
		}
		s.tables[id] = values
	}
	return nil
}

// A coefficient can only be introduced once, then refined by one bit at
// a time. This also bounds repeated decoder work on tiny progressive scans.
func (s *jpegScans) add(p []byte) error {
	if len(p) < 6 || p[0] == 0 || int(p[0]) > len(s.ids) || len(p) != 4+2*int(p[0]) {
		return jpeg.FormatError("bad SOS")
	}
	lo, hi, ah, al := 0, 63, byte(0), byte(0)
	if s.progressive {
		tail := p[len(p)-3:]
		lo, hi, ah, al = int(tail[0]), int(tail[1]), tail[2]>>4, tail[2]&15
		if hi > 63 || lo > hi || ah != 0 && ah != al+1 {
			return jpeg.FormatError("bad progressive scan")
		}
	}
	for i := range int(p[0]) {
		c := bytes.IndexByte(s.ids, p[1+2*i])
		if c < 0 || lo > 0 && s.level[c][0] == 0 {
			return jpeg.FormatError("bad scan component")
		}
		q := s.tableID[c]
		if q >= 4 || s.tables[q] == nil {
			return jpeg.FormatError("missing or invalid quantization table")
		}
		s.used[q] = true
		for k := lo; k <= hi; k++ {
			prev := s.level[c][k]
			if ah == 0 && prev != 0 || ah != 0 && prev != ah+1 {
				return jpeg.FormatError("out of order scan")
			}
			s.level[c][k] = al + 1
		}
	}
	return nil
}

// Skip complete segments (a thumbnail can contain its own EOI) and stuffed
// bytes or restart markers inside a scan. DecodeConfig has checked the SOI.
func checkJPEGScans(data []byte, forceColor bool) (trailing int, err error) {
	var scans jpegScans
	var entropy, asymmetric, restart bool
	for b := data[2:]; len(b) >= 2; {
		// Until SOF identifies an asymmetric JPEG, tolerate the same stray
		// bytes as image/jpeg. Conversion still has its own metadata checks.
		if entropy || !forceColor && scans.ids == nil {
			pos := bytes.IndexByte(b, 255)
			if pos < 0 || pos+1 >= len(b) {
				break
			}
			b = b[pos:]
			// JPEG markers can be preceded by any number of FF fill bytes.
			if b[1] == 255 {
				b = b[1:]
				continue
			}
			if b[1] == 0 || b[1] >= 0xd0 && b[1] <= 0xd7 {
				restart = restart || entropy && b[1] != 0
				b = b[2:]
				continue
			}
			entropy = false
		}
		if b[0] != 255 {
			return 0, jpeg.FormatError("expected marker")
		}
		marker := b[1]
		if marker == 255 {
			b = b[1:]
			continue
		}
		if marker == 0xd9 {
			for i := range scans.ids {
				if scans.level[i][0] == 0 {
					return 0, jpeg.FormatError("missing DC scan")
				}
			}
			// Go 1.27 can lose synchronization on non-interleaved
			// restart intervals. Keep this combination unchanged.
			if asymmetric && scans.progressive && restart {
				return 0, errors.New("暂不支持带重启标记的非对称采样渐进式 JPEG")
			}
			return len(b) - 2, nil
		}
		if len(b) < 4 {
			break
		}
		n := int(binary.BigEndian.Uint16(b[2:])) + 2
		if n < 4 || n > len(b) {
			break
		}
		p := b[4:n]
		b = b[n:]
		switch marker {
		case 0xdb:
			if err := scans.quantizers(p); err != nil {
				return 0, err
			}
		case 0xc0, 0xc1, 0xc2:
			if scans.ids != nil || len(p) < 6 || p[5] < 1 || p[5] > 4 || len(p) != 6+3*int(p[5]) {
				return 0, jpeg.FormatError("bad SOF")
			}
			asymmetric = p[5] == 3 && p[10] != p[13]
			if !forceColor && !asymmetric {
				return 0, nil
			}
			scans.progressive = marker == 0xc2
			for i := range int(p[5]) {
				scans.ids = append(scans.ids, p[6+3*i])
				scans.tableID[i] = p[8+3*i]
			}
		case 0xda:
			if err := scans.add(p); err != nil {
				return 0, err
			}
			entropy = true
		}
	}
	return 0, io.ErrUnexpectedEOF
}
