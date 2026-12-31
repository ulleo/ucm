package main

import (
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ulleo/ucm/internal/library"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// The reader has its own selection, independent of edits in the main window.
type Reader struct {
	books *library.Service

	mu       sync.Mutex
	request  uint64
	window   *application.WebviewWindow
	current  *reading
	chapters map[string]*reading // Current and retained books in the same fixed order.
}

type reading struct {
	ID string `json:"id"`
	*library.Book
	Previous string `json:"previous,omitempty"`
	Next     string `json:"next,omitempty"`

	order     []library.ReadingMember
	index     int
	detecting sync.WaitGroup
}

// Pin only the order, not the files of the other books in the series.
func newReading(book *library.Book, order []library.ReadingMember, index int) *reading {
	current := &reading{ID: rand.Text(), Book: book, order: order, index: index}
	if index > 0 {
		current.Previous = order[index-1].Title
	}
	if index >= 0 && index+1 < len(order) {
		current.Next = order[index+1].Title
	}
	return current
}

func (r *Reader) CurrentBook() *reading {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current
}

func (r *Reader) chapter(id string) *reading {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.chapters[id]
}

// A fast turn can retire the opening book before its layout is known.
// Revoke its page URLs immediately, but let the window finish detection.
func (r *Reader) AutoStrip(id string) bool {
	r.mu.Lock()
	book := r.chapters[id]
	if book != nil {
		book.detecting.Add(1)
	}
	r.mu.Unlock()
	if book == nil {
		return false
	}
	defer book.detecting.Done()
	return book.AutoStrip()
}

func (book *reading) retire() {
	book.detecting.Wait()
	book.Close()
}

func (r *Reader) OpenReader(gid string, seriesID int) error {
	r.mu.Lock()
	r.request++
	request := r.request
	r.mu.Unlock()

	book, err := library.OpenBook(r.books, gid)
	if err != nil {
		return err
	}
	order, err := library.ReadingOrder(r.books, gid, seriesID)
	if err != nil {
		book.Close()
		return errors.New("无法读取系列，请刷新后重试。")
	}
	index := slices.IndexFunc(order, func(member library.ReadingMember) bool { return member.GID == gid })
	current := newReading(book, order, index)
	// Switches can invalidate a pending open under the library write lock.
	// Do not hold r.mu while waiting to enter the UI thread.
	application.InvokeSync(func() { r.show(current, request) })
	return nil
}

var errReadingChanged = errors.New("当前漫画已变化，请重新打开。")

// Only the small set of open chapters needs searching. Caller holds r.mu.
func (r *Reader) chapterAt(index int) *reading {
	for _, book := range r.chapters {
		if book.index == index {
			return book
		}
	}
	return nil
}

// Extend either end of the reading window without changing the active chapter.
func (r *Reader) PrepareAdjacent(id string, direction int) (*reading, error) {
	r.mu.Lock()
	from, request := r.chapters[id], r.request
	if from == nil || from.index < 0 || (direction != -1 && direction != 1) {
		r.mu.Unlock()
		return nil, errReadingChanged
	}
	index := from.index + direction
	next := r.chapterAt(index)
	r.mu.Unlock()
	if index < 0 || index >= len(from.order) {
		return nil, errors.New("已到系列边界。")
	}
	if next != nil {
		return next, nil
	}
	// A library switch may call reset while holding the library write lock.
	book, err := library.OpenBook(r.books, from.order[index].GID)
	if err != nil {
		return nil, err
	}
	return r.retain(from, index, request, book)
}

// The source may have been retired or another request may have opened the
// same chapter while the file index was being built.
func (r *Reader) retain(from *reading, index int, request uint64, book *library.Book) (*reading, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.chapters[from.ID] != from || r.request != request {
		go book.Close()
		return nil, errReadingChanged
	}
	if existing := r.chapterAt(index); existing != nil {
		go book.Close()
		return existing, nil
	}
	next := newReading(book, from.order, index)
	r.chapters[next.ID] = next
	return next, nil
}

// Commit the viewport's active chapter and evict only explicitly retired IDs.
func (r *Reader) SetChapter(id string, discard []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	book := r.chapters[id]
	if book == nil {
		return errReadingChanged
	}
	r.current = book
	for _, old := range discard {
		if chapter := r.chapters[old]; chapter != nil && chapter != book {
			delete(r.chapters, old)
			go chapter.retire()
		}
	}
	return nil
}

// Revoke all old IDs together. Never wait for an offline drive under r.mu.
func (r *Reader) replace(book *reading) {
	for _, old := range r.chapters {
		go old.retire()
	}
	r.current = book
	r.chapters = nil
	if book != nil {
		r.chapters = map[string]*reading{book.ID: book}
	}
}

func (r *Reader) show(book *reading, request uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if request != r.request {
		go book.Close()
		return
	}
	r.replace(book)
	if w := r.window; w != nil {
		w.EmitEvent("ucm:reader-changed")
		if w.IsMinimised() {
			w.UnMinimise()
		}
		w.Focus()
		return
	}
	w := application.Get().Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "reader", Title: "ucm · 浏览漫画", URL: "/?reader",
		Width: 880, Height: 760, MinWidth: 360, MinHeight: 320,
		BackgroundColour: application.NewRGB(16, 17, 20),
	})
	r.window = w
	w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.window == w {
			r.clear()
		}
	})
}

func (r *Reader) clear() {
	r.request++
	r.replace(nil)
	r.window = nil
}

func (r *Reader) reset() {
	r.mu.Lock()
	w := r.window
	r.clear()
	r.mu.Unlock()
	if w != nil {
		application.InvokeAsync(w.Close)
	}
}

// Serve only retained books through Wails' existing asset handler. There
// is no listening socket, file path parameter or base64 copy of a full page.
func (r *Reader) images(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path, ok := strings.CutPrefix(req.URL.Path, "/reader-pages/")
		if !ok {
			next.ServeHTTP(w, req)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		id, page, _ := strings.Cut(path, "/")
		n, err := strconv.Atoi(page)
		book := r.chapter(id)
		if req.Method != http.MethodGet || book == nil || err != nil || n < 1 || n > book.Total {
			http.NotFound(w, req)
			return
		}
		display, err := book.Page(req.Context(), n, req.URL.Query().Get("still") != "1")
		if book != r.chapter(id) {
			http.NotFound(w, req)
			return
		}
		if err != nil {
			if errors.Is(err, library.ErrUnsupportedPage) {
				w.Header().Set("X-Ucm-Page-Error", "unsupported")
			} else {
				w.Header().Set("X-Ucm-Page-Error", "unreadable")
			}
			http.NotFound(w, req)
			return
		}
		if display.FirstFrame {
			w.Header().Set("X-Ucm-First-Frame", "1")
		}
		w.Header().Set("Content-Type", display.Type)
		w.Header().Set("Content-Length", strconv.Itoa(len(display.Data)))
		w.Write(display.Data)
	})
}
