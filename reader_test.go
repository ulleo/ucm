package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func readerLibrary(t *testing.T) (*library.Service, library.Setup) {
	t.Helper()
	root := t.TempDir()
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewGray(image.Rect(0, 0, 120, 180)), nil); err != nil {
		t.Fatal(err)
	}
	for i, count := range []int{1, 2, 0, 1} {
		src := filepath.Join(root, strconv.Itoa(i+1))
		if err := os.Mkdir(src, 0700); err != nil {
			t.Fatal(err)
		}
		for page := range count {
			if err := os.WriteFile(filepath.Join(src, strconv.Itoa(page+1)+".jpg"), data.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	s := library.NewDesktop(nil, filepath.Join(root, "desktop.yaml"))
	setup := library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(root, "work.db")}}
	if _, err := s.Configure(setup); err != nil {
		t.Fatal(err)
	}
	if err := library.Write(s, func(tx *sql.Tx, p library.Paths) error {
		for i, title := range []string{"书名", "上册", "缺图", "下册"} {
			id := strconv.Itoa(i + 1)
			if _, err := tx.Exec("INSERT INTO manga(gid,title,source_path,status,created_at,updated_at) VALUES(?,?,?,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)",
				"ehv:"+id, title, filepath.Join(root, id)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s, setup
}

func TestReaderAssetsBoundToRetainedBooks(t *testing.T) {
	s, setup := readerLibrary(t)
	book, err := library.OpenBook(s, "ehv:1")
	if err != nil {
		t.Fatal(err)
	}
	r := &Reader{books: s}
	r.replace(&reading{ID: "current", Book: book, order: []library.ReadingMember{{GID: "ehv:1"}, {GID: "ehv:2"}}})
	defer r.reset()
	library.OnLibrarySwitch(s, r.reset)
	if info, err := json.Marshal(r.CurrentBook()); err != nil || len(book.Key) != 64 ||
		string(info) != `{"id":"current","key":"`+book.Key+`","title":"书名","source":"原件","total":1}` {
		t.Fatal("只应返回显示资料和会话编号", string(info), err)
	}
	handler := r.images(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	get := func(url string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
		return rec
	}
	if get("/ucm.svg").Code != http.StatusNoContent {
		t.Fatal("阅读器拦截了应用资源")
	}
	for _, invalid := range []string{"old/1", "current/0", "current/2", "current/../1", "current/1.jpg"} {
		if get("/reader-pages/"+invalid).Code != http.StatusNotFound {
			t.Errorf("未拒绝 %q", invalid)
		}
	}
	const page = "/reader-pages/current/1"
	resp := get(page)
	if resp.Code != http.StatusOK || resp.Header().Get("Cache-Control") != "no-store" || resp.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal(resp.Code, resp.Header())
	}
	if _, err := jpeg.Decode(resp.Body); err != nil {
		t.Fatal(err)
	}
	next, err := r.PrepareAdjacent("current", 1)
	if err != nil {
		t.Fatal(err)
	}
	adjacent := "/reader-pages/" + next.ID + "/2"
	if get(adjacent).Code != http.StatusOK || get(page).Code != http.StatusOK {
		t.Fatal("当前册和预打开册应能同时取图")
	}
	setup.Paths.Database = filepath.Join(t.TempDir(), "other.db")
	if _, err := s.Configure(setup); err != nil {
		t.Fatal(err)
	}
	if r.CurrentBook() != nil || get(page).Code != http.StatusNotFound || get(adjacent).Code != http.StatusNotFound {
		t.Fatal("切换工作库后旧地址仍可用")
	}
}

func TestReaderStripAndErrorsFollowActiveBook(t *testing.T) {
	s, setup := readerLibrary(t)
	dir := filepath.Join(filepath.Dir(setup.Paths.Database), "2")
	var tall bytes.Buffer
	if err := jpeg.Encode(&tall, image.NewGray(image.Rect(0, 0, 40, 100)), nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"1.jpg", "3.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), tall.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "2.jpg")
	if err := os.WriteFile(file, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	open := func(s *library.Service, gid string) *library.Book {
		book, err := library.OpenBook(s, gid)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { book.Close() })
		return book
	}
	book := open(s, "ehv:2")
	other, _ := readerLibrary(t)
	if book.Key != open(s, "ehv:2").Key || book.Key == open(s, "ehv:1").Key || book.Key == open(other, "ehv:2").Key {
		t.Fatal("本册偏好必须按工作库及 GID 隔离")
	}
	r := &Reader{books: s}
	r.replace(&reading{ID: "current", Book: book, order: []library.ReadingMember{{GID: "ehv:2"}, {GID: "ehv:1"}}})
	defer r.reset()
	if !r.AutoStrip("current") || r.AutoStrip("old") {
		t.Fatal("仅在有效会话按过半长图识别条漫")
	}
	check := func(reason string) {
		t.Helper()
		resp := httptest.NewRecorder()
		r.images(nil).ServeHTTP(resp, httptest.NewRequest("GET", "/reader-pages/current/2", nil))
		if resp.Code != http.StatusNotFound || resp.Header().Get("X-Ucm-Page-Error") != reason {
			t.Fatal(resp.Code, resp.Header())
		}
	}
	check("unsupported")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	check("unreadable")
	next, err := r.PrepareAdjacent("current", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetChapter(next.ID, nil); err != nil || !r.AutoStrip("current") || r.AutoStrip(next.ID) {
		t.Fatal("保留的非当前册仍应能独立识别条漫", err)
	}
	check("unreadable")
	if err := r.SetChapter(next.ID, []string{"current"}); err != nil || r.AutoStrip("current") {
		t.Fatal("已释放的会话仍能读取尺寸", err)
	}
	previous, err := r.PrepareAdjacent(next.ID, -1)
	if err != nil || !r.AutoStrip(previous.ID) {
		t.Fatal("预打开册未识别为条漫", err)
	}
	r.reset()
	if r.AutoStrip(previous.ID) {
		t.Fatal("已关窗的会话仍能读取尺寸")
	}
}

func TestReaderAdjacent(t *testing.T) {
	s, _ := readerLibrary(t)
	series, err := s.CreateSeries(library.NewSeries{Name: "连读", GIDs: []string{"ehv:2", "ehv:1", "ehv:3"}})
	if err != nil {
		t.Fatal(err)
	}
	order, err := library.ReadingOrder(s, "ehv:2", series)
	if err != nil || len(order) != 3 || order[0].GID != "ehv:2" {
		t.Fatal(order, err)
	}
	book, err := library.OpenBook(s, "ehv:2")
	if err != nil {
		t.Fatal(err)
	}
	first := newReading(book, order, 0)
	r := &Reader{books: s}
	r.replace(first)
	defer r.reset()
	if first.Previous != "" || first.Next != "书名" {
		t.Fatal("起点不符", first)
	}
	for _, direction := range []int{-1, 0, 2} {
		if _, err := r.PrepareAdjacent(first.ID, direction); err == nil || r.CurrentBook() != first {
			t.Fatal("不允许循环或跳册", direction)
		}
	}
	second, err := r.PrepareAdjacent(first.ID, 1)
	if err != nil || r.CurrentBook() != first || second.ID == first.ID || second.Title != "书名" || second.Previous != "上册" || second.Next != "缺图" {
		t.Fatal(second, err)
	}
	if err := r.SetChapter(second.ID, []string{first.ID, second.ID, first.ID}); err != nil || r.CurrentBook() != second {
		t.Fatal("切换并释放上一册失败", err)
	}
	if _, err := r.PrepareAdjacent(first.ID, 1); err == nil || r.CurrentBook() != second {
		t.Fatal("旧窗口请求改变了当前书")
	}
	if err := r.SetChapter(first.ID, []string{second.ID}); err == nil || r.CurrentBook() != second {
		t.Fatal("失效目标不能切换或释放其他册")
	}
	if _, err := r.PrepareAdjacent(second.ID, 1); err == nil || r.CurrentBook() != second {
		t.Fatal("下一本缺图时应留在当前书")
	}
	if _, err := second.Page(t.Context(), 1, true); err != nil {
		t.Fatal("跨册失败后当前页不可读", err)
	}
	back, err := r.PrepareAdjacent(second.ID, -1)
	if err != nil || back.Title != "上册" || back.Total != 2 || back.ID == first.ID {
		t.Fatal("反向跨册应打开上册并使用新会话", back, err)
	}
}

func TestReaderChapterWindow(t *testing.T) {
	s, _ := readerLibrary(t)
	order := []library.ReadingMember{{GID: "ehv:2"}, {GID: "ehv:1"}, {GID: "ehv:4"}}
	book, err := library.OpenBook(s, order[1].GID)
	if err != nil {
		t.Fatal(err)
	}
	middle := newReading(book, order, 1)
	r := &Reader{books: s}
	r.replace(middle)
	defer r.reset()

	var wg sync.WaitGroup
	var results [3]*reading
	for i, direction := range []int{-1, 1, 1} {
		wg.Go(func() {
			result, err := r.PrepareAdjacent(middle.ID, direction)
			if err != nil {
				t.Error(err)
			}
			results[i] = result
		})
	}
	wg.Wait()
	first, last := results[0], results[1]
	if first == nil || last == nil || first.Title != "上册" || last.Title != "下册" || last != results[2] || r.CurrentBook() != middle {
		t.Fatal("两侧可并行预打开，重复请求应复用同一会话", results)
	}
	if _, err := r.PrepareAdjacent(last.ID, 1); err == nil {
		t.Fatal("末册不能向后越界")
	}
	if err := r.SetChapter(first.ID, []string{middle.ID}); err != nil {
		t.Fatal(err)
	}
	checkPage := func(chapter *reading, code int) {
		t.Helper()
		resp := httptest.NewRecorder()
		r.images(nil).ServeHTTP(resp, httptest.NewRequest("GET", "/reader-pages/"+chapter.ID+"/1", nil))
		if resp.Code != code {
			t.Fatalf("%s 取图状态 %d，期望 %d", chapter.Title, resp.Code, code)
		}
	}
	checkPage(first, http.StatusOK)
	checkPage(middle, http.StatusNotFound)
	checkPage(last, http.StatusOK)
	if _, err := r.retain(middle, r.request, newReading(&library.Book{}, order, 0)); err != errReadingChanged {
		t.Fatal("预打开来源失效时应丢弃迟回结果", err)
	}
	back, err := r.PrepareAdjacent(last.ID, -1)
	if err != nil || back.ID == middle.ID || back.Title != middle.Title || r.CurrentBook() != first {
		t.Fatal("应能从保留的非当前册按原章序向前预打开", err)
	}
	if reused, err := r.PrepareAdjacent(first.ID, 1); err != nil || reused != back {
		t.Fatal("正反向预打开应复用同一会话", err)
	}

	request := r.request
	r.request++ // Another cover was clicked while a file index was being built.
	if _, err := r.retain(first, request, newReading(&library.Book{}, order, 1)); err != errReadingChanged {
		t.Fatal("点击新封面后不能接收旧预打开结果", err)
	}
	reopened, err := library.OpenBook(s, order[0].GID)
	if err != nil {
		t.Fatal(err)
	}
	r.replace(newReading(reopened, order, 0))
	checkPage(r.CurrentBook(), http.StatusOK)
	for _, old := range []*reading{first, last, back} {
		checkPage(old, http.StatusNotFound)
		if err := r.SetChapter(old.ID, nil); err == nil {
			t.Fatal("重新打开后旧会话仍可切换")
		}
	}
}

func TestReaderAnimationAndFirstFrame(t *testing.T) {
	s, setup := readerLibrary(t)
	palette := color.Palette{color.Black, color.White}
	left := image.NewPaletted(image.Rect(16, 0, 32, 16), palette)
	right := image.NewPaletted(image.Rect(0, 0, 16, 16), palette)
	var anim bytes.Buffer
	if err := gif.EncodeAll(&anim, &gif.GIF{
		Image: []*image.Paletted{left, right}, Delay: []int{100, 50}, LoopCount: -1,
		Config: image.Config{Width: 32, Height: 16, ColorModel: palette},
	}); err != nil {
		t.Fatal(err)
	}
	// Deliberately keep the wrong extension.
	file := filepath.Join(filepath.Dir(setup.Paths.Database), "1", "1.jpg")
	if err := os.WriteFile(file, anim.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	book, err := library.OpenBook(s, "ehv:1")
	if err != nil {
		t.Fatal(err)
	}
	r := &Reader{books: s}
	r.replace(&reading{ID: "current", Book: book})
	defer r.reset()
	get := func(query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.images(nil).ServeHTTP(rec, httptest.NewRequest("GET", "/reader-pages/current/1"+query, nil))
		return rec
	}
	res := get("")
	if res.Header().Get("Content-Type") != "image/gif" || !bytes.Equal(res.Body.Bytes(), anim.Bytes()) {
		t.Fatalf("会话应返回完整动图，得到 %v", res.Header())
	}
	res = get("?still=1")
	if res.Header().Get("Content-Type") != "image/jpeg" || res.Header().Get("X-Ucm-First-Frame") != "1" {
		t.Fatalf("静态回退缺少提示 %v", res.Header())
	}
	img, err := jpeg.Decode(res.Body)
	if err != nil || img.Bounds() != image.Rect(0, 0, 32, 16) ||
		color.GrayModel.Convert(img.At(8, 8)).(color.Gray).Y < 250 ||
		color.GrayModel.Convert(img.At(24, 8)).(color.Gray).Y > 5 {
		t.Fatalf("首帧应在白色画布上保留原位置 %v", err)
	}
}
