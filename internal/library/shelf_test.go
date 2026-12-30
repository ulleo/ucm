package library_test

import (
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestShelfReadOnlySearchAndReopen(t *testing.T) {
	books := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,status,packed_path,notes,updated_at) VALUES
 ('ehv:1','春','packed','春.cbz',NULL,CURRENT_TIMESTAMP),
 ('ehv:2','夏','pending',NULL,'第二章备注',CURRENT_TIMESTAMP),
 ('ehv:3','冬','organized',NULL,NULL,CURRENT_TIMESTAMP);
 INSERT INTO series VALUES (42,'四季','甲');
 INSERT INTO manga_series VALUES ('ehv:1',42,'1',1),('ehv:2',42,'2-3',2);
 INSERT INTO tag_definitions VALUES (1,'artist','alpha','甲'),(2,'group','beta','乙');
 INSERT INTO tags VALUES (1,'ehv:2',1,NULL),(2,'ehv:1',2,NULL);`)
	shelf, err := library.OpenShelf(books)
	if err != nil {
		t.Fatal(err)
	}
	tags, err := shelf.Tags("甲")
	if err != nil || len(tags) != 1 || tags[0].Namespace != "artist" || tags[0].Name != "alpha" {
		t.Fatal("应按译名找到作者标签", tags, err)
	}
	group, err := shelf.Tags("beta")
	if err != nil || len(group) != 1 {
		t.Fatal("应按原名找到社团标签", group, err)
	}
	var cardID string
	for _, filter := range []library.ShelfFilter{
		{Query: "夏"}, {Tags: []library.ShelfTagKey{tags[0].ShelfTagKey}},
		{Query: "春", Tags: []library.ShelfTagKey{tags[0].ShelfTagKey, group[0].ShelfTagKey}},
		{Query: "乙", Tags: []library.ShelfTagKey{tags[0].ShelfTagKey}},
	} {
		index, err := shelf.List(filter)
		if err != nil || len(index.Cards) != 1 || len(index.Groups) == 0 {
			t.Fatal("应只命中一个系列并保留分组", index, err)
		}
		card := index.Cards[0]
		if card.Title != "四季" || len(card.Members) != 2 || card.Members[0].BookID != "ehv:1" || card.Members[1].Chapter != "2-3" {
			t.Fatal("命中第二章应保留完整系列和章序", card)
		}
		if cardID != "" && card.CardID != cardID {
			t.Fatal("各筛选应指向同一卡片", card)
		}
		cardID = card.CardID
	}
	if _, err := shelf.List(library.ShelfFilter{Tags: []library.ShelfTagKey{tags[0].ShelfTagKey, {}}}); err == nil {
		t.Error("无效标签不可静默忽略")
	}
	detail, err := shelf.Detail(cardID)
	if err != nil || len(detail.Members) != 2 || detail.Members[1].Notes != "第二章备注" || !slices.Equal(detail.Members[1].TagDetails, tags) {
		t.Fatal("详情应包含命中章节的备注和标签", detail, err)
	}
	if m := detail.Members[0]; m.Readable || m.PathID != "" || m.Reason == "" {
		t.Fatal("只读工作库不可凭入库状态提供正文", m)
	}
	if _, err := books.Open(); err != nil {
		t.Fatal(err)
	}
	if _, err := shelf.List(library.ShelfFilter{}); err == nil {
		t.Error("重开同一库后旧书架不应再返回列表")
	}
	if _, err := shelf.Tags("甲"); err == nil {
		t.Error("重开同一库后旧书架不应再返回标签")
	}
	if _, err := shelf.Detail(cardID); err == nil {
		t.Error("重开同一库后旧书架不应再返回详情")
	}
}

func TestShelfDetailTagGroups(t *testing.T) {
	books := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,status,updated_at) VALUES ('ehv:1','春','pending',CURRENT_TIMESTAMP);
 INSERT INTO tag_definitions VALUES
 (1,'z','za',NULL),(2,'tag','tea',NULL),(3,'other','blue',NULL),(4,'female','sun',NULL),
 (5,'male','moon',NULL),(6,'parody','summer',NULL),(7,'character','spring',NULL),
 (8,'language','zh',NULL),(9,'cosplayer','green',NULL),(10,'group','sky',NULL),
 (11,'artist','rain',NULL),(12,'a','aa',NULL),(13,'tag','snow',NULL),(14,'z','zb',NULL),(15,'','wind',NULL);
 INSERT INTO tags SELECT id,'ehv:1',id,NULL FROM tag_definitions;`)
	shelf, err := library.OpenShelf(books)
	if err != nil {
		t.Fatal(err)
	}
	card, err := shelf.Detail("book:ehv:1")
	if err != nil {
		t.Fatal(err)
	}
	want := []library.ShelfTagGroup{
		{Namespace: "artist", Indexes: []int{10}}, {Namespace: "group", Indexes: []int{9}},
		{Namespace: "cosplayer", Indexes: []int{8}}, {Namespace: "language", Indexes: []int{7}},
		{Namespace: "character", Indexes: []int{6}}, {Namespace: "parody", Indexes: []int{5}},
		{Namespace: "male", Indexes: []int{4}}, {Namespace: "female", Indexes: []int{3}},
		{Namespace: "other", Indexes: []int{2}}, {Namespace: "tag", Indexes: []int{1, 12}},
		{Namespace: "z", Indexes: []int{0, 13}}, {Namespace: "a", Indexes: []int{11}},
		{Namespace: "", Indexes: []int{14}},
	}
	member := card.Members[0]
	if !reflect.DeepEqual(member.TagGroups, want) {
		t.Fatal("内置类型按固定顺序，自定义类型按首次出现顺序，同组保留关联顺序", member.TagGroups)
	}
	for _, group := range member.TagGroups {
		for _, i := range group.Indexes {
			if member.TagDetails[i].Namespace != group.Namespace {
				t.Fatal("分组索引应对应本册原顺序中的标签", group, member.TagDetails)
			}
		}
	}
}

func TestShelfDetailRechecksPackedCBZ(t *testing.T) {
	books, path := viewerBooks(t, coverPNG(t, 11, 12), coverPNG(t, 13, 14))
	shelf, err := library.OpenShelf(books)
	if err != nil {
		t.Fatal(err)
	}
	index, err := shelf.List(library.ShelfFilter{})
	if err != nil || len(index.Cards) != 1 {
		t.Fatal(index, err)
	}
	id := index.Cards[0].CardID
	card, err := shelf.Detail(id)
	if err != nil || len(card.Members) != 1 || !card.Members[0].Readable || card.Members[0].PageCount != 2 {
		t.Fatal("已入库正文应可读，页数应排除附件", card, err)
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	card, err = shelf.Detail(id)
	if err != nil || len(card.Members) != 1 || card.Members[0].Readable || card.Members[0].PageCount != 0 || card.Members[0].Reason == "" {
		t.Fatal("登记包移走后不可回退到原件或复用旧页数", card, err)
	}
}
