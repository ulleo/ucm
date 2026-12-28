package local_test

import (
	"archive/zip"
	"errors"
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
	if got, err := p.Read(1, 100); err != nil || string(got) != "10.jpg" {
		t.Fatal("其他页面应仍能读取", string(got), err)
	}
}
