package library_test

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func groupedLocalBook(t *testing.T, s *library.Service, src local.Source, rel string) string {
	t.Helper()
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: rel, Action: "import"})
	page, err := s.List(1)
	if err != nil || page.Total != 1 {
		t.Fatal(page, err)
	}
	gid := page.Items[0].GID
	folder := "精选"
	if err := s.MoveManga(gid, library.MangaMove{TargetFolder: &folder}); err != nil {
		t.Fatal(err)
	}
	return gid
}

func checkLocalCBZ(t *testing.T, archive, gid string, want ...oldEntry) {
	t.Helper()
	z, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != len(want)+1 || z.File[0].Name != "ComicInfo.xml" {
		t.Fatalf("条目错误：%+v", z.File)
	}
	for i, entry := range z.File {
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if !strings.Contains(string(data), "<Gid>"+gid+"</Gid>") {
				t.Errorf("缺少编号：%s", data)
			}
			continue
		}
		if entry.Name != want[i-1].name || string(data) != want[i-1].data {
			t.Errorf("第 %d 页 = %s %q", i, entry.Name, data)
		}
	}
}

func TestPackLocalImagesInReadingOrder(t *testing.T) {
	for _, kind := range []string{"zip", "merge", "dir"} {
		t.Run(kind, func(t *testing.T) {
			s, src := newLocalSource(t, local.Rule{Path: "四季", Merge: kind == "merge"})
			pages := []oldEntry{{"10.jpg", "十", zip.Deflate}, {"2.jpg", "二", zip.Store}, {"说明.txt", "附件", zip.Store}, {"__MACOSX/2.jpg", "残留", zip.Store}, {"ComicInfo.xml", "<ComicInfo><Gid>ehv:42</Gid></ComicInfo>", zip.Store}, {".cover.jpg", "隐藏", zip.Store}}
			want := []oldEntry{{"2.jpg", "二", zip.Store}, {"10.jpg", "十", zip.Store}}
			if kind != "dir" {
				pages = append(pages, oldEntry{"章10/1.png", "末", zip.Store}, oldEntry{"章2/1.png", "中", zip.Store})
				want = []oldEntry{{"0001.jpg", "二", zip.Store}, {"0002.jpg", "十", zip.Store}, {"0003.png", "中", zip.Store}, {"0004.png", "末", zip.Store}}
			}
			rel := "四季"
			if kind == "zip" {
				rel += ".zip"
				writeLegacy(t, filepath.Join(src.Root, rel), pages...)
			} else {
				for _, p := range pages {
					path := filepath.Join(src.Root, rel, p.name)
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(p.data), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			gid := groupedLocalBook(t, s, src, rel)
			result, err := s.Pack(gid)
			if err != nil || result.Rebuild || result.Pages != len(want) {
				t.Fatal(result, err)
			}
			dest := filepath.Join(s.Settings().Kavita, result.Path)
			checkLocalCBZ(t, dest, gid, want...)
			if kind == "zip" {
				saved := readBytes(t, dest)
				writeLegacy(t, filepath.Join(src.Root, rel), oldEntry{"1.jpg", "新版", zip.Store})
				if _, err := s.Pack(gid); err == nil || !bytes.Equal(saved, readBytes(t, dest)) {
					t.Fatalf("待确认换图不应覆盖旧包：%v", err)
				}
			}
		})
	}
}

func TestLocalTargetRecoveryAndRemovalUseProjectedPages(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "甲"})
	archive := filepath.Join(src.Root, "四季.zip")
	writeLegacy(t, archive, oldEntry{"春/1.jpg", "首", zip.Store}, oldEntry{"秋/1.jpg", "末", zip.Store}, oldEntry{"附件.txt", "说明", zip.Store})
	gid := groupedLocalBook(t, s, src, "四季.zip")
	result, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareRemoval(gid)
	if err != nil || plan.Warning != "" || plan.Path != filepath.Join(s.Settings().Kavita, result.Path) {
		t.Fatalf("扁平化后的页序和名称应能重新核对：%+v %v", plan, err)
	}
	recovered := emptyTargetLibrary(t, s.Settings().Kavita)
	if got := targetScan(t, recovered); got.New != 1 || got.Verified != 1 {
		t.Fatalf("目标恢复失败：%+v", got)
	}
	d, err := recovered.Detail(gid)
	if err != nil || d.Status != "packed" || d.SourcePath != "" || d.PackedPath != result.Path || d.FinalTitle != "四季" || len(d.Tags) != 1 || d.Tags[0].Name != "甲" {
		t.Fatal(d, err)
	}
	if _, err := recovered.SaveManga(gid, library.MangaEdit{Notes: new("笔记")}); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := recovered.Pack(gid)
	if err != nil || !rebuilt.Rebuild || rebuilt.Pages != 2 {
		t.Fatal(rebuilt, err)
	}
	checkLocalCBZ(t, plan.Path, gid, oldEntry{"0001.jpg", "首", zip.Store}, oldEntry{"0002.jpg", "末", zip.Store})
	if removal, err := recovered.PrepareRemoval(gid); err != nil || removal.Warning == "" {
		t.Fatalf("无源应提示风险：%+v %v", removal, err)
	}
}

func TestLocalReplacementRequiresConfirmationAndNewPack(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "四季", "原版")
	gid := groupedLocalBook(t, s, src, "四季")
	r, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Settings().Kavita, r.Path)
	before := readBytes(t, path)
	localPage(t, src.Root, "四季", "新版")
	if _, err := s.SaveManga(gid, library.MangaEdit{Notes: new("内容待重打")}); err != nil {
		t.Fatal(err)
	}
	for _, start := range []func() (string, error){s.StartPackAll, func() (string, error) { return s.StartBatchPack([]string{gid}) }} {
		id, err := start()
		if err != nil {
			t.Fatal(err)
		}
		if got := awaitPack(t, s, id); got.Success != 0 || got.Failed != 1 || !bytes.Equal(before, readBytes(t, path)) {
			t.Fatalf("未经确认的换图被批量打包：%+v", got)
		}
	}
	if _, err := s.SaveManga(gid, library.MangaEdit{Notes: new("")}); err != nil {
		t.Fatal(err)
	}
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "四季", Action: "replace", GID: gid})
	if got := targetScan(t, s); got.Verified != 0 || got.RestoredPacked != 0 || got.Review != 1 {
		t.Fatalf("旧包被误认成新版：%+v", got)
	}
	d, err := s.Detail(gid)
	if err != nil || d.Status != "organized" || d.PackedPath != r.Path || !bytes.Equal(before, readBytes(t, path)) {
		t.Fatal(d, err)
	}
	if got, err := s.Pack(gid); err != nil || got.Path != r.Path || got.Rebuild {
		t.Fatal(got, err)
	}
	checkLocalCBZ(t, path, gid, oldEntry{"01.jpg", "新版", zip.Store})
	if got := targetScan(t, s); got.Verified != 1 {
		t.Fatal(got)
	}
}

func TestLocalPackRefusesChangedRegisteredArchive(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "书", "原页")
	gid := groupedLocalBook(t, s, src, "书")
	r, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Settings().Kavita, r.Path)
	other := priorCBZ(t, s.Settings().Kavita, r.Path, gid)
	if _, err := s.Pack(gid); err == nil || !bytes.Equal(other, readBytes(t, path)) {
		t.Fatalf("同编号但内容不同的包不应被覆盖：%v", err)
	}
	if _, err := s.PrepareRemoval(gid); err == nil {
		t.Fatal("同编号但内容不同的包不应允许移除")
	}
}

func TestLocalReattachByImagesAfterArchiveOnlyRecovery(t *testing.T) {
	s, src := newLocalSource(t)
	writeLegacy(t, filepath.Join(src.Root, "原件.zip"), oldEntry{"章1/1.jpg", "甲", zip.Store}, oldEntry{"章2/1.jpg", "乙", zip.Store})
	gid := groupedLocalBook(t, s, src, "原件.zip")
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	recovered := emptyTargetLibrary(t, s.Settings().Kavita)
	if got := targetScan(t, recovered); got.New != 1 {
		t.Fatal(got)
	}
	root := t.TempDir()
	for name, data := range map[string]string{"2.jpg": "甲", "10.jpg": "乙"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	moved, err := recovered.SaveLocalSource(local.Source{Name: "新盘", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, recovered, moved)
	if len(p.Items) != 1 || p.Items[0].State != "reconnect" || p.Items[0].GID != gid {
		t.Fatalf("同页序改名后未能接回：%+v", p)
	}
	applyLocal(t, recovered, moved, p, library.LocalChoice{Path: ".", Action: "reconnect", GID: gid})
	r, err := recovered.Pack(gid)
	if err != nil || r.Rebuild {
		t.Fatal(r, err)
	}
	checkLocalCBZ(t, filepath.Join(s.Settings().Kavita, r.Path), gid, oldEntry{"2.jpg", "甲", zip.Store}, oldEntry{"10.jpg", "乙", zip.Store})
	bin := filepath.Join(t.TempDir(), "回收.cbz")
	library.UseTrash(recovered, func(path string) (string, error) { return bin, os.Rename(path, bin) })
	if removal := removeConfirmed(t, recovered, gid); removal.Warning != "" {
		t.Fatal(removal)
	}
	if d, err := recovered.Detail(gid); err != nil || d.PackedPath != "" || d.SourcePath != root || d.Status != "organized" {
		t.Fatal(d, err)
	}
	if string(readBytes(t, filepath.Join(root, "2.jpg"))) != "甲" {
		t.Fatal("移除目标包改变了原件")
	}
}
