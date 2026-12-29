package library_test

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/pagecodec"
)

// Compare with individually encoded pages, including a small page behind a
// slower one and a final page that must be written before the ZIP is closed.
func mixedWebPPages(t *testing.T, n int) (input, want []oldEntry) {
	t.Helper()
	page := func(name, output string, w, h int) {
		data := coverPNG(t, w+n, h)
		encoded, err := pagecodec.Convert([]byte(data))
		if err != nil || encoded.Extension != ".webp" || encoded.Warning != "" {
			t.Fatal(name, encoded.Warning, err)
		}
		input = append(input, oldEntry{name, data, zip.Deflate})
		want = append(want, oldEntry{output, string(encoded.Data), zip.Store})
	}
	keep := func(name, output, data string) {
		input = append(input, oldEntry{name, data, zip.Deflate})
		want = append(want, oldEntry{output, data, zip.Store})
	}
	page("1.png", "0001.webp", 512, 384)
	page("2.png", "0002.webp", 7, 5)
	keep("3.txt", "3.txt", "笔记")
	page("4.png", "0003.webp", 320, 240)
	keep("5.jpg", "0004.png", coverPNG(t, 16384+n, 1))
	keep("6.png", "0005.webp", string(webPPicture(t)))
	keep("7.jpg", "0006.png", coverPNG(t, 1, 16384+n))
	page("10.png", "0007.webp", 31, 17)
	return input, want
}

func TestWebPParallelBatchKeepsEachBooksPagesInOrder(t *testing.T) {
	root := t.TempDir()
	p := library.Paths{Database: filepath.Join(root, "work.db"), Download: filepath.Join(root, "下载"), Kavita: filepath.Join(root, "书库")}
	gids := []string{"ehv:1", "ehv:2"}
	titles := []string{"春", "夏"}
	var want [2][]oldEntry
	for i, title := range titles {
		dir := filepath.Join(p.Download, title)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		input, expected := mixedWebPPages(t, i)
		want[i] = expected
		for _, entry := range input {
			if err := os.WriteFile(filepath.Join(dir, entry.name), []byte(entry.data), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	s := scanLibrary(t, p)
	for i, title := range titles {
		editPack(t, s, "INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at) VALUES(?,?,?,'画师','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", gids[i], title, filepath.Join(p.Download, title))
	}
	id, err := s.StartBatchPack(gids)
	if err != nil {
		t.Fatal(err)
	}
	r := awaitPack(t, s, id)
	if r.Success != 2 || len(r.Warnings) != 2 {
		t.Fatal(r)
	}
	for i, gid := range gids {
		warning := r.Warnings[i]
		if !strings.HasPrefix(warning, gid+"：第 4 页 5.jpg ") || !strings.Contains(warning, "，第 6 页 7.jpg ") || strings.Count(warning, "已保留原图") != 2 {
			t.Errorf("%s 回退页序错误：%s", gid, warning)
		}
		checkLocalCBZ(t, filepath.Join(p.Kavita, "画师", titles[i]+".cbz"), gid, want[i]...)
	}
}

func TestWebPParallelConversionKeepsArchiveOrder(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ordinary)
	input, want := mixedWebPPages(t, 0)
	input[0].name = "20.png" // ZIP order differs from filename order.
	writeLegacy(t, path, append([]oldEntry{{"ComicInfo.xml", currentXML, zip.Store}}, input...)...)
	s := emptyTargetLibrary(t, root)
	if r := targetScan(t, s); r.Verified != 1 {
		t.Fatal(r)
	}
	id, _ := webPInventory(t, s)
	backup := t.TempDir()
	out := runScan(t, s, "webp_convert", func() (string, error) {
		return s.StartWebPConversion(id, []string{"ehv:42"}, backup)
	})
	r := out.Result
	if r == nil || r.Success != 1 || r.WebP == nil || r.WebP.RetainedPages != 2 || len(r.Warnings) != 2 {
		t.Fatal(out, r)
	}
	if !strings.Contains(r.Warnings[0], "第 4 页 5.jpg ") || !strings.Contains(r.Warnings[1], "第 6 页 7.jpg ") {
		t.Errorf("回退页序错误：%v", r.Warnings)
	}
	checkLocalCBZ(t, path, "ehv:42", want...)
}

func TestWebPParallelFailureNamesTheBrokenPage(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ordinary)
	// Reading the attachment forces the writer to collect earlier pages.
	// Its name must not replace the damaged page's name in the error.
	writeLegacy(t, path,
		oldEntry{"ComicInfo.xml", currentXML, zip.Store},
		oldEntry{"01.png", coverPNG(t, 130, 90), zip.Store},
		oldEntry{"broken.jpg", "\xff\xd8\xff", zip.Store},
		oldEntry{"03.png", coverPNG(t, 40, 30), zip.Store},
		oldEntry{"later.txt", "笔记", zip.Store})
	before := readBytes(t, path)
	s := emptyTargetLibrary(t, root)
	if r := targetScan(t, s); r.Verified != 1 {
		t.Fatal(r)
	}
	id, _ := webPInventory(t, s)
	for range 2 {
		out := runScan(t, s, "webp_trial", func() (string, error) {
			return s.StartWebPTrial(id, []string{"ehv:42"})
		})
		r := out.Result
		if r == nil || r.Failed != 1 || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "第 2 页 broken.jpg") ||
			strings.Contains(r.Errors[0], "later.txt") || strings.Contains(r.Errors[0], "03.png") {
			t.Fatal(out, r)
		}
		if !bytes.Equal(before, readBytes(t, path)) {
			t.Fatal("试转失败改变原包")
		}
	}
}

func TestWebPParallelLocalReportsBrokenPageOnce(t *testing.T) {
	s, src := newLocalSource(t)
	dir := filepath.Join(src.Root, "本地")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.jpg"), []byte("\xff\xd8\xff"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2.webp"), webPPicture(t), 0600); err != nil {
		t.Fatal(err)
	}
	gid := groupedLocalBook(t, s, src, "本地")
	if _, err := s.Pack(gid); err == nil || strings.Count(err.Error(), "第 1 页 1.jpg") != 1 {
		t.Fatal("本地目录应只报告一次坏页", err)
	}
}
