package remote_test

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

const releaseFeed = "https://github.com/ulleo/ucm/releases.atom"

func TestViewerUpdateRateLimitViaProxy(t *testing.T) {
	opt := options(t)
	p := publisher(t)
	p.desktop(t, &opt)
	const tag = "android-0.1.0-1"
	const atom = `<feed xmlns="http://www.w3.org/2005/Atom">
	<entry><link href="https://example.org/releases/tag/v1.0.1"/></entry>
	<entry><link href="https://github.com/ulleo/ucm/releases/tag/../../v1.0.2"/></entry>
	<entry><link href="https://github.com/ulleo/ucm/releases/tag/v1.0.3-preview.1"/></entry>
	<entry><link href="https://github.com/ulleo/ucm/releases/tag/v0.1.0"/></entry>
	<entry><link href="https://github.com/ulleo/ucm/releases/tag/android-0.1.0-1"/></entry>
	<entry><link href="https://github.com/ulleo/ucm/releases/tag/v0.1.0-preview.4"/></entry>
	</feed>`
	apk := []byte("verified download")
	manifest := p.manifest(t, apk, 2, opt.Version, 1)
	var api, feeds atomic.Int32
	proxy, tr := githubProxy(t, "socks5", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch "https://" + r.Host + r.RequestURI {
		case releases:
			api.Add(1)
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", fmt.Sprint(time.Now().Add(time.Minute).Unix()))
			w.WriteHeader(http.StatusForbidden)
		case releaseFeed:
			if feeds.Add(1) == 1 {
				io.WriteString(w, "<html/>")
			} else {
				io.WriteString(w, atom)
			}
		case download + tag + "/ucm-viewer.json":
			w.Write(manifest)
		case download + "v0.1.0/ucm-viewer.json":
			w.Write(opt.Manifest)
		case download + tag + "/ucm-viewer.apk":
			w.Write(apk)
		default:
			t.Errorf("非预期下载地址 %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	dir := t.TempDir()
	opt.Books = library.NewDesktop(nil, filepath.Join(dir, "desktop.yaml"))
	defer opt.Books.ServiceShutdown()
	paths := library.Paths{Database: filepath.Join(dir, "db")}
	if _, err := opt.Books.Configure(library.Setup{Mode: "create", Paths: paths, Proxy: &proxy}); err != nil {
		t.Fatal(err)
	}
	opt.UpdateTransport = tr
	s := remote.New(opt)
	defer s.ServiceShutdown()
	if _, err := s.SetViewerProxy(true); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{1, 2, 2} {
		if err := s.CheckViewerUpdate(); err != nil {
			t.Fatal(err)
		}
		state := checked(t, s)
		if state.APK.VersionCode != want || api.Load() != 1 || int(feeds.Load()) != i+1 ||
			i != 1 && !strings.Contains(state.UpdateStatus, "限流") {
			t.Fatalf("检查 %d，API %d 次，订阅 %d 次，构建号 %d，状态 %s", i, api.Load(), feeds.Load(), state.APK.VersionCode, state.UpdateStatus)
		}
	}
	// A different proxy is allowed to query the full release list immediately.
	next, nextTransport := githubProxy(t, "http", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if "https://"+r.Host+r.RequestURI != releases {
			t.Error("新代理不应沿用原代理的限流状态")
		}
		io.WriteString(w, "[]")
	}))
	tr.DialContext = nextTransport.DialContext
	if _, err := opt.Books.Configure(library.Setup{Mode: "save", Paths: paths, Proxy: &next}); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckViewerUpdate(); err != nil {
		t.Fatal(err)
	}
	if state := checked(t, s); state.UpdateStatus != "没有可用的兼容新版" || state.APK.VersionCode != 2 {
		t.Fatal(state.UpdateStatus)
	}
}
