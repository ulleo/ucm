package library_test

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestSeriesCreateAndReopen(t *testing.T) {
	s, root := editSample(t, "")
	if _, err := s.CreateSeries(library.NewSeries{Name: "四季", TargetFolder: "作者"}); err == nil {
		t.Fatal("允许在同目录创建同名系列")
	}
	id, err := s.CreateSeries(library.NewSeries{Name: "四季", Description: "新系列", TargetFolder: "另一位作者"})
	if err != nil {
		t.Fatal(err)
	}
	s = desktop(t, root)
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	series, err := s.Series(id)
	if err != nil || series.Name != "四季" || series.Description != "新系列" || series.TargetFolder != "另一位作者" || len(series.Members) != 0 {
		t.Fatalf("空系列应保留目录和说明: %+v %v", series, err)
	}
}

const moreMembers = `
 INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at)
 VALUES('ehv:2','春','/gone/2','社团','organized','2026-01-01','2026-01-01'),
 ('ehv:3','夏','/gone/3','作者','organized','2026-01-01','2026-01-01');`

func TestSeriesPackedDirsUseReservationsAndMemberFolders(t *testing.T) {
	s, _ := editSample(t, moreMembers+`
		INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at)
		VALUES ('ehv:4','秋','',NULL,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
			('ehv:5','冬','','_unknown','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
		INSERT INTO manga_series VALUES ('ehv:2',42,'4',8),('ehv:3',42,'5',9),('ehv:4',42,'6',10),('ehv:5',42,'7',11);`)
	previous, err := filepath.EvalSymlinks(s.Settings().Kavita)
	if err != nil {
		t.Fatal(err)
	}
	// editSample imports a bare legacy database. Record its original root
	// before changing the current workspace setting.
	editPack(t, s, "INSERT INTO config VALUES('desktop.archive_root',?,CURRENT_TIMESTAMP)", previous)
	s = switchArchiveRoot(t, s, t.TempDir())
	// The same relative directory in another (currently offline) library
	// is a separate destination. Both historical separators are accepted.
	offline := filepath.Join(t.TempDir(), "离线")
	editPack(t, s, `UPDATE manga SET packed_path='作者\第二.cbz' WHERE gid='ehv:2'`)
	editPack(t, s, `UPDATE manga SET packed_path='作者/第三.cbz' WHERE gid='ehv:3'`)
	editPack(t, s, `INSERT INTO config VALUES('desktop.archive_root:ehv:3',?,CURRENT_TIMESTAMP)`, offline)
	series, err := s.Series(42)
	if err != nil || len(series.Members) != 5 {
		t.Fatal(series, err)
	}
	for i, folder := range []string{"作者", "社团", "作者", "", "_unknown"} {
		if series.Members[i].TargetFolder != folder {
			t.Fatalf("成员 %s 分组应为 %q，实际为 %q", series.Members[i].GID, folder, series.Members[i].TargetFolder)
		}
	}
	want := []library.SeriesPackedDir{
		{GID: "ehv:1", Path: filepath.Join(previous, "作者")},
		{GID: "ehv:3", Path: filepath.Join(offline, "作者")},
	}
	if !slices.Equal(series.PackedDirs, want) {
		t.Fatalf("系列目录 = %+v，预期 %+v", series.PackedDirs, want)
	}
	var opened string
	dialogs := library.Dialogs{Library: s, OpenFolder: func(path string) error { opened = path; return nil }}
	if err := dialogs.RevealPacked(series.PackedDirs[0].GID); err != nil || opened != want[0].Path {
		t.Fatal(opened, err)
	}
	opened = ""
	if err := dialogs.RevealPacked(series.PackedDirs[1].GID); err == nil || opened != "" {
		t.Fatal("应在打开前重新检查目录", opened, err)
	}
}

func TestSeriesSkipsMissingAndUnsafePackedDirs(t *testing.T) {
	s, _ := editSample(t, moreMembers+`
		UPDATE manga SET packed_path='../其他/原件.cbz' WHERE gid='ehv:1';
		INSERT INTO manga_series VALUES ('ehv:2',42,'4',8),('ehv:3',42,'5',9);`)
	series, err := s.Series(42)
	if err != nil || len(series.Members) != 3 || len(series.PackedDirs) != 0 {
		t.Fatal(series, err)
	}
}

func TestSeriesCreateAndRenameUseAllMemberFolders(t *testing.T) {
	s, _ := editSample(t, moreMembers)
	req := library.NewSeries{Name: "四季", TargetFolder: "保存目录", GIDs: []string{"ehv:2", "ehv:3"}}
	if _, err := s.CreateSeries(req); err == nil {
		t.Fatal("创建未检查第二个成员的目录冲突")
	}
	d, err := s.Detail("ehv:2")
	if err != nil || len(d.Series) > 0 {
		t.Fatalf("冲突后残留成员: %+v %v", d, err)
	}
	req.Name = "春夏"
	id, err := s.CreateSeries(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSeries(id, library.SeriesUpdate{Name: new("四季")}); err == nil {
		t.Fatal("改名未检查跨目录冲突")
	}
	series, err := s.Series(id)
	if err != nil || !series.CrossFolder || series.TargetFolder != "" || series.Name != "春夏" || len(series.Members) != 2 || series.Members[0].GID != "ehv:2" || series.Members[1].SortOrder != 1 {
		t.Fatalf("跨目录系列: %+v %v", series, err)
	}
	if _, err := s.CreateSeries(library.NewSeries{Name: "春夏", TargetFolder: "保存目录"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSeries(42, library.SeriesUpdate{Description: new("描述")}); err != nil {
		t.Fatal(err)
	}
	checkSeriesPack(t, s, "packed")
	if err := s.UpdateSeries(42, library.SeriesUpdate{Name: new("秋冬")}); err != nil {
		t.Fatal(err)
	}
	checkSeriesPack(t, s, "organized")
}

func checkSeriesPack(t *testing.T, s *library.Service, status string) {
	t.Helper()
	d, err := s.Detail("ehv:1")
	if err != nil || d.Status != status || d.PackedPath != "作者/原件.cbz" {
		t.Fatalf("应保留旧路径并处于 %s: %+v %v", status, d, err)
	}
}

func TestSeriesAddChapterAndReorder(t *testing.T) {
	s, root := editSample(t, moreMembers+`
 INSERT INTO series VALUES(43,'四月',NULL,'作者','2026-01-01');
 INSERT INTO manga_series VALUES('ehv:1',43,'1',9);`)
	if err := s.AddSeriesMembers(42, []library.SeriesEdit{
		{GID: "ehv:2", Chapter: new("1")}, {GID: "ehv:3", Chapter: new("2-3")}, {GID: "ehv:1", Chapter: new("9")},
	}); err != nil {
		t.Fatal(err)
	}
	checkSeriesPack(t, s, "packed")
	series, err := s.Series(42)
	if err != nil || len(series.Members) != 3 || series.Members[0].Chapter != "2-3" || series.Members[1].SortOrder != 8 || series.Members[2].SortOrder != 9 {
		t.Fatalf("应按加入顺序追加并跳过已有成员: %+v %v", series, err)
	}
	if err := s.ReorderSeries(42, []library.SeriesEdit{{GID: "ehv:1", SortOrder: new(9)}}); err != nil {
		t.Fatal(err)
	}
	checkSeriesPack(t, s, "packed")
	if err := s.ReorderSeries(42, []library.SeriesEdit{
		{GID: "ehv:1", SortOrder: new(10)}, {GID: "ehv:2", Chapter: new("4-6")}, {GID: "ehv:3", Chapter: new("")},
	}); err != nil {
		t.Fatal(err)
	}
	checkSeriesPack(t, s, "organized")
	s = desktop(t, root)
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	series, err = s.Series(42)
	if err != nil || len(series.Members) != 3 || series.Members[0].GID != "ehv:2" || series.Members[0].SortOrder != 8 ||
		series.Members[0].Chapter != "4-6" || series.Members[1].Chapter != "" || series.Members[2].Chapter != "2-3" {
		t.Fatalf("改章和排序应相互独立: %+v %v", series, err)
	}
	db, err := sql.Open("sqlite", s.Settings().Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var types string
	if err := db.QueryRow(`SELECT group_concat(typeof(chapter),',' ORDER BY sort_order) FROM manga_series WHERE series_id=42`).Scan(&types); err != nil || types != "text,null,text" {
		t.Fatalf("应以字符串和 NULL 存储: %q %v", types, err)
	}
}

func TestSeriesSpecialNumberAndMembership(t *testing.T) {
	s, _ := editSample(t, moreMembers+`
 INSERT INTO manga_series VALUES('ehv:2',42,'4',1);
 INSERT INTO manga_series VALUES('ehv:3',42,'2.0',8);`)
	for _, gid := range []string{"ehv:1", "ehv:2", "ehv:3"} {
		d, err := s.SaveManga(gid, library.MangaEdit{IsSpecial: new(true)})
		if err != nil || !d.IsSpecial {
			t.Fatalf("特典设置: %+v %v", d, err)
		}
	}
	checkSeriesPack(t, s, "organized")
	series, err := s.Series(42)
	if err != nil || len(series.Members) != 3 || series.Members[0].SP != "" || series.Members[1].SP != "SP02" || series.Members[2].SP != "SP04" || !series.Members[0].IsSpecial {
		t.Fatalf("特典有编号时，无编号按 0 排在前面: %+v %v", series, err)
	}
	if _, err := s.SaveManga("ehv:1", library.MangaEdit{IsSpecial: new(false)}); err != nil {
		t.Fatal(err)
	}
	series, err = s.Series(42)
	if err != nil || series.Members[0].IsSpecial || series.Members[0].Chapter != "2-3" || series.Members[0].Title != "原题" {
		t.Fatalf("普通章节应排在特典之前: %+v %v", series, err)
	}
}

const twoOrdinaryChapters = `
 UPDATE manga_series SET chapter='1';
 INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at)
 VALUES('ehv:2','春','','作者','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
 INSERT INTO manga_series VALUES('ehv:2',42,'2',8);`

func TestSeriesUpdateChapterAndSpecial(t *testing.T) {
	s, _ := editSample(t, twoOrdinaryChapters)
	update := func(chapter *string, special *bool) {
		t.Helper()
		if err := s.ReorderSeries(42, []library.SeriesEdit{{GID: "ehv:1", Chapter: chapter, IsSpecial: special}}); err != nil {
			t.Fatal(err)
		}
	}
	update(new("1"), new(false))
	checkSeriesPack(t, s, "packed")
	update(nil, new(true))
	checkSeriesPack(t, s, "organized")
	series, err := s.Series(42)
	if err != nil || len(series.Members) != 2 || series.Members[0].GID != "ehv:2" ||
		!series.Members[1].IsSpecial || series.Members[1].SP != "SP01" || series.Members[1].SortOrder != 7 {
		t.Fatalf("同号改为特典后应排在正篇之后并保留原排序值：%+v %v", series, err)
	}
	tree, err := s.Tree()
	if err != nil {
		t.Fatal(err)
	}
	if book := tree[1].Children[0].Children[1]; !book.IsSpecial || book.Name != "SP01 原题" {
		t.Fatalf("目录树未切换为特典：%+v", book)
	}
	update(new("4"), nil)
	d, err := s.Detail("ehv:1")
	if err != nil || !d.IsSpecial || d.Series[0].Label != "SP04" {
		t.Fatalf("单独改编号应保留特典：%+v %v", d, err)
	}
	update(new("2-3"), new(false))
	normal, err := s.Detail("ehv:1")
	if err != nil || normal.IsSpecial || normal.Series[0].Label != "2-3" || normal.UpdatedAt == d.UpdatedAt {
		t.Fatalf("取消特典时应同时保存新章节：%+v %v", normal, err)
	}
}

func TestSeriesSpecialEditRequiresCurrentMembership(t *testing.T) {
	s, _ := editSample(t, moreMembers+`
 INSERT INTO series VALUES(43,'春夏',NULL,'社团','2026-01-01');
 INSERT INTO manga_series VALUES('ehv:2',43,'1',1);`)
	err := s.ReorderSeries(42, []library.SeriesEdit{
		{GID: "ehv:1", Chapter: new("4"), IsSpecial: new(true)},
		{GID: "ehv:2", IsSpecial: new(true)},
	})
	if err == nil {
		t.Fatal("不应通过已退出的系列修改作品特典状态")
	}
	checkSeriesPack(t, s, "packed")
	for gid, chapter := range map[string]string{"ehv:1": "2-3", "ehv:2": "1"} {
		d, err := s.Detail(gid)
		if err != nil || d.IsSpecial || d.Series[0].Chapter != chapter {
			t.Fatalf("失败应回滚编号和特典状态：%+v %v", d, err)
		}
	}
}

func TestSeriesRejectStandaloneSpecial(t *testing.T) {
	s, _ := editSample(t, moreMembers)
	if _, err := s.SaveManga("ehv:2", library.MangaEdit{IsSpecial: new(true)}); err == nil {
		t.Fatal("独立作品不应允许标记特典")
	}
}

func TestSeriesClearSpecialOnlyOnLastExit(t *testing.T) {
	for _, action := range []string{"移出漫画", "删除系列"} {
		t.Run(action, func(t *testing.T) {
			s, _ := editSample(t, `
 UPDATE manga SET is_special=1;
 UPDATE series SET target_folder='保存目录';
 INSERT INTO series VALUES(43,'第一季',NULL,'作者','2026-01-01');
 INSERT INTO manga_series VALUES('ehv:1',43,'1',9);`)
			if err := s.RemoveSeriesMember(43, "ehv:1"); err != nil {
				t.Fatal(err)
			}
			d, err := s.Detail("ehv:1")
			if err != nil || !d.IsSpecial || len(d.Series) != 1 || d.Status != "organized" {
				t.Fatalf("仍有系列应保留特典: %+v %v", d, err)
			}
			if action == "移出漫画" {
				if err := s.RemoveSeriesMember(42, "ehv:1"); err != nil {
					t.Fatal(err)
				}
				series, err := s.Series(42)
				if err != nil || series.TargetFolder != "保存目录" || len(series.Members) != 0 {
					t.Fatalf("空系列未恢复目录: %+v %v", series, err)
				}
			} else {
				if err := s.DeleteSeries(42); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Series(42); err == nil {
					t.Fatal("系列未删除")
				}
			}
			d, err = s.SaveManga("ehv:1", library.MangaEdit{Title: new("独立作品"), Notes: new("编辑备注")})
			if err != nil || d.IsSpecial || len(d.Series) != 0 || d.Title != "独立作品" || d.Notes != "编辑备注" {
				t.Fatalf("退出后应能继续编辑: %+v %v", d, err)
			}
			checkSeriesPack(t, s, "organized")
		})
	}
}

func TestSeriesFailureRollsBackAllMembers(t *testing.T) {
	s, _ := editSample(t, moreMembers+`
 CREATE TRIGGER rejectMember BEFORE INSERT ON manga_series WHEN NEW.manga_gid='ehv:3'
 BEGIN SELECT RAISE(ABORT,'模拟写入失败'); END;`)
	id, err := s.CreateSeries(library.NewSeries{Name: "全年", TargetFolder: "作者"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSeriesMembers(id, []library.SeriesEdit{{GID: "ehv:1"}, {GID: "ehv:3"}}); err == nil {
		t.Fatal("写入失败应报错")
	}
	series, err := s.Series(id)
	if err != nil || len(series.Members) != 0 {
		t.Fatalf("失败后残留成员: %+v %v", series, err)
	}
	checkSeriesPack(t, s, "packed")
}

func TestSeriesListUpdatesAsMembersMoveOrLeave(t *testing.T) {
	s, _ := editSample(t, moreMembers+"UPDATE series SET target_folder='保存目录';")
	check := func(folder string, cross bool, count int) {
		t.Helper()
		series, err := s.ListSeries()
		if err != nil || len(series) != 1 || series[0].ID != 42 || series[0].Name != "四季" || series[0].TargetFolder != folder || series[0].CrossFolder != cross || series[0].Count != count {
			t.Fatalf("系列目录或成员数错误: %+v %v", series, err)
		}
	}
	check("作者", false, 1)
	if err := s.AddSeriesMembers(42, []library.SeriesEdit{{GID: "ehv:2"}}); err != nil {
		t.Fatal(err)
	}
	check("", true, 2)
	if err := s.RemoveSeriesMember(42, "ehv:1"); err != nil {
		t.Fatal(err)
	}
	check("社团", false, 1)
	if err := s.RemoveSeriesMember(42, "ehv:2"); err != nil {
		t.Fatal(err)
	}
	check("保存目录", false, 0)
}

func TestSeriesOnlyActualChapterEditInvalidatesOldPackage(t *testing.T) {
	s, _ := editSample(t, "")
	for _, chapter := range []string{"2-3", "1"} {
		if err := s.ReorderSeries(42, []library.SeriesEdit{{GID: "ehv:1", Chapter: &chapter}}); err != nil {
			t.Fatal(err)
		}
		if chapter == "2-3" {
			checkSeriesPack(t, s, "packed")
		} else {
			checkSeriesPack(t, s, "organized")
		}
	}
	series, err := s.Series(42)
	if err != nil || series.Members[0].SortOrder != 7 || series.Members[0].Chapter != "1" {
		t.Fatalf("单章编辑影响排序: %+v %v", series, err)
	}
}

func TestSeriesStoredOrderForHiddenInferredSpecial(t *testing.T) {
	s, _ := editSample(t, moreMembers+`
        UPDATE manga SET is_special=1,status='pending' WHERE gid='ehv:2';
        UPDATE manga SET title='SP０２ 花絮',status='pending' WHERE gid='ehv:3';
        UPDATE manga_series SET chapter='SP03' WHERE manga_gid='ehv:1';
        INSERT INTO manga_series VALUES('ehv:2',42,'2',8),('ehv:3',42,NULL,9);`)
	series, err := s.Series(42)
	if err != nil || len(series.Members) != 3 || series.Members[0].GID != "ehv:2" || series.Members[1].GID != "ehv:3" || series.Members[1].IsSpecial || series.Members[1].ChapterOrder != series.Members[0].ChapterOrder {
		t.Fatal(series, err)
	}
	read, err := library.ReadingOrder(s, "ehv:1", 42)
	if err != nil || len(read) != 3 || read[0].GID != series.Members[0].GID {
		t.Fatal(read, err)
	}
}
