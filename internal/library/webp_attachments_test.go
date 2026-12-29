package library_test

import (
	"archive/zip"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestWebPConversionPreservesHiddenAttachmentsAndReadingOrder(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ordinary)
	entries := []oldEntry{
		{"ComicInfo.xml", currentXML, zip.Store},
		{"__MACOSX/._1.jpg", "资源分支", zip.Deflate},
		{"章/10.png", coverPNG(t, 12, 8), zip.Store},
		{".隐藏.jpg", coverPNG(t, 4, 5), zip.Store},
		{"../影像.jpg", coverPNG(t, 6, 7), zip.Store},
		{"./2.png", coverPNG(t, 8, 12), zip.Store},
	}
	writeLegacy(t, path, entries...)
	recoverBook := func() *library.Service {
		t.Helper()
		s := emptyTargetLibrary(t, root)
		if r := targetScan(t, s); r.New != 1 || r.Verified != 1 {
			t.Fatal(r)
		}
		book, err := library.OpenBook(s, "ehv:42")
		if err != nil {
			t.Fatal(err)
		}
		defer book.Close()
		if book.Total != 2 {
			t.Fatalf("应只有两页正文，读到 %d 页", book.Total)
		}
		checkReaderPage(t, book, 1, 12, 8)
		checkReaderPage(t, book, 2, 8, 12)
		checkCover(t, s.Cover("ehv:42"), 12, 8)
		return s
	}

	s := recoverBook()
	id, inv := webPInventory(t, s)
	if len(inv.Items) != 1 || inv.Items[0].Status != "ready" || !inv.Items[0].Backup {
		t.Fatal(inv)
	}
	backup := t.TempDir()
	out := runScan(t, s, "webp_convert", func() (string, error) {
		return s.StartWebPConversion(id, []string{"ehv:42"}, backup)
	})
	if out.Result == nil || out.Result.Success != 1 || out.Result.WebP == nil {
		t.Fatal(out, out.Result)
	}
	if out.Result.WebP.RetainedPages != 0 || len(out.Result.Warnings) != 0 {
		t.Errorf("附件被误报为回退页：%v", out.Result.Warnings)
	}
	_, again := webPInventory(t, recoverBook())
	if len(again.Items) != 1 || again.Items[0].Status != "skip" {
		t.Fatal(again)
	}

	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != len(entries) || z.File[2].Name != "0001.webp" || z.File[5].Name != "0002.webp" {
		t.Fatalf("正文未连续编号：%v", z.File)
	}
	for _, i := range []int{0, 1, 3, 4} {
		r, err := z.File[i].Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil || z.File[i].Name != entries[i].name || string(data) != entries[i].data {
			t.Fatalf("描述或附件 %s 被改写：%v", entries[i].name, err)
		}
	}
}

func TestWebPInventoryReportsTruncatedPageInReadingOrder(t *testing.T) {
	root := t.TempDir()
	picture := webPPicture(t)
	writeLegacy(t, filepath.Join(root, ordinary),
		oldEntry{"ComicInfo.xml", currentXML, zip.Store},
		oldEntry{"章/10.webp", string(picture), zip.Store},
		oldEntry{"__MACOSX/._1.jpg", "附件", zip.Store},
		oldEntry{"章/2.jpg", string(picture[:len(picture)-1]), zip.Deflate})
	s := emptyTargetLibrary(t, root)
	targetScan(t, s)
	_, inv := webPInventory(t, s)
	if len(inv.Items) != 1 || inv.Items[0].Status != "error" {
		t.Fatal(inv)
	}
	problem := inv.Items[0].Problem
	if strings.Count(problem, "章/2.jpg") != 1 || !strings.Contains(problem, "第 2 页") || !strings.Contains(problem, "WebP 数据不完整") {
		t.Fatalf("异常应标明正文页码并只列一次条目名：%s", problem)
	}
}

func TestWebPInventoryRejectsArchiveWithOnlyImageAttachments(t *testing.T) {
	root := t.TempDir()
	writeLegacy(t, filepath.Join(root, ordinary),
		oldEntry{"ComicInfo.xml", currentXML, zip.Store},
		oldEntry{"__MACOSX/1.jpg", coverPNG(t, 7, 8), zip.Store})
	s := emptyTargetLibrary(t, root)
	targetScan(t, s)
	_, inv := webPInventory(t, s)
	if len(inv.Items) != 1 || inv.Items[0].Status != "error" || inv.Items[0].Problem == "" {
		t.Fatal(inv)
	}
}
