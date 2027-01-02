package remote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, code, message string) {
	reply(w, status, map[string]string{"code": code, "message": message})
}

func decode(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(r.Body)
	if decoder.Decode(value) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, 400, "invalid", "无效请求")
		return false
	}
	return true
}

type ranges struct {
	ConnectionMin *int `json:"connectionMin"`
	ConnectionMax *int `json:"connectionMax"`
	ReadingMin    *int `json:"readingMin"`
	ReadingMax    *int `json:"readingMax"`
}

func negotiate(minimum, maximum *int) string {
	if minimum == nil || maximum == nil || *minimum < 0 || *minimum > *maximum {
		return "invalid"
	}
	if *minimum > 1 {
		return "updateUCM"
	}
	if *maximum < 1 {
		return "updateViewer"
	}
	return "ok"
}

func incompatible(w http.ResponseWriter, code string) {
	switch code {
	case "updateUCM":
		fail(w, 426, code, "请先更新电脑上的 UCM")
	case "updateViewer":
		fail(w, 426, code, "请更新 Viewer")
	default:
		fail(w, 400, "invalid", "无效协议范围")
	}
}

func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != "POST" || r.URL.RawQuery != "" {
		fail(w, 400, "invalid", "无效请求")
		return
	}
	path := r.URL.Path
	if !strings.HasPrefix(path, "/v1/sync/") {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	}
	var a *access
	if path != "/v1/hello" && path != "/v1/login" {
		a = s.authenticate(r)
		if a == nil {
			fail(w, 401, "unauthorized", "请重新登录")
			return
		}
		if path != "/v1/logout" {
			// Interrupt a blocked socket write too. Wait for a racing deadline
			// callback before net/http reuses this connection.
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			controller := http.NewResponseController(w)
			done := make(chan struct{})
			stop := context.AfterFunc(a.ctx, func() {
				defer close(done)
				cancel()
				controller.SetWriteDeadline(time.Now())
			})
			defer func() {
				if !stop() {
					<-done
				}
			}()
			r = r.WithContext(ctx)
			w = guardedWriter{w, a.ctx}
		}
	}
	if op, ok := strings.CutPrefix(path, "/v1/sync/"); ok {
		s.handleSync(w, r, a, op)
		return
	}
	switch path {
	case "/v1/hello", "/v1/login", "/v1/session":
		var in login
		if !decode(w, r, &in) {
			return
		}
		if code := negotiate(in.ConnectionMin, in.ConnectionMax); code != "ok" {
			incompatible(w, code)
			return
		}
		code := negotiate(in.ReadingMin, in.ReadingMax)
		if code == "invalid" {
			incompatible(w, code)
			return
		}
		result := map[string]any{"connection": 1, "reading": 1, "compatibility": code}
		if code != "ok" {
			result["reading"] = 0
		}
		if path == "/v1/hello" {
			reply(w, 200, result)
			return
		}
		if path == "/v1/login" {
			s.login(w, r, in, code)
			return
		}
		s.mu.Lock()
		a.compatibility = code
		s.mu.Unlock()
		result["ucmVersion"] = s.options.Version
		result["computerName"] = s.options.ComputerName
		result["library"] = library.ViewerLibrary{}
		if code == "ok" && s.viewer != nil {
			// The main window can be using another computer's shelf.
			// Restore only an existing local workspace for this authorized peer.
			s.viewer.ResumeForLogin()
			result["library"] = s.viewer.Library()
		}
		result["updateAvailable"] = s.updates.available()
		reply(w, 200, result)
	case "/v1/logout":
		s.mu.Lock()
		err := s.revoke(a.id)
		s.mu.Unlock()
		if err != nil {
			fail(w, 503, "retry", "请重试")
			return
		}
		reply(w, 200, struct{}{})
	case "/v1/update/info", "/v1/update/apk":
		s.update(w, r)
	case "/v1/catalog", "/v1/detail", "/v1/tags", "/v1/tag-icon", "/v1/cover", "/v1/open", "/v1/page", "/v1/check", "/v1/close":
		s.mu.Lock()
		code := a.compatibility
		s.mu.Unlock()
		if code == "" {
			// Credentials survive a process restart. Protocol negotiation does not.
			fail(w, http.StatusConflict, "changed", "电脑已重启，请重新连接")
			return
		}
		if code != "ok" {
			incompatible(w, code)
			return
		}
		if s.viewer == nil {
			fail(w, 503, "no_library", "请先在电脑打开工作库")
			return
		}
		s.viewer.ServeHTTP(w, r.WithContext(library.WithViewerDevice(r.Context(), a.id)))
	default:
		fail(w, 404, "unavailable", "服务不可用")
	}
}

type guardedWriter struct {
	http.ResponseWriter
	grant context.Context
}

func (w guardedWriter) WriteHeader(status int) {
	if w.grant.Err() != nil {
		panic(http.ErrAbortHandler)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w guardedWriter) Write(data []byte) (int, error) {
	if w.grant.Err() != nil {
		panic(http.ErrAbortHandler)
	}
	return w.ResponseWriter.Write(data)
}

func (w guardedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
