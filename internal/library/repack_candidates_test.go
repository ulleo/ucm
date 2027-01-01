package library_test

import (
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestRepackCandidatesMatchAllPagesAndSavedFolders(t *testing.T) {
	s, _ := packSetup(t)
	seedScanRows(t, s, `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<24)
		INSERT INTO manga(gid,title,final_title,source_path,target_folder,status,created_at,updated_at)
		SELECT 'ehv:'||n,'第1卷',CASE WHEN n=1 THEN '修订版' END,'',
			CASE WHEN n=2 THEN NULL WHEN n=3 THEN '_unknown' ELSE '精选' END,
			CASE WHEN n=24 THEN 'pending' ELSE 'packed' END,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM seq`)
	order := library.ListOrder{Key: "gid", Descending: true}
	books, err := s.RepackCandidates("1", "packed", "ehv", nil, order)
	if err != nil || len(books) != 23 || books[0].GID != "ehv:1" || books[0].Title != "修订版" ||
		books[1].GID != "ehv:23" || books[1].Folder != "精选" || books[21].Folder != "_unknown" || books[22].Folder != "" {
		t.Fatal(books, err)
	}
	for n := 1; n <= 2; n++ {
		page, err := s.SearchSorted(n, "1", "packed", "ehv", nil, order)
		if err != nil || page.Total != len(books) {
			t.Fatal(page, err)
		}
		for i, item := range page.Items {
			book := books[(n-1)*page.PageSize+i]
			if book.GID != item.GID || book.Status != item.Status {
				t.Fatalf("第 %d 页第 %d 本与候选不一致：%+v, %+v", n, i+1, item, book)
			}
		}
	}
	if _, err := s.RepackCandidates("", "", "", nil, library.ListOrder{Key: "gid DESC"}); err == nil {
		t.Fatal("候选排序字段应与列表使用同一白名单")
	}
}

func TestRepackCandidatesUseEffectiveErrorsAndNamedSource(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "画师"})
	localPage(t, src.Root, "四季", string(webPPicture(t)[:25]))
	gid := groupedLocalBook(t, s, src, "四季")
	if done := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP); done.Status != "completed" {
		t.Fatal(done)
	}
	tag := &library.TagKey{Namespace: "artist", Name: "画师"}
	for _, tc := range []struct {
		keyword, status, source string
		tag                     *library.TagKey
		want                    int
	}{
		{"", "error", src.ID, tag, 1},
		{"画师", "error", src.ID, nil, 1},
		{"", "pending", src.ID, tag, 0},
		{"", "error", "ehv", tag, 0},
		{"", "error", "other", tag, 0},
	} {
		books, err := s.RepackCandidates(tc.keyword, tc.status, tc.source, tc.tag, library.ListOrder{})
		if err != nil || books == nil || len(books) != tc.want {
			t.Fatalf("%+v: %+v, %v", tc, books, err)
		}
		if tc.want == 1 && (books[0].GID != gid || books[0].Folder != "精选" || books[0].Status != "error") {
			t.Fatal(books)
		}
	}
}

func TestWarningFiltersKeepIndependentCountsAndStatuses(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "画师"})
	localPage(t, src.Root, "四季", "春")
	gid := groupedLocalBook(t, s, src, "四季")
	seedScanRows(t, s, `INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at)
		VALUES ('ehv:1','四季','','精选','packed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
			('ehv:2','四季','','精选','packed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	seedScanRows(t, s, `INSERT INTO config(key,value,updated_at) VALUES
		('desktop.pack_warning:'||?1,'{"messages":["第 1 页已保留原图"],"original":true}',CURRENT_TIMESTAMP),
		('desktop.book_issue.scan:'||?1,'来源冲突',CURRENT_TIMESTAMP),
		('desktop.pack_warning:ehv:1','{"messages":["跳过子目录"],"original":false}',CURRENT_TIMESTAMP),
		('desktop.pack_warning:ehv:3','{"messages":["库外"],"original":true}',CURRENT_TIMESTAMP)`, gid)
	stats := library.Stats{Total: 3, Packed: 2, Error: 1}
	order := library.ListOrder{Key: "status"}
	page, err := s.SearchSorted(1, "四季", "warning", "", nil, order)
	if err != nil || page.Total != 2 || page.Stats != stats || page.WarningCount != 2 || page.OriginalCount != 1 {
		t.Fatal(page, err)
	}
	first, second := page.Items[0], page.Items[1]
	if first.GID != "ehv:1" || !first.HasWarning || first.KeptOriginal || first.Status != "packed" ||
		second.GID != gid || !second.HasWarning || !second.KeptOriginal || second.Status != "error" {
		t.Fatal(page)
	}
	tag := &library.TagKey{Namespace: "artist", Name: "画师"}
	for _, tc := range []struct {
		keyword, status, source string
		tag                     *library.TagKey
		want                    int
	}{
		{"", "original", src.ID, tag, 1},
		{"画师", "warning", src.ID, nil, 1},
		{"四季", "original", "ehv", nil, 0},
		{"", "warning", "other", tag, 0},
		{"", "error", "", nil, 1},
	} {
		page, err := s.SearchSource(1, tc.keyword, tc.status, tc.source, tc.tag)
		if err != nil || page.Total != tc.want || page.Stats != stats || page.WarningCount != 2 || page.OriginalCount != 1 {
			t.Fatalf("%+v: %+v, %v", tc, page, err)
		}
		books, err := s.RepackCandidates(tc.keyword, tc.status, tc.source, tc.tag, order)
		if err != nil || len(books) != tc.want {
			t.Fatalf("%+v: %+v, %v", tc, books, err)
		}
		if tc.want == 1 && (books[0].GID != gid || !books[0].HasWarning || !books[0].KeptOriginal || books[0].Status != "error") {
			t.Fatal(books)
		}
	}
	tree, err := s.Tree()
	if err != nil || len(tree) != 2 || len(tree[0].Children) != 1 || len(tree[1].Children) != 2 {
		t.Fatal(tree, err)
	}
	localBook := tree[0].Children[0]
	if localBook.GID != gid || localBook.Status != "error" || localBook.TargetFolder != "精选" ||
		!localBook.HasWarning || !localBook.KeptOriginal || tree[0].HasWarning || tree[0].KeptOriginal {
		t.Fatal(localBook)
	}
	for _, book := range tree[1].Children {
		if book.HasWarning != (book.GID == "ehv:1") || book.KeptOriginal {
			t.Fatal(book)
		}
	}
}

func TestWarningFiltersWithoutConfig(t *testing.T) {
	s := openBrowsingSample(t, `INSERT INTO manga(gid,title,status,updated_at)
		VALUES ('ehv:1','春','pending','2026-01-01')`)
	page, err := s.Search(1, "", "warning")
	if err != nil || page.Total != 0 || page.Stats.Pending != 1 || page.OriginalCount != 0 || page.WarningCount != 0 {
		t.Fatal(page, err)
	}
	books, err := s.RepackCandidates("", "original", "", nil, library.ListOrder{})
	if err != nil || len(books) != 0 {
		t.Fatal(books, err)
	}
	tree, err := s.Tree()
	if err != nil || len(tree) != 1 || len(tree[0].Children) != 1 || tree[0].Children[0].HasWarning {
		t.Fatal(tree, err)
	}
}
