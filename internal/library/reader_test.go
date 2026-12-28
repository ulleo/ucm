package library_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func checkReaderPage(t *testing.T, book *library.Book, n, width, height int) {
	t.Helper()
	page, err := book.Page(t.Context(), n, true)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(page.Data))
	if err != nil || img.Bounds().Dx() != width || img.Bounds().Dy() != height {
		t.Fatalf("第 %d 页应为 %d×%d 像素的 JPEG，得到 %v", n, width, height, err)
	}
}

func TestReadBookWithoutWritableLibrary(t *testing.T) {
	dir := t.TempDir()
	for name, contents := range map[string]string{
		"1.jpg": "坏图", "10.png": coverPNG(t, 400, 800), "2.png": coverPNG(t, 24, 31), "notes.txt": "说明",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := openBrowsingSample(t, `INSERT INTO manga(gid,title,final_title,status,source_path,updated_at)
		VALUES('ehv:42','原标题','四季','pending','`+strings.ReplaceAll(dir, "'", "''")+`',CURRENT_TIMESTAMP)`)
	if _, err := library.OpenBook(s, dir); err == nil {
		t.Fatal("不应按前端传入的路径读取")
	}
	book, err := library.OpenBook(s, "ehv:42")
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if book.Title != "四季" || book.Total != 3 || book.Source != "原件" {
		t.Fatal(book)
	}
	for _, n := range []int{0, 1, 4} {
		if data, err := book.Page(t.Context(), n, true); err == nil || data != nil {
			t.Fatalf("应拒绝损坏或越界页 %d", n)
		}
	}
	checkReaderPage(t, book, 3, 400, 800)
	checkReaderPage(t, book, 2, 24, 31)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := book.Page(ctx, 2, true); !errors.Is(err, context.Canceled) {
		t.Fatal("应取消过期请求", err)
	}
	if err := book.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := book.Page(t.Context(), 2, true); err == nil {
		t.Fatal("关闭后仍能读取图片")
	}
}

func TestReadLocalZIPDoesNotMixInArchivePages(t *testing.T) {
	s, src := newLocalSource(t)
	path := filepath.Join(src.Root, "Book.zip")
	writeLegacy(t, path, oldEntry{"10.png", coverPNG(t, 30, 40), zip.Deflate}, oldEntry{"2.png", "坏图", zip.Deflate})
	before := readBytes(t, path)
	gid := groupedLocalBook(t, s, src, "Book.zip")
	writeLegacy(t, filepath.Join(s.Settings().Kavita, ordinary),
		oldEntry{"ComicInfo.xml", "<ComicInfo><Gid>" + gid + "</Gid></ComicInfo>", zip.Store},
		oldEntry{"1.png", coverPNG(t, 11, 12), zip.Store})
	editPack(t, s, "UPDATE manga SET packed_path=?", ordinary)
	book, err := library.OpenBook(s, gid)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if _, err := book.Page(t.Context(), 1, true); err == nil {
		t.Fatal("原件坏页不应与其他版本拼接")
	}
	editPack(t, s, "UPDATE manga SET notes='阅读时可编辑'")
	checkReaderPage(t, book, 2, 30, 40)
	if entries, err := os.ReadDir(src.Root); err != nil || len(entries) != 1 || !bytes.Equal(before, readBytes(t, path)) {
		t.Fatal("浏览不应修改 ZIP 或解压到来源目录", err)
	}
}

func TestReadBookUsesOnlyOwnedCBZAndAllowsReplacement(t *testing.T) {
	s, p := rebuildSetup(t, ordinary)
	path := filepath.Join(p.Kavita, ordinary)
	writeLegacy(t, path, oldEntry{"ComicInfo.xml", priorXML, zip.Deflate},
		oldEntry{"10.png", coverPNG(t, 8, 9), zip.Deflate}, oldEntry{"2.png", coverPNG(t, 10, 11), zip.Store})
	s = switchArchiveRoot(t, s, t.TempDir())
	book, err := library.OpenBook(s, "ehv:42")
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if book.Source != "已打包 CBZ" || book.Total != 2 {
		t.Fatal(book)
	}
	checkReaderPage(t, book, 1, 8, 9)
	if err := os.Rename(path, path+".previous"); err != nil {
		t.Fatal("浏览窗口不应阻止主窗口替换 CBZ", err)
	}
	writeLegacy(t, path, oldEntry{"ComicInfo.xml", "<ComicInfo><Gid>ehv:9</Gid></ComicInfo>", zip.Store},
		oldEntry{"2.png", coverPNG(t, 20, 21), zip.Store})
	checkReaderPage(t, book, 2, 10, 11)
	if _, err := library.OpenBook(s, "ehv:42"); err == nil {
		t.Fatal("不应打开编号不匹配的替换包")
	}
}

func TestReadBookAnimationAfterPackingAndRecovery(t *testing.T) {
	s, p := packSetup(t)
	dir := t.TempDir()
	palette := color.Palette{color.Black, color.White}
	first := image.NewPaletted(image.Rect(0, 0, 32, 16), palette)
	last := image.NewPaletted(first.Rect, palette)
	for i := range last.Pix {
		last.Pix[i] = 1
	}
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, &gif.GIF{Image: []*image.Paletted{first, last}, Delay: []int{40, 60}, LoopCount: -1}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.jpg"), data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "UPDATE manga SET source_path=?", dir)
	if _, err := s.Pack("ehv:42"); err != nil {
		t.Fatal(err)
	}
	recovered := emptyTargetLibrary(t, p.Kavita)
	if got := targetScan(t, recovered); got.New != 1 {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		lib          *library.Service
		source, mime string
	}{{s, "原件", "image/gif"}, {recovered, "已打包 CBZ", "image/webp"}} {
		book, err := library.OpenBook(tc.lib, "ehv:42")
		if err != nil {
			t.Fatal(err)
		}
		defer book.Close()
		page, err := book.Page(t.Context(), 1, true)
		if err != nil || book.Source != tc.source || page.Type != tc.mime || page.FirstFrame {
			t.Fatal("读不到原始动画", tc.source, err)
		}
		checkCover(t, tc.lib.Cover("ehv:42"), 32, 16)
	}
}
