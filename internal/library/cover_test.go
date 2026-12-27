package library_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func coverPNG(t *testing.T, width, height int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func checkCover(t *testing.T, data string, width, height int) {
	t.Helper()
	payload, ok := strings.CutPrefix(data, "data:image/jpeg;base64,")
	if !ok {
		t.Fatal("未返回 JPEG 封面")
	}
	img, err := jpeg.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(payload)))
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds().Size(); got != image.Pt(width, height) {
		t.Fatalf("封面尺寸 %v，期望 %dx%d", got, width, height)
	}
}

func TestCoverReadOnlyEhViewer(t *testing.T) {
	src := filepath.Join(t.TempDir(), "42-Book")
	if err := os.MkdirAll(filepath.Join(src, "1"), 0700); err != nil {
		t.Fatal(err)
	}
	first, other := coverPNG(t, 500, 1000), coverPNG(t, 12, 16)
	for name, data := range map[string]string{"2.PNG": first, "10.png": other, ".0.png": other, "0.txt": other, "1/0.png": other} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := openBrowsingSample(t, `INSERT INTO manga(gid,title,status,source_path,updated_at)
		VALUES('ehv:42','Book','pending','`+strings.ReplaceAll(src, "'", "''")+`',CURRENT_TIMESTAMP)`)
	checkCover(t, s.Cover("ehv:42"), 240, 480)
	if s.Cover("ehv:404") != "" || s.Cover(src) != "" {
		t.Error("不存在的编号或直接传入的路径不应返回封面")
	}
	if files, err := os.ReadDir(src); err != nil || len(files) != 5 || string(readBytes(t, filepath.Join(src, "2.PNG"))) != first {
		t.Fatal("浏览封面改变了下载源", err)
	}
}

func TestCoverPrefersLocalZIP(t *testing.T) {
	s, src := newLocalSource(t)
	path := filepath.Join(src.Root, "Book.zip")
	writeLegacy(t, path, oldEntry{"page/1.png", coverPNG(t, 20, 30), zip.Deflate})
	gid := groupedLocalBook(t, s, src, "Book.zip")
	writeLegacy(t, filepath.Join(s.Settings().Kavita, ordinary),
		oldEntry{"ComicInfo.xml", "<ComicInfo><Gid>" + gid + "</Gid></ComicInfo>", zip.Store},
		oldEntry{"1.png", coverPNG(t, 16, 10), zip.Store})
	editPack(t, s, "UPDATE manga SET packed_path=?", ordinary)
	before := readBytes(t, path)
	checkCover(t, s.Cover(gid), 20, 30)
	plan, err := s.PreviewLocalRemoval(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
		t.Fatal(err)
	}
	checkCover(t, s.Cover(gid), 16, 10)
	if !bytes.Equal(before, readBytes(t, path)) {
		t.Fatal("浏览封面改变了本地 ZIP")
	}
}

func TestCoverFallsBackToRegisteredArchive(t *testing.T) {
	s, p := packSetup(t) // 下载目录中的 jpg 不是有效图片。
	editPack(t, s, "UPDATE manga SET packed_path=?", ordinary)
	old, next := filepath.Join(p.Kavita, ordinary), t.TempDir()
	xml := oldEntry{"ComicInfo.xml", priorXML, zip.Deflate}
	page := oldEntry{"1.png", coverPNG(t, 22, 33), zip.Store}
	writeLegacy(t, old, xml, page)
	writeLegacy(t, filepath.Join(next, ordinary), xml, oldEntry{"1.png", coverPNG(t, 18, 12), zip.Store})
	s = switchArchiveRoot(t, s, next)
	before := readBytes(t, old)
	checkCover(t, s.Cover("ehv:42"), 22, 33)
	editPack(t, s, "UPDATE manga SET source_path=''")
	checkCover(t, s.Cover("ehv:42"), 22, 33)
	if !bytes.Equal(before, readBytes(t, old)) {
		t.Fatal("浏览封面改变了旧包")
	}
	for _, data := range []string{"<ComicInfo/>", "<ComicInfo><Gid>ehv:99</Gid></ComicInfo>"} {
		writeLegacy(t, old, oldEntry{"ComicInfo.xml", data, zip.Store}, page)
		if s.Cover("ehv:42") != "" {
			t.Errorf("不应展示编号缺失或不匹配的封面 %s", data)
		}
	}
}

func TestCoverRejectsArchiveOutsideLibrary(t *testing.T) {
	s, p := rebuildSetup(t, "../outside/Book.cbz")
	outside := filepath.Join(filepath.Dir(p.Kavita), "outside")
	writeLegacy(t, filepath.Join(outside, "Book.cbz"),
		oldEntry{"ComicInfo.xml", priorXML, zip.Store}, oldEntry{"1.png", coverPNG(t, 8, 12), zip.Store})
	if err := os.MkdirAll(p.Kavita, 0700); err != nil {
		t.Fatal(err)
	}
	if s.Cover("ehv:42") != "" {
		t.Error("不应读取书库外的 CBZ")
	}
	galleryLink(t, outside, filepath.Join(p.Kavita, "Artist"))
	editPack(t, s, "UPDATE manga SET packed_path=?", ordinary)
	if s.Cover("ehv:42") != "" {
		t.Error("不应通过目录链接读取书库外的 CBZ")
	}
}
