package library

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type deviceContextKey struct{}

// WithViewerDevice binds pagination and reading sessions to an authenticated
// device. The caller cancels the context on revocation or server shutdown.
func WithViewerDevice(ctx context.Context, deviceID string) context.Context {
	return context.WithValue(ctx, deviceContextKey{}, deviceID)
}

type viewerRequest struct {
	Scan                                                         int64
	Tag                                                          *ShelfTagKey
	Tags                                                         []ShelfTagKey
	Query                                                        string
	Epoch, Version, Cursor, CardID, Cover                        string
	BookID, SeriesID, PathID, PackageVersion, Session, Operation string
	Page, Part                                                   int
	Prefetch                                                     bool
	device                                                       string
	reading                                                      *viewerSession
}

type viewerError struct {
	status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

var (
	busyViewer      = &viewerError{503, "busy", "电脑正在打包，稍后重试。"}
	goneViewer      = &viewerError{404, "gone", "原作品或关系已变化，请刷新书架。"}
	unavailableBook = &viewerError{403, "unavailable", "漫画未入库或登记包无法核验，请在电脑检查书库。"}
	invalidRequest  = &viewerError{400, "invalid", "请求无效，请刷新后重试。"}
	noLibrary       = &viewerError{503, "no_library", "请先在电脑打开工作库。"}
	changedLibrary  = &viewerError{409, "changed", "书库已切换，请返回书架。"}
	expiredViewer   = &viewerError{410, "expired", "阅读会话或书目已过期，请重试。"}
	retryViewer     = &viewerError{503, "retry", "暂时无法读取，请稍后重试。"}
)

func viewerDigest(data []byte) string {
	hash := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

func (v *Viewer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	var req viewerRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	req.device, _ = r.Context().Value(deviceContextKey{}).(string)
	fail := func(problem *viewerError) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(problem.status)
		_ = json.NewEncoder(w).Encode(problem)
	}
	if req.device == "" || r.Context().Err() != nil {
		fail(&viewerError{401, "unauthorized", "请重新登录。"})
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" || dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		fail(invalidRequest)
		return
	}
	before := v.replacements.Load()
	if v.yieldToPacking(req, r.URL.Path) {
		fail(busyViewer)
		return
	}
	if r.URL.Path != "/v1/close" {
		select {
		case v.inFlight <- struct{}{}:
			defer func() { <-v.inFlight }()
		default:
			fail(retryViewer)
			return
		}
	}
	if req.Prefetch {
		select {
		case v.prefetch <- struct{}{}:
			defer func() { <-v.prefetch }()
		default:
			fail(retryViewer)
			return
		}
	}
	if r.URL.Path == "/v1/page" {
		select {
		case v.images <- struct{}{}:
			defer func() { <-v.images }()
		default:
			fail(retryViewer)
			return
		}
	}
	scope := v.scope()
	if scope.Epoch == "" {
		fail(noLibrary)
		return
	}
	if req.Epoch != scope.Epoch && !(req.Epoch == "" && r.URL.Path == "/v1/catalog" && req.Cursor == "" && req.Tag == nil && req.Tags == nil && req.Query == "") {
		fail(changedLibrary)
		return
	}
	var data any
	var problem *viewerError
	switch r.URL.Path {
	case "/v1/open":
		data, problem = v.openViewer(r.Context(), scope, &req)
	case "/v1/page", "/v1/check", "/v1/close":
		data, problem = v.useViewer(scope, &req, r.URL.Path)
	case "/v1/cover":
		data, problem = v.cover(req)
	case "/v1/detail":
		data, problem = v.detail(scope, req)
	case "/v1/tags":
		var tags []ShelfTag
		tags, problem = v.shelf(scope).tags(req.Query)
		data = map[string]any{"tags": tags}
	case "/v1/tag-icon":
		data, problem = v.tagIcon(r.Context(), scope, req)
	case "/v1/catalog":
		data, problem = v.catalog(scope, req)
	default:
		problem = invalidRequest
	}
	verified := before
	for {
		if r.Context().Err() != nil {
			return
		}
		if v.yieldToPacking(req, r.URL.Path) {
			fail(busyViewer)
			return
		}
		if scope != v.scope() {
			fail(changedLibrary)
			return
		}
		// A whole publication can fit between the archive check and reply.
		// Revalidate the actual session so another book's publication or a
		// verified rollback does not invalidate it. Check again after I/O.
		if problem != nil || req.reading == nil {
			break
		}
		current := v.replacements.Load()
		if current == verified || verified != before {
			// At most one extra archive check. Further changes mean retry.
			problem = v.finishReading(scope, req, r.URL.Path == "/v1/open", verified)
			break
		}
		verified = current
		problem = v.recheck(scope, req.reading)
	}
	if problem != nil {
		// A publication may start and finish during open/check/page.
		// A transient eligibility failure must never authorize skipping.
		if problem.Code == unavailableBook.Code && before != v.replacements.Load() {
			problem = retryViewer
		}
		fail(problem)
		return
	}
	if img, ok := data.(viewerImage); ok {
		w.Header().Set("X-Version", img.version)
		if img.imageID != "" {
			w.Header().Set("X-Image-Id", img.imageID)
			w.Header().Set("X-Operation", req.Operation)
		}
		if img.data == nil {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", img.mime)
		w.Header().Set("Content-Length", strconv.Itoa(len(img.data)))
		_, _ = w.Write(img.data)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

type viewerImage struct {
	mime, version, imageID string
	data                   []byte
}

func (v *Viewer) cover(req viewerRequest) (viewerImage, *viewerError) {
	preview := v.books.Cover(req.Cover)
	if preview == "" {
		return viewerImage{}, goneViewer
	}
	img := viewerImage{mime: "image/jpeg", version: viewerDigest([]byte(req.Cover + "\x00" + preview))}
	if req.Version != img.version {
		img.data, _ = base64.StdEncoding.DecodeString(strings.TrimPrefix(preview, "data:image/jpeg;base64,"))
		if len(img.data) == 0 {
			return viewerImage{}, goneViewer
		}
	}
	return img, nil
}

// Admission is non-blocking. Reserve capacity first for the desktop encoders,
// then the visible page. Never queue speculative work behind a packing job.
func (v *Viewer) yieldToPacking(req viewerRequest, route string) bool {
	if route == "/v1/close" {
		return false
	}
	if gid := v.replacing.Load(); gid != nil {
		if *gid == req.BookID || *gid == req.Cover {
			return true
		}
		v.mu.Lock()
		session := v.sessions[req.Session]
		v.mu.Unlock()
		if session != nil && session.gid == *gid {
			return true
		}
	}
	if !v.books.tasks.Running() {
		return false
	}
	p, _ := v.books.tasks.Progress("")
	switch p.Phase {
	case "packing", webPConvertPhase, webPTrialPhase, "webp_restore":
		if req.Prefetch || route == "/v1/cover" || route == "/v1/tag-icon" {
			return true
		}
		active := len(pageSlots) + len(v.images)
		switch route {
		case "/v1/open":
			return active*2 >= cap(pageSlots)
		case "/v1/check", "/v1/page":
			v.mu.Lock()
			session := v.sessions[req.Session]
			first := session != nil && !session.displayed
			v.mu.Unlock()
			return len(pageSlots) >= cap(pageSlots) || first && active*2 >= cap(pageSlots)
		}
	}
	return false
}

// ServeDesktopViewer reuses the active publisher and its eligibility checks.
// The fixed device is local to the process and cannot be issued by login.
func ServeDesktopViewer(books *Service, w http.ResponseWriter, r *http.Request) {
	v := books.viewer.Load()
	if v == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(noLibrary)
		return
	}
	v.ServeHTTP(w, r.WithContext(WithViewerDevice(r.Context(), "desktop:local")))
}
