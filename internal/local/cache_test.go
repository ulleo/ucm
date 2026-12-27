package local

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPreviewReusesOnlyUnchangedOriginals(t *testing.T) {
	src := Source{ID: "test", Root: t.TempDir(), Rules: []Rule{{Path: "本", Merge: true}}}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	name := func(rel string) string { return filepath.Join(src.Root, rel) }
	write := func(rel, data string) {
		t.Helper()
		check(os.MkdirAll(filepath.Dir(name(rel)), 0700))
		check(os.WriteFile(name(rel), []byte(data), 0600))
	}
	archive := func(first string) string {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		for i, data := range []string{first, "second"} {
			w, err := z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%d/1.jpg", i), Method: zip.Store})
			check(err)
			_, err = w.Write([]byte(data))
			check(err)
		}
		check(z.Close())
		return buf.String()
	}
	write("本/一/1.jpg", "aaaa")
	write("本/二/1.jpg", "bbbb")
	write("本/ComicInfo.xml", "<ComicInfo><Title>旧名</Title></ComicInfo>")
	write("另一本.zip", archive("first"))
	// Let the initial files age beyond the whole-second race window.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second + 10*time.Millisecond)))
	initial, cache, err := ScanForPreview(src, nil)
	check(err)
	if len(initial.Items) != 2 || len(initial.Gaps) != 0 {
		t.Fatal(initial)
	}
	// Determine the expectation independently of the cache being tested.
	f, err := os.Open(name("本/一/1.jpg"))
	check(err)
	_, usable := versionOf(f, time.Now().Unix())
	check(f.Close())
	if usable && (len(cache.images) != 2 || len(cache.archives) != 1) {
		t.Fatal("支持文件版本的卷未缓存全部原件")
	}
	if !usable {
		t.Log("临时卷无法可靠判断文件版本，验证完整复读")
	}
	verify := func(saved *PreviewCache, want int) Inventory {
		t.Helper()
		var last string
		got, err := saved.Recheck(src, func(_, _ int, msg string) { last = msg })
		check(err)
		full, err := Scan(src)
		check(err)
		if !reflect.DeepEqual(got, full) {
			t.Fatalf("与完整扫描不符，复核 %+v，完整 %+v", got, full)
		}
		if !usable {
			want = 0
		}
		if want > 0 && !strings.Contains(last, fmt.Sprintf("复用 %d 页", want)) || want == 0 && strings.Contains(last, "复用") {
			t.Fatalf("应复用 %d 页，进度 %s", want, last)
		}
		return got
	}
	if !reflect.DeepEqual(verify(cache, 4), initial) {
		t.Fatal("预览改变了候选")
	}
	// Simulate unchanged file attributes but different directory listings.
	// Neither a reordered ZIP nor a new attachment changes page projection.
	if usable {
		old := cache.archives["另一本.zip"]
		data := archive("first")
		z, err := zip.NewReader(strings.NewReader(data), int64(len(data)))
		check(err)
		for _, entries := range [][]*zip.File{
			{z.File[1], z.File[0]},
			{z.File[0], z.File[1], {FileHeader: zip.FileHeader{Name: "note.txt"}}},
		} {
			other := old
			other.directory = directoryDigest(&zip.Reader{File: entries})
			cache.archives["另一本.zip"] = other
			verify(cache, 2)
		}
		cache.archives["另一本.zip"] = old
	}
	verify(nil, 0)
	src.ID = "另一个来源"
	verify(cache, 0)
	src.ID = "test"
	write("本/ComicInfo.xml", "<ComicInfo><Title>新名</Title></ComicInfo>")
	if reflect.DeepEqual(verify(cache, 4), initial) {
		t.Fatal("未更新资料")
	}
	write("本/一/0.png", "new")
	verify(cache, 4)
	check(os.Rename(name("本/一/0.png"), name("本/一/.old")))
	verify(cache, 4)
	replace := func(rel, data string, rename bool) {
		t.Helper()
		// Windows may defer an os.Stat path lookup for SameFile until after the rename.
		file, err := os.Open(name(rel))
		check(err)
		old, err := file.Stat()
		check(file.Close())
		check(err)
		if rename {
			write(".tmp", data)
			check(os.Rename(name(".tmp"), name(rel)))
		} else {
			write(rel, data)
		}
		check(os.Chtimes(name(rel), old.ModTime(), old.ModTime()))
		info, err := os.Stat(name(rel))
		check(err)
		if old.Size() != info.Size() || !info.ModTime().Equal(old.ModTime()) || os.SameFile(old, info) == rename {
			t.Fatal("样本未能模拟等长同时间替换")
		}
	}
	replace("本/一/1.jpg", "cccc", false)
	verify(cache, 3)
	replace("另一本.zip", archive("other"), true)
	verify(cache, 1)
	// Changing only stored image bytes leaves the central directory intact.
	replace("另一本.zip", strings.Replace(archive("first"), "first", "wrong", 1), false)
	got := verify(cache, 1)
	if len(got.Gaps) != 1 || !got.Gaps[0].ZIP || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "CRC") {
		t.Fatal(got)
	}
	check(os.Rename(name("本/二/1.jpg"), name("本/二/2.jpg")))
	verify(cache, 0)
}

func TestRecheckDoesNotReuseAfterRootReplacement(t *testing.T) {
	dir := t.TempDir()
	src := Source{Root: filepath.Join(dir, "root")}
	for _, name := range []string{"root", "next"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	_, cache, err := ScanForPreview(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src.Root, filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "next"), src.Root); err != nil {
		t.Fatal(err)
	}
	s := scanner{reuse: cache}
	if _, err := s.scan(src, nil); err != nil || s.reuse != nil {
		t.Fatal("根目录身份变化仍复用", err)
	}
}
