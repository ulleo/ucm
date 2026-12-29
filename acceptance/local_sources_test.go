package acceptance_test

import (
	"bytes"
	"encoding/xml"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestFourSeasonsAcrossSources(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	originals := filepath.Join(root, "originals")
	check(t, os.Mkdir(originals, 0700))
	// Keep the first chapter of the legacy series. Its download and CBZ both include an attachment.
	seedLegacy(t, originals, `DELETE FROM tags;
		DELETE FROM manga_series WHERE manga_gid <> 'ehv:102';
		DELETE FROM manga WHERE gid <> 'ehv:102';`)
	download := filepath.Join(originals, "downloads", "102-原题102")
	attachment := entry{"说明.txt", []byte("第一章附录")}
	check(t, os.WriteFile(filepath.Join(download, attachment.name), attachment.data, 0600))
	const first = "作者/四季/1.cbz"
	legacy := filepath.Join(originals, "library", first)
	writeArchive(t, legacy, append(entries(t, "102", true), attachment))

	main := filepath.Join(originals, "正篇盘")
	extra := filepath.Join(originals, "特典盘")
	const bundle = "102-原题102.zip"
	const fourth = "四季 Ch.04"
	const special = "四季 SP02"
	writeArchive(t, filepath.Join(main, bundle), []entry{
		{"第3章/1.jpg", []byte("秋")},
		{"第2章/1.jpg", []byte("夏")},
		{"说明.txt", []byte("不要打包")},
		{"ComicInfo.xml", []byte(`<ComicInfo><Gid>ehv:102</Gid><Title>导入102 %_</Title><Series>四季</Series><Number>02-03</Number></ComicInfo>`)},
	})
	for path, data := range map[string]string{
		filepath.Join(main, fourth, "10.jpg"):  "冬末",
		filepath.Join(main, fourth, "2.jpg"):   "冬初",
		filepath.Join(main, fourth, "说明.txt"):  "不要打包",
		filepath.Join(extra, special, "1.png"): "后记",
	} {
		check(t, os.MkdirAll(filepath.Dir(path), 0700))
		check(t, os.WriteFile(path, []byte(data), 0600))
	}
	pristine := hashes(t, originals)
	defer func() {
		if !maps.Equal(pristine, hashes(t, originals)) {
			t.Error("旧库、EhViewer 下载或本地原件的目录清单或内容发生变化")
		}
	}()

	shelf := filepath.Join(root, "work-library")
	check(t, os.CopyFS(shelf, os.DirFS(filepath.Join(originals, "library"))))
	oldShelf := hashes(t, shelf)
	open := func() *library.Service { return library.NewDesktop(nil, filepath.Join(root, "desktop.yaml")) }
	s := open()
	defer func() { shutdown(t, s) }()
	req, err := s.Preview(filepath.Join(originals, "config.yaml"))
	check(t, err)
	req.Paths.Database, req.Paths.Kavita = filepath.Join(root, "work.db"), shelf
	req.Paths.DisableWebP = true // 保留跨来源历史页名校验。
	page, err := s.Configure(req)
	check(t, err)
	if !page.Writable || page.Total != 1 || page.Stats.Packed != 1 || !bytes.Equal(read(t, req.Paths.Database+".backup"), read(t, req.LegacyDatabase)) {
		t.Fatal("旧库导入或备份不完整")
	}

	add := func(name, path string) local.Source {
		t.Helper()
		src, err := s.SaveLocalSource(local.Source{Name: name, Root: path, Rules: []local.Rule{{Path: ".", Artist: "作者", Folder: "作者"}}})
		check(t, err)
		return src
	}
	regular := add("正篇", main)
	bonus := add("特典", extra)
	confirm := func(src local.Source, before int, paths ...string) {
		t.Helper()
		previewID, err := s.StartLocalPreview(src.ID)
		check(t, err)
		summary := complete(t, s, func() (string, error) { return previewID, nil })
		if summary.Total != len(paths) || summary.SourceID != src.ID || !s.TaskSeen(previewID) {
			t.Fatalf("本地扫描摘要不符 %+v", summary)
		}
		p, err := s.LocalPreviewResult(previewID)
		check(t, err)
		page, err := s.List(1)
		check(t, err)
		if page.Total != before || len(p.Items) != len(paths) {
			t.Fatalf("预览后有 %d 本，候选 %+v", page.Total, p.Items)
		}
		for _, c := range p.Items {
			if c.State != "new" || c.GID != "" {
				t.Fatalf("新书被误认为已有作品 %+v", c)
			}
		}
		var choices []library.LocalChoice
		for _, path := range paths {
			choices = append(choices, library.LocalChoice{Path: path, Action: "import"})
		}
		result := complete(t, s, func() (string, error) { return s.StartLocalApply(src.ID, p.Token, choices) })
		if result.Success != len(paths) || result.New != len(paths) {
			t.Fatalf("本地确认结果不符 %+v", result)
		}
	}
	confirm(regular, 1, bundle, fourth)
	confirm(bonus, 3, special)
	sameTitle, err := s.SearchSource(1, "导入102 %_", "", regular.ID, nil)
	check(t, err)
	if len(sameTitle.Items) != 1 || sameTitle.Items[0].SourceKind != "zip" || sameTitle.Items[0].GID == "ehv:102" {
		t.Fatalf("同名同号 ZIP 未能按来源单独查到 %+v", sameTitle)
	}
	pending, err := s.SearchSource(1, "", "pending", "local", nil)
	check(t, err)
	if pending.Total != 3 {
		t.Fatalf("应有三本待整理，实际 %+v", pending)
	}
	ids := map[string]string{}
	for _, book := range pending.Items {
		d, err := s.Detail(book.GID)
		check(t, err)
		if !strings.HasPrefix(d.GID, "local:") || d.TargetFolder != "" || len(d.Series) != 0 || d.PackedPath != "" || !d.SourceExists {
			t.Fatalf("新书来源或整理状态有误 %+v", d)
		}
		ids[filepath.Base(d.SourcePath)] = d.GID
	}
	if r := complete(t, s, s.StartPackAll); r.Total != 1 || r.Skipped != 1 || !maps.Equal(hashes(t, shelf), oldShelf) {
		t.Fatalf("未分组的本地书不应参与全库打包 %+v", r)
	}

	gids := []string{ids[bundle], ids[fourth], ids[special]}
	_, err = s.SaveManga(ids[special], library.MangaEdit{SubTitle: new("后记")})
	check(t, err)
	if r := complete(t, s, func() (string, error) { return s.StartOrganize(gids) }); r.Success != 3 {
		t.Fatalf("手动发起批量整理失败 %+v", r)
	}
	p, err := s.DetectSeries(gids)
	check(t, err)
	if len(p.Groups) != 1 || p.Groups[0].Name != "四季" || len(p.Groups[0].Members) != 3 ||
		len(p.Groups[0].Candidates) != 1 || p.Groups[0].Candidates[0].ID != 42 {
		t.Fatalf("未识别为同一分组下已有的《四季》 %+v", p)
	}
	linked, err := s.ApplyDetectedSeries(gids, p.Token, []library.SeriesChoice{{ExistingID: 42}})
	check(t, err)
	if linked.Created != 0 || linked.Linked != 3 {
		t.Fatalf("未能加入原系列 %+v", linked)
	}
	if r := complete(t, s, s.StartPackAll); r.Total != 4 || r.Success != 3 || r.Skipped != 1 {
		t.Fatalf("应只新增三份本地 CBZ %+v", r)
	}
	shutdown(t, s)
	s = open()
	resumeWork(t, s, root)
	packed := hashes(t, shelf)
	reconnectSpecial(t, s, bonus, ids[special])
	if !maps.Equal(packed, hashes(t, shelf)) {
		t.Fatal("移除或接回来源改变了目标书库")
	}
	ehv, err := s.Detail("ehv:102")
	check(t, err)
	if ehv.SourcePath != download || ehv.PackedPath != first || ehv.Status != "packed" ||
		len(ehv.Series) != 1 || ehv.Series[0].ID != 42 || ehv.Series[0].Chapter != "1" {
		t.Fatalf("第一章登记发生变化 %+v", ehv)
	}
	for _, book := range []struct {
		path, chapter, number, stem string
		pages                       []entry
	}{
		{filepath.Join(main, bundle), "2-3", "2-3", "2-3", []entry{{"0001.jpg", []byte("夏")}, {"0002.jpg", []byte("秋")}}},
		{filepath.Join(main, fourth), "4", "4", "4", []entry{{"2.jpg", []byte("冬初")}, {"10.jpg", []byte("冬末")}}},
		{filepath.Join(extra, special), "2", "SP02", "SP02 后记", []entry{{"1.png", []byte("后记")}}},
	} {
		gid := ids[filepath.Base(book.path)]
		d, err := s.Detail(gid)
		check(t, err)
		rel := "作者/四季/" + book.stem + ".cbz"
		if d.Status != "packed" || d.PackedPath != rel || d.TargetFolder != "作者" || d.SourcePath != book.path ||
			len(d.Series) != 1 || d.Series[0].ID != 42 || d.Series[0].Chapter != book.chapter || d.IsSpecial != (book.number == "SP02") ||
			len(d.Tags) != 1 || d.Tags[0].Namespace != "artist" || d.Tags[0].Name != "作者" {
			t.Fatalf("重开后系列成员资料不符 %+v", d)
		}
		entries := readArchive(t, filepath.Join(shelf, rel))
		if len(entries) != len(book.pages)+1 || entries[0].name != "ComicInfo.xml" || !reflect.DeepEqual(entries[1:], book.pages) {
			t.Fatalf("%s 的描述、页序或图片内容不符 %+v", rel, entries)
		}
		var info struct {
			XMLName                                    xml.Name `xml:"ComicInfo"`
			Gid, Series, Number, Title, Writer, Format string
		}
		check(t, xml.Unmarshal(entries[0].data, &info))
		if info.Gid != gid || info.Series != "四季" || info.Number != book.number || info.Title != "四季 "+book.stem ||
			info.Writer != "artist:作者" || (info.Format == "Special") != d.IsSpecial {
			t.Fatalf("%s 描述不符 %s", rel, entries[0].data)
		}
		delete(packed, filepath.FromSlash(rel))
	}
	if !maps.Equal(oldShelf, packed) {
		t.Fatal("第一章旧包或附件变化，或目标书库中出现了预期外的文件")
	}
}

func reconnectSpecial(t *testing.T, s *library.Service, bonus local.Source, gid string) {
	t.Helper()
	plan, err := s.PreviewLocalRemoval(bonus.ID)
	check(t, err)
	if plan.Keep != 1 || plan.Remove != 0 {
		t.Fatalf("移除特典盘应保留已入库的特典 %+v", plan)
	}
	check(t, s.RemoveLocalSource(bonus.ID, plan.Token))
	if r := complete(t, s, s.StartDeepScan); r.Total != 1 || r.EHVArchives != 1 || r.LocalArchives != 3 || r.Verified != 4 || r.Removed != 0 || len(r.Warnings)+len(r.Errors) != 0 {
		t.Fatalf("深度扫描应同时核对下载章节、本地章节和已解除来源关联的特典 %+v", r)
	}
	detached, err := s.Detail(gid)
	check(t, err)
	if detached.SourcePath != "" || detached.SubTitle != "后记" || detached.PackedPath != "作者/四季/SP02 后记.cbz" || detached.Status != "packed" {
		t.Fatalf("无源特典的资料或登记丢失 %+v", detached)
	}
	back, err := s.SaveLocalSource(local.Source{Name: "接回的特典", Root: bonus.Root})
	check(t, err)
	reconnect, err := s.PreviewLocal(back.ID)
	check(t, err)
	if len(reconnect.Items) != 1 || reconnect.Items[0].State != "reconnect" || reconnect.Items[0].GID != gid {
		t.Fatalf("未按原编号接回特典 %+v", reconnect)
	}
	check(t, s.ApplyLocal(back.ID, reconnect.Token, []library.LocalChoice{{Path: reconnect.Items[0].Item.Path, Action: "reconnect", GID: gid}}))
	found, err := s.SearchSource(1, gid, "packed", back.ID, nil)
	check(t, err)
	if found.Total != 1 || found.Stats.Total != 4 {
		t.Fatalf("接回后作品数量或归属有误 %+v", found)
	}
}
