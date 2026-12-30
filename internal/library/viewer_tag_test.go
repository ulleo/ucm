package library_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestShelfGroupTagRequiresUniqueAttachedIdentity(t *testing.T) {
	s := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,target_folder,status,updated_at) VALUES
 ('ehv:1','春','甲 (alpha)','organized',CURRENT_TIMESTAMP),
 ('ehv:2','夏','旧译 (club)','organized',CURRENT_TIMESTAMP),
 ('ehv:3','秋','舞者','organized',CURRENT_TIMESTAMP),
 ('ehv:4','冬','同名','organized',CURRENT_TIMESTAMP),
 ('ehv:5','雨','同名','organized',CURRENT_TIMESTAMP),
 ('ehv:6','晴','同译','organized',CURRENT_TIMESTAMP),
 ('ehv:7','雪','自定义','organized',CURRENT_TIMESTAMP),
 ('ehv:8','花','多作者','organized',CURRENT_TIMESTAMP),
 ('ehv:9','草','_unknown','organized',CURRENT_TIMESTAMP),
 ('ehv:10','树','甲 (alpha)','pending',CURRENT_TIMESTAMP),
 ('ehv:11','风',NULL,'organized',CURRENT_TIMESTAMP);
 INSERT INTO series VALUES (42,'空系列','club');
 INSERT INTO tag_definitions VALUES
 (1,'artist','alpha','甲'),(2,'group','club','社团'),(3,'cosplayer','dance','舞者'),
 (4,'artist','同名',NULL),(5,'group','同名',NULL),
 (6,'artist','a','同译'),(7,'artist','b','同译'),
 (8,'custom','自定义',NULL),(9,'artist','自定义',NULL),
 (10,'artist','多作者',NULL),(11,'group','_unknown',NULL),(12,'group','alpha','甲');
 INSERT INTO tags VALUES
 (1,'ehv:1',1,NULL),(2,'ehv:1',1,NULL),(3,'ehv:1',9,NULL),
 (4,'ehv:2',2,NULL),(5,'ehv:3',3,NULL),(6,'ehv:4',4,NULL),(7,'ehv:5',5,NULL),
 (8,'ehv:6',6,NULL),(9,'ehv:6',7,NULL),(10,'ehv:7',8,NULL),
 (11,'ehv:8',10,NULL),(12,'ehv:9',11,NULL),(13,'ehv:10',12,NULL),(14,'ehv:11',1,NULL);`)
	shelf, err := library.OpenShelf(s)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]viewerTag{
		"甲 (alpha)": {Namespace: "artist", Name: "alpha", DisplayName: "甲"},
		"alpha":     {Namespace: "artist", Name: "alpha", DisplayName: "甲"},
		"旧译 (club)": {Namespace: "group", Name: "club", DisplayName: "社团"},
		"舞者":        {Namespace: "cosplayer", Name: "dance", DisplayName: "舞者"},
	}
	for _, query := range []string{"", "冬"} {
		result, err := shelf.List(library.ShelfFilter{Query: query})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Groups) != 11 {
			t.Fatalf("筛选不应增减分组 %+v", result.Groups)
		}
		got := map[string]viewerTag{}
		for _, group := range result.Groups {
			if tag := group.Tag; tag != nil {
				got[group.Name] = viewerTag{Namespace: tag.Namespace, Name: tag.Name, DisplayName: tag.DisplayName}
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("搜索 %q，分组标签为 %+v，应为 %+v", query, got, want)
		}
	}
}

func TestShelfGroupOrderUsesOriginalFoldersBeforeRemovingTagImages(t *testing.T) {
	s := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,status,updated_at) VALUES
 ('ehv:1','春','organized',CURRENT_TIMESTAMP),('ehv:2','秋','organized',CURRENT_TIMESTAMP);
 INSERT INTO tag_definitions VALUES (1,'artist','![图](https://example.invalid/test.png)z','乙'),(2,'artist','a','甲');
 INSERT INTO tags VALUES (1,'ehv:1',1,NULL),(2,'ehv:2',2,NULL);`)
	shelf, err := library.OpenShelf(s)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := shelf.List(library.ShelfFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Groups) != 3 || catalog.Groups[1].Name != "z" || catalog.Groups[2].Name != "a" {
		t.Fatal("去除图标只应改变显示文字，保留桌面原目录排序", catalog.Groups)
	}
}

func TestViewerGroupTagChangesCatalogVersion(t *testing.T) {
	s, _ := packSetup(t)
	v := viewerAt(t, s, t.TempDir())
	before := ask(t, v, "catalog", body{}, "")
	editPack(t, s, `
 INSERT INTO tag_definitions VALUES (1,'artist','Artist','画家','manual',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
 INSERT INTO tags VALUES (1,'ehv:42',1,'manual',CURRENT_TIMESTAMP);`)
	after := ask(t, v, "catalog", body{"version": before.Version}, "")
	if after.Unchanged || before.Version == after.Version || !slices.Equal(before.Groups, after.Groups) {
		t.Fatal("新关联应改变书目版本，保留原分组编号、名称与类型", before, after)
	}
	if !ask(t, v, "catalog", body{"version": after.Version}, "").Unchanged {
		t.Fatal("重复请求同一分组标签不应改变版本")
	}
}

func TestViewerTagSearchKeepsCompleteSeriesAndExactIdentity(t *testing.T) {
	s := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,status,updated_at,notes) VALUES
 ('ehv:1','春','organized',CURRENT_TIMESTAMP,'private-marker'),
 ('ehv:2','夏','pending',CURRENT_TIMESTAMP,'private-marker'),
 ('ehv:3','冬','organized',CURRENT_TIMESTAMP,NULL);
 INSERT INTO series VALUES (42,'四季','甲'),(43,'夏日','乙');
 INSERT INTO manga_series VALUES ('ehv:1',42,'1',1),('ehv:2',42,'2-3',2),('ehv:2',43,'3',3);
 INSERT INTO tag_definitions VALUES (1,'artist','alpha','同名'),(2,'group','alpha','同名'),(3,'artist','beta','同名');
 INSERT INTO tags VALUES (1,'ehv:2',1,NULL),(2,'ehv:2',1,NULL),(3,'ehv:3',2,NULL),(4,'ehv:3',3,NULL);`)
	v := viewerAt(t, s, t.TempDir())
	all := ask(t, v, "catalog", body{}, "")
	filter := body{"tag": body{"namespace": "artist", "name": "alpha"}}
	ask(t, v, "catalog", filter, "changed")
	filter["epoch"] = all.Library.Epoch
	found := ask(t, v, "catalog", filter, "")
	if len(found.Cards) != 2 || found.Version == all.Version {
		t.Fatal("应只命中同标签的两个系列", found)
	}
	for _, card := range found.Cards {
		if card.SeriesID == "42" {
			if len(card.Members) != 2 || card.Members[0].BookID != "ehv:1" || card.Members[1].Chapter != "2-3" {
				t.Fatal("命中第二章仍应保留全系列", card)
			}
		} else if card.SeriesID != "43" {
			t.Fatal("不能按同名或同译名匹配", card)
		}
	}
	filter["version"] = found.Version
	if !ask(t, v, "catalog", filter, "").Unchanged {
		t.Fatal("同一筛选的版本不稳定")
	}
	filter["tag"] = body{"namespace": "group", "name": "alpha"}
	if cards := ask(t, v, "catalog", filter, "").Cards; len(cards) != 1 || cards[0].CardID != "book:ehv:3" {
		t.Fatal("应匹配单本所属的社团", cards)
	}
	filter["tag"] = body{"namespace": "artist", "name": "同名"}
	if cards := ask(t, v, "catalog", filter, "").Cards; len(cards) != 0 {
		t.Fatal("不按译名猜测", cards)
	}
	filter["tag"] = body{"namespace": "artist", "name": ""}
	ask(t, v, "catalog", filter, "invalid")
}

func TestViewerCombinedSearchAcrossChapters(t *testing.T) {
	s := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,status,updated_at) VALUES
 ('ehv:1','春','organized',CURRENT_TIMESTAMP),('ehv:2','夏','pending',CURRENT_TIMESTAMP),
 ('ehv:3','秋','pending',CURRENT_TIMESTAMP),('ehv:4','冬','organized',CURRENT_TIMESTAMP);
 INSERT INTO series VALUES (42,'四季','甲'),(43,'节气','乙');
 INSERT INTO manga_series VALUES
 ('ehv:1',42,'1',1),('ehv:2',42,'2',2),('ehv:3',42,'3',3),('ehv:2',43,'1',1),('ehv:3',43,'2',2);
 INSERT INTO tag_definitions VALUES
 (1,'artist','alpha','同名'),(2,'group','alpha','同名'),
 (3,'custom','A![图](https://example.invalid/private-marker.png)BC','红![图](data:image/png;base64,QUJD)叶');
 INSERT INTO tags VALUES
 (1,'ehv:1',1,NULL),(2,'ehv:2',2,NULL),(3,'ehv:3',3,NULL),
 (4,'ehv:4',1,NULL),(5,'ehv:4',2,NULL),(6,'ehv:2',2,NULL);`)
	v := viewerAt(t, s, t.TempDir())
	epoch := v.Library().Epoch
	a := body{"namespace": "artist", "name": "alpha"}
	b := body{"namespace": "group", "name": "alpha"}
	tags := []body{a, b, a}
	ask(t, v, "catalog", body{"tags": tags}, "changed")
	ask(t, v, "catalog", body{"epoch": epoch, "tag": a, "tags": tags}, "invalid")
	ask(t, v, "catalog", body{"epoch": epoch, "tags": []body{a, {"namespace": "group"}}}, "invalid")
	both := ask(t, v, "catalog", body{"epoch": epoch, "tags": tags}, "")
	if len(both.Cards) != 2 {
		t.Fatal("应命中跨章系列与单本，重复条件和关联不影响结果", both.Cards)
	}
	for _, q := range []string{"四季", "秋", " AbC ", "红叶"} {
		cards := ask(t, v, "catalog", body{"epoch": epoch, "tags": tags, "query": q}, "").Cards
		if len(cards) != 1 || cards[0].SeriesID != "42" || len(cards[0].Members) != 3 || cards[0].Members[0].BookID != "ehv:1" {
			t.Fatalf("%q 与各标签可由不同章命中，结果必须保留完整系列 %+v", q, cards)
		}
	}
	for _, q := range []string{"节气", "private-marker", "QUJD", "base64", ".png"} {
		if cards := ask(t, v, "catalog", body{"epoch": epoch, "tags": tags, "query": q}, "").Cards; len(cards) != 0 {
			t.Fatalf("不得跨系列拼凑条件或匹配图标内容 %q %+v", q, cards)
		}
	}
	if cards := ask(t, v, "catalog", body{"epoch": epoch, "query": "叶"}, "").Cards; len(cards) != 2 {
		t.Fatal("直接输入译名片段应命中两套完整系列", cards)
	}
}

func TestViewerTagSearchIsNotLimitedToSuggestions(t *testing.T) {
	s := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,status,updated_at) VALUES
 ('ehv:1','春','organized',CURRENT_TIMESTAMP),('ehv:2','夏','organized',CURRENT_TIMESTAMP);
 WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<25)
 INSERT INTO tag_definitions SELECT n,'custom','tag'||n,'标签'||n FROM seq;
 INSERT INTO tags SELECT id,'ehv:1',id,NULL FROM tag_definitions;
 INSERT INTO tags VALUES(26,'ehv:2',25,NULL);`)
	v := viewerAt(t, s, t.TempDir())
	epoch := v.Library().Epoch
	if tags := viewerTagCandidates(t, v, "标签"); len(tags) != 24 {
		t.Fatal("候选只需展示前 24 项", tags)
	}
	req := body{"epoch": epoch, "query": "标签"}
	if cards := ask(t, v, "catalog", req, "").Cards; len(cards) != 2 {
		t.Fatal("输入文字检索仍应覆盖第 25 项", cards)
	}
	var tags []body
	for i := 1; i <= 25; i++ {
		tags = append(tags, body{"namespace": "custom", "name": fmt.Sprintf("tag%d", i)})
	}
	req["tags"] = tags
	if cards := ask(t, v, "catalog", req, "").Cards; len(cards) != 1 || cards[0].CardID != "book:ehv:1" {
		t.Fatal("应同时满足全部 25 个标签", cards)
	}
}

func TestViewerTitleSearchPreservesChapters(t *testing.T) {
	s := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,final_title,title_japanese,sub_title,status,updated_at) VALUES
 ('ehv:1','春',NULL,NULL,NULL,'organized',CURRENT_TIMESTAMP),
 ('ehv:2','Summer ＡＢＣ','夏','なつ','雨后 Été','pending',CURRENT_TIMESTAMP),
 ('ehv:3','雪','冬日',NULL,NULL,'organized',CURRENT_TIMESTAMP);
 INSERT INTO series VALUES (42,'四季','甲');
 INSERT INTO manga_series VALUES ('ehv:1',42,'1',1),('ehv:2',42,'2-3',2);`)
	v := viewerAt(t, s, t.TempDir())
	epoch := v.Library().Epoch
	ask(t, v, "catalog", body{"query": "四季"}, "changed")
	ask(t, v, "catalog", body{"epoch": epoch, "query": "夏", "tag": body{"name": "夏"}}, "invalid")
	for _, q := range []string{"四季", "  SuM ", "夏", "なつ", "雨后", "été", "ＡＢＣ"} {
		cards := ask(t, v, "catalog", body{"epoch": epoch, "query": q}, "").Cards
		if len(cards) != 1 || cards[0].SeriesID != "42" || len(cards[0].Members) != 2 ||
			cards[0].Members[0].Title != "春" || cards[0].Members[1].Chapter != "2-3" {
			t.Fatalf("搜索 %q 未保留完整系列 %+v", q, cards)
		}
	}
	if cards := ask(t, v, "catalog", body{"epoch": epoch, "query": "雪"}, "").Cards; len(cards) != 1 || cards[0].Title != "冬日" {
		t.Fatal("单本按原题查找时仍应显示整理后标题", cards)
	}
}

func viewerTagCandidates(t *testing.T, v *library.Viewer, query string) []viewerTag {
	t.Helper()
	w := viewerCall(t, v, "phone", "tags", body{"epoch": v.Library().Epoch, "query": query})
	var got struct{ Tags []viewerTag }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got.Tags == nil || strings.Contains(w.Body.String(), "private-marker") {
		t.Fatalf("候选 %q 返回 %d %.300s %v", query, w.Code, w.Body.String(), err)
	}
	return got.Tags
}

func TestViewerDuplicateTagDefinitionsCountOnceBeforeCandidateLimit(t *testing.T) {
	icon := "![图](data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(coverPNG(t, 7, 5))) + ")"
	s := openBrowsingSample(t, fmt.Sprintf(`
 INSERT INTO manga(gid,title,status,updated_at) VALUES ('ehv:1','四季','pending',CURRENT_TIMESTAMP);
 WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<24)
 INSERT INTO tag_definitions SELECT n,'artist','rain','小雨' FROM seq;
 INSERT INTO tag_definitions VALUES (25,'artist','rain','雨%s'),(26,'group','rain','春雨');
 INSERT INTO tags SELECT id,'ehv:1',id,NULL FROM tag_definitions;`, icon))
	v := viewerAt(t, s, t.TempDir())
	got := viewerTagCandidates(t, v, "雨")
	if len(got) != 2 || got[0].Namespace != "artist" || got[0].DisplayName != "雨" || got[1].Namespace != "group" {
		t.Fatalf("同一标签只保留最佳命中，不能挤掉其他类型的候选 %+v", got)
	}
	req := body{"epoch": v.Library().Epoch, "version": got[0].Icon, "tag": body{"namespace": "artist", "name": "rain"}}
	w := viewerCall(t, v, "phone", "tag-icon", req)
	if cfg, err := png.DecodeConfig(w.Body); w.Code != 200 || err != nil || cfg.Width != 7 {
		t.Fatal("候选使用后续定义的图标时仍可取图", w.Code, cfg, err)
	}
}

func TestViewerTagCandidatesUseAttachedNamesAndCleanTranslations(t *testing.T) {
	s := openBrowsingSample(t, `
 INSERT INTO manga(gid,title,status,updated_at) VALUES ('ehv:1','四季','pending',CURRENT_TIMESTAMP);
 INSERT INTO tag_definitions VALUES
 (1,'tag','sunrain','晨雨'),(2,'cosplayer','rain dance','雨舞'),
 (3,'artist','Rain','![alt-marker](https://example.invalid/private-marker(a(1)).png)雨'),(4,'group','Rain','雨![图](data:image/png;base64,QUJD'),
 (5,'tag','rainbow','彩雨'),(6,'artist','rainy','雨天');
 INSERT INTO tags VALUES (1,'ehv:1',1,NULL),(2,'ehv:1',2,NULL),(3,'ehv:1',3,NULL),
 (4,'ehv:1',4,NULL),(5,'ehv:1',3,NULL),(6,'missing',6,NULL);`)
	v := viewerAt(t, s, t.TempDir())
	ask(t, v, "tags", body{"query": "雨"}, "changed")
	ask(t, v, "tags", body{"epoch": v.Library().Epoch, "query": "  "}, "invalid")
	want := []viewerTag{
		{Namespace: "artist", Name: "Rain", DisplayName: "雨"},
		{Namespace: "group", Name: "Rain", DisplayName: "雨"},
		{Namespace: "cosplayer", Name: "rain dance", DisplayName: "雨舞"},
		{Namespace: "tag", Name: "sunrain", DisplayName: "晨雨"},
	}
	for _, query := range []string{"  rAiN ", "雨"} {
		got := viewerTagCandidates(t, v, query)
		if len(got) == 0 || got[0].Icon == "" {
			t.Fatalf("候选 %q 缺少图标摘要", query)
		}
		want[0].Icon = got[0].Icon
		if !slices.Equal(got, want) {
			t.Errorf("候选 %q 应按精确、前缀、包含排序，只列出已关联标签且保留类型，实际 %+v", query, got)
		}
	}
	for _, query := range []string{"private-marker", "alt-marker", ".png", "QUJD", "base64"} {
		if got := viewerTagCandidates(t, v, query); len(got) != 0 {
			t.Errorf("图标内容 %q 不应命中 %+v", query, got)
		}
	}
}

func TestViewerTagImageInOriginalName(t *testing.T) {
	icon := func(w int) string {
		return "![小[图]\\]private-marker](data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(coverPNG(t, w, 4))) + ")"
	}
	picture := icon(5)
	original := "win" + picture + "ter"
	s := openBrowsingSample(t, fmt.Sprintf(`
 INSERT INTO manga(gid,title,status,updated_at) VALUES
 ('ehv:1','甲','organized',CURRENT_TIMESTAMP),('ehv:2','乙','organized',CURRENT_TIMESTAMP);
 INSERT INTO tag_definitions VALUES
 (1,'artist','%s','冬日'),(2,'artist','winter','冬日'),(3,'custom','%s','雪%s');
 INSERT INTO tags VALUES (1,'ehv:1',1,NULL),(2,'ehv:2',2,NULL),(3,'ehv:2',3,NULL);`, original, picture, icon(7)))
	v := viewerAt(t, s, t.TempDir())
	epoch := v.Library().Epoch
	candidates := viewerTagCandidates(t, v, "winter")
	nameHash := fmt.Sprintf("%x", sha256.Sum256([]byte(original)))
	if len(candidates) != 2 || candidates[0].Name != "winter" || candidates[0].NameHash != nameHash ||
		candidates[0].Icon == "" || candidates[1].NameHash != "" || candidates[1].Icon != "" {
		t.Fatal("带图原名应传纯文字和原名摘要，纯文本原名保持不变", candidates)
	}
	for _, query := range []string{"base64", "private-marker"} {
		if got := viewerTagCandidates(t, v, query); len(got) != 0 {
			t.Fatal("原名中的图标不参与匹配", got)
		}
	}
	detail := body{"epoch": epoch, "operation": "metadata", "cardId": "book:ehv:1"}
	member := ask(t, v, "detail", detail, "").Card.Members[0]
	if !slices.Equal(member.TagDetails, candidates[:1]) || member.Group != "winter" {
		t.Fatal("章节详情与分组均应去除图片标记", member)
	}
	w := viewerCall(t, v, "phone", "catalog", body{})
	var catalog struct {
		Groups []struct {
			Name string
			Tag  *viewerTag
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &catalog); err != nil || w.Code != 200 || strings.Contains(w.Body.String(), "private-marker") || strings.Contains(w.Body.String(), "base64") {
		t.Fatalf("分组不应暴露原图 %d %.300s %v", w.Code, w.Body.String(), err)
	}
	var groupTags []viewerTag
	for _, group := range catalog.Groups {
		if group.Name == "winter" && group.Tag != nil {
			groupTags = append(groupTags, *group.Tag)
		}
	}
	if len(groupTags) != 2 || !slices.Contains(groupTags, candidates[0]) || !slices.Contains(groupTags, candidates[1]) {
		t.Fatal("可见名相同的不同分组仍须保留各自原名摘要和图标", groupTags)
	}
	pure := viewerTagCandidates(t, v, "雪")
	if len(pure) != 1 || pure[0].Name != "" || pure[0].NameHash == "" {
		t.Fatal("纯图片原名仍需保留精确身份", pure)
	}
	for _, test := range []struct {
		tag   viewerTag
		card  string
		width int
	}{{candidates[0], "book:ehv:1", 5}, {candidates[1], "book:ehv:2", 0}, {pure[0], "book:ehv:2", 7}} {
		tag := test.tag
		key := body{"namespace": tag.Namespace, "name": tag.Name, "nameHash": tag.NameHash}
		req := body{"epoch": epoch, "tag": key}
		if cards := ask(t, v, "catalog", req, "").Cards; len(cards) != 1 || cards[0].CardID != test.card {
			t.Fatal("不得混淆同名标签", cards)
		}
		if test.width == 0 {
			continue
		}
		req["version"] = tag.Icon
		w := viewerCall(t, v, "phone", "tag-icon", req)
		if cfg, err := png.DecodeConfig(w.Body); w.Code != 200 || err != nil || cfg.Width != test.width {
			t.Fatal("译名图标优先，未提供时使用原名图标", w.Code, cfg, err)
		}
		key["name"] = "错误"
		ask(t, v, "tag-icon", req, "unavailable")
	}
	for _, key := range []body{
		{"namespace": "artist", "name": "winter", "nameHash": strings.Repeat("0", 64)},
		{"namespace": "artist", "name": "different", "nameHash": nameHash},
		{"namespace": "custom", "name": "winter", "nameHash": nameHash},
	} {
		if cards := ask(t, v, "catalog", body{"epoch": epoch, "tag": key}, "").Cards; len(cards) != 0 {
			t.Fatal("类型、原名摘要和可见名均须匹配", cards)
		}
	}
}

func TestViewerSearchPaginatesReadOnlyCopyWithoutOptionalColumns(t *testing.T) {
	s := openBrowsingSample(t, `
 DROP TABLE tags; DROP TABLE tag_definitions;
 ALTER TABLE manga DROP COLUMN title_japanese;
 ALTER TABLE manga DROP COLUMN sub_title;
 WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<514)
 INSERT INTO manga(gid,title,status,updated_at)
 SELECT 'ehv:'||n,CASE WHEN n%2=0 THEN '春' ELSE '夏' END,'pending',CURRENT_TIMESTAMP FROM seq;`)
	v := viewerAt(t, s, t.TempDir())
	epoch := v.Library().Epoch
	filter := body{"epoch": epoch, "tag": body{"namespace": "artist", "name": "春"}}
	if len(viewerTagCandidates(t, v, "春")) != 0 || len(ask(t, v, "catalog", filter, "").Cards) != 0 {
		t.Fatal("无标签表时不应把标题当标签")
	}
	first := ask(t, v, "catalog", body{"epoch": epoch, "query": "春"}, "")
	if !first.Library.ReadOnly || len(first.Cards) != 256 || first.Cursor == "" {
		t.Fatal("应先筛选再分页", len(first.Cards), first.Cursor)
	}
	last := ask(t, v, "catalog", body{"epoch": epoch, "cursor": first.Cursor}, "")
	if last.Version != first.Version || last.SnapshotID != first.SnapshotID || len(last.Cards) != 1 || last.Cursor != "" {
		t.Fatal("续页应复用同一份筛选快照", last)
	}
	seen := map[string]bool{}
	for _, card := range append(first.Cards, last.Cards...) {
		if seen[card.CardID] || card.Title != "春" || len(card.Members) != 1 || card.Members[0].Readable {
			t.Fatal("只读搜索混入无关、重复或可读的作品", card)
		}
		seen[card.CardID] = true
	}
}
