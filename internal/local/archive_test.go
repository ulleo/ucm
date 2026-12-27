package local_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/ulleo/ucm/internal/local"
)

func TestFingerprintsPreserveStoredValuesAndVerifyEveryPage(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, entry := range []struct{ name, data string }{
		{"1.jpg", "first"}, {"ComicInfo.xml", "metadata"}, {"2.png", ""}, {"10.webp", "last"},
	} {
		page, err := w.CreateHeader(&zip.FileHeader{Name: entry.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(page, entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	// Recorded with the original pair of streaming Payload writers.
	const wantHash = "8329f72f8aea3b58741ba427ed17c3403b16772fd05bb2995d819214491e3dbe"
	const wantPayload = "1b547e434874d1ed6529a71929b6ef2b3f8fbc61714d7e7ab95bc2c87b34487d"
	hash, payload, err := local.Fingerprints(z)
	if err != nil || hash != wantHash || payload != wantPayload {
		t.Fatal(hash, payload, err)
	}

	last := z.File[len(z.File)-1]
	offset, err := last.DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	buf.Bytes()[offset+int64(last.UncompressedSize64)-1] ^= 1
	hash, payload, err = local.Fingerprints(z)
	if !errors.Is(err, zip.ErrChecksum) || hash != "" || payload != "" {
		t.Fatal(hash, payload, err)
	}
}
