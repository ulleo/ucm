package local

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFileVersionCutoff(t *testing.T) {
	v := fileVersion{device: 1, id: 2, size: 3, mode: 4, modified: time.Unix(9, 0), changed: time.Unix(9, 0)}
	if !v.validBefore(10) {
		t.Fatal("whole-second timestamps from an earlier second should be reusable")
	}
	for _, stamp := range []time.Time{{}, time.Unix(0, 0), time.Unix(10, 0), time.Unix(10, 1), time.Unix(11, 0)} {
		m, c := v, v
		m.modified, c.changed = stamp, stamp
		if m.validBefore(10) || c.validBefore(10) {
			t.Errorf("accepted missing or recent timestamp %v", stamp)
		}
	}
	noDevice, noID, badSize, noMode := v, v, v, v
	noDevice.device, noID.id, badSize.size, noMode.mode = 0, 0, -1, 0
	if noDevice.validBefore(10) || noID.validBefore(10) || badSize.validBefore(10) || noMode.validBefore(10) {
		t.Fatal("accepted an incomplete file version")
	}
}

func TestVersionOfOpenFiles(t *testing.T) {
	dir := t.TempDir()
	before := time.Now().Unix() + 60
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, ok := versionOf(d, before); ok {
		t.Fatal("accepted directory")
	}
	old := time.Unix(1_600_000_000, 0)
	open := func(name string) *os.File {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("page"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	a, b := open("a.jpg"), open("b.jpg")
	va, ok := versionOf(a, before)
	if ok != versionedVolume(a.Fd()) {
		t.Fatalf("unexpected version eligibility for a regular file: %v, %v", va, ok)
	}
	if !ok {
		t.Skip("temporary volume does not provide reusable file versions")
	}
	if !va.modified.Equal(old) || !va.changed.After(old) || va.size != 4 {
		t.Fatalf("wrong file metadata for a backdated image: %v", va)
	}
	if _, ok := versionOf(a, va.changed.Unix()); ok {
		t.Fatal("accepted current change time with backdated modification time")
	}
	if again, ok := versionOf(a, before); !ok || va != again {
		t.Fatalf("version changed without a write: %v -> %v", va, again)
	}
	vb, ok := versionOf(b, before)
	if !ok || va.device != vb.device || va.id == vb.id || va.modified != vb.modified || va.size != vb.size {
		t.Fatalf("wrong identity for equal-size files with equal mtimes: %v, %v", va, vb)
	}
}
