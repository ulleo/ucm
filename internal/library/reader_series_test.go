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
	want := []string{"ehv:6", "ehv:7", "ehv:2", "ehv:3", "ehv:1", "ehv:5", "ehv:4", "local:8", "ehv:10", "ehv:9", "ehv:11"}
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
