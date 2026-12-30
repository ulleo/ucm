package remote_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

// Finish the proxy handshake before httptest starts TLS on the same socket.
// Never resolve or dial the destination requested by the client.
type githubProxyListener struct {
	net.Listener
	scheme string
	t      *testing.T
}

func (l githubProxyListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if l.scheme == "http" {
		req, e := http.ReadRequest(bufio.NewReader(c))
		if e != nil || req.Method != http.MethodConnect || req.Header.Get("Proxy-Authorization") == "" || req.Header.Get("Cookie") != "" {
			err = errors.New("代理请求的认证信息不符")
		} else {
			_, err = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
		}
	} else {
		err = acceptSOCKS5(c)
	}
	if err != nil {
		c.Close()
		l.t.Error(err)
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

func acceptSOCKS5(c net.Conn) error {
	var hello [3]byte
	if _, err := io.ReadFull(c, hello[:]); err != nil || hello != [3]byte{5, 1, 0} {
		return errors.New("SOCKS5 协商失败")
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return err
	}
	var req [5]byte
	if _, err := io.ReadFull(c, req[:]); err != nil || !bytes.Equal(req[:4], []byte{5, 1, 0, 3}) {
		return errors.New("SOCKS5 未按域名发起连接")
	}
	host := make([]byte, req[4])
	var port uint16
	if _, err := io.ReadFull(c, host); err != nil || binary.Read(c, binary.BigEndian, &port) != nil || port != 443 {
		return errors.New("SOCKS5 目标地址不符")
	}
	switch string(host) {
	case "api.github.com", "github.com", "release-assets.githubusercontent.com":
	default:
		return errors.New("SOCKS5 目标域名不符")
	}
	_, err := c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
	return err
}

func githubProxy(t *testing.T, scheme string, upstream http.Handler) (string, *http.Transport) {
	t.Helper()
	server := httptest.NewUnstartedServer(upstream)
	server.Listener = githubProxyListener{server.Listener, scheme, t}
	server.StartTLS()
	t.Cleanup(server.Close)
	proxy := server.Listener.Addr().String()
	tr := server.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.ServerName = "example.com" // httptest's certificate
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != proxy {
			t.Error("请求绕过已保存的代理")
			return nil, errors.New("unexpected direct request")
		}
		return new(net.Dialer).DialContext(ctx, network, addr)
	}
	if scheme == "http" {
		return "http://viewer:proxy-secret@" + proxy, tr
	}
	return scheme + "://" + proxy, tr
}

func TestViewerUpdateProxyAtLoginAndAfterSettingsChange(t *testing.T) {
	for _, scheme := range []string{"http", "socks5", "socks5h"} {
		t.Run(scheme, func(t *testing.T) { checkViewerUpdateProxy(t, scheme) })
	}
}

func checkViewerUpdateProxy(t *testing.T, scheme string) {
	opt := options(t)
	opt.SetLoginItem = func(bool, func(string) error) error { return nil }
	profile := filepath.Join(t.TempDir(), "desktop.yaml")
	opt.Books = library.NewDesktop(nil, profile)
	s, _ := start(t, opt)
	if s.State().UseViewerProxy {
		t.Fatal("默认不应启用代理")
	}
	if _, err := s.SetBackground(true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetViewerProxy(true); err != nil {
		t.Fatal(err)
	}
	p := publisher(t)
	p.desktop(t, &opt)
	apk := []byte("verified download")
	manifest := p.manifest(t, apk, 2, opt.Version, 1)
	const tag = "android-0.1.0-1"
	proxy, tr := githubProxy(t, scheme, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("GitHub 收到了额外凭据")
		}
		switch "https://" + r.Host + r.RequestURI {
		case releases:
			io.WriteString(w, "["+release(tag, 2)+"]")
		case download + tag + "/ucm-viewer.json":
			w.Write(manifest)
		case download + tag + "/ucm-viewer.apk":
			http.Redirect(w, r, "https://release-assets.githubusercontent.com/signed.apk", http.StatusFound)
		case "https://release-assets.githubusercontent.com/signed.apk":
			w.Write(apk)
		default:
			t.Error("请求了非预期地址")
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	paths := library.Paths{Database: filepath.Join(t.TempDir(), "work.db"), Kavita: t.TempDir()}
	cookie := "cookie-secret"
	if _, err := opt.Books.Configure(library.Setup{Mode: "create", Paths: paths, Proxy: &proxy, Cookie: &cookie}); err != nil {
		t.Fatal(err)
	}
	s.ServiceShutdown()
	opt.Books.ServiceShutdown()
	if err := os.Remove(paths.Kavita); err != nil {
		t.Fatal(err)
	}
	opt.LoginLaunch, opt.UpdateTransport = true, tr
	opt.Books = library.NewDesktop(nil, profile)
	defer opt.Books.ServiceShutdown()
	restarted := remote.New(opt)
	defer restarted.ServiceShutdown()
	state := checked(t, restarted)
	if !state.UseViewerProxy || !state.Running || state.APK.VersionCode != 2 || opt.Books.Settings().Database != "" {
		t.Fatal("登录启动未通过代理下载更新，或提前打开了工作库", state.UpdateStatus)
	}
	if _, err := os.Stat(paths.Kavita); !os.IsNotExist(err) {
		t.Fatal("不应为离线书库创建目标目录", err)
	}
	config, err := os.ReadFile(filepath.Join(opt.StateDir, "remote.json"))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{config, payload} {
		if !bytes.Contains(data, []byte(`"useViewerProxy":true`)) || bytes.Contains(data, []byte(proxy)) ||
			bytes.Contains(data, []byte("proxy-secret")) || bytes.Contains(data, []byte(cookie)) {
			t.Fatal("远程设置未保存开关或泄露网络凭据")
		}
	}

	if _, err := opt.Books.Resume(); err != nil {
		t.Fatal(err)
	}
	empty := ""
	if _, err := opt.Books.Configure(library.Setup{Mode: "save", Paths: paths, Proxy: &empty}); err != nil {
		t.Fatal(err)
	}
	if err := restarted.CheckViewerUpdate(); err != nil {
		t.Fatal(err)
	}
	state = checked(t, restarted)
	if state.APK.VersionCode != 2 || !state.Running || !strings.Contains(state.UpdateStatus, "ExHentai 网络设置") {
		t.Fatal("清空代理后应保留更新和阅读服务并提示重新配置", state.UpdateStatus)
	}
}

func TestViewerUpdateProxyRejectsInvalidAddressAndNeverRetriesDirectly(t *testing.T) {
	opt := options(t)
	publisher(t).desktop(t, &opt)
	profile := filepath.Join(t.TempDir(), "desktop.yaml")
	opt.Books = library.NewDesktop(nil, profile)
	defer opt.Books.ServiceShutdown()
	var direct, proxied atomic.Int32
	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer fail.Close()
	opt.UpdateTransport = &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == fail.Listener.Addr().String() {
			return new(net.Dialer).DialContext(ctx, network, addr)
		}
		direct.Add(1)
		return nil, errors.New("offline")
	}}
	s := remote.New(opt)
	defer s.ServiceShutdown()
	check := func(want string, wantDirect, wantProxied int32) {
		t.Helper()
		if err := s.CheckViewerUpdate(); err != nil {
			t.Fatal(err)
		}
		state := checked(t, s)
		if !strings.Contains(state.UpdateStatus, want) || strings.Contains(state.UpdateStatus, "secret") ||
			state.APK.VersionCode != 1 || direct.Load() != wantDirect || proxied.Load() != wantProxied {
			t.Fatal("更新失败时提示、代理请求次数或原安装包不符", direct.Load(), proxied.Load())
		}
	}
	if _, err := s.SetViewerProxy(true); err != nil {
		t.Fatal(err)
	}
	check("ExHentai 网络设置", 0, 0)
	paths := library.Paths{Database: filepath.Join(t.TempDir(), "work.db")}
	if _, err := opt.Books.Configure(library.Setup{Mode: "create", Paths: paths, Proxy: &fail.URL}); err != nil {
		t.Fatal(err)
	}
	check("GitHub", 0, 1)
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.ReplaceAll(data, []byte(fail.URL), []byte("http://secret@%zz"))
	if err := os.WriteFile(profile, bad, 0600); err != nil {
		t.Fatal(err)
	}
	check("ExHentai 网络设置", 0, 1)
	if _, err := s.SetViewerProxy(false); err != nil {
		t.Fatal(err)
	}
	check("请稍后重试", 1, 1)
}

func TestViewerProxySwitchCancelsPreviousCheck(t *testing.T) {
	opt := options(t)
	publisher(t).desktop(t, &opt)
	started := make(chan struct{})
	opt.UpdateTransport = updateTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	s := remote.New(opt)
	defer s.ServiceShutdown()
	if err := s.CheckViewerUpdate(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("未开始检查")
	}
	if _, err := s.SetViewerProxy(true); err != nil {
		t.Fatal(err)
	}
	if state := checked(t, s); !state.UseViewerProxy || !strings.Contains(state.UpdateStatus, "停止") {
		t.Fatal("切换更新代理后未停止已有检查")
	}
}
