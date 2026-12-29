package acceptance_test

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
	"golang.org/x/image/webp"
)

func TestFourSeasonsWebP(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	originals := filepath.Join(root, "originals")
	downloads := filepath.Join(originals, "downloads")
	localRoot := filepath.Join(originals, "local")
	// Give each page a distinct translucent pixel so renaming alone can't pass.
	page := func(id byte) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		img.SetNRGBA(0, 0, color.NRGBA{R: id, A: 128})
		var data bytes.Buffer
		check(t, png.Encode(&data, img))
		return data.Bytes()
	}
	for name, data := range map[string][]byte{
		"downloads/102-春/2.png": page(1), "downloads/102-春/10.jpg": page(2),
		"downloads/102-春/5.txt": []byte("附录"), "downloads/102-春/COMICINFO.xml": []byte("旧描述"),
		"local/冬/2.jpg": page(5), "local/冬/2.png": page(6),
		"local/合订/10.png": page(7), "local/合订/2/1.png": page(8), "local/合订/10/1.png": page(9),
	} {
		path := filepath.Join(originals, name)
		check(t, os.MkdirAll(filepath.Dir(path), 0700))
		check(t, os.WriteFile(path, data, 0600))
	}
	writeArchive(t, filepath.Join(localRoot, "夏秋.zip"), []entry{
		{"第3章/1.png", page(4)}, {"第2章/1.png", page(3)}, {"说明.txt", []byte("本地附件")},
	})
	pristine := hashes(t, originals)
	defer func() {
		if !maps.Equal(pristine, hashes(t, originals)) {
			t.Error("原件被修改")
		}
	}()

	shelf := filepath.Join(root, "work-library")
	open := func() *library.Service { return library.NewDesktop(nil, filepath.Join(root, "desktop.yaml")) }
	s := open()
	defer func() { shutdown(t, s) }()
	_, err = s.Configure(library.Setup{Mode: "create", Paths: library.Paths{
		Database: filepath.Join(root, "work.db"), Kavita: shelf, Download: downloads,
	}})
	check(t, err)
	complete(t, s, s.StartScan)
	source := local.Source{Name: "原件", Root: localRoot, Rules: []local.Rule{{Path: "合订", Merge: true}}}
	src, err := s.SaveLocalSource(source)
	check(t, err)
	preview, err := s.PreviewLocal(src.ID)
	check(t, err)
	check(t, s.ApplyLocal(src.ID, preview.Token, []library.LocalChoice{
		{Path: "夏秋.zip", Action: "import"}, {Path: "冬", Action: "import"}, {Path: "合订", Action: "import"},
	}))
	books, err := s.List(1)
	check(t, err)
	ids := map[string]string{}
	for _, book := range books.Items {
		d, err := s.Detail(book.GID)
		check(t, err)
		ids[filepath.Base(d.SourcePath)] = d.GID
	}
	series, err := s.CreateSeries(library.NewSeries{Name: "四季", TargetFolder: "作者"})
	check(t, err)
	add := func(gid, chapter string) {
		t.Helper()
		check(t, s.MoveManga(gid, library.MangaMove{TargetFolder: new("作者")}))
		check(t, s.AddSeriesMembers(series, []library.SeriesEdit{{GID: gid, Chapter: &chapter}}))
	}

	add("ehv:102", "1")
	_, err = s.Pack("ehv:102")
	check(t, err)
	bundle := ids["夏秋.zip"]
	add(bundle, "2-3")
	directory := complete(t, s, func() (string, error) { return s.StartBatchPack([]string{"ehv:102", bundle}) })
	if directory.Success != 1 || directory.Skipped != 1 {
		t.Fatalf("目录打包应只新增合包 %+v", directory)
	}
	add(ids["冬"], "4")
	add(ids["合订"], "5")
	if r := complete(t, s, s.StartPackAll); r.Success != 2 || r.Skipped != 2 {
		t.Fatalf("全库打包应只新增两本目录漫画 %+v", r)
	}
	shutdown(t, s)
	s = open()
	resumeWork(t, s, root)
	checkWebPChapter(t, shelf, "ehv:102", "1", 1, 2)
	checkWebPChapter(t, shelf, bundle, "2-3", 3, 4)
	checkWebPChapter(t, shelf, ids["冬"], "4", 5, 6)
	checkWebPChapter(t, shelf, ids["合订"], "5", 7, 8, 9)

	// Repack the combined chapter as an old-style CBZ, then disconnect the source.
	p := s.Settings()
	p.DisableWebP = true
	_, err = s.Configure(library.Setup{Mode: "save", Paths: p})
	check(t, err)
	_, err = s.Pack(bundle)
	check(t, err)
	p.DisableWebP = false
	_, err = s.Configure(library.Setup{Mode: "save", Paths: p})
	check(t, err)
	detach, err := s.PreviewLocalRemoval(src.ID)
	check(t, err)
	check(t, s.RemoveLocalSource(src.ID, detach.Token))
	_, err = s.SaveManga(bundle, library.MangaEdit{Tags: []library.TagKey{{Namespace: "artist", Name: "作者"}}})
	check(t, err)
	rebuilt, err := s.Pack(bundle)
	check(t, err)
	const rel = "作者/四季/2-3.cbz"
	path := filepath.Join(shelf, rel)
	old := readArchive(t, path)
	if !rebuilt.Rebuild || len(old) != 3 || !bytes.Contains(old[0].data, []byte("artist:作者")) {
		t.Fatal("缺源改标签后应沿用合包并更新描述")
	}
	checkArchiveEntries(t, path, []entry{old[0], {"0001.png", page(3)}, {"0002.png", page(4)}})
	before := hashes(t, shelf)

	id, err := s.StartWebPInventory()
	check(t, err)
	complete(t, s, func() (string, error) { return id, nil })
	inv, err := s.WebPInventoryResult(id)
	check(t, err)
	if len(inv.Items) != 4 {
		t.Fatalf("盘点应包含四本 %+v", inv)
	}
	for _, item := range inv.Items {
		if item.GID == bundle {
			if item.Status != "ready" || !item.Backup {
				t.Fatalf("离线合包需要备份 %+v", item)
			}
		} else if item.Status != "skip" {
			t.Fatalf("其他三本无需转换 %+v", item)
		}
	}
	trial := complete(t, s, func() (string, error) { return s.StartWebPTrial(id, []string{bundle}) })
	if trial.Success != 1 || trial.WebP == nil || !maps.Equal(before, hashes(t, shelf)) {
		t.Fatalf("试转后应保留旧书库 %+v", trial)
	}
	backups := t.TempDir()
	r := complete(t, s, func() (string, error) { return s.StartWebPConversion(id, []string{bundle}, backups) })
	if r.Success != 1 || r.WebP == nil || r.WebP.AfterBytes != trial.WebP.AfterBytes {
		t.Fatalf("正式转换与试转不一致 %+v", r)
	}
	backup := filepath.Join(r.WebP.BackupDir, rel+".bak")
	checkWebPChapter(t, shelf, bundle, "2-3", 3, 4)
	if !bytes.Equal(old[0].data, readArchive(t, path)[0].data) {
		t.Fatal("转换改写了原描述")
	}
	recoverWebPSeries(t, shelf, backup, downloads, source, ids)

	if r := complete(t, s, func() (string, error) { return s.StartWebPRestore(backup) }); r.Success != 1 {
		t.Fatalf("合包未还原 %+v", r)
	}
	shutdown(t, s)
	s = open()
	resumeWork(t, s, root)
	if r := complete(t, s, s.StartTargetScan); r.Verified != 4 || r.New != 0 || !maps.Equal(before, hashes(t, shelf)) {
		t.Fatalf("还原并重开后应能完整核验原书库 %+v", r)
	}
}

func recoverWebPSeries(t *testing.T, converted, backup, downloads string, source local.Source, ids map[string]string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	shelf := filepath.Join(root, "work-library")
	check(t, os.CopyFS(shelf, os.DirFS(converted)))
	open := func() *library.Service { return library.NewDesktop(nil, filepath.Join(root, "desktop.yaml")) }
	s := open()
	defer func() { shutdown(t, s) }()
	_, err = s.Configure(library.Setup{Mode: "create", Paths: library.Paths{
		Database: filepath.Join(root, "work.db"), Kavita: shelf,
	}})
	check(t, err)
	if r := complete(t, s, s.StartTargetScan); r.New != 4 || r.Verified != 4 {
		t.Fatalf("仅凭转换后的正式书库应能恢复四本 %+v", r)
	}
	check(t, os.WriteFile(filepath.Join(shelf, filepath.Base(backup)), read(t, backup), 0600))
	before := hashes(t, shelf)
	if r := complete(t, s, s.StartTargetScan); r.Total != 4 || r.Verified != 4 || r.New != 0 {
		t.Fatalf("复扫时备份不应作为重复的正式包 %+v", r)
	}
	shutdown(t, s)
	s = open()
	resumeWork(t, s, root)
	p := s.Settings()
	p.Download = downloads
	_, err = s.Configure(library.Setup{Mode: "save", Paths: p})
	check(t, err)
	if r := complete(t, s, s.StartDeepScan); r.New != 0 || len(r.SourceCandidates) != 0 || r.Verified != 4 || r.LocalArchives != 3 || r.EHVArchives != 1 {
		t.Fatalf("应自动接回 EhViewer 原件并核验两种来源的 WebP 包 %+v", r)
	}
	src, err := s.SaveLocalSource(source)
	check(t, err)
	preview, err := s.PreviewLocal(src.ID)
	check(t, err)
	var choices []library.LocalChoice
	for _, c := range preview.Items {
		if c.State != "reconnect" || c.GID != ids[c.Item.Path] {
			t.Fatalf("应按转码前的图片匹配原件 %+v", c)
		}
		choices = append(choices, library.LocalChoice{Path: c.Item.Path, Action: "reconnect", GID: c.GID})
	}
	check(t, s.ApplyLocal(src.ID, preview.Token, choices))
	for name, chapter := range map[string]string{"102-春": "1", "夏秋.zip": "2-3", "冬": "4", "合订": "5"} {
		d, err := s.Detail(ids[name])
		check(t, err)
		if !d.SourceExists || filepath.Base(d.SourcePath) != name || d.Status != "packed" ||
			len(d.Series) != 1 || d.Series[0].Name != "四季" || d.Series[0].Chapter != chapter || d.PackedPath != "作者/四季/"+chapter+".cbz" {
			t.Fatalf("%s 接回后的来源或章节有误 %+v", name, d)
		}
	}
	books, err := s.List(1)
	check(t, err)
	if books.Total != 4 || !maps.Equal(before, hashes(t, shelf)) {
		t.Fatal("接回原件造成重复建档或修改了书库")
	}
}

func checkWebPChapter(t *testing.T, shelf, gid, chapter string, pages ...byte) {
	t.Helper()
	entries := readArchive(t, filepath.Join(shelf, "作者", "四季", chapter+".cbz"))
	if len(entries) == 0 || entries[0].name != "ComicInfo.xml" {
		t.Fatalf("%s 缺少描述", gid)
	}
	var info struct{ Gid, Series, Number string }
	check(t, xml.Unmarshal(entries[0].data, &info))
	if info.Gid != gid || info.Series != "四季" || info.Number != chapter {
		t.Fatalf("%s 章节描述有误 %+v", gid, info)
	}
	images := entries[1:]
	if chapter == "1" {
		if len(images) != 3 || images[1].name != "5.txt" || string(images[1].data) != "附录" {
			t.Fatal("EhViewer 附件丢失或位置错误")
		}
		images = []entry{images[0], images[2]}
	}
	if len(images) != len(pages) {
		t.Fatalf("%s 应有 %d 张图片，实际有 %d 个条目", gid, len(pages), len(images))
	}
	for i, id := range pages {
		if images[i].name != fmt.Sprintf("%04d.webp", i+1) {
			t.Fatalf("%s 第 %d 页名称有误 %s", gid, i+1, images[i].name)
		}
		img, err := webp.Decode(bytes.NewReader(images[i].data))
		check(t, err)
		if img.Bounds().Size() != image.Pt(1, 1) || color.NRGBAModel.Convert(img.At(0, 0)) != (color.NRGBA{R: id, A: 128}) {
			t.Fatalf("%s 第 %d 页的画面或顺序有误", gid, i+1)
		}
	}
}
