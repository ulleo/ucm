package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

func TestDesktopShelfStartupDoesNotCreateWorkspace(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "desktop.yaml")
	books := library.NewDesktop(nil, profile)
	t.Cleanup(func() { books.ServiceShutdown() })
	if _, err := library.NewViewer(books, filepath.Join(root, "viewer")); err != nil {
		t.Fatal(err)
	}
	d := DesktopShelf{profile: profile, books: books, client: remote.NewDesktopClient(books, nil)}
	state := d.Startup()
	if state.Existing || state.Host.ID != "" || state.Host.Issue != "" {
		t.Fatal(state)
	}
	for _, file := range []string{profile, filepath.Join(root, "workspace.db")} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("远程启动不应打开本地工作库", err)
		}
	}
	if _, err := books.Resume(); err != nil || !d.Startup().Existing {
		t.Fatal("主动管理才应建库", err)
	}
}

func TestDesktopShelfLocalBridge(t *testing.T) {
	r, source, epoch, card := shelfReaderLibrary(t)
	d := r.shelf
	source.stale = r.closeStaleShelf
	ctx := t.Context()
	if _, err := d.Query(ctx, source.key, "open", shelfQuery{}); err == nil {
		t.Fatal("书目桥不得直接开册")
	}
	data, err := d.Query(ctx, source.key, "detail", shelfQuery{Epoch: epoch, CardID: card.CardID, Operation: "metadata"})
	var result struct{ Card library.ShelfCard }
	if err != nil || json.Unmarshal(data, &result) != nil || result.Card.Members[0].PageCount != 3 || result.Card.Members[1].Readable {
		t.Fatal("资料须逐册核验", err)
	}
	covers := d.covers(http.NotFoundHandler())
	cover := func(epoch string) int {
		res := httptest.NewRecorder()
		path := "/shelf-cover?" + url.Values{"epoch": {epoch}, "source": {source.key}, "cover": {card.Cover}}.Encode()
		covers.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code == 200 && (res.Body.Len() == 0 || res.Header().Get("Content-Type") != "image/jpeg" || res.Header().Get("Cache-Control") != "no-store") {
			t.Fatal("封面响应无效")
		}
		return res.Code
	}
	if cover(epoch) != 200 || cover("old") != 404 {
		t.Fatal("封面须绑定当前书库")
	}
	m := card.Members[0]
	book, err := openShelfReading(source, shelfOpenRequest{Epoch: epoch, Scope: "scope", SeriesID: card.SeriesID, BookID: m.BookID, PathID: m.PathID, Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	r.replace(book)
	r.closeStaleShelf(source, "old")
	if key, _ := d.Local(); key != source.key || r.CurrentBook() != book {
		t.Fatal("重复选择和过期响应不能打断阅读")
	}
	if remoteKey := d.selectHost("one"); remoteKey != d.selectHost("one") || r.CurrentBook() != nil || source.ctx.Err() == nil {
		t.Fatal("真正切换来源才失效")
	}
	if _, err := d.Query(ctx, source.key, "catalog", shelfQuery{}); shelfErrorCode(err) != "changed" || cover(epoch) != 404 {
		t.Fatal("拒绝旧书库句柄", err)
	}
}

func TestDesktopShelfSwitchKeepsOrganizerAndRejectsLateOpen(t *testing.T) {
	r, source, epoch, card := shelfReaderLibrary(t)
	source.stale = r.closeStaleShelf
	m := card.Members[0]
	request := r.beginOpen()
	late, err := openShelfReading(source, shelfOpenRequest{Epoch: epoch, Scope: "scope", SeriesID: card.SeriesID, BookID: m.BookID, PathID: m.PathID, Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer late.retire()
	book, err := library.OpenBook(r.books, m.BookID)
	if err != nil {
		t.Fatal(err)
	}
	original := newReading(book, nil, -1)
	r.replace(original)
	r.shelf.selectHost("other")
	defer r.shelf.current.cancel()
	if r.CurrentBook() != original || !r.canShow(original, request) || r.canShow(late, request) {
		t.Fatal("切换书架应保留整理入口的阅读，不能再显示旧来源返回的书")
	}
}

func TestDesktopShelfLateReply(t *testing.T) {
	r, source, epoch, card := shelfReaderLibrary(t)
	source.stale = r.closeStaleShelf
	m := card.Members[0]
	book, err := openShelfReading(source, shelfOpenRequest{Epoch: epoch, Scope: "scope", SeriesID: card.SeriesID, BookID: m.BookID, PathID: m.PathID, Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	r.replace(book)
	if _, err = r.books.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(t.TempDir(), "other.db")}}); err != nil {
		t.Fatal(err)
	}
	_, err = r.shelf.Query(t.Context(), source.key, "catalog", shelfQuery{Epoch: epoch})
	if shelfErrorCode(err) != "changed" || r.CurrentBook() != nil {
		t.Fatal("确认书库已切换后必须结束原来的阅读", err)
	}
}

func TestDesktopShelfTargetChangeClosesWithoutNextPage(t *testing.T) {
	r, source, epoch, card := shelfReaderLibrary(t)
	library.OnTargetSwitch(r.books, r.resetTarget)
	m := card.Members[0]
	book, err := openShelfReading(source, shelfOpenRequest{Epoch: epoch, Scope: "scope", SeriesID: card.SeriesID, BookID: m.BookID, PathID: m.PathID, Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	r.replace(book)
	paths := r.books.Settings()
	paths.Kavita = t.TempDir()
	if _, err = r.books.Configure(library.Setup{Mode: "save", Paths: paths}); err != nil {
		t.Fatal(err)
	}
	if r.CurrentBook() != nil {
		t.Fatal("目标书库已切换，旧正文仍在显示")
	}
}

func TestDesktopShelfRejectedReconnectRetiresOnlyRemote(t *testing.T) {
	var expired *shelfSource
	var revoked string
	d := DesktopShelf{stale: func(src *shelfSource, epoch string) { expired = src }, revoked: func(key string) { revoked = key }}
	_, _ = d.Local()
	d.loginExpired()
	if expired != nil || revoked != "" {
		t.Fatal("远程登录失效不能打断本地阅读")
	}
	local := d.current
	key := d.selectHost("host")
	if expired != local || revoked != "" {
		t.Fatal("切换来源只应退役之前的本地书架")
	}
	expired = nil
	source := d.current
	_, _ = d.connected(remote.HostInfo{}, os.ErrDeadlineExceeded)
	if expired != nil {
		t.Fatal("超时不代表撤权")
	}
	d.loginExpired()
	if expired != source || revoked != key || source.ctx.Err() == nil || d.current != nil || d.selectHost("host") == key {
		t.Fatal("明确撤权后应清除书架和阅读会话，重新连接使用新句柄")
	}
	d.current.cancel()
}
