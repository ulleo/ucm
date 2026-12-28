package library_test

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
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
			legacyPacking(t, s)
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
	root, err := filepath.EvalSymlinks(s.Settings().Kavita)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareRemoval(gid)
	if err != nil || plan.Warning != "" || plan.Path != filepath.Join(root, result.Path) {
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
	legacyPacking(t, s)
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
	// 延迟外键约束在新版已发布、提交入库登记时触发。
	editPack(t, s, `CREATE TABLE fault(gid REFERENCES manga(gid) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER reject AFTER UPDATE ON manga WHEN NEW.status='packed'
 BEGIN INSERT INTO fault VALUES('missing'); END;`)
	if _, err := s.Pack(gid); err == nil || !strings.Contains(err.Error(), r.Path) {
		t.Fatalf("提交失败后未提示恢复路径：%v", err)
	}
	s = desktop(t, filepath.Dir(s.Settings().Database))
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "DROP TRIGGER reject")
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

func TestLocalBatchReplacementKeepsEachPackedBook(t *testing.T) {
	s, src := newLocalSource(t)
	legacyPacking(t, s)
	localPage(t, src.Root, "春", "春原版")
	localPage(t, src.Root, "夏", "夏原版")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "import"}, library.LocalChoice{Path: "夏", Action: "import"})
	series, err := s.CreateSeries(library.NewSeries{Name: "四季", TargetFolder: "精选"})
	if err != nil {
		t.Fatal(err)
	}
	chapters := map[string]string{"春": "1", "夏": "2-3"}
	paths := map[string]string{}
	var choices []library.LocalChoice
	for _, c := range localPreview(t, s, src).Items {
		name, gid := c.Item.Path, c.GID
		edit := library.MangaEdit{Notes: new(name + "备注"), Tags: []library.TagKey{{Namespace: "artist", Name: name + "作者"}}}
		if _, err := s.SaveManga(gid, edit); err != nil {
			t.Fatal(err)
		}
		if err := s.MoveManga(gid, library.MangaMove{TargetFolder: new(name + "分组")}); err != nil {
			t.Fatal(err)
		}
		if err := s.AddSeriesMembers(series, []library.SeriesEdit{{GID: gid, Chapter: new(chapters[name])}}); err != nil {
			t.Fatal(err)
		}
		packed, err := s.Pack(gid)
		if err != nil {
			t.Fatal(err)
		}
		paths[gid] = packed.Path
		choices = append(choices, library.LocalChoice{Path: name, GID: gid, Action: "replace"})
		localPage(t, src.Root, name, name+"新版")
	}
	if len(paths) != 2 {
		t.Fatal(paths)
	}
	preview := localPreview(t, s, src)
	applyLocal(t, s, src, preview)
	for gid, path := range paths {
		if d, err := s.Detail(gid); err != nil || d.Status != "packed" || d.PackedPath != path {
			t.Fatalf("暂不处理改变了入库记录：%+v %v", d, err)
		}
	}
	for i, status := range []string{"pending", "error"} {
		if _, err := s.SaveManga(choices[i].GID, library.MangaEdit{Status: &status}); err != nil {
			t.Fatal(err)
		}
	}
	applyLocal(t, s, src, localPreview(t, s, src), choices...)
	for _, choice := range choices {
		name, gid := choice.Path, choice.GID
		d, err := s.Detail(gid)
		if err != nil || d.Status != "organized" || d.PackedPath != paths[gid] || d.SourcePath != filepath.Join(src.Root, name) ||
			d.Notes != name+"备注" || d.TargetFolder != name+"分组" || len(d.Tags) != 1 || d.Tags[0].Name != name+"作者" || d.Tags[0].Origin != "manual" ||
			len(d.Series) != 1 || d.Series[0].ID != series || d.Series[0].Chapter != chapters[name] {
			t.Fatalf("%s 换版后资料或入库登记有误：%+v %v", gid, d, err)
		}
		path := filepath.Join(s.Settings().Kavita, paths[gid])
		checkLocalCBZ(t, path, gid, oldEntry{"01.jpg", name + "原版", zip.Store})
		if packed, err := s.Pack(gid); err != nil || packed.Rebuild || packed.Path != paths[gid] {
			t.Fatal(packed, err)
		}
		checkLocalCBZ(t, path, gid, oldEntry{"01.jpg", name + "新版", zip.Store})
	}
}

func TestLocalImportAtOccupiedPathPreservesRegisteredBook(t *testing.T) {
	s, src := newLocalSource(t)
	legacyPacking(t, s)
	localPage(t, src.Root, "原件", "旧作")
	gid := groupedLocalBook(t, s, src, "原件")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Settings().Kavita, packed.Path)
	before := readBytes(t, path)
	localPage(t, src.Root, "原件", "另一部")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "原件", Action: "import", GID: gid})
	old, err := s.Detail(gid)
	if err != nil || old.SourcePath != "" || old.TargetFolder != "精选" || old.PackedPath != packed.Path || !bytes.Equal(before, readBytes(t, path)) {
		t.Fatalf("另建新书改变了旧作或旧包：%+v %v", old, err)
	}
	preview := localPreview(t, s, src)
	if len(preview.Items) != 1 || preview.Items[0].GID == gid {
		t.Fatal(preview)
	}
	book, err := s.Detail(preview.Items[0].GID)
	if err != nil || book.Status != "pending" || book.SourcePath != filepath.Join(src.Root, "原件") || book.TargetFolder != "" || book.PackedPath != "" {
		t.Fatal(book, err)
	}
	if rebuilt, err := s.Pack(gid); err != nil || !rebuilt.Rebuild {
		t.Fatal(rebuilt, err)
	}
	checkLocalCBZ(t, path, gid, oldEntry{"01.jpg", "旧作", zip.Store})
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
	legacyPacking(t, recovered)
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

func TestLocalDetachedReplacementMustReconnectBeforeRepack(t *testing.T) {
	for _, detach := range []string{"移除来源", "同址另建新书"} {
		t.Run(detach, func(t *testing.T) {
			s, src := newLocalSource(t)
			legacyPacking(t, s)
			localPage(t, src.Root, "书", "原版")
			gid := groupedLocalBook(t, s, src, "书")
			packed, err := s.Pack(gid)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(s.Settings().Kavita, packed.Path)
			before := readBytes(t, path)
			localPage(t, src.Root, "书", "新版")
			applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "书", Action: "replace", GID: gid})
			if detach == "移除来源" {
				plan, err := s.PreviewLocalRemoval(src.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
					t.Fatal(err)
				}
			} else {
				localPage(t, src.Root, "书", "另一本")
				applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "书", Action: "import", GID: gid})
			}
			if got := targetScan(t, s); got.Verified != 0 || got.RestoredPacked != 0 || got.Review != 1 {
				t.Errorf("解除关联后旧包被误认成新版：%+v", got)
			}
			if _, err := s.Pack(gid); err == nil {
				t.Error("用未换版的旧包重建了新版")
			}
			d, err := s.Detail(gid)
			if err != nil || d.SourcePath != "" || d.Status != "organized" || d.PackedPath != packed.Path || !bytes.Equal(before, readBytes(t, path)) {
				t.Errorf("旧包或登记发生变化：%+v %v", d, err)
			}

			next, err := s.SaveLocalSource(local.Source{Name: "新盘", Root: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			localPage(t, next.Root, "书", "新版")
			p := localPreview(t, s, next)
			if len(p.Items) != 1 || p.Items[0].State != "reconnect" || p.Items[0].GID != gid {
				t.Fatal(p)
			}
			applyLocal(t, s, next, p, library.LocalChoice{Path: "书", Action: "reconnect", GID: gid})
			id, err := s.StartPackAll()
			if err != nil {
				t.Fatal(err)
			}
			if got := awaitPack(t, s, id); got.Success != 1 || got.Failed != 0 {
				t.Fatalf("接回后全库打包未写入新版：%+v", got)
			}
			checkLocalCBZ(t, path, gid, oldEntry{"01.jpg", "新版", zip.Store})
		})
	}
}

func TestLocalPackChecksRegisteredPagesEvenWithMatchingDescription(t *testing.T) {
	for _, mode := range []string{"全库", "单本"} {
		t.Run(mode, func(t *testing.T) {
			s, src := newLocalSource(t)
			localPage(t, src.Root, "书", "原版")
			gid := groupedLocalBook(t, s, src, "书")
			r, err := s.Pack(gid)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(s.Settings().Kavita, r.Path)
			z, err := zip.OpenReader(path)
			if err != nil {
				t.Fatal(err)
			}
			xml, err := fs.ReadFile(z, "ComicInfo.xml")
			z.Close()
			if err != nil {
				t.Fatal(err)
			}
			writeLegacy(t, path, oldEntry{"ComicInfo.xml", string(xml), zip.Store}, oldEntry{"01.jpg", "换页", zip.Store})
			before := readBytes(t, path)
			if mode == "全库" {
				id, err := s.StartPackAll()
				if err != nil {
					t.Fatal(err)
				}
				if got := awaitPack(t, s, id); got.Failed != 1 || got.Skipped != 0 {
					t.Errorf("换页后未报告入库冲突：%+v", got)
				}
			} else if _, err := s.Pack(gid); err == nil {
				t.Error("覆盖了内容已变的登记包")
			}
			d, err := s.Detail(gid)
			if err != nil || d.Status != "organized" || d.PackedPath != r.Path || !bytes.Equal(before, readBytes(t, path)) {
				t.Fatalf("换页后应保留旧件和登记并等待重打：%+v %v", d, err)
			}
		})
	}
}

func TestLocalTargetRecoveryDistinguishesLiteralAndTranslatedTags(t *testing.T) {
	const artist = "Jane (edition: limited)"
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: artist})
	localPage(t, src.Root, "书", "图片")
	gid := groupedLocalBook(t, s, src, "书")
	keys := []library.TagKey{
		{Namespace: "artist", Name: artist},
		{Namespace: "tag", Name: "Alice(female:snow)"},
		{Namespace: "female", Name: "snow"},
		{Namespace: "tag", Name: `100%3A, "Jane" (artist:foo)`},
		{Namespace: "character", Name: "ice"},
	}
	if _, err := s.SaveManga(gid, library.MangaEdit{Tags: keys}); err != nil {
		t.Fatal(err)
	}
	// The first translation used to serialize identically to the literal Alice tag.
	displays := map[string]string{"female": "tag:Alice", "character": "100%3A:冰"}
	for ns, display := range displays {
		defs, err := s.TagDefinitions(ns)
		if err != nil || len(defs) != 1 {
			t.Fatal(defs, err)
		}
		if _, err := s.UpdateTagDefinition(defs[0].ID, &display); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	recovered := emptyTargetLibrary(t, s.Settings().Kavita)
	if got := targetScan(t, recovered); got.New != 1 || got.Verified != 1 || got.Review != 0 {
		t.Fatal(got)
	}
	d, err := recovered.Detail(gid)
	if err != nil || len(d.Tags) != len(keys) {
		t.Fatal(d, err)
	}
	for _, key := range keys {
		if p, err := recovered.SearchByTag(1, key, "packed"); err != nil || p.Total != 1 || p.Items[0].GID != gid {
			t.Fatal(key, d.Tags, err)
		}
	}
	for _, tag := range d.Tags {
		if tag.DisplayName != displays[tag.Namespace] {
			t.Fatal(tag)
		}
	}
}

func TestLocalTargetRecoveryRequiresReviewForAmbiguousLegacyTags(t *testing.T) {
	const xml = `<?xml version='1.0' encoding='utf-8'?>
<ComicInfo>
  <Title>书</Title>
  <Series>书</Series>
  <Volume>1</Volume>
  <Tags>tag:Alice(female:snow)</Tags>
  <Gid>local:00000000-0000-4000-8000-000000000000</Gid>
</ComicInfo>`
	for _, raw := range []string{"tag:Alice(female:snow)", "评分(个人):推荐"} {
		root := t.TempDir()
		doc := strings.Replace(xml, "tag:Alice(female:snow)", raw, 1)
		writeLegacy(t, filepath.Join(root, "精选/书.cbz"), oldEntry{"ComicInfo.xml", doc, zip.Store}, oldEntry{"01.jpg", "图片", zip.Store})
		if got := targetScan(t, emptyTargetLibrary(t, root)); got.New != 0 || got.Verified != 0 || got.Review != 1 {
			t.Fatal("不能猜测旧包中有歧义的标签", raw, got)
		}
	}
}

func TestLocalTargetRecoveryKeepsCommasInIndividualTagNames(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Children: "artist", Group: `Studio "2", West`})
	const rel = "Doe, Jane/书"
	localPage(t, src.Root, rel, "图片")
	gid := groupedLocalBook(t, s, src, rel)
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	recovered := emptyTargetLibrary(t, s.Settings().Kavita)
	if got := targetScan(t, recovered); got.New != 1 || got.Verified != 1 || got.Review != 0 {
		t.Fatal(got)
	}
	d, err := recovered.Detail(gid)
	if err != nil || len(d.Tags) != 2 || d.Tags[0].Namespace != "artist" || d.Tags[0].Name != "Doe, Jane" ||
		d.Tags[1].Namespace != "group" || d.Tags[1].Name != `Studio "2", West` {
		t.Fatal(d, err)
	}
}

func TestLocalTargetRecoveryKeepsParenthesesInTagNamespaces(t *testing.T) {
	s, src := newLocalSource(t)
	const xml = "<ComicInfo><Tags>评分(个人):推荐</Tags></ComicInfo>"
	writeLegacy(t, filepath.Join(src.Root, "书.zip"), oldEntry{"1.jpg", "图", 0}, oldEntry{"ComicInfo.xml", xml, 0})
	gid := groupedLocalBook(t, s, src, "书.zip")
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	recovered := emptyTargetLibrary(t, s.Settings().Kavita)
	if got := targetScan(t, recovered); got.New != 1 || got.Verified != 1 || got.Review != 0 {
		t.Fatal(got)
	}
	d, err := recovered.Detail(gid)
	if err != nil || len(d.Tags) != 1 || d.Tags[0].Namespace != "评分(个人)" || d.Tags[0].Name != "推荐" {
		t.Fatal(d, err)
	}
}
