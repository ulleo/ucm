package library_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/pagecodec"
)

func viewerAt(t *testing.T, s *library.Service, dir string) *library.Viewer {
	t.Helper()
	v, err := library.NewViewer(s, dir)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestViewerLibraryFollowsSuccessfulSwitchOnly(t *testing.T) {
	s, p := packSetup(t)
	if err := os.MkdirAll(p.Kavita, 0700); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	v := viewerAt(t, s, dir)
	first := v.Library()
	if first.Epoch == "" || first.WorkspaceID == "" || first.TargetID == "" || first.ReadOnly {
		t.Fatal(first)
	}
	if _, err := s.Configure(library.Setup{Mode: "save"}); err == nil || v.Library() != first {
		t.Fatal("切换失败不应丢失原库")
	}
	other := p
	other.Kavita = t.TempDir()
	for _, paths := range []library.Paths{other, p} {
		if _, err := s.Configure(library.Setup{Mode: "save", Paths: paths}); err != nil {
			t.Fatal(err)
		}
	}
	last := v.Library()
	if first.Epoch == last.Epoch || first.WorkspaceID != last.WorkspaceID || first.TargetID != last.TargetID {
		t.Fatal("切回时仅访问代次更新", last)
	}
	restarted := viewerAt(t, s, dir).Library()
	if restarted.Epoch == last.Epoch || restarted.WorkspaceID != last.WorkspaceID || restarted.TargetID != last.TargetID {
		t.Fatal("重启后库身份应稳定", restarted)
	}
}

func TestViewerExportProtectsSources(t *testing.T) {
	s, p := packSetup(t)
	if _, err := library.NewViewer(s, filepath.Join(p.Download, "state")); err == nil {
		t.Fatal("设置写入来源")
	}
	v := viewerAt(t, s, t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "reader.apk")
	if err := v.ExportAPK(path, []byte("apk")); err != nil {
		t.Fatal(err)
	}
	if err := v.ExportAPK(path, []byte("changed")); err == nil || string(readBytes(t, path)) != "apk" {
		t.Fatal("不能覆盖已有文件")
	}
	link := filepath.Join(dir, "source")
	if err := os.Symlink(p.Download, link); err != nil {
		t.Skip(err)
	}
	if err := v.ExportAPK(filepath.Join(link, "viewer.apk"), []byte("apk")); err == nil {
		t.Fatal("越界导出")
	}
}

type viewerMember struct {
	PageCount                                                    int
	BookID, PathID, Title, Chapter, Status, Reason, Group, Cover string
	Readable, Special                                            bool
	Tags, Authors, Series                                        []string
	Language, Category, Notes                                    string
	TagDetails                                                   []viewerTag
	TagGroups                                                    []library.ShelfTagGroup
}
type viewerTag struct{ Namespace, Name, DisplayName, Icon, NameHash string }
type viewerCard struct {
	CardID, SeriesID, Title, Cover string
	GroupIDs                       []string
	Members                        []viewerMember
}

type viewerReply struct {
	Scan    int64
	Removed []struct {
		PathID string
		Scan   int64
	}
	Session, PackageVersion, Operation string
	Total, Page, Part                  int
	Strip                              bool
	Members                            []viewerMember
	Pages                              []*struct{ Width, Height, Parts int }
	Library                            library.ViewerLibrary
	Code, Version, Cursor, SnapshotID  string
	Unchanged                          bool
	Groups                             []struct{ GroupID, Name, Kind string }
	Cards                              []viewerCard
	Card                               viewerCard
}

type body map[string]any

func viewerCall(t testing.TB, v *library.Viewer, device, route string, fields body) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(library.WithViewerDevice(t.Context(), device), "POST", "/v1/"+route, bytes.NewReader(data))
	w := httptest.NewRecorder()
	v.ServeHTTP(w, req)
	return w
}

func ask(t *testing.T, v *library.Viewer, route string, fields body, want string) viewerReply {
	t.Helper()
	w := viewerCall(t, v, "phone", route, fields)
	var got viewerReply
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Code != want || want == "" && w.Code != 200 || want != "" && w.Code < 400 || strings.Contains(w.Body.String(), "private-marker") {
		t.Fatalf("%s 应返回 %q，实际 %d %.300s %v", route, want, w.Code, w.Body.String(), err)
	}
	return got
}

func TestViewerReadOnlyCatalogUsesCompleteSeries(t *testing.T) {
	s := openBrowsingSample(t, `
 ALTER TABLE manga ADD COLUMN created_at DATETIME;
 INSERT INTO manga(gid,title,target_folder,status,created_at,updated_at,notes,token,packed_path) VALUES
 ('ehv:1','春','A','packed','2026-01-01',CURRENT_TIMESTAMP,'private-marker','private-marker','A/private-marker.cbz'),
 ('ehv:2','雨','A','organized','2026-02-01',CURRENT_TIMESTAMP,NULL,NULL,NULL),
 ('ehv:3','夏','B','error','2026-03-01',CURRENT_TIMESTAMP,NULL,NULL,NULL),
 ('ehv:4','前言','A','pending','2026-03-01',CURRENT_TIMESTAMP,NULL,NULL,NULL);
 INSERT INTO series VALUES (42,'四季','A'),(43,'四季','B');
 INSERT INTO manga_series VALUES ('ehv:1',42,'1',1),('ehv:3',42,'2-3',2),('ehv:3',43,'1',1),('ehv:4',42,NULL,3);`)
	v := viewerAt(t, s, t.TempDir())
	got := ask(t, v, "catalog", body{}, "")
	if !got.Library.ReadOnly || got.Library.TargetID != "" || len(got.Groups) != 3 || got.Groups[0].Name != "待整理" || got.Groups[1].Name != "A" || len(got.Cards) != 3 || got.Cards[2].Title != "雨" {
		t.Fatal(got)
	}
	seasons := got.Cards[0]
	if seasons.SeriesID != "42" || got.Cards[1].SeriesID != "43" || len(seasons.Members) != 3 || len(seasons.GroupIDs) != 3 || seasons.Members[0].Title != "前言" || seasons.Members[2].Chapter != "2-3" || seasons.Cover == "" {
		t.Fatal(seasons)
	}
	detail := ask(t, v, "detail", body{"epoch": got.Library.Epoch, "cardId": seasons.CardID}, "").Card
	if detail.SeriesID != seasons.SeriesID || len(detail.Members) != 3 {
		t.Fatal("缺创建时间的旧库仍可查看系列详情", detail)
	}
	for _, m := range seasons.Members {
		if m.Readable || m.Reason == "" || m.PathID != "" {
			t.Fatalf("只读时不提供登记或正文 %+v", m)
		}
	}
}

func TestViewerSpecialEditRefreshesCatalogAndDetail(t *testing.T) {
	s, _ := editSample(t, twoOrdinaryChapters+"UPDATE manga SET status='organized';")
	v := viewerAt(t, s, t.TempDir())
	index := ask(t, v, "catalog", body{}, "")
	card := index.Cards[0]
	req := body{"epoch": index.Library.Epoch, "cardId": card.CardID, "operation": "metadata"}
	detail := ask(t, v, "detail", req, "")
	if card.Members[0].BookID != "ehv:1" || detail.Card.Members[0].Special {
		t.Fatal("初始应为普通第 1 章", card, detail.Card)
	}

	var edits []library.SeriesEdit
	if err := json.Unmarshal([]byte(`[{"gid":"ehv:1","is_special":true}]`), &edits); err != nil {
		t.Fatal(err)
	}
	if err := s.ReorderSeries(42, edits); err != nil {
		t.Fatal(err)
	}
	req["version"] = detail.Version
	next := ask(t, v, "catalog", body{"version": index.Version}, "")
	full := ask(t, v, "detail", req, "")
	if next.Unchanged || full.Unchanged || next.Version == index.Version || full.Version == detail.Version {
		t.Fatal("只切换特典也应刷新书目和详情版本")
	}
	for _, c := range []viewerCard{next.Cards[0], full.Card} {
		if c.Cover != "ehv:2" || len(c.Members) != 2 || c.Members[0].BookID != "ehv:2" ||
			c.Members[1].BookID != "ehv:1" || !c.Members[1].Special || c.Members[1].Chapter != "1" {
			t.Fatalf("特典应保留原始编号并排在普通章之后，封面跟随新首章：%+v", c)
		}
	}
}

func TestViewerRequestedMetadata(t *testing.T) {
	s, _ := packSetup(t)
	editPack(t, s, `
 UPDATE manga SET language='中文',category='漫画',notes='春日',token='private-marker',url='private-marker',
 source_path=source_path || '/private-marker',packed_path='Artist/private-marker.cbz';
 INSERT INTO manga(gid,title,source_path,status,created_at,updated_at,notes) VALUES
 ('ehv:43','夏','','pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'夏日');
 INSERT INTO series(id,name,created_at) VALUES(1,'四季',CURRENT_TIMESTAMP);
 INSERT INTO manga_series(manga_gid,series_id,chapter) VALUES('ehv:42',1,'1'),('ehv:43',1,'2-3');
 INSERT INTO tag_definitions(id,namespace,name,display_name,source,created_at,updated_at) VALUES
 (1,'group','alpha','小组','user',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 (2,'artist','alpha','![](https://example.invalid/a)甲','user',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 (3,'cosplayer','beta',NULL,'user',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 (4,'custom','gamma','丙','user',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
 INSERT INTO tags(manga_gid,tag_def_id,created_at) VALUES
 ('ehv:42',2,CURRENT_TIMESTAMP),('ehv:42',1,CURRENT_TIMESTAMP),
 ('ehv:42',3,CURRENT_TIMESTAMP),('ehv:42',4,CURRENT_TIMESTAMP);`)
	v := viewerAt(t, s, t.TempDir())
	index := ask(t, v, "catalog", body{"operation": "metadata"}, "")
	card := index.Cards[0]
	if m := card.Members[0]; m.Notes != "" || m.TagDetails != nil || m.TagGroups != nil || m.Language != "" || m.Category != "" {
		t.Fatal("书目不应返回详情资料", m)
	}
	req := body{"epoch": index.Library.Epoch, "cardId": card.CardID}
	legacy := ask(t, v, "detail", req, "")
	old := legacy.Card.Members[0]
	if old.Notes != "" || old.TagDetails != nil || old.TagGroups != nil || old.Language != "" || old.Category != "" {
		t.Fatal("普通详情请求不应返回扩展资料", old)
	}
	req["operation"], req["version"] = "counts", legacy.Version
	counts := ask(t, v, "detail", req, "")
	if counts.Unchanged || len(counts.Card.Members) != 2 {
		t.Fatal("列表页数不可复用包含图标原文的旧详情", counts)
	}
	for _, m := range counts.Card.Members {
		if m.Tags != nil || m.Authors != nil || m.TagDetails != nil || m.TagGroups != nil || m.Series != nil || m.Group != "" || m.Notes != "" {
			t.Fatal("列表统计不应包含作品资料", m)
		}
	}
	req["operation"] = "index"
	rows := ask(t, v, "detail", req, "")
	if m := rows.Card.Members[0]; len(m.TagDetails) != 4 || m.TagDetails[0].Name != "alpha" || m.TagDetails[0].Icon != "" || m.Notes != "" || m.Authors[0] != "甲" {
		t.Fatal("资料索引应只取得净化标签和作者，不取备注与图标", m)
	}
	if w := viewerCall(t, v, "desktop", "detail", req); strings.Contains(w.Body.String(), "\"notes\"") || strings.Contains(w.Body.String(), "example.invalid") {
		t.Fatal("资料索引不得传输备注或原始图片地址")
	}
	req["operation"], req["version"] = "metadata", legacy.Version
	if w := viewerCall(t, v, "", "detail", req); w.Code != 401 || strings.Contains(w.Body.String(), "春日") {
		t.Fatal("未登录请求不应取得扩展资料", w)
	}
	got := ask(t, v, "detail", req, "")
	if got.Unchanged || len(got.Card.Members) != 2 {
		t.Fatal("旧详情版本不能复用为扩展资料", got)
	}
	first, second := got.Card.Members[0], got.Card.Members[1]
	if len(first.TagDetails) != 4 || first.TagDetails[0].Icon == "" || strings.Contains(first.TagDetails[0].Icon, "https") {
		t.Fatal("图标应仅传来源摘要", first.TagDetails)
	}
	want := []viewerTag{
		{Namespace: "artist", Name: "alpha", DisplayName: "甲", Icon: first.TagDetails[0].Icon},
		{Namespace: "group", Name: "alpha", DisplayName: "小组"},
		{Namespace: "cosplayer", Name: "beta"},
		{Namespace: "custom", Name: "gamma", DisplayName: "丙"},
	}
	if first.Language != "中文" || first.Category != "漫画" || first.Notes != "春日" || !slices.Equal(first.TagDetails, want) ||
		!slices.Equal(first.Tags, []string{"甲", "小组", "beta", "丙"}) || !slices.Equal(first.Authors, first.Tags[:3]) || first.Group != "Artist" ||
		old.Tags[0] != "![](https://example.invalid/a)甲" || old.Authors[0] != old.Tags[0] {
		t.Fatal("扩展资料应清理图标并保留标签身份和关联顺序，普通请求仍沿用原字段", first, old)
	}
	wantGroups := []library.ShelfTagGroup{
		{Namespace: "artist", Indexes: []int{0}}, {Namespace: "group", Indexes: []int{1}},
		{Namespace: "cosplayer", Indexes: []int{2}}, {Namespace: "custom", Indexes: []int{3}},
	}
	if !reflect.DeepEqual(first.TagGroups, wantGroups) {
		t.Fatal("完整详情应按册返回标签分组索引", first.TagGroups)
	}
	if second.Chapter != "2-3" || second.Notes != "夏日" || second.TagDetails == nil || len(second.TagDetails) != 0 ||
		second.TagGroups == nil || len(second.TagGroups) != 0 {
		t.Fatal("应按册读取资料，缺少标签时返回空数组", second)
	}
	req["version"] = got.Version
	if !ask(t, v, "detail", req, "").Unchanged {
		t.Fatal("扩展详情版本不稳定")
	}
	editPack(t, s, "UPDATE tag_definitions SET namespace='language' WHERE id=4")
	updated := ask(t, v, "detail", req, "")
	wantGroups[3].Namespace = "language"
	if updated.Unchanged || updated.Version == got.Version || !reflect.DeepEqual(updated.Card.Members[0].TagGroups, wantGroups) {
		t.Fatal("只改标签类型也应更新扩展详情版本和分组", updated)
	}
	req["version"] = updated.Version
	editPack(t, s, "UPDATE manga SET notes='改后' WHERE gid='ehv:43'")
	if changed := ask(t, v, "detail", req, ""); changed.Unchanged || changed.Card.Members[1].Notes != "改后" {
		t.Fatal("备注变更未使扩展详情失效", changed)
	}
	req["operation"], req["version"] = "other", legacy.Version
	if !ask(t, v, "detail", req, "").Unchanged {
		t.Fatal("普通详情内容未变时应复用原版本")
	}
}

func TestViewerTagIconRequiresCurrentAssociationAndVersion(t *testing.T) {
	s, _ := packSetup(t)
	icon := func(size int) string {
		return "![private-marker](data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(coverPNG(t, size, 9))) + ")甲"
	}
	editPack(t, s, `INSERT INTO tag_definitions(id,namespace,name,display_name,source,created_at,updated_at)
 VALUES(1,'artist','alpha',?,'user',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, icon(8))
	editPack(t, s, "INSERT INTO tags(manga_gid,tag_def_id,created_at) VALUES('ehv:42',1,CURRENT_TIMESTAMP)")
	v := viewerAt(t, s, t.TempDir())
	epoch := v.Library().Epoch
	detail := body{"epoch": epoch, "cardId": "book:ehv:42", "operation": "metadata"}
	tag := ask(t, v, "detail", detail, "").Card.Members[0].TagDetails[0]
	if tag.DisplayName != "甲" || len(tag.Icon) != 43 {
		t.Fatal("内联图标应以摘要代替", tag)
	}
	req := body{"epoch": epoch, "tag": body{"namespace": "artist", "name": "alpha"}, "version": tag.Icon}
	if w := viewerCall(t, v, "", "tag-icon", req); w.Code != 401 {
		t.Fatal("图标需要登录", w.Code)
	}
	for range 2 {
		w := viewerCall(t, v, "phone", "tag-icon", req)
		cfg, err := png.DecodeConfig(w.Body)
		if err != nil || w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Version") != tag.Icon ||
			cfg.Width != 8 || cfg.Height != 9 {
			t.Fatal("应返回当前小图标", w.Code, w.Header(), cfg, err)
		}
	}
	req["url"] = "https://example.invalid"
	ask(t, v, "tag-icon", req, "invalid")
	delete(req, "url")
	editPack(t, s, "UPDATE tag_definitions SET display_name=?", icon(257))
	ask(t, v, "tag-icon", req, "unavailable")
	req["version"] = ask(t, v, "detail", detail, "").Card.Members[0].TagDetails[0].Icon
	ask(t, v, "tag-icon", req, "unavailable")
	editPack(t, s, "UPDATE tag_definitions SET display_name=?", icon(8))
	editPack(t, s, "DELETE FROM tags")
	req["version"] = tag.Icon
	ask(t, v, "tag-icon", req, "unavailable")
}

func TestViewerPaginationPinsCommittedIndex(t *testing.T) {
	s, _ := packSetup(t)
	editPack(t, s, `WITH RECURSIVE seq(n) AS(VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<300)
 INSERT INTO manga(gid,title,source_path,status,created_at,updated_at)
 SELECT 'local:'||n,'雨'||n,'','pending','2020-01-01',CURRENT_TIMESTAMP FROM seq`)
	v := viewerAt(t, s, t.TempDir())
	first := ask(t, v, "catalog", body{}, "")
	if first.Cursor == "" || first.SnapshotID == "" || first.Version == "" {
		t.Fatal("应先给首批与游标")
	}
	same := ask(t, v, "catalog", body{"version": first.Version}, "")
	if !same.Unchanged || len(same.Cards) != 0 {
		t.Fatal("已缓存的完整书目可复用")
	}
	editPack(t, s, "UPDATE manga SET title='改名' WHERE gid='local:300'")
	next := body{"epoch": first.Library.Epoch, "cursor": first.Cursor}
	if w := viewerCall(t, v, "tv", "catalog", next); w.Code != 410 {
		t.Fatal("其他设备复用了游标", w.Code)
	}
	cards := first.Cards
	for cursor := first.Cursor; cursor != ""; {
		next["cursor"] = cursor
		page := ask(t, v, "catalog", next, "")
		if page.SnapshotID != first.SnapshotID || page.Version != first.Version || len(page.Cards) == 0 {
			t.Fatal("混用目录")
		}
		cards = append(cards, page.Cards...)
		cursor = page.Cursor
	}
	if len(cards) != 301 || cards[300].Title != "雨300" {
		t.Fatal("旧快照漏卡或混入新数据")
	}
	changed := ask(t, v, "catalog", body{"version": first.Version}, "")
	if changed.Version == first.Version || changed.Unchanged {
		t.Fatal("应生成新书目版本")
	}
	v.Restart()
	ask(t, v, "catalog", next, "changed")
}

func viewerSource(t *testing.T, pages ...string) *library.Service {
	t.Helper()
	s, _ := packSetup(t)
	legacyPacking(t, s)
	dir := t.TempDir()
	for i, data := range append(pages, "attachment") {
		name := strconv.Itoa(i+1) + ".png"
		if i == len(pages) {
			name = "notes.txt"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	editPack(t, s, "UPDATE manga SET source_path=?,notes='private-marker',token='private-marker'", dir)
	return s
}

func viewerBooks(t *testing.T, pages ...string) (*library.Service, string) {
	t.Helper()
	s := viewerSource(t, pages...)
	pack, err := s.Pack("ehv:42")
	if err != nil {
		t.Fatal(err)
	}
	return s, filepath.Join(s.Settings().Kavita, pack.Path)
}

func TestViewerDetailRevalidatesPackAndProgressPath(t *testing.T) {
	s, path := viewerBooks(t, coverPNG(t, 11, 12), "broken image")
	v := viewerAt(t, s, t.TempDir())
	got := ask(t, v, "catalog", body{}, "")
	card := got.Cards[0]
	m := card.Members[0]
	if !m.Readable || m.PathID == "" {
		t.Fatal("缺少登记标识", m)
	}
	req := body{"epoch": got.Library.Epoch, "cardId": card.CardID}
	d := ask(t, v, "detail", req, "")
	if n := d.Card.Members[0].PageCount; n != 2 {
		t.Fatalf("详情应按阅读器页码计数，包含坏页、排除附件，实际 %d 页", n)
	}
	if !d.Card.Members[0].Readable || d.Card.Members[0].Group != "Artist" || d.Card.Members[0].PathID != m.PathID {
		t.Fatal("详情应验证当前包", d)
	}
	countReq := body{"epoch": got.Library.Epoch, "cardId": card.CardID, "operation": "counts"}
	counts := ask(t, v, "detail", countReq, "")
	if c := counts.Card.Members[0]; c.PageCount != 2 || c.BookID != m.BookID || c.PathID != m.PathID || c.Status != m.Status || !c.Readable {
		t.Fatal("列表统计应提供登记信息和实际页数", c)
	}
	countReq["version"] = counts.Version
	if !ask(t, v, "detail", countReq, "").Unchanged {
		t.Fatal("列表页数版本不稳定")
	}
	req["version"] = d.Version
	if !ask(t, v, "detail", req, "").Unchanged {
		t.Fatal("详情版本不稳定")
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if missing := ask(t, v, "detail", countReq, ""); missing.Unchanged || missing.Card.Members[0].PageCount != 0 {
		t.Fatal("缺包应使列表页数失效", missing)
	}
	missing := ask(t, v, "detail", req, "").Card.Members[0]
	if missing.PageCount != 0 || missing.Readable || missing.Reason == "" || missing.PathID != m.PathID {
		t.Fatal("缺包不能清掉历史", missing)
	}
	if err := os.Rename(path+".bak", path); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "UPDATE manga SET final_title='新标题',status='organized'")
	stale := ask(t, v, "detail", req, "").Card.Members[0]
	if stale.PageCount != 0 || stale.Title != "新标题" || stale.Readable || stale.Status != "organized" || stale.PathID != m.PathID {
		t.Fatal("详情仍是旧版", stale)
	}
	editPack(t, s, "DELETE FROM manga")
	ask(t, v, "detail", req, "gone")
}

func TestViewerCoverIsStaticAndVersionedWithoutOpeningBook(t *testing.T) {
	s, _ := viewerBooks(t, coverPNG(t, 19, 21))
	editPack(t, s, "UPDATE manga SET status='organized'")
	v := viewerAt(t, s, t.TempDir())
	got := ask(t, v, "catalog", body{}, "")
	request := body{"epoch": got.Library.Epoch, "cover": got.Cards[0].Cover}
	first := viewerCall(t, v, "phone", "cover", request)
	image, err := jpeg.DecodeConfig(first.Body)
	if err != nil || image.Width != 19 || image.Height != 21 || first.Header().Get("X-Version") == "" {
		t.Fatal("待重打仍可看静态缩略图", first.Code, err)
	}
	request["version"] = first.Header().Get("X-Version")
	if w := viewerCall(t, v, "phone", "cover", request); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal(w.Code)
	}
	request["cover"] = "../private-marker"
	ask(t, v, "cover", request, "gone")
}

func openViewer(t *testing.T, v *library.Viewer) (viewerReply, body) {
	t.Helper()
	got := ask(t, v, "catalog", body{}, "")
	card := got.Cards[0]
	m := card.Members[0]
	req := body{"epoch": got.Library.Epoch, "bookId": m.BookID, "seriesId": card.SeriesID, "pathId": m.PathID}
	return ask(t, v, "open", req, ""), req
}

func TestViewerSessionBindsDeviceOperationAndCurrentPack(t *testing.T) {
	valid := coverPNG(t, 20, 29)
	s, path := viewerBooks(t, "坏图", valid)
	v := viewerAt(t, s, t.TempDir())
	open, req := openViewer(t, v)
	if open.Total != 2 || open.Session == "" || open.PackageVersion == "" || len(open.Pages) != 2 || open.Pages[0].Height != 0 || open.Pages[1].Height != 29 {
		t.Fatal("坏页保留编号，排除附件", open)
	}
	page := body{"epoch": req["epoch"], "session": open.Session, "packageVersion": open.PackageVersion, "operation": "1", "page": 1}
	ask(t, v, "page", page, "bad_page")
	page["page"] = 2
	if got := viewerCall(t, v, "tv", "page", page); got.Code != 410 {
		t.Fatal("设备越权", got.Code)
	}
	w := viewerCall(t, v, "phone", "page", page)
	if w.Code != 200 || w.Body.String() != valid || w.Header().Get("X-Operation") != "1" || w.Header().Get("X-Version") != open.PackageVersion || w.Header().Get("X-Image-Id") == "" {
		t.Fatal(w.Code, w.Header())
	}
	page["operation"] = "2"
	if got := ask(t, v, "check", page, ""); got.Operation != "2" || got.Page != 2 || got.PackageVersion != open.PackageVersion {
		t.Fatal(got)
	}
	// A v0.2 client keys disk slices by the bare package digest. Even when
	// the archive is unchanged, its old first slice must not pass as a page.
	page["packageVersion"] = strings.TrimPrefix(open.PackageVersion, "p2-")
	ask(t, v, "check", page, "updated")
	page["packageVersion"] = open.PackageVersion
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, readBytes(t, path+".old"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"check", "page"} {
		ask(t, v, route, page, "updated")
	}
	req["packageVersion"] = open.PackageVersion
	next := ask(t, v, "open", req, "")
	if next.PackageVersion == open.PackageVersion {
		t.Fatal("替换实体仍沿用原包版本")
	}
	page["session"] = next.Session
	page["packageVersion"] = next.PackageVersion
	editPack(t, s, "UPDATE manga SET status='organized'")
	ask(t, v, "check", page, "unavailable")
	page["prefetch"] = true
	ask(t, v, "page", page, "unavailable")
	ask(t, v, "open", req, "unavailable")
	ask(t, v, "close", body{"epoch": req["epoch"], "session": next.Session}, "")
	ask(t, v, "check", page, "expired")
}

func TestViewerPartialLayoutStopsWhenDecidedAndIncludesReadingPage(t *testing.T) {
	tall, short := coverPNG(t, 8, 20), coverPNG(t, 8, 19)
	for _, strip := range []bool{false, true} {
		t.Run("strip="+strconv.FormatBool(strip), func(t *testing.T) {
			pages := []string{short, "坏图", short, tall, tall, tall}
			decided := 3 // At most three of six can be tall, including the unknown tail.
			if strip {
				pages = []string{tall, tall, tall, tall, short, short}
				decided = 4
			}
			s, _ := viewerBooks(t, pages...)
			v := viewerAt(t, s, t.TempDir())
			shelf := ask(t, v, "catalog", body{}, "")
			member := shelf.Cards[0].Members[0]
			req := body{"epoch": shelf.Library.Epoch, "bookId": member.BookID, "pathId": member.PathID, "operation": "partial", "page": 1}
			first := ask(t, v, "open", req, "")
			if first.Strip != strip || first.Total != 6 || len(first.Pages) != 6 || first.Pages[decided-1] == nil || first.Pages[decided] != nil || first.Pages[5] != nil {
				t.Fatalf("一旦能确定布局就应停止读取后续尺寸，实际 %+v", first)
			}
			if !strip && (first.Pages[1] == nil || first.Pages[1].Width != 0 || first.Pages[1].Parts != 1) {
				t.Fatal("已检查的坏图不能与未读尺寸混淆")
			}
			req["page"] = -1 // Turning backwards enters on the last page.
			last := ask(t, v, "open", req, "")
			if last.Pages[5] == nil || last.Pages[5].Width != 8 || last.Pages[4] != nil {
				t.Fatal("反向过章只需补齐末页")
			}
			req["page"] = 5
			resume := ask(t, v, "open", req, "")
			if resume.Pages[4] == nil || resume.Pages[5] == nil || resume.Strip != strip {
				t.Fatal("续读应包含落点尺寸，复用同包已有尺寸及排版")
			}
			delete(req, "operation")
			old := ask(t, v, "open", req, "")
			if slices.Contains(old.Pages, nil) || old.Strip != strip {
				t.Fatal("旧版客户端仍需完整尺寸")
			}
		})
	}
}

func TestViewerAnimationFailureIdentifiesAUsableFirstFrame(t *testing.T) {
	frame := image.NewPaletted(image.Rect(0, 0, 3, 4), color.Palette{color.Black, color.White})
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{5, 5}}); err != nil {
		t.Fatal(err)
	}
	// The missing GIF trailer prevents playback but leaves the first frame intact.
	s, _ := viewerBooks(t, data.String()[:data.Len()-1])
	v := viewerAt(t, s, t.TempDir())
	open, req := openViewer(t, v)
	page := body{"epoch": req["epoch"], "session": open.Session, "packageVersion": open.PackageVersion, "operation": "turn", "page": 1}
	w := viewerCall(t, v, "phone", "page", page)
	if got := w.Header().Get("Content-Type"); got != "image/jpeg; ucm-first-frame=1" {
		t.Fatalf("静态首帧应附回退标记，得到 %d %q", w.Code, got)
	}
	if _, err := jpeg.Decode(w.Body); err != nil {
		t.Fatal(err)
	}
}

func TestViewerLayoutImagesAndSegments(t *testing.T) {
	palette := color.Palette{color.Black, color.White}
	frame := image.NewPaletted(image.Rect(0, 0, 8, 20), palette)
	other := image.NewPaletted(frame.Rect, palette)
	other.SetColorIndex(0, 0, 1)
	var anim bytes.Buffer
	if err := gif.EncodeAll(&anim, &gif.GIF{Image: []*image.Paletted{frame, other}, Delay: []int{8, 11}, LoopCount: 2}); err != nil {
		t.Fatal(err)
	}
	webp, err := pagecodec.Convert(anim.Bytes())
	if err != nil || webp.Extension != ".webp" {
		t.Fatal("合成动态 WebP", err)
	}
	long := image.NewGray(image.Rect(0, 0, 41, 9001))
	for y := range 9001 {
		long.SetGray(y%41, y, color.Gray{255})
	}
	var strip bytes.Buffer
	if err := png.Encode(&strip, long); err != nil {
		t.Fatal(err)
	}
	regular := coverPNG(t, 8, 19)
	pages := []string{anim.String(), string(webp.Data), strip.String(), coverPNG(t, 8, 20), coverPNG(t, 8, 20), regular, regular, regular, regular, "无法确认"}
	for _, want := range []bool{false, true} {
		if want {
			pages[5] = coverPNG(t, 8, 20)
		}
		s, _ := viewerBooks(t, pages...)
		v := viewerAt(t, s, t.TempDir())
		open, req := openViewer(t, v)
		if open.Strip != want || open.Total != 10 || open.Pages[0].Height != 20 || open.Pages[1].Height != 20 {
			t.Fatal("条漫判定应严格过半，动图按画布", open)
		}
		page := body{"epoch": req["epoch"], "session": open.Session, "packageVersion": open.PackageVersion, "operation": "turn"}
		for i, mime := range []string{"image/gif", "image/webp"} {
			page["page"] = i + 1
			w := viewerCall(t, v, "phone", "page", page)
			if w.Body.String() != pages[i] || w.Header().Get("Content-Type") != mime {
				t.Fatal("未保留动画原图", i, w.Code, w.Header())
			}
		}
		page["page"] = 3
		parts := open.Pages[2].Parts
		if parts < 2 {
			t.Fatal("未分段", open.Pages[2])
		}
		imageID := ""
		for part := range parts {
			page["part"] = part
			w := viewerCall(t, v, "phone", "page", page)
			piece, err := png.Decode(w.Body)
			first, last := 9001*part/parts, 9001*(part+1)/parts
			if err != nil || piece.Bounds().Dy() != last-first || piece.Bounds().Dx() != 41 {
				t.Fatal("分段错位", part, err)
			}
			if id := w.Header().Get("X-Image-Id"); id == "" || part > 0 && id != imageID {
				t.Fatal("各段应共用图像版本")
			} else {
				imageID = id
			}
			for y := first; y < last; y++ {
				if r, _, _, _ := piece.At(y%41, y-first).RGBA(); r != 65535 {
					t.Fatal("跨段斜线缺行", y)
				}
			}
		}
		page["part"] = parts
		ask(t, v, "check", page, "invalid")
	}
}

// The shelf is deliberately stale. Only detail has seen this new registration.
func openNewlyPacked(t *testing.T, s *library.Service, v *library.Viewer) (string, body) {
	t.Helper()
	if err := os.MkdirAll(s.Settings().Kavita, 0700); err != nil {
		t.Fatal(err)
	}
	shelf := ask(t, v, "catalog", body{}, "")
	card := shelf.Cards[0]
	if card.Members[0].PathID != "" {
		t.Fatal("打包前已有登记")
	}
	pack, err := s.Pack(card.Members[0].BookID)
	if err != nil {
		t.Fatal(err)
	}
	detail := ask(t, v, "detail", body{"epoch": shelf.Library.Epoch, "cardId": card.CardID}, "")
	m := detail.Card.Members[0]
	req := body{"epoch": shelf.Library.Epoch, "bookId": m.BookID, "pathId": m.PathID}
	opened := ask(t, v, "open", req, "")
	page := body{"epoch": shelf.Library.Epoch, "session": opened.Session, "packageVersion": opened.PackageVersion, "operation": "1", "page": 1}
	if got := viewerCall(t, v, "phone", "page", page); got.Code != 200 {
		t.Fatal("未读到新包", got.Code)
	}
	return filepath.Join(s.Settings().Kavita, pack.Path), req
}

func TestViewerCleanupAfterOpeningNewPackWithoutShelfRefresh(t *testing.T) {
	s := viewerSource(t, coverPNG(t, 20, 30))
	dir := t.TempDir()
	path, req := openNewlyPacked(t, s, viewerAt(t, s, dir))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	v := viewerAt(t, s, dir)
	if got := targetScan(t, s); got.Missing != 1 {
		t.Fatal(got)
	}
	next := ask(t, v, "catalog", body{}, "")
	if len(next.Removed) != 1 || next.Removed[0].PathID != req["pathId"] {
		t.Fatal("未补取新开册的路径清理信息", next.Removed)
	}
}

func TestViewerReuseRequiresVerifiedRegistration(t *testing.T) {
	s := viewerSource(t, coverPNG(t, 20, 30))
	v := viewerAt(t, s, t.TempDir())
	path, req := openNewlyPacked(t, s, v)
	original := v.Library()
	next := s.Settings()
	next.Kavita = t.TempDir()
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: next}); err != nil {
		t.Fatal(err)
	}
	if v.Library().TargetID == original.TargetID {
		t.Fatal("新书库用了旧身份")
	}
	_, bindings, ok := v.DesktopState()
	if !ok || len(bindings) != 1 || v.Reuse(bindings[0].ID) == nil {
		t.Fatal("未验证搬迁", bindings)
	}
	newPath := filepath.Join(next.Kavita, "Artist", "Book.cbz")
	if err := os.MkdirAll(filepath.Dir(newPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, readBytes(t, path), 0600); err != nil {
		t.Fatal(err)
	}
	if got := targetScan(t, s); got.RestoredPacked != 1 {
		t.Fatal(got)
	}
	_, other := openViewer(t, v)
	if other["pathId"] == req["pathId"] {
		t.Fatal("副本默认不应沿用记录")
	}
	before := v.Library()
	editPack(t, s, `INSERT INTO manga(gid,title,source_path,packed_path,status,created_at,updated_at)
 VALUES('ehv:2','其他','','artist\BOOK.CBZ','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	reuseErr := v.Reuse(bindings[0].ID)
	after, remaining, ok := v.DesktopState()
	if reuseErr == nil || !ok || after != before || !slices.Equal(bindings, remaining) {
		t.Fatal("冲突登记不能用作搬迁证据，两个书库均须保留原身份")
	}
	editPack(t, s, `DELETE FROM manga WHERE gid='ehv:2'`)
	if err := v.Reuse(bindings[0].ID); err != nil {
		t.Fatal(err)
	}
	_, moved := openViewer(t, v)
	if v.Library().TargetID != original.TargetID || moved["pathId"] != req["pathId"] || moved["epoch"] == req["epoch"] {
		t.Fatal("搬迁后未沿用路径标识")
	}
	next.Kavita = filepath.Dir(filepath.Dir(path))
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: next}); err != nil {
		t.Fatal(err)
	}
	if v.Library().TargetID == original.TargetID {
		t.Fatal("两个位置仍同时沿用记录")
	}
}

func TestViewerHistoryCleanupRequiresCompleteCommittedTargetScan(t *testing.T) {
	s, path := viewerBooks(t, coverPNG(t, 10, 11))
	dir := t.TempDir()
	v := viewerAt(t, s, dir)
	first, req := openViewer(t, v)
	if err := os.Rename(path, path+".outside"); err != nil {
		t.Fatal(err)
	}
	gap := filepath.Join(s.Settings().Kavita, "unverified")
	if err := os.Symlink(t.TempDir(), gap); err != nil {
		t.Skip(err)
	}
	if result := targetScan(t, s); result.Unverified == 0 {
		t.Fatal("应存在未核验分支")
	}
	partial := ask(t, v, "catalog", body{"scan": first.Scan}, "")
	if len(partial.Removed) != 0 {
		t.Fatal("扫描有缺口不能清理历史")
	}
	if err := os.Remove(gap); err != nil {
		t.Fatal(err)
	}
	if result := targetScan(t, s); result.Missing != 1 {
		t.Fatal(result)
	}
	later := viewerAt(t, s, dir)
	complete := ask(t, later, "catalog", body{"scan": first.Scan}, "")
	if len(complete.Removed) != 1 || complete.Removed[0].PathID != req["pathId"] || complete.Removed[0].Scan <= first.Scan || complete.Scan < complete.Removed[0].Scan {
		t.Fatal("重连应能补取已提交的路径清理信息", complete)
	}
	if next := ask(t, later, "catalog", body{"scan": complete.Scan, "version": complete.Version}, ""); !next.Unchanged || len(next.Removed) != 0 {
		t.Fatal(next)
	}
}

func TestViewerPackingRejectsSpeculativeWork(t *testing.T) {
	s, _ := viewerBooks(t, coverPNG(t, 10, 11))
	v := viewerAt(t, s, t.TempDir())
	open, req := openViewer(t, v)
	id, err := s.StartPackAll()
	if err != nil {
		t.Fatal(err)
	}
	page := body{"epoch": req["epoch"], "session": open.Session, "packageVersion": open.PackageVersion, "operation": "prefetch", "page": 1, "prefetch": true}
	w := viewerCall(t, v, "phone", "page", page)
	result := awaitPack(t, s, id)
	if w.Code != 503 || !strings.Contains(w.Body.String(), `"code":"busy"`) || result.Failed != 0 {
		t.Fatal(w.Code, result)
	}
	page["prefetch"] = false
	ask(t, v, "check", page, "")
}

func TestViewerDetailPausesOnlyCardsContainingTheReplacedBook(t *testing.T) {
	for _, series := range []bool{false, true} {
		t.Run("series="+strconv.FormatBool(series), func(t *testing.T) {
			s := viewerSource(t, coverPNG(t, 15, 16))
			other := t.TempDir()
			if err := os.WriteFile(filepath.Join(other, "1.png"), []byte(coverPNG(t, 17, 18)), 0600); err != nil {
				t.Fatal(err)
			}
			editPack(t, s, `INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at)
 VALUES('ehv:43','雨',?,'Artist','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, other)
			if series {
				editPack(t, s, `INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at)
 VALUES('ehv:41','春','','Artist','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
				if _, err := s.CreateSeries(library.NewSeries{Name: "四季", GIDs: []string{"ehv:41", "ehv:42"}}); err != nil {
					t.Fatal(err)
				}
				editPack(t, s, "UPDATE manga_series SET chapter=CASE manga_gid WHEN 'ehv:41' THEN '1' ELSE '2' END")
			}
			for _, gid := range []string{"ehv:42", "ehv:43"} {
				if _, err := s.Pack(gid); err != nil {
					t.Fatal(err)
				}
			}
			v := viewerAt(t, s, t.TempDir())
			shelf := ask(t, v, "catalog", body{}, "")
			requests := map[string]body{}
			for _, card := range shelf.Cards {
				req := body{"epoch": shelf.Library.Epoch, "cardId": card.CardID}
				d := ask(t, v, "detail", req, "")
				req["version"] = d.Version
				for _, member := range d.Card.Members {
					if member.Readable {
						requests[member.BookID] = req
					}
				}
			}
			if len(requests) != 2 {
				t.Fatal("样本应有两册可读")
			}
			var checked int
			check := func(stage string) {
				checked++
				w := viewerCall(t, v, "phone", "detail", requests["ehv:42"])
				if w.Code != 503 || !strings.Contains(w.Body.String(), `"code":"busy"`) {
					t.Errorf("%s：替换中的详情应提示稍后重试，实际 %d %.350s", stage, w.Code, w.Body.String())
				}
				if !ask(t, v, "detail", requests["ehv:43"], "").Unchanged {
					t.Error("其他卡片应照常提供详情")
				}
			}
			disk := library.PackStorage{Link: func(dir *os.Root, from, to string) error {
				if filepath.Ext(to) != ".cbz" {
					return dir.Link(from, to)
				}
				check("原包已备份")
				if err := dir.Link(from, to); err != nil {
					return err
				}
				check("新包尚有临时硬链接")
				return nil
			}}
			if _, err := disk.Pack(s, "ehv:42"); err != nil {
				t.Fatal(err)
			}
			if checked != 2 || !ask(t, v, "detail", requests["ehv:42"], "").Unchanged {
				t.Fatal("换包后应可复核原详情")
			}
		})
	}
}

// Finish a real publication at the cancellation check before sending a
// response, after any earlier cancellation checks during admission and open.
type publishBeforeReply struct {
	context.Context
	publish func()
	skip    int
}

func (c *publishBeforeReply) Err() error {
	if c.skip > 0 {
		c.skip--
	} else if c.publish != nil {
		publish := c.publish
		c.publish = nil
		publish()
	}
	return c.Context.Err()
}

func callDuringPublication(t *testing.T, v *library.Viewer, route string, req body, skip int, publish func()) *httptest.ResponseRecorder {
	t.Helper()
	ctx := &publishBeforeReply{Context: library.WithViewerDevice(t.Context(), "phone"), skip: skip, publish: publish}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	v.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/v1/"+route, bytes.NewReader(data)))
	if ctx.publish != nil {
		t.Fatal("未触发回包前的重打")
	}
	return w
}

func TestViewerReplacementBeforeReplyRejectsOnlyTheOldEdition(t *testing.T) {
	for _, route := range []string{"open", "check", "page"} {
		for _, gid := range []string{"ehv:42", "ehv:43"} {
			t.Run(route+"/"+gid, func(t *testing.T) {
				s, _ := viewerBooks(t, coverPNG(t, 15, 16))
				v := viewerAt(t, s, t.TempDir())
				open, req := openViewer(t, v)
				if gid == "ehv:43" {
					other := t.TempDir()
					if err := os.WriteFile(filepath.Join(other, "1.png"), []byte(coverPNG(t, 17, 18)), 0600); err != nil {
						t.Fatal(err)
					}
					editPack(t, s, `INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at)
 VALUES('ehv:43','雨',?,'Artist','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, other)
				}
				skip := 1
				if route == "open" {
					skip += open.Total // Cached layout, one cancellation check per page.
				} else {
					req = body{"epoch": req["epoch"], "session": open.Session, "packageVersion": open.PackageVersion, "operation": "turn", "page": 1}
				}
				w := callDuringPublication(t, v, route, req, skip, func() {
					if _, err := s.Pack(gid); err != nil {
						t.Fatal(err)
					}
				})
				if gid == "ehv:43" {
					if w.Code != 200 {
						t.Fatalf("其他册打包时应仍可阅读，实际 %d %.300s", w.Code, w.Body.String())
					}
				} else if w.Code != 409 || !strings.Contains(w.Body.String(), `"code":"updated"`) || w.Header().Get("X-Image-Id") != "" {
					t.Fatalf("同册重打后不应发出旧会话、旧版复核或图片，实际 %d %s", w.Code, w.Header().Get("Content-Type"))
				}
			})
		}
	}
}

func TestViewerDiscardedOpenKeepsExistingSessions(t *testing.T) {
	s, _ := viewerBooks(t, coverPNG(t, 15, 16))
	v := viewerAt(t, s, t.TempDir())
	first, req := openViewer(t, v)
	for i := 1; i < 32; i++ {
		ask(t, v, "open", req, "")
	}
	req["session"] = first.Session // An open request cannot retire a supplied session.
	w := callDuringPublication(t, v, "open", req, 1+first.Total, func() {
		if _, err := s.Pack("ehv:42"); err != nil {
			t.Fatal(err)
		}
	})
	if w.Code != 409 {
		t.Fatal("回包前的换包应使本次开册失败", w.Code)
	}
	ask(t, v, "check", body{"epoch": req["epoch"], "session": first.Session, "packageVersion": first.PackageVersion, "operation": "turn", "page": 1}, "updated")
}

func TestViewerReplacementCompletedBeforeReplyNeverSkipsChapter(t *testing.T) {
	for _, route := range []string{"open", "check", "page"} {
		t.Run(route, func(t *testing.T) {
			s, path := viewerBooks(t, coverPNG(t, 15, 16))
			v := viewerAt(t, s, t.TempDir())
			open, req := openViewer(t, v)
			if route != "open" {
				req = body{"epoch": req["epoch"], "session": open.Session, "packageVersion": open.PackageVersion, "operation": "turn", "page": 1}
			}
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			ask(t, v, route, req, "unavailable")
			w := callDuringPublication(t, v, route, req, 1, func() {
				if err := os.Rename(path+".old", path); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Pack("ehv:42"); err != nil {
					t.Fatal(err)
				}
			})
			if w.Code != 503 || !strings.Contains(w.Body.String(), `"code":"retry"`) {
				t.Fatalf("换包期间的缺包不能作为跳章依据，实际 %d %.300s", w.Code, w.Body.String())
			}
			if route == "open" {
				ask(t, v, route, req, "")
			} else {
				ask(t, v, route, req, "updated")
			}
		})
	}
}

func TestViewerRollbackPausesReplacementAndRechecks(t *testing.T) {
	s, _ := viewerBooks(t, coverPNG(t, 15, 16))
	v := viewerAt(t, s, t.TempDir())
	open, req := openViewer(t, v)
	page := body{"epoch": req["epoch"], "session": open.Session, "packageVersion": open.PackageVersion, "operation": "turn", "page": 1}
	checked := make(chan bool, 1)
	_, err := packWith(t, s, library.PackStorage{Commit: func(*sql.Tx) error {
		go func() {
			_, _, available := v.DesktopState()
			response := viewerCall(t, v, "phone", "check", page)
			checked <- !available && response.Code == 503 && strings.Contains(response.Body.String(), "busy")
		}()
		select {
		case ok := <-checked:
			if !ok {
				t.Error("替换期间未暂停该书")
			}
		case <-time.After(time.Second):
			t.Error("读取或设置状态阻塞在写事务")
		}
		return errors.New("模拟提交失败")
	}})
	if err == nil {
		t.Fatal("未触发回滚")
	}
	ask(t, v, "check", page, "")
}

func TestViewerRejectsConflictingRegistrationAliasesAndWrongXML(t *testing.T) {
	s, path := viewerBooks(t, coverPNG(t, 10, 11))
	v := viewerAt(t, s, t.TempDir())
	open, req := openViewer(t, v)
	page := body{"epoch": req["epoch"], "session": open.Session, "packageVersion": open.PackageVersion, "operation": "turn", "page": 1}
	editPack(t, s, `INSERT INTO manga(gid,title,source_path,packed_path,status,created_at,updated_at)
 VALUES('ehv:2','其他','','artist\BOOK.CBZ','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	ask(t, v, "check", page, "unavailable")
	ask(t, v, "open", req, "unavailable")
	editPack(t, s, `DELETE FROM manga WHERE gid='ehv:2'`)
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".bak", path); err == nil {
		ask(t, v, "open", req, "unavailable")
		ask(t, v, "page", page, "unavailable")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	writeLegacy(t, path, oldEntry{"ComicInfo.xml", priorXML, 0}, oldEntry{"1.png", coverPNG(t, 9, 10), 0})
	ask(t, v, "open", req, "unavailable")
}

// Benchmark the public content handler separately from TLS, network and
// Android rendering. No real database, images or user configuration involved.
func BenchmarkViewerCatalog(b *testing.B) {
	for _, size := range []int{2048, 10000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			root := b.TempDir()
			s := library.NewDesktop(nil, filepath.Join(root, "desktop.yaml"))
			p := library.Paths{Database: filepath.Join(root, "work.db"), Kavita: b.TempDir()}
			if _, err := s.Configure(library.Setup{Mode: "create", Paths: p}); err != nil {
				b.Fatal(err)
			}
			if err := library.Write(s, func(tx *sql.Tx, _ library.Paths) error {
				_, err := tx.Exec(`WITH RECURSIVE seq(n) AS(VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
     INSERT INTO manga(gid,title,source_path,target_folder,packed_path,status,created_at,updated_at)
     SELECT 'ehv:'||n,'漫画'||n,'','作者'||(n%128),'作者'||(n%128)||'/漫画'||n||'.cbz','packed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM seq;`, size)
				if err != nil {
					return err
				}
				_, err = tx.Exec(`INSERT INTO series(id,name,created_at)
      SELECT rowid,'系列'||rowid,CURRENT_TIMESTAMP FROM manga WHERE rowid%10=0;
      INSERT INTO manga_series(manga_gid,series_id,chapter,sort_order)
      SELECT gid,rowid-rowid%10,(rowid%10)+1,rowid%10 FROM manga WHERE rowid>=10 AND rowid%10<4`)
				return err
			}); err != nil {
				b.Fatal(err)
			}
			v, err := library.NewViewer(s, b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			first := viewerCall(b, v, "phone", "catalog", body{})
			var catalog viewerReply
			if err := json.Unmarshal(first.Body.Bytes(), &catalog); err != nil || first.Code != 200 || catalog.Version == "" || catalog.Cursor == "" {
				b.Fatal(err, first.Code)
			}
			for _, test := range []struct{ name, version string }{{"first", ""}, {"cached", catalog.Version}} {
				b.Run(test.name, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						w := viewerCall(b, v, "phone", "catalog", body{"version": test.version})
						if w.Code != 200 {
							b.Fatal(w.Code)
						}
					}
				})
			}
		})
	}
}

func TestViewerBasicReadOnlyCopy(t *testing.T) {
	path := database(t, schema+`; INSERT INTO manga(gid,title,status,updated_at,language) VALUES ('ehv:9','雨','packed',CURRENT_TIMESTAMP,'中文')`)
	s := library.New(func() (string, error) { return path, nil })
	v := viewerAt(t, s, t.TempDir())
	ask(t, v, "catalog", body{}, "no_library")
	if _, err := s.Open(); err != nil {
		t.Fatal(err)
	}
	got := ask(t, v, "catalog", body{}, "")
	if len(got.Cards) != 1 || got.Cards[0].Title != "雨" || !got.Library.ReadOnly {
		t.Fatal(got)
	}
	detail := ask(t, v, "detail", body{"epoch": got.Library.Epoch, "cardId": got.Cards[0].CardID}, "")
	if len(detail.Card.Members) != 1 || detail.Card.Members[0].Readable {
		t.Fatal(detail)
	}
	req := body{"epoch": got.Library.Epoch, "cardId": got.Cards[0].CardID, "operation": "metadata"}
	if m := ask(t, v, "detail", req, "").Card.Members[0]; m.Language != "中文" || m.Notes != "" || m.TagDetails == nil || m.TagGroups == nil || m.Readable {
		t.Fatal("缺少备注列和标签表的只读库仍应返回已有资料", m)
	}
	ask(t, v, "open", body{"epoch": got.Library.Epoch, "pathId": "fake", "bookId": "ehv:9"}, "unavailable")
}

func TestViewerPrefetchedBookStillRequiresAdmissionOnFirstDisplay(t *testing.T) {
	s, _ := viewerBooks(t, coverPNG(t, 10, 11))
	v := viewerAt(t, s, t.TempDir())
	current, req := openViewer(t, v)
	check := func(book viewerReply) body {
		return body{"epoch": req["epoch"], "session": book.Session, "packageVersion": book.PackageVersion, "operation": "show", "page": 1}
	}
	ask(t, v, "check", check(current), "")
	req["prefetch"] = true
	next := ask(t, v, "open", req, "")
	page := check(next)
	page["prefetch"] = true
	if got := viewerCall(t, v, "phone", "page", page); got.Code != 200 {
		t.Fatal(got.Code)
	}
	req["prefetch"] = false
	library.WithViewerPackingPressure(t, s, func() {
		ask(t, v, "open", req, "busy")
		ask(t, v, "check", check(next), "busy")
		ask(t, v, "page", check(next), "busy")
		ask(t, v, "check", check(current), "")
	})
	ask(t, v, "check", check(next), "")
	library.WithViewerPackingPressure(t, s, func() { ask(t, v, "check", check(next), "") })
}

func TestViewerReadOnlyCatalogWithoutRegistrationColumn(t *testing.T) {
	s := openBrowsingSample(t, `
 ALTER TABLE manga DROP COLUMN packed_path;
 INSERT INTO manga(gid,title,status,updated_at) VALUES ('ehv:1','春','organized',CURRENT_TIMESTAMP);`)
	v := viewerAt(t, s, t.TempDir())
	got := ask(t, v, "catalog", body{}, "")
	if !got.Library.ReadOnly || len(got.Cards) != 1 || got.Cards[0].Members[0].Readable {
		t.Fatal(got)
	}
}

func TestViewerSeriesRenameAndReusedNumber(t *testing.T) {
	s := viewerSource(t, coverPNG(t, 20, 30))
	create := func(name, created string) int {
		id, err := s.CreateSeries(library.NewSeries{Name: name, GIDs: []string{"ehv:42"}})
		if err != nil {
			t.Fatal(err)
		}
		// Keep the two creation times within the same millisecond.
		editPack(t, s, "UPDATE series SET created_at=? WHERE id=?", created, id)
		return id
	}
	id := create("春夏", "2026-01-02 03:04:05.000001")
	v := viewerAt(t, s, t.TempDir())
	first := ask(t, v, "catalog", body{}, "").Cards[0]
	if err := s.UpdateSeries(id, library.SeriesUpdate{Name: new("四季")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pack("ehv:42"); err != nil {
		t.Fatal(err)
	}
	_, req := openViewer(t, v)
	detail := body{"epoch": req["epoch"], "cardId": first.CardID}
	renamed := ask(t, v, "detail", detail, "").Card
	if renamed.Title != "四季" || renamed.SeriesID != first.SeriesID || renamed.SeriesID != req["seriesId"] {
		t.Fatal("改名后原系列身份应保留", renamed)
	}
	if err := s.DeleteSeries(id); err != nil {
		t.Fatal(err)
	}
	if next := create("四季", "2026-01-02 03:04:05.000002"); next != id {
		t.Fatal("样本未复用系列编号")
	}
	if _, err := s.Pack("ehv:42"); err != nil {
		t.Fatal(err)
	}
	t.Run("detail", func(t *testing.T) { ask(t, v, "detail", detail, "gone") })
	t.Run("open", func(t *testing.T) { ask(t, v, "open", req, "gone") })
	_, fresh := openViewer(t, v)
	if fresh["seriesId"] == req["seriesId"] || fresh["pathId"] != req["pathId"] {
		t.Fatal("同名同册同路径的重建系列须使用新身份")
	}
}

func TestViewerSettingsCannotBeUsedAsDatabase(t *testing.T) {
	for _, name := range []string{
		"libraries.json", "remote.json", "desktop-client.json", "update.cache", "update-preview.cache", "update.check",
		"eh-sync.json", "eh-selection-a.json", "eh-selection-b.json", "eh-transaction.json", "eh-export-pending.json",
	} {
		for _, alias := range []bool{false, true} {
			t.Run(name+"/alias="+strconv.FormatBool(alias), func(t *testing.T) {
				dir := t.TempDir()
				selected := dir
				if alias {
					selected = filepath.Join(t.TempDir(), "viewer")
					if err := os.Symlink(dir, selected); err != nil {
						t.Skip(err)
					}
				}
				path := filepath.Join(selected, name)
				s := library.NewDesktop(func() (string, error) { return path, nil }, filepath.Join(t.TempDir(), "desktop.yaml"))
				viewerAt(t, s, dir)
				p := library.Paths{Database: path}
				if _, err := s.Configure(library.Setup{Mode: "create", Paths: p}); err == nil {
					t.Error("允许把 Viewer 设置文件作为新工作库")
				}
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatal("创建工作库有残留", err)
				}
				before := readBytes(t, database(t, schema))
				if err := os.WriteFile(path, before, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Open(); err == nil {
					t.Error("允许从 Viewer 设置路径只读打开工作库")
				}
				if !bytes.Equal(readBytes(t, path), before) {
					t.Fatal("只读工作库被覆盖")
				}
			})
		}
	}
}

func TestViewerSettingsStayReservedAfterFailedStartup(t *testing.T) {
	_, sample := packSetup(t)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"corrupt", []byte("{")},
		{"database", readBytes(t, sample.Database)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			records := filepath.Join(dir, "libraries.json")
			if err := os.WriteFile(records, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			s := library.NewDesktop(func() (string, error) { return records, nil }, filepath.Join(t.TempDir(), "desktop.yaml"))
			if v, err := library.NewViewer(s, dir); err == nil || v != nil {
				t.Fatal("书库记录异常时不能启用远程服务")
			}
			if tc.name == "database" {
				if _, err := s.Open(); err == nil {
					t.Error("从书库记录路径只读打开了工作库")
				}
				if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: records}}); err == nil {
					t.Error("从书库记录路径启用了工作库")
				}
			}
			remote := filepath.Join(dir, "remote.json")
			if _, err := s.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: remote}}); err == nil {
				t.Error("在设备设置路径创建了工作库")
			}
			if _, err := os.Lstat(remote); !os.IsNotExist(err) || !bytes.Equal(readBytes(t, records), tc.data) {
				t.Error("远程设置被写入")
			}
			if _, err := s.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(t.TempDir(), "work.db")}}); err != nil {
				t.Fatal("正常工作库应可使用", err)
			}
		})
	}
}

func TestViewerSettingsNeverReplaceUnrecognizedFiles(t *testing.T) {
	for _, name := range []string{"libraries.json", "remote.json"} {
		for _, existing := range []bool{false, true} {
			t.Run(name+"/existing="+strconv.FormatBool(existing), func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, name)
				s, p := packSetup(t)
				v := viewerAt(t, s, dir)
				save := func() bool {
					if name == "remote.json" {
						return v.SaveRemote(body{"Enabled": false}) == nil
					}
					return v.Library().WorkspaceID != ""
				}
				if existing {
					if !save() {
						t.Fatal("初次保存失败")
					}
					p.Kavita = t.TempDir()
					if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
						t.Fatal(err)
					}
				}
				before := readBytes(t, database(t, schema))
				if err := os.WriteFile(path, before, 0600); err != nil {
					t.Fatal(err)
				}
				if save() || !bytes.Equal(readBytes(t, path), before) {
					t.Fatal("覆盖了同名 SQLite 文件")
				}
			})
		}
	}
}

func TestViewerOpensReadOnlyCatalogWithoutSourceColumn(t *testing.T) {
	path := database(t, schema+`;
	 ALTER TABLE manga DROP COLUMN source_path;
	 ALTER TABLE manga DROP COLUMN packed_path;
	 CREATE TABLE config(key TEXT, value TEXT);
	 INSERT INTO manga(gid,title,status,updated_at) VALUES ('ehv:9','雨','packed',CURRENT_TIMESTAMP)`)
	source := t.TempDir()
	data, err := json.Marshal(body{"root": source})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO config VALUES ('desktop.local_source:1',?)", string(data)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	before := readBytes(t, path)
	s := library.NewDesktop(func() (string, error) { return path, nil }, filepath.Join(t.TempDir(), "desktop.yaml"))
	library.EnableDiagnostics(s)
	defer s.ServiceShutdown()
	v := viewerAt(t, s, t.TempDir())
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	page, err := s.Open()
	if err != nil || page.Writable || page.Total != 1 {
		t.Fatal("只读打开", page, err)
	}
	got := ask(t, v, "catalog", body{}, "")
	if !got.Library.ReadOnly || len(got.Cards) != 1 || got.Cards[0].Title != "雨" {
		t.Fatal(got)
	}
	if err := v.ExportAPK(filepath.Join(source, "viewer.apk"), []byte("apk")); err == nil {
		t.Fatal("只读库的本地来源也须受保护")
	}
	if _, err := s.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(t.TempDir(), "new.db")}}); err != nil {
		t.Fatal("无法从只读浏览切回工作库", err)
	}
	if !bytes.Equal(readBytes(t, path), before) {
		t.Fatal("修改了只读库")
	}
}
