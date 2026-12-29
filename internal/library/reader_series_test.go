package library_test

import (
	"slices"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestReadingOrderSelectsOnlyCurrentSeries(t *testing.T) {
	s := openBrowsingSample(t, `
		INSERT INTO manga(gid,title,final_title,target_folder,status,updated_at) VALUES
			('ehv:1','原题','春','A','organized',CURRENT_TIMESTAMP),
			('ehv:2','夏',NULL,'A','organized',CURRENT_TIMESTAMP),
			('ehv:3','秋','','B','organized',CURRENT_TIMESTAMP),
			('ehv:4','冬',NULL,NULL,'pending',CURRENT_TIMESTAMP);
		INSERT INTO series VALUES (42,'四季','A'),(43,'四季','B'),(44,'其他','B');
		INSERT INTO manga_series VALUES ('ehv:1',42,'1',2),('ehv:2',42,'2',1),
			('ehv:1',43,'2',1),('ehv:3',43,'1',2),('ehv:3',44,'3',2);`)
	spring := library.ReadingMember{GID: "ehv:1", Title: "春"}
	summer := library.ReadingMember{GID: "ehv:2", Title: "夏"}
	autumn := library.ReadingMember{GID: "ehv:3", Title: "秋"}
	for _, tc := range []struct {
		gid  string
		id   int
		want []library.ReadingMember
	}{
		{"ehv:1", 42, []library.ReadingMember{spring, summer}},
		{"ehv:1", 0, []library.ReadingMember{autumn, spring}},
		{"ehv:3", 0, []library.ReadingMember{autumn, spring}},
		{"ehv:1", 44, nil},
		{"ehv:1", 99, nil},
		{"ehv:4", 0, nil},
	} {
		got, err := library.ReadingOrder(s, tc.gid, tc.id)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s 系列 %d 的阅读顺序 = %v, %v", tc.gid, tc.id, got, err)
		}
	}
}

func TestReadingOrderMatchesFullSeriesAcrossBranches(t *testing.T) {
	s := openBrowsingSample(t, `
		CREATE TABLE config(key TEXT PRIMARY KEY, value TEXT);
		INSERT INTO manga(gid,title,target_folder,status,is_special,updated_at) VALUES
			('ehv:1','乙','B','organized',0,CURRENT_TIMESTAMP),
			('ehv:2','甲',NULL,'organized',0,CURRENT_TIMESTAMP),
			('ehv:3','同章','A','packed',0,CURRENT_TIMESTAMP),
			('ehv:4','待整理','A','pending',0,CURRENT_TIMESTAMP),
			('ehv:5','未分组','_unknown','organized',0,CURRENT_TIMESTAMP),
			('ehv:6','前言',NULL,'pending',0,CURRENT_TIMESTAMP),
			('ehv:7','多作者','多作者','error',0,CURRENT_TIMESTAMP),
			('local:8','尾声','A','organized',0,CURRENT_TIMESTAMP),
			('ehv:9','特典二','A','organized',1,CURRENT_TIMESTAMP),
			('ehv:10','特典一','B','organized',1,CURRENT_TIMESTAMP),
			('ehv:11','未编号特典','B','organized',1,CURRENT_TIMESTAMP);
		INSERT INTO tag_definitions VALUES (1,'artist','A',NULL);
		INSERT INTO tags VALUES (1,'ehv:2',1,'manual');
		INSERT INTO series VALUES (42,'四季','A');
		INSERT INTO manga_series VALUES ('ehv:1',42,'2',1),('ehv:2',42,'2-3',8),
			('ehv:3',42,'2',4),('ehv:4',42,'2',3),('ehv:5',42,'2',2),
			('ehv:6',42,NULL,5),('ehv:7',42,'2',6),('local:8',42,'10',7),
			('ehv:9',42,'２',9),('ehv:10',42,'１',10),('ehv:11',42,NULL,0);`)
	books, err := library.ReadingOrder(s, "ehv:4", 42)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, book := range books {
		got = append(got, book.GID)
	}
	want := []string{"ehv:6", "ehv:7", "ehv:3", "ehv:1", "ehv:5", "ehv:4", "ehv:2", "local:8", "ehv:11", "ehv:10", "ehv:9"}
	if !slices.Equal(got, want) {
		t.Fatalf("跨目录系列的阅读顺序 = %v", got)
	}
}

func TestReadingOrderUsesCompleteTreeBranch(t *testing.T) {
	s := openBrowsingSample(t, `
		INSERT INTO manga(gid,title,target_folder,status,is_special,updated_at) VALUES
			('ehv:1','特典二','A','organized',1,CURRENT_TIMESTAMP),
			('ehv:2','特典一','A','organized',1,CURRENT_TIMESTAMP);
		INSERT INTO series VALUES (42,'四季','A');
		INSERT INTO manga_series VALUES ('ehv:2',42,'１',1),('ehv:1',42,'２',2);`)
	tree, err := s.Tree()
	if err != nil {
		t.Fatal(err)
	}
	branch := tree[1].Children[0]
	got, err := library.ReadingOrder(s, "ehv:1", 42)
	if err != nil || len(got) != 2 || got[0].GID != branch.CoverGID || got[1].GID != branch.Children[1].GID {
		t.Fatalf("完整分支的阅读顺序应与目录和封面一致，得到 %v, %v", got, err)
	}
}

func TestReadingOrderUnnumberedAcrossFolders(t *testing.T) {
	s := openBrowsingSample(t, `
		INSERT INTO manga(gid,title,target_folder,status,updated_at) VALUES
			('ehv:1','甲','A','organized',CURRENT_TIMESTAMP),('ehv:2','乙','B','organized',CURRENT_TIMESTAMP);
		INSERT INTO series VALUES (42,'四季','A');
		INSERT INTO manga_series VALUES ('ehv:1',42,'',2),('ehv:2',42,NULL,1);`)
	got, err := library.ReadingOrder(s, "ehv:1", 42)
	if err != nil || len(got) != 2 || got[0].GID != "ehv:1" {
		t.Fatalf("旧库的空串和 NULL 均为未编号，按目录顺序阅读，得到 %v, %v", got, err)
	}
	roots, err := s.Tree()
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range roots {
		for _, branch := range folder.Children {
			if branch.SeriesID == 42 && branch.CoverGID != got[0].GID {
				t.Fatal("系列封面与连读首本不同", branch.CoverGID)
			}
		}
	}
}

func TestReadingOrderLegacyLibraries(t *testing.T) {
	const books = `INSERT INTO manga(gid,title,status,updated_at) VALUES
		('ehv:1','甲','pending',CURRENT_TIMESTAMP),('ehv:2','乙','pending',CURRENT_TIMESTAMP);`
	s := openBrowsingSample(t, books+`
		ALTER TABLE manga_series DROP COLUMN sort_order;
		ALTER TABLE manga DROP COLUMN is_special;
		INSERT INTO series VALUES (42,'四季','A');
		INSERT INTO manga_series VALUES ('ehv:2',42,NULL),('ehv:1',42,NULL);`)
	got, err := library.ReadingOrder(s, "ehv:1", 0)
	if err != nil || len(got) != 2 || got[0].GID != "ehv:2" {
		t.Fatalf("无排序列时应沿用成员加入顺序，得到 %v, %v", got, err)
	}
	s = openBrowsingSample(t, books+`DROP TABLE manga_series; DROP TABLE series;`)
	if got, err := library.ReadingOrder(s, "ehv:1", 0); err != nil || len(got) != 0 {
		t.Fatalf("无系列表时应保留单本浏览，得到 %v, %v", got, err)
	}
}

func TestKavitaRanksCoverAndReaderAcrossFolders(t *testing.T) {
	s := openBrowsingSample(t, `
        INSERT INTO manga(gid,title,sub_title,target_folder,status,is_special,updated_at) VALUES
            ('a','甲','花絮10','A','organized',1,CURRENT_TIMESTAMP),
            ('b','乙','花絮2','B','organized',1,CURRENT_TIMESTAMP),
            ('c','补充','', 'A','organized',0,CURRENT_TIMESTAMP),
            ('d','章节','', 'B','pending',0,CURRENT_TIMESTAMP),
            ('e','卷内','', 'A','organized',0,CURRENT_TIMESTAMP);
        INSERT INTO series VALUES (42,'四季','A'), (43,'番外','B');
        INSERT INTO manga_series VALUES ('a',42,NULL,1),('b',42,NULL,2),
            ('c',42,'15.HU',3), ('d',42,'15',4),('e',42,'15.05',5),
            ('a',43,NULL,1),('b',43,NULL,2);`)
	tree, err := s.Tree()
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range tree[1:] {
		for _, branch := range folder.Children {
			if branch.SeriesID == 42 && branch.CoverGID != "d" || branch.SeriesID == 43 && branch.CoverGID != "b" {
				t.Fatalf("封面与全系列首本不一致 %+v", branch)
			}
			if branch.SeriesID == 42 && folder.Name == "A" && branch.Children[0].GID != "e" {
				t.Fatal("分支遗漏的待整理章节也应参与排序")
			}
		}
	}
	for id, want := range map[int][]string{42: {"d", "e", "c", "b", "a"}, 43: {"b", "a"}} {
		books, err := library.ReadingOrder(s, "a", id)
		if err != nil || len(books) != len(want) {
			t.Fatal(books, err)
		}
		for i, book := range books {
			if book.GID != want[i] {
				t.Fatal(books, want)
			}
		}
	}
}

func TestKavitaTiedSpecialsKeepTreeOrder(t *testing.T) {
	s := openBrowsingSample(t, `
        INSERT INTO manga(gid,title,target_folder,status,is_special,updated_at) VALUES
            ('a','花絮2','A','organized',1,CURRENT_TIMESTAMP),
            ('b','花絮02','A','organized',1,CURRENT_TIMESTAMP),
            ('z','Z','A','organized',1,CURRENT_TIMESTAMP),
            ('y','A','A','organized',1,CURRENT_TIMESTAMP);
        INSERT INTO series VALUES (42,'番外','A'),(43,'同号特典','A'),(44,'零号','A');
        INSERT INTO manga_series VALUES ('b',42,NULL,1),('a',42,NULL,2),
          ('y',43,'4',1),('z',43,'4',2),('y',44,'0',1),('z',44,'0',2);`)
	tree, err := s.Tree()
	if err != nil {
		t.Fatal(err)
	}
	if len(tree[1].Children) != 3 {
		t.Fatal(tree[1].Children)
	}
	for _, branch := range tree[1].Children {
		first := "z"
		if branch.SeriesID == 42 {
			first = "a"
		}
		got, err := library.ReadingOrder(s, first, branch.SeriesID)
		if err != nil || len(got) != 2 || branch.CoverGID != first || got[0].GID != branch.CoverGID || got[1].GID != branch.Children[1].GID || branch.Children[0].ChapterOrder != branch.Children[1].ChapterOrder {
			t.Fatalf("同号或自然序并列时，封面和连读应按树序，得到 %s, %v, %v", branch.CoverGID, got, err)
		}
	}
}

func TestKavitaNaturalOrderUsesRecoveredSubtitleOnlyWithMarker(t *testing.T) {
	s := openBrowsingSample(t, `
        CREATE TABLE config(key TEXT PRIMARY KEY,value TEXT);
        INSERT INTO config VALUES('desktop.recovered_subtitle:a','A');
        INSERT INTO manga(gid,title,target_folder,status,is_special,updated_at) VALUES
            ('b','B','A','organized',1,CURRENT_TIMESTAMP),
            ('a','番外 A','A','organized',1,CURRENT_TIMESTAMP),
            ('c','番外 0','A','organized',1,CURRENT_TIMESTAMP);
        INSERT INTO series VALUES (42,'番外','A');
        INSERT INTO manga_series VALUES ('b',42,NULL,1),('a',42,NULL,2),('c',42,NULL,3);`)
	tree, err := s.Tree()
	if err != nil {
		t.Fatal(err)
	}
	branch := tree[1].Children[0]
	got, err := library.ReadingOrder(s, "a", 42)
	if err != nil || len(got) != 3 || branch.CoverGID != "a" || got[0].GID != "a" || got[1].GID != "b" || got[2].GID != "c" {
		t.Fatalf("仅恢复标记匹配时使用原副标题，得到 %s, %v, %v", branch.CoverGID, got, err)
	}
}
