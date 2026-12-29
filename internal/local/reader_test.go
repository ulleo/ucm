package local_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ulleo/ucm/internal/local"
)

func checkPages(t *testing.T, p *local.Pages, want ...string) {
	t.Helper()
	if p.Len() != len(want) {
		t.Fatalf("应有 %d 页，得到 %d 页", len(want), p.Len())
	}
	for _, i := range []int{-1, len(want)} {
		if data, err := p.Read(i, 100); err == nil || data != nil {
			t.Fatalf("越界页码 %d 未拒绝", i)
		}
	}
	var wg sync.WaitGroup
	for i, page := range want {
		wg.Go(func() {
			size := int64(len(page))
			if data, err := p.Read(i, size-1); err == nil || data != nil {
				t.Errorf("超限的第 %d 页未拒绝", i+1)
			}
			if data, err := p.Read(i, size); err != nil || string(data) != page {
				t.Errorf("第 %d 页应为 %q，得到 %q，%v", i+1, page, data, err)
			}
		})
	}
	wg.Wait()
}

func TestPagesKeepOriginalDirectoryScopeAndOrder(t *testing.T) {
	src := pageSource(t)
	if _, err := local.OpenPages(src, local.Record{Path: "../其他", Kind: "dir"}); err == nil {
		t.Fatal("不应读取来源以外的目录")
	}
	flat, err := local.OpenPages(src, local.Record{Path: ".", Kind: "dir"})
	if err != nil {
		t.Fatal(err)
	}
	defer flat.Close()
	merged, err := local.OpenPages(src, local.Record{Path: ".", Kind: "merge"})
	if err != nil {
		t.Fatal(err)
	}
	defer merged.Close()
	// A new page should not shift an already open book.
	if err := os.WriteFile(filepath.Join(src.Root, "0.jpg"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	checkPages(t, flat, "书/2.jpg", "书/10.jpg")
	checkPages(t, merged, "书/2.jpg", "书/10.jpg", "书/卷/2/2.png", "书/卷/2/10.png", "书/卷/10/1.png")
}

func TestPagesRejectFileReplacedByLink(t *testing.T) {
	src := pageSource(t)
	p, err := local.OpenPages(src, local.Record{Path: ".", Kind: "dir"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	first := filepath.Join(src.Root, "2.jpg")
	if err := os.Rename(first, first+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("10.jpg", first); err != nil {
		t.Skip(err)
	}
	if data, err := p.Read(0, 100); err == nil || data != nil {
		t.Fatal("不应跟随枚举后换入的符号链接")
	}
	if name, data, _, err := p.InspectPage(0, 100, func([]byte) bool { return true }); err == nil || name != "2.jpg" || data != nil {
		t.Fatal("盘点应拒绝链接并返回原文件名", name, err)
	}
}

func TestPagesRejectSwappedParentDirectory(t *testing.T) {
	src := pageSource(t)
	p, err := local.OpenPages(src, local.Record{Path: "卷", Kind: "merge"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	dir := filepath.Join(src.Root, "卷", "2")
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("2.old", dir); err != nil {
		t.Skip(err)
	}
	if data, err := p.Read(0, 100); err == nil || data != nil {
		t.Fatal("不应跟随枚举后换入的目录链接")
	}
}

func TestPagesRejectZIPThroughRedirectedDirectory(t *testing.T) {
	src := local.Source{Root: t.TempDir()}
	data, _ := pageArchive(t)
	if err := os.Mkdir(filepath.Join(src.Root, "另一册"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src.Root, "另一册", "卷.zip"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("另一册", filepath.Join(src.Root, "旧位置")); err != nil {
		t.Skip(err)
	}
	rec := local.Record{Path: "旧位置/卷.zip", Kind: "zip"}
	if p, err := local.OpenPages(src, rec); err == nil {
		p.Close()
		t.Fatal("不应通过上级目录链接打开另一册 ZIP")
	}
	if data, _ := local.Cover(src, rec, 100); data != nil {
		t.Fatal("封面也应拒绝读取被重定向的 ZIP")
	}
}

func TestPagesUseStoredCBZOrderAndNaturalZIPOrder(t *testing.T) {
	data, z := pageArchive(t)
	archive := local.ArchivePages(z)
	checkPages(t, archive, "10.jpg", "章/1.jpg", "./2.png")
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	src := local.Source{Root: t.TempDir()}
	rec := local.Record{Path: "卷.zip", Kind: "zip"}
	if err := os.WriteFile(filepath.Join(src.Root, rec.Path), data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := local.OpenPages(src, rec)
	if err != nil {
		t.Fatal(err)
	}
	checkPages(t, p, "./2.png", "10.jpg", "章/1.jpg")
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if data, err := p.Read(0, 100); err == nil || data != nil {
		t.Fatal("关闭后仍能读取 ZIP")
	}
}

func TestPagesVerifyOnlyRequestedEntry(t *testing.T) {
	data, z := pageArchive(t)
	last := z.File[len(z.File)-1]
	offset, err := last.DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	data[offset] ^= 1
	src := local.Source{Root: t.TempDir()}
	rec := local.Record{Path: "卷.zip", Kind: "zip"}
	if err := os.WriteFile(filepath.Join(src.Root, rec.Path), data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := local.OpenPages(src, rec)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got, err := p.Read(0, 100); !errors.Is(err, zip.ErrChecksum) || got != nil {
		t.Fatal("损坏的 ZIP 页未拒绝", err)
	}
	if name, got, _, err := p.InspectPage(0, 100, func([]byte) bool { return true }); name != "2.png" || !errors.Is(err, zip.ErrChecksum) || got != nil {
		t.Fatal("盘点短页时未报告 ZIP 条目名和 CRC 错误", name, err)
	}
	if got, err := p.Read(1, 100); err != nil || string(got) != "10.jpg" {
		t.Fatal("其他页面应仍能读取", string(got), err)
	}
}

func TestInspectPageDirectorySizeAndScope(t *testing.T) {
	src := pageSource(t)
	p, err := local.OpenPages(src, local.Record{Path: "卷", Kind: "merge"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const first = "卷/2/2.png"
	path := filepath.Join(src.Root, first)
	for _, n := range []int{0, 64, 65} {
		original := bytes.Repeat([]byte("a"), n)
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
		name, data, size, err := p.InspectPage(0, int64(n), func(prefix []byte) bool {
			if !bytes.Equal(prefix, original[:min(n, 64)]) {
				t.Errorf("前缀错误 %q", prefix)
			}
			return true
		})
		if name != first || err != nil || size != int64(n) || !bytes.Equal(data, original) {
			t.Fatal(name, data, size, err)
		}
	}
	for _, changed := range []int64{66, 63} {
		name, data, _, err := p.InspectPage(0, 100, func([]byte) bool {
			if err := os.Truncate(path, changed); err != nil {
				t.Fatal(err)
			}
			return true
		})
		if name != first || data != nil || err == nil {
			t.Fatal("应检测到读取期间的文件长度变化", name, changed, err)
		}
	}
}

func TestInspectPageShortDeflateChecksum(t *testing.T) {
	_, z := pageArchive(t)
	for _, entry := range z.File {
		if entry.Name == "章/1.jpg" {
			entry.CRC32 ^= 1
		}
	}
	// A decompressor can return the checksum error with the last bytes.
	p := local.ArchivePages(z)
	name, data, _, err := p.InspectPage(1, 100, func([]byte) bool { return true })
	if name != "章/1.jpg" || data != nil || !errors.Is(err, zip.ErrChecksum) {
		t.Fatal("短压缩页的 CRC 错误未检出", name, err)
	}
}

func TestInspectPageZIPReadsOnlySelectedBodies(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	original := bytes.Repeat([]byte("0123456789"), 100)
	for _, name := range []string{"1.jpg", "2.png"} {
		var err error
		var dst io.Writer
		if name == "1.jpg" {
			dst, err = w.Create(name)
		} else {
			// A zero CRC without a data descriptor is unchecked by archive/zip.
			n := uint64(len(original))
			dst, err = w.CreateRaw(&zip.FileHeader{Name: name, CompressedSize64: n, UncompressedSize64: n})
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dst.Write(original); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	src := local.Source{Root: t.TempDir()}
	rec := local.Record{Path: "卷.zip", Kind: "zip"}
	if err := os.WriteFile(filepath.Join(src.Root, rec.Path), buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := local.OpenPages(src, rec)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	n := int64(len(original))
	accept := func([]byte) bool { return true }
	reject := func([]byte) bool { return false }
	for _, tc := range []struct {
		limit int64
		want  func([]byte) bool
	}{{n, reject}, {n - 1, accept}} {
		name, data, size, err := p.InspectPage(1, tc.limit, tc.want)
		if name != "2.png" || err != nil || size != n || !bytes.Equal(data, original[:64]) {
			t.Fatal("跳过正文时应只读取前缀", name, size, err)
		}
	}
	if name, data, size, err := p.InspectPage(1, n, accept); name != "2.png" || !errors.Is(err, zip.ErrChecksum) || data != nil || size != n {
		t.Fatal("完整读取应检查零 CRC", name, size, err)
	}
	if name, data, size, err := p.InspectPage(0, n, accept); name != "1.jpg" || err != nil || size != n || !bytes.Equal(data, original) {
		t.Fatal("应完整读取压缩页", name, size, err)
	}
}
