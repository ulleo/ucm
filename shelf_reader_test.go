package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

// The fixture uses the same import and publication paths as a real library.
// All four chapters have readable originals, only 1, 3 and 4 are published.
func shelfReaderLibrary(t *testing.T) (*Reader, *shelfSource, string, library.ShelfCard) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	var tall, animation bytes.Buffer
	must(png.Encode(&tall, image.NewGray(image.Rect(0, 0, 24, 5200))))
	palette := color.Palette{color.Black, color.White}
	frame := image.NewPaletted(image.Rect(0, 0, 16, 16), palette)
	must(gif.EncodeAll(&animation, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{20, 30}}))
	var imports []library.LocalChoice
	for _, name := range []string{"1", "2", "3", "4"} {
		dir := filepath.Join(root, name)
		must(os.Mkdir(dir, 0700))
		must(os.WriteFile(filepath.Join(dir, "1.png"), tall.Bytes(), 0600))
		must(os.WriteFile(filepath.Join(dir, "2.png"), tall.Bytes(), 0600))
		must(os.WriteFile(filepath.Join(dir, "3.gif"), animation.Bytes(), 0600))
		imports = append(imports, library.LocalChoice{Path: name, Action: "import"})
	}
	books := library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	t.Cleanup(func() { books.ServiceShutdown() })
	paths := library.Paths{Database: filepath.Join(t.TempDir(), "工作库.db"), Kavita: t.TempDir(), DisableWebP: true}
	_, err := books.Configure(library.Setup{Mode: "create", Paths: paths})
	must(err)
	src, err := books.SaveLocalSource(local.Source{Root: root, Name: "合成"})
	must(err)
	preview, err := books.PreviewLocal(src.ID)
	must(err)
	must(books.ApplyLocal(src.ID, preview.Token, imports))
	list, err := books.List(1)
	must(err)
	id, err := books.CreateSeries(library.NewSeries{Name: "连读"})
	must(err)
	var edits []library.SeriesEdit
	for i, item := range list.Items {
		must(books.MoveManga(item.GID, library.MangaMove{TargetFolder: new("甲")}))
		edits = append(edits, library.SeriesEdit{GID: item.GID, Chapter: new(strconv.Itoa(i + 1))})
	}
	must(books.AddSeriesMembers(id, edits))
	for i, edit := range edits {
		if i != 1 {
			_, err = books.Pack(edit.GID)
			must(err)
		}
	}

	_, err = library.NewViewer(books, t.TempDir())
	must(err)
	d := &DesktopShelf{books: books}
	key, err := d.Local()
	must(err)
	source, err := d.source(key)
	must(err)
	t.Cleanup(source.cancel)
	catalog, err := d.Query(t.Context(), key, "catalog", shelfQuery{})
	must(err)
	var result struct {
		Library library.ViewerLibrary
		Cards   []library.ShelfCard
	}
	must(json.Unmarshal(catalog, &result))
	if len(result.Cards) != 1 || len(result.Cards[0].Members) != 4 {
		t.Fatal("应保留完整系列", result.Cards)
	}
	r := &Reader{books: books, shelf: d}
	t.Cleanup(r.reset)
	return r, source, result.Library.Epoch, result.Cards[0]
}

func TestShelfReaderUsesOnlyPublishedWholePages(t *testing.T) {
	r, source, epoch, card := shelfReaderLibrary(t)
	open := func(i int) (*reading, error) {
		m := card.Members[i]
		return openShelfReading(source, shelfOpenRequest{
			Epoch: epoch, Scope: "测试库", SeriesID: card.SeriesID, BookID: m.BookID, PathID: m.PathID, Page: 2, Offset: .25, ImageID: "图2",
		})
	}
	if _, err := open(1); shelfErrorCode(err) != "unavailable" {
		t.Fatal("未入库有原件也不能直接打开", err)
	}
	book, err := open(0)
	if err != nil {
		t.Fatal(err)
	}
	r.replace(book)
	if book.Shelf.Page != 2 || book.Shelf.Offset != .25 || book.Total != 3 || !r.AutoStrip(book.ID) ||
		book.Shelf.Scope != "测试库" || book.Shelf.ImageID != "图2" || book.Next != card.Members[2].Title {
		t.Fatal("初始位置、条漫识别或章序错误", book)
	}
	raw, err := json.Marshal(book)
	if err != nil || bytes.Contains(raw, []byte(book.Shelf.session)) {
		t.Fatal("窗口不应拿到 Viewer 会话", err)
	}
	get := func(page string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		r.images(nil).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/reader-pages/"+book.ID+"/"+page, nil))
		return res
	}
	// A standard Viewer page is sliced. Desktop must receive the whole
	// canvas even if this page was not inspected at open time.
	session := book.Shelf.session
	body := map[string]any{"epoch": epoch, "session": session, "packageVersion": book.Shelf.version, "page": 1, "operation": "phone"}
	headers, data, err := source.post(t.Context(), "/v1/page", body)
	part, decodeErr := png.Decode(bytes.NewReader(data))
	if err != nil || decodeErr != nil || part.Bounds().Dy() >= 5200 {
		t.Fatal("手机仍按区段读取", err, decodeErr)
	}
	res := get("1")
	if id := res.Header().Get("X-Image-Id"); id == "" || id != headers.Get("X-Image-Id") {
		t.Fatal("书架整图须带回原图标识")
	}
	full, err := jpeg.Decode(res.Body)
	if err != nil || full.Bounds().Dy() != 5200 {
		t.Fatal("桌面长图被截断", err)
	}
	if res := get("3"); res.Header().Get("Content-Type") != "image/gif" {
		t.Fatal("桌面未播放动图", res.Header())
	}
	if res := get("3?still=1"); res.Header().Get("X-Ucm-First-Frame") != "1" || res.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal("动图首帧回退失败", res.Header())
	}
	book.Shelf.run.release(session)
	if get("2?check=1").Code != http.StatusNoContent || session == book.Shelf.session || get("2?prefetch=1").Code != http.StatusOK {
		t.Fatal("闲置过期应重新核验同版本后恢复取图")
	}
	// Chapter three becomes stale after opening chapter one. Skip it in
	// both directions, preserving the opening series and current chapter.
	stale := func(i int) {
		if err := r.books.MoveManga(card.Members[i].BookID, library.MangaMove{TargetFolder: new("乙")}); err != nil {
			t.Fatal(err)
		}
	}
	stale(2)
	next, err := r.PrepareAdjacent(book.ID, 1)
	if err != nil || next.Shelf.BookID != card.Members[3].BookID || next.Shelf.Page != 1 ||
		next.Shelf.Offset != 0 || r.CurrentBook() != book {
		t.Fatal("跳过未入库和失效包，预打开不切章", next, err)
	}
	if back, err := r.PrepareAdjacent(next.ID, -1); err != nil || back != book {
		t.Fatal("回翻应跳过失效包并复用保留的上一册", err)
	}
	stale(0)
	if get("1").Code != http.StatusNotFound || get("1?check=1").Code != http.StatusNotFound ||
		r.CurrentBook() != nil || r.chapter(next.ID) != nil || book.Shelf.run.ctx.Err() == nil {
		t.Fatal("登记失效后须立即撤下整次阅读及预读")
	}
	original, err := library.OpenBook(r.books, book.Shelf.BookID)
	if err != nil || original.Source != "原件" {
		t.Fatal("整理入口仍应能打开原件", err)
	}
	original.Close()
}

func TestShelfReaderEditionChange(t *testing.T) {
	r, source, epoch, card := shelfReaderLibrary(t)
	m := card.Members[0]
	input := shelfOpenRequest{
		Epoch: epoch, Scope: "合成", SeriesID: card.SeriesID, BookID: m.BookID, PathID: m.PathID,
		Page: 4, Offset: .75, ImageID: "旧末页",
	}
	open := func() *reading {
		t.Helper()
		b, err := openShelfReading(source, input)
		if err != nil {
			t.Fatal(err)
		}
		if b.Shelf.Page != 1 || b.Shelf.Offset != 0 || b.Shelf.ImageID != "" {
			t.Fatal("原页码越界时应从首页开始")
		}
		r.replace(b)
		return b
	}
	for _, path := range []string{"?prefetch=1", "?check=1", "?expired"} {
		b := open()
		old := b.Shelf.run
		next, err := r.PrepareAdjacent(b.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if path == "?expired" {
			old.release(b.Shelf.session)
		}
		if _, err := r.books.Pack(m.BookID); err != nil {
			t.Fatal(err)
		}
		request := r.beginOpen()
		w := httptest.NewRecorder()
		r.images(nil).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/reader-pages/"+b.ID+"/1"+path, nil))
		if w.Code == http.StatusOK || r.CurrentBook() != nil || r.chapter(next.ID) != nil || old.ctx.Err() == nil {
			t.Fatal("换包后仍保留原会话", path, w.Code)
		}
		fresh := open()
		r.shelfUpdated(old)
		if r.CurrentBook() != fresh || !r.canShow(fresh, request) || fresh.Shelf.run.ctx.Err() != nil {
			t.Fatal("旧版本的迟回不能覆盖或打断新开册")
		}
	}
	r.resetLocal()
	if r.CurrentBook() != nil {
		t.Fatal("切工作库应释放本地阅读会话")
	}
}

func TestShelfReaderLocalSwitchPreservesRemoteChapter(t *testing.T) {
	run := &shelfRun{source: &shelfSource{remote: true}}
	run.ctx, run.cancel = context.WithCancel(t.Context())
	book := &reading{ID: "remote", Shelf: &shelfReading{run: run}}
	r := &Reader{}
	r.replace(book)
	request := r.beginOpen()
	r.resetTarget()
	local := &reading{Shelf: &shelfReading{run: &shelfRun{source: &shelfSource{}, ctx: t.Context()}}}
	if !r.canShow(&reading{}, request) || !r.canShow(book, request) || r.canShow(local, request) || r.CurrentBook() != book {
		t.Fatal("切目标只应使本地书架开册失效")
	}
	r.resetLocal()
	if r.CurrentBook() != book || r.chapter(book.ID) != book || !r.canShow(book, request) {
		t.Fatal("进入整理时不能打断远程阅读")
	}
	if r.canShow(&reading{}, request) || !r.canShow(&reading{}, r.beginOpen()) {
		t.Fatal("切库前的整理开册不可迟回，切库后仍能重新打开")
	}
	request = r.beginOpen()
	r.closeStaleShelf(run.source, "")
	if r.CurrentBook() != nil || r.canShow(book, request) {
		t.Fatal("明确撤权时应关闭该来源的远程会话")
	}
}
