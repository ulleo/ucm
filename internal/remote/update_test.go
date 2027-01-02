package remote_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

const releases = "https://api.github.com/repos/ulleo/ucm/releases?per_page=100&page=1"
const download = "https://github.com/ulleo/ucm/releases/download/"

type updateTransport func(*http.Request) (*http.Response, error)

func (f updateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(data []byte) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: -1}, nil
}

// Synthetic signer, with the private key only in memory. Format the signed
// bytes independently, as viewer-package.mjs does on the build host.
type testPublisher struct {
	key  *ecdsa.PrivateKey
	cert []byte
}

func publisher(t *testing.T) testPublisher {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return testPublisher{key, cert}
}

func (p testPublisher) manifest(t *testing.T, apk []byte, code int, prefix string, reading int) []byte {
	t.Helper()
	version := prefix
	if !strings.Contains(version, "+") {
		version += "+20261230.1"
	}
	m := struct {
		remote.Package
		Pin       string `json:"certificateSha256"`
		Source    string `json:"sourceSha256"`
		Cert      []byte `json:"certificate,omitempty"`
		Signature []byte `json:"signature,omitempty"`
	}{
		Package: remote.Package{
			ApplicationID: "com.ulleo.ucm.viewer", VersionName: version, VersionCode: code,
			Preview: strings.Contains(prefix, "preview"), Notes: "手机\n电视",
			Size: len(apk), SHA256: fmt.Sprintf("%x", sha256.Sum256(apk)),
			ConnectionMin: 1, ConnectionMax: 1, ReadingMin: reading, ReadingMax: reading,
		},
		Pin: fmt.Sprintf("%x", sha256.Sum256(p.cert)), Source: strings.Repeat("a", 64),
	}
	m.Cert = p.cert
	fields := []any{"ucm-viewer-v1", m.ApplicationID, m.VersionName, code, m.Preview, len(apk), m.SHA256, m.Pin, m.Source, 1, 1, reading, reading, m.Notes}
	var lines []string
	for _, x := range fields {
		lines = append(lines, fmt.Sprint(x))
	}
	hash := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	sig, err := ecdsa.SignASN1(rand.Reader, p.key, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	m.Signature = sig
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (p testPublisher) desktop(t *testing.T, opt *remote.Options) {
	opt.Version, opt.APK = "0.1.0", []byte("bundled")
	opt.Manifest = p.manifest(t, opt.APK, 1, opt.Version, 1)
}

func release(tag string, day int) string {
	return fmt.Sprintf(`{"tag_name":%q,"published_at":"2026-12-%02dT00:00:00Z","prerelease":%t,"assets":[{"name":"ucm-viewer.json"},{"name":"ucm-viewer.apk"}]}`, tag, day, strings.Contains(tag, "preview"))
}

func feed(t *testing.T, tags []string, assets map[string][]byte) updateTransport {
	t.Helper()
	return func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("检查请求包含非预期信息")
		}
		if r.URL.String() == releases {
			return response([]byte("[" + strings.Join(tags, ",") + "]"))
		}
		path, ok := strings.CutPrefix(r.URL.String(), download)
		if data := assets[path]; ok && data != nil {
			return response(data)
		}
		t.Errorf("非预期请求 %s", r.URL)
		return nil, errors.New("unexpected request")
	}
}

func checked(t *testing.T, s *remote.Service) remote.State {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if state := s.State(); !state.CheckingUpdate && state.UpdateStatus != "" {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待检查完成超时")
	return remote.State{}
}

func TestViewerUpdateWhileServingAndOfflineExport(t *testing.T) {
	opt := options(t)
	p := publisher(t)
	p.desktop(t, &opt)
	path := filepath.Join(t.TempDir(), "viewer.apk")
	opt.PickAPK = func(string) (string, error) { return path, nil }
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	defer opt.Books.ServiceShutdown()
	next := []byte("verified")
	const tag = "android-0.1.0-1"
	online := feed(t, []string{release(tag, 2)}, map[string][]byte{
		tag + "/ucm-viewer.json": p.manifest(t, next, 2, opt.Version, 1),
		tag + "/ucm-viewer.apk":  next,
	})
	var requests atomic.Int32
	wait := make(chan struct{})
	opt.UpdateTransport = updateTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == releases {
			requests.Add(1)
			select {
			case <-wait:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return online(r)
	})
	s, state := start(t, opt)
	v := connect(t, state)
	token := v.login(t, "手机")
	if got := v.post(t, "update/info", token, "{}", 200); got["versionCode"] != float64(1) {
		t.Fatal(got)
	}
	if !s.State().CheckingUpdate {
		t.Fatal("未自动检查")
	}
	if err := s.CheckViewerUpdate(); err != nil {
		t.Fatal(err)
	}
	close(wait)
	if state = checked(t, s); state.APK.VersionCode != 2 || requests.Load() != 1 {
		t.Fatal(state, requests.Load())
	}
	info := v.post(t, "update/info", token, "{}", 200)
	if info["versionCode"] != float64(2) || len(info) != 11 {
		t.Fatal(info)
	}
	v.post(t, "update/apk", token, `{"versionCode":1}`, 409)
	_, got := v.fetch(t, "update/apk", token, `{"versionCode":2}`, 200)
	if !bytes.Equal(got, next) {
		t.Fatal("下载字节不符")
	}
	s.ServiceShutdown()
	offline := remote.New(opt)
	defer offline.ServiceShutdown()
	if _, err := offline.ExportAPK(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, next) {
		t.Fatal("离线导出未用缓存", err)
	}
	if requests.Load() != 1 || offline.State().CheckingUpdate {
		t.Fatal("同一天重启不应再次检查")
	}
	if _, err := offline.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := offline.CheckViewerUpdate(); err != nil {
		t.Fatal(err)
	}
	if state = checked(t, offline); state.APK.VersionCode != 2 || requests.Load() != 2 {
		t.Fatal(state)
	}
}

func TestViewerUpdateChannelCompatibilityAndFallback(t *testing.T) {
	p := publisher(t)
	const stable = "android-0.1.0-1"
	const preview = "android-0.2.0-preview.1-1"
	const future = "v0.3.0"
	next := []byte("new")
	for _, test := range []struct {
		name, desktop string
		want          int
	}{
		{"正式版跳过预览和不兼容包", "0.1.0", 2},
		{"预览版跨渠道取最高兼容构建号", "0.2.0-preview.1", 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			opt := options(t)
			p.desktop(t, &opt)
			opt.Version = test.desktop
			assets := map[string][]byte{
				future + "/ucm-viewer.json": p.manifest(t, next, 4, "0.3.0", 2),
				stable + "/ucm-viewer.json": p.manifest(t, next, 2, "0.1.0", 1),
			}
			if test.want == 3 {
				assets[preview+"/ucm-viewer.json"] = p.manifest(t, next, 3, "0.2.0-preview.1", 1)
				assets[preview+"/ucm-viewer.apk"] = next
			} else {
				assets[stable+"/ucm-viewer.apk"] = next
			}
			opt.UpdateTransport = feed(t, []string{release(stable, 2), release(preview, 3), release(future, 4), release("viewer-0.1.0-5", 5)}, assets)
			s := remote.New(opt)
			defer s.ServiceShutdown()
			if err := s.CheckViewerUpdate(); err != nil {
				t.Fatal(err)
			}
			if state := checked(t, s); state.APK.VersionCode != test.want {
				t.Fatal(state)
			}
		})
	}
}

func TestViewerUpdateRejectsUntrustedPackages(t *testing.T) {
	p := publisher(t)
	next := []byte("new")
	good := p.manifest(t, next, 2, "0.1.0", 1)
	const tag = "android-0.1.0-1"
	for name, manifest := range map[string][]byte{
		"错误证书":   publisher(t).manifest(t, next, 2, "0.1.0", 1),
		"改写说明":   bytes.ReplaceAll(good, []byte("电视"), []byte("TV")),
		"改写构建号":  bytes.ReplaceAll(good, []byte(`"versionCode":2`), []byte(`"versionCode":3`)),
		"无效日期":   p.manifest(t, next, 2, "0.1.0+20260230.1", 1),
		"错误版本前缀": p.manifest(t, next, 2, "0.1.2", 1),
		"预览包":    p.manifest(t, next, 2, "0.1.0-preview.1", 1),
		"构建号相同":  p.manifest(t, next, 1, "0.1.0", 1),
		"APK被替换": good,
		"APK超长":  good,
	} {
		t.Run(name, func(t *testing.T) {
			opt := options(t)
			p.desktop(t, &opt)
			assets := map[string][]byte{tag + "/ucm-viewer.json": manifest}
			if name == "APK被替换" {
				assets[tag+"/ucm-viewer.apk"] = []byte("bad")
			}
			if name == "APK超长" {
				assets[tag+"/ucm-viewer.apk"] = []byte("new!")
			}
			opt.UpdateTransport = feed(t, []string{release(tag, 1)}, assets)
			s := remote.New(opt)
			defer s.ServiceShutdown()
			if err := s.CheckViewerUpdate(); err != nil {
				t.Fatal(err)
			}
			if state := checked(t, s); state.APK.VersionCode != 1 {
				t.Fatal(state)
			}
		})
	}
}

func TestViewerUpdateRejectsForeignRedirectAndCancelsOnDisable(t *testing.T) {
	opt := options(t)
	publisher(t).desktop(t, &opt)
	started := make(chan struct{})
	var attempts atomic.Int32
	opt.UpdateTransport = updateTransport(func(r *http.Request) (*http.Response, error) {
		switch attempts.Add(1) {
		case 1:
			close(started)
			<-r.Context().Done()
			return nil, r.Context().Err()
		case 2:
			return response([]byte("[" + release("v0.1.1", 1) + "]"))
		case 3:
			res, _ := response(nil)
			res.StatusCode = 302
			res.Header = http.Header{"Location": {"https://example.com/file"}}
			return res, nil
		}
		t.Error("跟随外部重定向")
		return nil, errors.New("redirect")
	})
	s, _ := start(t, opt)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("未检查")
	}
	if _, err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if state := checked(t, s); !strings.Contains(state.UpdateStatus, "停止") {
		t.Fatal(state)
	}
	if err := s.CheckViewerUpdate(); err != nil {
		t.Fatal(err)
	}
	if state := checked(t, s); attempts.Load() != 3 || state.APK.VersionCode != 1 {
		t.Fatal(state)
	}
}

func TestViewerUpdateCachedProofAndVersionRequired(t *testing.T) {
	p := publisher(t)
	opt := options(t)
	p.desktop(t, &opt)
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	defer opt.Books.ServiceShutdown()
	path := filepath.Join(t.TempDir(), "export.apk")
	opt.PickAPK = func(string) (string, error) { return path, nil }
	fresh := []byte("new")
	broken := []byte("bad")
	for _, tc := range []struct {
		name     string
		manifest []byte
		apk      []byte
	}{
		{"坏包", p.manifest(t, fresh, 4, "0.1.0", 1), broken},
		{"非发布签名", publisher(t).manifest(t, fresh, 4, "0.1.0", 1), fresh},
		{"不兼容", p.manifest(t, fresh, 4, "0.1.0", 2), fresh},
		{"预览混入", p.manifest(t, fresh, 4, "0.1.0-preview.1", 1), fresh},
		{"旧包", p.manifest(t, fresh, 2, "0.1.0", 1), fresh},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt.StateDir = t.TempDir()
			opt.Manifest = p.manifest(t, opt.APK, 3, "0.1.0", 1)
			cache, err := library.NewViewerSettings(opt.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			if err = cache.SaveViewerAPK(false, tc.apk, tc.manifest); err != nil {
				t.Fatal(err)
			}
			s := remote.New(opt)
			defer s.ServiceShutdown()
			path = filepath.Join(t.TempDir(), "viewer.apk")
			if _, err = s.ExportAPK(); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, opt.APK) {
				t.Fatal("没有回退到内嵌包", err)
			}
		})
	}
}

func TestViewerUpdateRetryAfterRestoringSettings(t *testing.T) {
	opt := options(t)
	p := publisher(t)
	p.desktop(t, &opt)
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	defer opt.Books.ServiceShutdown()
	export := filepath.Join(t.TempDir(), "viewer.apk")
	opt.PickAPK = func(string) (string, error) { return export, nil }
	cache, err := library.NewViewerSettings(opt.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	apk := []byte("verified")
	if err = cache.SaveViewerAPK(false, apk, p.manifest(t, apk, 2, "0.1.0", 1)); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(opt.StateDir, "libraries.json")
	if err = os.WriteFile(bad, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	opt.UpdateTransport = feed(t, nil, nil)
	s := remote.New(opt)
	defer s.ServiceShutdown()
	if s.State().CanCheckUpdate {
		t.Fatal("设置异常不应写缓存")
	}
	if err = os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if state, err := s.Retry(); err != nil || !state.CanCheckUpdate {
		t.Fatalf("重试未恢复更新 %v %v", state, err)
	}
	if _, err := s.EHSync("", "", false); err != nil {
		t.Fatalf("重试未恢复手机同步 %v", err)
	}
	if _, err := s.ExportAPK(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(export); err != nil || !bytes.Equal(data, apk) {
		t.Fatal("重试未恢复原有缓存", err)
	}
	if err = s.CheckViewerUpdate(); err != nil {
		t.Fatal(err)
	}
	if st := checked(t, s); st.APK.VersionCode != 2 {
		t.Fatal(st)
	}
}
