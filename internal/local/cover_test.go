package local_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/local"
)

func pageSource(t *testing.T) local.Source {
	t.Helper()
	base := t.TempDir()
	src := local.Source{Root: filepath.Join(base, "书"), Rules: []local.Rule{
		{Path: "卷/0", Mode: "ignore"}, {Path: "卷/1", Mode: "zip"},
	}}
	for _, rel := range []string{"书/.1.jpg", "书/2.jpg", "书/10.jpg", "书/卷/0/1.png", "书/卷/1/1.png",
		"书/卷/2/2.png", "书/卷/2/10.png", "书/卷/10/1.png", "其他/1.png", "书/说明.txt"} {
		name := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(rel), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

func TestCoverFollowsOriginalScopeAndLimit(t *testing.T) {
	src := pageSource(t)
	for _, tc := range []struct{ path, kind, want string }{
		{".", "dir", "书/2.jpg"}, {".", "merge", "书/2.jpg"},
		{"卷", "dir", ""}, {"卷", "merge", "书/卷/2/2.png"}, {"缺失", "dir", ""},
	} {
		got, err := local.Cover(src, local.Record{Path: tc.path, Kind: tc.kind}, 100)
		if err != nil || string(got) != tc.want {
			t.Fatalf("%+v：%q，%v", tc, got, err)
		}
	}
	if got, _ := local.Cover(src, local.Record{Path: ".", Kind: "dir"}, int64(len("书/2.jpg")-1)); got != nil {
		t.Fatal("不应读取超限的目录首图")
	}
	if got, _ := local.Cover(src, local.Record{Path: "../其他", Kind: "dir"}, 100); got != nil {
		t.Fatal("不应读取来源以外的目录")
	}
}

func pageArchive(t *testing.T) ([]byte, *zip.Reader) {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range []string{"ComicInfo.xml", ".hidden.jpg", "__MACOSX/0.jpg", "../0.jpg", "C:/0.jpg",
		"/0.jpg", "link.jpg", "10.jpg", "章/1.jpg", "./2.png"} {
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		if name == "章/1.jpg" {
			h.Method = zip.Deflate
		}
		if name == "link.jpg" {
			h.SetMode(os.ModeSymlink | 0600)
		}
		entry, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, name); err != nil {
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
	return buf.Bytes(), z
}

func TestCoverUsesPageOrderForZIPAndStoredOrderForCBZ(t *testing.T) {
	data, z := pageArchive(t)
	if got, err := local.ArchiveCover(z, 6); err != nil || string(got) != "10.jpg" {
		t.Fatal(string(got), err)
	}
	if got, _ := local.ArchiveCover(z, 5); got != nil {
		t.Fatal("不应读取超限的 CBZ 首图")
	}

	// A corrupt later page must not prevent reading the first ZIP page.
	for _, entry := range z.File {
		if entry.Name == "10.jpg" {
			offset, err := entry.DataOffset()
			if err != nil {
				t.Fatal(err)
			}
			data[offset] ^= 1
		}
	}
	if got, err := local.ArchiveCover(z, 10); got != nil || !errors.Is(err, zip.ErrChecksum) {
		t.Fatal("损坏的 CBZ 首图应被拒绝", err)
	}
	src := local.Source{Root: t.TempDir()}
	rec := local.Record{Path: "卷.zip", Kind: "zip"}
	if err := os.WriteFile(filepath.Join(src.Root, rec.Path), data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := local.Cover(src, rec, 7); err != nil || string(got) != "./2.png" {
		t.Fatal(string(got), err)
	}
	if got, _ := local.Cover(src, rec, 6); got != nil {
		t.Fatal("不应读取超限的 ZIP 首图")
	}
}
