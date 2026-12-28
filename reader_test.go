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
	for i, count := range []int{1, 2, 0} {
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
		for i, title := range []string{"书名", "上册", "缺图"} {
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

func TestReaderAssetsBoundToCurrentBook(t *testing.T) {
	s, setup := readerLibrary(t)
	book, err := library.OpenBook(s, "ehv:1")
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	r := &Reader{books: s, current: &reading{ID: "current", Book: book}}
	library.OnLibrarySwitch(s, r.reset)
	if info, err := json.Marshal(r.CurrentBook()); err != nil || string(info) != `{"id":"current","title":"书名","source":"原件","total":1}` {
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
	setup.Paths.Database = filepath.Join(t.TempDir(), "other.db")
	if _, err := s.Configure(setup); err != nil {
		t.Fatal(err)
	}
	if r.CurrentBook() != nil || get(page).Code != http.StatusNotFound {
		t.Fatal("切换工作库后旧地址仍可用")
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
	r := &Reader{books: s, current: first}
	defer r.reset()
	if first.Previous != "" || first.Next != "书名" {
		t.Fatal("起点不符", first)
	}
	for _, direction := range []int{-1, 0, 2} {
		if _, err := r.Adjacent(first.ID, direction); err == nil || r.CurrentBook() != first {
			t.Fatal("不允许循环或跳册", direction)
		}
	}
	second, err := r.Adjacent(first.ID, 1)
	if err != nil || second.ID == first.ID || second.Title != "书名" || second.Previous != "上册" || second.Next != "缺图" {
		t.Fatal(second, err)
	}
	if _, err := r.Adjacent(first.ID, 1); err == nil || r.CurrentBook() != second {
		t.Fatal("旧窗口请求改变了当前书")
	}
	if _, err := r.Adjacent(second.ID, 1); err == nil || r.CurrentBook() != second {
		t.Fatal("下一本缺图时应留在当前书")
	}
	if _, err := second.Page(t.Context(), 1, true); err != nil {
		t.Fatal("跨册失败后当前页不可读", err)
	}
	back, err := r.Adjacent(second.ID, -1)
	if err != nil || back.Title != "上册" || back.Total != 2 || back.ID == first.ID {
		t.Fatal("反向跨册应打开上册并使用新会话", back, err)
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
	defer book.Close()
	r := &Reader{books: s, current: &reading{ID: "current", Book: book}}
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
