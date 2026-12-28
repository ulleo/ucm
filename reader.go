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

	mu      sync.Mutex
	request uint64
	window  *application.WebviewWindow
	current *reading
}

type reading struct {
	ID string `json:"id"`
	*library.Book
	Previous string `json:"previous,omitempty"`
	Next     string `json:"next,omitempty"`

	order []library.ReadingMember
	index int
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

// Adjacent keeps the current page available until the next book has opened.
// An explicit open or a library switch takes precedence over a slow page turn.
func (r *Reader) Adjacent(id string, direction int) (*reading, error) {
	r.mu.Lock()
	current, request := r.current, r.request
	r.mu.Unlock()
	if current == nil || current.ID != id || current.index < 0 || (direction != -1 && direction != 1) {
		return nil, errors.New("当前漫画已变化，请重新打开。")
	}
	index := current.index + direction
	if index < 0 || index >= len(current.order) {
		return nil, errors.New("已到系列边界。")
	}
	book, err := library.OpenBook(r.books, current.order[index].GID)
	if err != nil {
		return nil, err
	}
	next := newReading(book, current.order, index)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current != current || r.request != request {
		go book.Close()
		return nil, errors.New("当前漫画已变化，请重新打开。")
	}
	r.current = next
	go current.Close()
	return next, nil
}

func (r *Reader) show(book *reading, request uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if request != r.request {
		go book.Close()
		return
	}
	if r.current != nil {
		go r.current.Close()
	}
	r.current = book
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
	if r.current != nil {
		// Never hold up a library change waiting for an offline drive.
		go r.current.Close()
	}
	r.current = nil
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

// Serve only the active book through Wails' existing asset handler. There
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
		book := r.CurrentBook()
		if req.Method != http.MethodGet || book == nil || id != book.ID || err != nil || n < 1 || n > book.Total {
			http.NotFound(w, req)
			return
		}
		display, err := book.Page(req.Context(), n, req.URL.Query().Get("still") != "1")
		if err != nil || book != r.CurrentBook() {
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
