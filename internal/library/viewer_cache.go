package library

import (
	"bytes"
	"encoding/binary"
	"io"
	"time"
)

const (
	MaxViewerAPKSize      = 256 << 20
	MaxViewerManifestSize = 128 << 10

	viewerAPK        = "update.cache"
	viewerPreviewAPK = "update-preview.cache"
	viewerCheck      = "update.check"
	apkHeader        = "ucm-viewer-apk-v1\n"
	checkHeader      = "ucm-viewer-check-v1\n"
)

func viewerAPKName(preview bool) string {
	if preview {
		return viewerPreviewAPK
	}
	return viewerAPK
}

// Recognize our files separately from decoding their contents. A malformed
// cache can be replaced on the next successful check, an unrelated file cannot.
func (d *ViewerSettings) readCache(name, header string, limit int64) ([]byte, error) {
	data, err := d.readFile(name, int64(len(header))+limit, func(b []byte) bool {
		return bytes.HasPrefix(b, []byte(header))
	})
	if err != nil || data == nil {
		return nil, err
	}
	return data[len(header):], nil
}

// LoadViewerAPK returns untrusted bytes. The caller must verify the signed
// manifest, channel and APK again before serving or exporting a cached package.
func (d *ViewerSettings) LoadViewerAPK(preview bool) (apk, manifest []byte, err error) {
	data, err := d.readCache(viewerAPKName(preview), apkHeader, 4+MaxViewerManifestSize+MaxViewerAPKSize)
	if err != nil || data == nil {
		return nil, nil, err
	}
	if len(data) < 4 {
		return nil, nil, errViewerFile
	}
	size := binary.BigEndian.Uint32(data)
	if size == 0 || size > MaxViewerManifestSize || len(data) <= 4+int(size) || len(data)-4-int(size) > MaxViewerAPKSize {
		return nil, nil, errViewerFile
	}
	return data[4+size:], data[4 : 4+size : 4+size], nil
}

// SaveViewerAPK publishes the original signed manifest and APK atomically.
func (d *ViewerSettings) SaveViewerAPK(preview bool, apk, manifest []byte) error {
	if len(apk) == 0 || len(apk) > MaxViewerAPKSize || len(manifest) == 0 || len(manifest) > MaxViewerManifestSize {
		return errViewerFile
	}
	return d.saveFile(viewerAPKName(preview), func(w io.Writer) error {
		header := binary.BigEndian.AppendUint32([]byte(apkHeader), uint32(len(manifest)))
		for _, data := range [][]byte{header, manifest, apk} {
			if _, err := w.Write(data); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *ViewerSettings) LoadViewerCheck() (time.Time, error) {
	data, err := d.readCache(viewerCheck, checkHeader, 64)
	if err != nil || data == nil {
		return time.Time{}, err
	}
	checked, err := time.Parse(time.RFC3339Nano, string(data))
	if err != nil {
		return time.Time{}, errViewerFile
	}
	return checked, nil
}

func (d *ViewerSettings) SaveViewerCheck(checked time.Time) error {
	return d.saveFile(viewerCheck, func(w io.Writer) error {
		_, err := io.WriteString(w, checkHeader+checked.UTC().Format(time.RFC3339Nano))
		return err
	})
}
