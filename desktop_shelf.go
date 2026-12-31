package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

// Only the desktop shell owns source changes. Reading windows retain the
// source they opened with, independently of which main view is visible.
type DesktopShelf struct {
	books    *library.Service
	profile  string
	recovery bool
	client   *remote.DesktopClient
	stale    func(*shelfSource, string)
	revoked  func(string)
	change   sync.Mutex
	mu       sync.Mutex
	current  *shelfSource
}

type shelfSource struct {
	ctx       context.Context
	cancel    context.CancelFunc
	key, host string
	remote    bool
	books     *library.Service
	client    *remote.DesktopClient
	stale     func(*shelfSource, string)
}

type shelfStart struct {
	Existing bool            `json:"existing"`
	Host     remote.HostInfo `json:"host"`
}

func (d *DesktopShelf) Startup() shelfStart {
	// A broken or unavailable profile must still offer the normal recovery UI.
	_, err := os.Lstat(d.profile)
	return shelfStart{d.recovery || !os.IsNotExist(err), d.client.Saved()}
}

func (d *DesktopShelf) Discover(ctx context.Context) ([]string, error) {
	return d.client.Discover(ctx)
}
func (d *DesktopShelf) Probe(ctx context.Context, address string) (remote.HostInfo, error) {
	return d.client.Probe(ctx, address)
}

type shelfConnection struct {
	Key  string          `json:"key"`
	Host remote.HostInfo `json:"host"`
}

func (d *DesktopShelf) Pair(ctx context.Context, address, code, password string) (shelfConnection, error) {
	d.change.Lock()
	defer d.change.Unlock()
	host, err := d.client.Pair(ctx, address, code, password)
	if err != nil {
		return shelfConnection{}, err
	}
	return d.connected(host, nil)
}
func (d *DesktopShelf) Reconnect(ctx context.Context) (shelfConnection, error) {
	d.change.Lock()
	defer d.change.Unlock()
	return d.connected(d.client.Reconnect(ctx))
}
func (d *DesktopShelf) SwitchAddress(ctx context.Context, address string, backup bool) (shelfConnection, error) {
	d.change.Lock()
	defer d.change.Unlock()
	return d.connected(d.client.SwitchAddress(ctx, address, backup))
}
func (d *DesktopShelf) connected(host remote.HostInfo, err error) (shelfConnection, error) {
	if err != nil {
		return shelfConnection{}, err
	}
	return shelfConnection{d.selectHost(host.ID), host}, nil
}

func (d *DesktopShelf) loginExpired() {
	d.mu.Lock()
	src := d.current
	if src == nil || !src.remote {
		d.mu.Unlock()
		return
	}
	d.retire()
	d.mu.Unlock()
	if d.revoked != nil {
		d.revoked(src.key)
	}
}
func (d *DesktopShelf) Forget(ctx context.Context) error {
	d.change.Lock()
	defer d.change.Unlock()
	if err := d.client.Forget(ctx); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current != nil && d.current.remote {
		d.retire()
	}
	return nil
}
func (d *DesktopShelf) Local() (string, error) {
	d.change.Lock()
	defer d.change.Unlock()
	return d.selectHost(""), nil
}
func (d *DesktopShelf) retire() {
	src := d.current
	src.cancel()
	d.current = nil
	if src.stale != nil {
		src.stale(src, "")
	}
}

func (d *DesktopShelf) selectHost(host string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current != nil {
		if d.current.host == host {
			return d.current.key
		}
		d.retire()
	}
	prefix := "local:"
	if host != "" {
		prefix = "remote:" + host + ":"
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.current = &shelfSource{ctx: ctx, cancel: cancel, remote: host != "", host: host, key: prefix + rand.Text(), books: d.books, client: d.client, stale: d.stale}
	return d.current.key
}
func (d *DesktopShelf) source(key string) (*shelfSource, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current == nil || d.current.key != key {
		return nil, errShelfChanged
	}
	return d.current, nil
}

type shelfError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *shelfError) Error() string { return e.Message }
func shelfErrorCode(err error) string {
	var problem *shelfError
	if errors.As(err, &problem) {
		return problem.Code
	}
	return ""
}

var errShelfChanged = &shelfError{"changed", "书库已切换，请返回书架。"}

func (s *shelfSource) post(ctx context.Context, route string, body any) (http.Header, []byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	if s.ctx.Err() != nil {
		return nil, nil, errShelfChanged
	}
	var status int
	var header http.Header
	var raw []byte
	if s.remote {
		status, header, raw, err = s.client.PostFor(ctx, s.host, route, data)
	} else {
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, route, bytes.NewReader(data))
		if e != nil {
			return nil, nil, e
		}
		res := &shelfReply{header: make(http.Header), status: http.StatusOK}
		library.ServeDesktopViewer(s.books, res, req)
		status, header, raw = res.status, res.header, res.body.Bytes()
	}
	if s.ctx.Err() != nil {
		return nil, nil, errShelfChanged
	}
	if err != nil {
		return nil, nil, err
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if status != http.StatusOK {
		var problem shelfError
		if json.Unmarshal(raw, &problem) == nil && problem.Message != "" {
			if s.stale != nil && problem.Code == "changed" {
				var request struct{ Epoch string }
				if json.Unmarshal(data, &request) == nil && request.Epoch != "" {
					s.stale(s, request.Epoch)
				}
			}
			return nil, nil, &problem
		}
		return nil, nil, errors.New("书库暂时不可用，请重试。")
	}
	return header, raw, nil
}

// Run exactly the authenticated Viewer handler in process for local books.
// No loopback listener, grant or serialization of binary pages through Wails.
type shelfReply struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *shelfReply) Header() http.Header            { return r.header }
func (r *shelfReply) WriteHeader(status int)         { r.status = status }
func (r *shelfReply) Write(data []byte) (int, error) { return r.body.Write(data) }

// Reading operations and image bytes are deliberately absent from this bridge.
type shelfQuery struct {
	Epoch     string                `json:"epoch"`
	Cursor    string                `json:"cursor,omitempty"`
	Query     string                `json:"query,omitempty"`
	Tags      []library.ShelfTagKey `json:"tags,omitempty"`
	CardID    string                `json:"cardId,omitempty"`
	Operation string                `json:"operation,omitempty"`
}

func (d *DesktopShelf) Query(ctx context.Context, key, kind string, query shelfQuery) (json.RawMessage, error) {
	switch kind {
	case "catalog", "tags", "detail":
	default:
		return nil, errors.New("无效的书架查询。")
	}
	src, err := d.source(key)
	if err != nil {
		return nil, err
	}
	_, data, err := src.post(ctx, "/v1/"+kind, query)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, errors.New("无法读取书库响应。")
	}
	return data, nil
}
func (d *DesktopShelf) covers(next http.Handler) http.Handler {
	slots := make(chan struct{}, 6)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/shelf-cover" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		params := r.URL.Query()
		src, err := d.source(params.Get("source"))
		if err != nil || r.Method != http.MethodGet || params.Get("epoch") == "" || params.Get("cover") == "" {
			http.NotFound(w, r)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-r.Context().Done():
			return
		case <-src.ctx.Done():
			http.NotFound(w, r)
			return
		}
		header, body, err := src.post(r.Context(), "/v1/cover", map[string]string{"epoch": params.Get("epoch"), "cover": params.Get("cover")})
		if err != nil || header.Get("Content-Type") != "image/jpeg" || len(body) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(body)
	})
}
