package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"sync"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/pagecodec"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type shelfOpenRequest struct {
	Key      string  `json:"key"`
	Epoch    string  `json:"epoch"`
	Scope    string  `json:"scope"`
	SeriesID string  `json:"seriesId"`
	BookID   string  `json:"bookId"`
	PathID   string  `json:"pathId"`
	ImageID  string  `json:"imageId"`
	Page     int     `json:"page"`
	Offset   float64 `json:"offset"`
}

// Every retained chapter shares the opening source and its fixed Viewer order.
// A change of workspace in the main window cannot redirect an old page URL.
type shelfRun struct {
	source                     *shelfSource
	ctx                        context.Context
	cancel                     context.CancelFunc
	id, scope, epoch, seriesID string
	members                    []library.ShelfMember
	foreground, prefetch       chan struct{}
}

// Only display and progress fields cross the window boundary. Viewer session
// credentials stay in Go and can be renewed after five minutes of inactivity.
type shelfReading struct {
	Scope   string  `json:"scope"`
	BookID  string  `json:"bookId"`
	PathID  string  `json:"pathId"`
	ImageID string  `json:"imageId"`
	Scan    int64   `json:"scan"`
	Page    int     `json:"page"`
	Offset  float64 `json:"offset"`
	Strip   bool    `json:"strip"`

	run     *shelfRun
	version string
	mu      sync.Mutex
	session string
}

type shelfOpen struct {
	Session, PackageVersion string
	DesktopPage, Strip      bool
	Total                   int
	Scan                    int64
	Members                 []library.ShelfMember
}

func (run *shelfRun) release(id string) {
	if id != "" {
		_, _, _ = run.source.post(run.source.ctx, "/v1/close", map[string]string{"epoch": run.epoch, "session": id})
	}
}

func (run *shelfRun) open(ctx context.Context, bookID, pathID string, page int) (*shelfOpen, error) {
	_, data, err := run.source.post(ctx, "/v1/open", map[string]any{
		"epoch": run.epoch, "seriesId": run.seriesID, "bookId": bookID, "pathId": pathID,
		"operation": "desktop", "page": page,
	})
	if err != nil {
		return nil, err
	}
	var opened shelfOpen
	if json.Unmarshal(data, &opened) != nil || opened.Session == "" || opened.PackageVersion == "" || opened.Total < 1 {
		return nil, errors.New("无法读取书架漫画，请刷新后重试。")
	}
	if !opened.DesktopPage {
		run.release(opened.Session)
		return nil, errors.New("请更新远程电脑的 UCM 后再打开漫画。")
	}
	return &opened, nil
}

func (run *shelfRun) chapter(opened *shelfOpen, index int) *reading {
	m := run.members[index]
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(run.scope+"\x00"+m.BookID+"\x00"+m.PathID)))
	book := &reading{
		ID: rand.Text(), index: index,
		Book: &library.Book{Key: key, Title: m.Title, Source: "已打包 CBZ", Total: opened.Total},
		Shelf: &shelfReading{
			Scope: run.scope, BookID: m.BookID, PathID: m.PathID, Scan: opened.Scan,
			Page: 1, Strip: opened.Strip,
			run: run, version: opened.PackageVersion, session: opened.Session,
		},
	}
	if index > 0 {
		book.Previous = run.members[index-1].Title
	}
	if index+1 < len(run.members) {
		book.Next = run.members[index+1].Title
	}
	return book
}

func (r *Reader) OpenShelfReader(input shelfOpenRequest) error {
	request := r.beginOpen()
	source, err := r.shelf.source(input.Key)
	if err != nil {
		return err
	}
	book, err := openShelfReading(source, input)
	if err != nil {
		return err
	}
	application.InvokeSync(func() { r.show(book, request) })
	return nil
}

func openShelfReading(source *shelfSource, input shelfOpenRequest) (*reading, error) {
	run := &shelfRun{
		source: source, scope: input.Scope, epoch: input.Epoch, seriesID: input.SeriesID,
		foreground: make(chan struct{}, 2), prefetch: make(chan struct{}, 1),
	}
	opened, err := run.open(source.ctx, input.BookID, input.PathID, input.Page)
	if err != nil {
		return nil, err
	}
	run.members = slices.DeleteFunc(opened.Members, func(m library.ShelfMember) bool {
		return !m.Readable || m.PathID == ""
	})
	index := slices.IndexFunc(run.members, func(m library.ShelfMember) bool {
		return m.BookID == input.BookID && m.PathID == input.PathID
	})
	if index < 0 {
		run.release(opened.Session)
		return nil, errReadingChanged
	}
	book := run.chapter(opened, index)
	run.id = book.ID
	run.ctx, run.cancel = context.WithCancel(source.ctx)
	if input.Page >= 1 && input.Page <= opened.Total {
		book.Shelf.Page = input.Page
		if input.Offset > 0 && input.Offset < 1 && input.ImageID != "" {
			book.Shelf.Offset, book.Shelf.ImageID = input.Offset, input.ImageID
		}
	}
	return book, nil
}

func (r *Reader) adjacentShelf(from *reading, direction int, request uint64) (*reading, error) {
	run := from.Shelf.run
	for i := from.index + direction; i >= 0 && i < len(run.members); i += direction {
		r.mu.Lock()
		active := r.request == request && r.chapters[from.ID] == from
		next := r.chapterAt(i)
		r.mu.Unlock()
		if !active {
			return nil, errReadingChanged
		}
		if next != nil {
			return next, nil
		}
		m := run.members[i]
		opened, err := run.open(run.ctx, m.BookID, m.PathID, 1)
		if err != nil {
			// Only confirmed ineligibility permits skipping. Busy packaging
			// and network errors must retry from the same position.
			if shelfErrorCode(err) == "unavailable" {
				continue
			}
			return nil, err
		}
		return r.retain(from, request, run.chapter(opened, i))
	}
	return nil, errors.New("没有更多可读章节。")
}

func (s *shelfReading) close() {
	s.mu.Lock()
	session := s.session
	s.session = ""
	s.mu.Unlock()
	s.run.release(session)
}

var errShelfUpdated = errors.New("漫画已更新，请从书架重新打开。")

func (s *shelfReading) renew(ctx context.Context, expired string, page int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == "" {
		return "", errReadingChanged
	}
	if s.session == expired {
		opened, err := s.run.open(ctx, s.BookID, s.PathID, page)
		if err != nil {
			return "", err
		}
		if opened.PackageVersion != s.version {
			go s.run.release(opened.Session)
			return "", errShelfUpdated
		}
		s.session = opened.Session
	}
	return s.session, nil
}

func (s *shelfReading) request(ctx context.Context, route, operation string, number int, prefetch bool) (http.Header, []byte, error) {
	// The Viewer admits one speculative page at a time. Queue extra desktop
	// preloads here, keeping foreground turns independent of that queue.
	slots := s.run.foreground
	if prefetch {
		slots = s.run.prefetch
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case <-s.run.ctx.Done():
		return nil, nil, errReadingChanged
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.run.ctx, cancel)
	defer stop()
	s.mu.Lock()
	session := s.session
	s.mu.Unlock()
	if session == "" {
		return nil, nil, errReadingChanged
	}
	body := map[string]any{
		"epoch": s.run.epoch, "session": session, "packageVersion": s.version,
		"page": number, "operation": operation, "prefetch": prefetch,
	}
	headers, data, err := s.run.source.post(ctx, route, body)
	if err != nil && shelfErrorCode(err) == "expired" {
		body["session"], err = s.renew(ctx, session, number)
		if err != nil {
			return nil, nil, err
		}
		return s.run.source.post(ctx, route, body)
	}
	return headers, data, err
}

func (s *shelfReading) check(ctx context.Context, number int) error {
	_, data, err := s.request(ctx, "/v1/check", "desktop", number, false)
	if err != nil {
		return err
	}
	var reply struct {
		Operation, PackageVersion string
		Page, Part                int
	}
	if json.Unmarshal(data, &reply) != nil || reply.PackageVersion == "" ||
		reply.Operation != "desktop" || reply.Page != number || reply.Part != 0 {
		return errReadingChanged
	}
	if reply.PackageVersion != s.version {
		return errShelfUpdated
	}
	return nil
}

func (s *shelfReading) page(ctx context.Context, number int, play, prefetch bool) (*pagecodec.Display, string, error) {
	operation := "desktop"
	if !play {
		operation = "desktop-still"
	}
	headers, data, err := s.request(ctx, "/v1/page", operation, number, prefetch)
	if err != nil {
		if shelfErrorCode(err) == "bad_page" {
			return nil, "", library.ErrUnsupportedPage
		}
		return nil, "", err
	}
	imageID := headers.Get("X-Image-Id")
	if headers.Get("X-Version") == "" || headers.Get("X-Operation") != operation || imageID == "" {
		return nil, "", errReadingChanged
	}
	if headers.Get("X-Version") != s.version {
		return nil, "", errShelfUpdated
	}
	contentType, params, err := mime.ParseMediaType(headers.Get("Content-Type"))
	if err != nil || len(data) == 0 || len(data) > pagecodec.MaxBytes {
		return nil, "", library.ErrUnsupportedPage
	}
	switch contentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return &pagecodec.Display{Type: contentType, Data: data, FirstFrame: params["ucm-first-frame"] == "1"}, imageID, nil
	}
	return nil, "", library.ErrUnsupportedPage
}
