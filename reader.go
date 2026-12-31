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
	"github.com/ulleo/ucm/internal/pagecodec"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// The reader has its own selection, independent of edits in the main window.
type Reader struct {
	books *library.Service
	shelf *DesktopShelf

	mu          sync.Mutex
	request     uint64
	localReset  uint64 // Local opens started through this request are obsolete.
	targetReset uint64 // A target switch only affects local shelf opens.
	window      *application.WebviewWindow
	current     *reading
	chapters    map[string]*reading // Current and retained books in the same fixed order.
}

type reading struct {
	ID string `json:"id"`
	*library.Book
	Previous string        `json:"previous,omitempty"`
	Next     string        `json:"next,omitempty"`
	Shelf    *shelfReading `json:"shelf,omitempty"`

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
	if book.Shelf != nil {
		return book.Shelf.Strip
	}
	return book.AutoStrip()
}

func (book *reading) retire() {
	book.detecting.Wait()
	if book.Shelf != nil {
		book.Shelf.close()
		return
	}
	book.Close()
}

func (r *Reader) beginOpen() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.request++
	return r.request
}

func (r *Reader) OpenReader(gid string, seriesID int) error {
	request := r.beginOpen()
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
	if next != nil {
		return next, nil
	}
	if from.Shelf != nil {
		return r.adjacentShelf(from, direction, request)
	}
	if index < 0 || index >= len(from.order) {
		return nil, errors.New("已到系列边界。")
	}
	// A library switch may call reset while holding the library write lock.
	book, err := library.OpenBook(r.books, from.order[index].GID)
	if err != nil {
		return nil, err
	}
	return r.retain(from, request, newReading(book, from.order, index))
}

// The source may have been retired or another request may have opened the
// same chapter while the file index was being built.
func (r *Reader) retain(from *reading, request uint64, next *reading) (*reading, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.chapters[from.ID] != from || r.request != request {
		go next.retire()
		return nil, errReadingChanged
	}
	if existing := r.chapterAt(next.index); existing != nil {
		go next.retire()
		return existing, nil
	}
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
	r.current.cancelShelf()
	for _, old := range r.chapters {
		go old.retire()
	}
	r.current = book
	r.chapters = nil
	if book != nil {
		r.chapters = map[string]*reading{book.ID: book}
	}
}

func (book *reading) cancelShelf() {
	if book != nil && book.Shelf != nil {
		book.Shelf.run.cancel()
	}
}

func (book *reading) remote() bool {
	return book != nil && book.Shelf != nil && book.Shelf.run.source.remote
}

func (r *Reader) canShow(book *reading, request uint64) bool {
	if request != r.request || book.Shelf != nil && book.Shelf.run.ctx.Err() != nil {
		return false
	}
	return book.remote() || (request > r.localReset && (book.Shelf == nil || request > r.targetReset))
}

func (r *Reader) show(book *reading, request uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.canShow(book, request) {
		book.cancelShelf()
		go book.retire()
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
			r.clear(allReadings)
		}
	})
}

type readerReset int

const (
	allReadings readerReset = iota
	localReadings
	localShelfReadings
)

func (r *Reader) clear(scope readerReset) *application.WebviewWindow {
	switch scope {
	case localShelfReadings:
		r.targetReset = r.request
		if r.current == nil || r.current.Shelf == nil || r.current.remote() {
			return nil
		}
	case localReadings:
		// An in-flight remote open or remote chapter turn is independent
		// of the local database, even if a local reader was visible.
		r.localReset = r.request
		if r.current.remote() {
			return nil
		}
	case allReadings:
		r.request++
	}
	return r.detachWindow()
}

func (r *Reader) detachWindow() *application.WebviewWindow {
	w := r.window
	r.replace(nil)
	r.window = nil
	return w
}

func (r *Reader) reset() {
	r.resetWindow(allReadings)
}

func (r *Reader) resetLocal() {
	r.resetWindow(localReadings)
}

func (r *Reader) resetTarget() {
	r.resetWindow(localShelfReadings)
}

// A late reply from a previous workspace must not close an organizer book
// or a newer shelf session that already opened in the same native window.
func (r *Reader) closeStaleShelf(source *shelfSource, epoch string) {
	r.mu.Lock()
	if r.current == nil || r.current.Shelf == nil || r.current.Shelf.run.source != source ||
		(epoch != "" && r.current.Shelf.run.epoch != epoch) {
		r.mu.Unlock()
		return
	}
	// The retired source cancels pending opens from this shelf. A newer
	// organizer open or another source can still use its own request.
	w := r.detachWindow()
	r.mu.Unlock()
	if w != nil {
		application.InvokeAsync(w.Close)
	}
}

func (r *Reader) resetWindow(scope readerReset) {
	r.mu.Lock()
	w := r.clear(scope)
	r.mu.Unlock()
	if w != nil {
		application.InvokeAsync(w.Close)
	}
}

// A confirmed edition change invalidates the entire strip, including any
// preloaded neighbours. Keep the window and any newer open already in flight.
func (r *Reader) shelfUpdated(run *shelfRun) {
	r.mu.Lock()
	if r.current == nil || r.current.Shelf == nil || r.current.Shelf.run != run {
		r.mu.Unlock()
		return
	}
	r.replace(nil)
	w := r.window
	r.mu.Unlock()
	if w != nil {
		w.EmitEvent("ucm:shelf-reader-updated", run.id)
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
		var display *pagecodec.Display
		var imageID string
		play := req.URL.Query().Get("still") != "1"
		check := book.Shelf != nil && req.URL.Query().Get("check") == "1"
		if check {
			err = book.Shelf.check(req.Context(), n)
		} else if book.Shelf != nil {
			display, imageID, err = book.Shelf.page(req.Context(), n, play, req.URL.Query().Get("prefetch") == "1")
		} else {
			display, err = book.Page(req.Context(), n, play)
		}
		if err != nil && book.Shelf != nil {
			code := shelfErrorCode(err)
			if errors.Is(err, errShelfUpdated) || code == "updated" || code == "unavailable" || code == "gone" {
				r.shelfUpdated(book.Shelf.run)
			}
		}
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
		if check {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if imageID != "" {
			w.Header().Set("X-Image-Id", imageID)
		}
		if display.FirstFrame {
			w.Header().Set("X-Ucm-First-Frame", "1")
		}
		w.Header().Set("Content-Type", display.Type)
		w.Header().Set("Content-Length", strconv.Itoa(len(display.Data)))
		w.Write(display.Data)
	})
}
