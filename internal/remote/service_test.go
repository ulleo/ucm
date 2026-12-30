package remote_test

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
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

func TestDisabledUntilPasswordSetAndNetworkApproved(t *testing.T) {
	options := remote.Options{StateDir: t.TempDir()}
	desktop := remote.New(options)
	defer desktop.ServiceShutdown()
	if got := desktop.State(); got.Enabled || got.Running || got.HasPassword {
		t.Fatalf("初始状态 = %+v", got)
	}
	if _, err := desktop.SetEnabled(true); err == nil {
		t.Fatal("不应无密码开启")
	}
	if _, err := desktop.SetPassword("  "); err == nil {
		t.Fatal("不能设定空密码")
	}
	if got, err := desktop.SetPassword("隔离测试密码"); err != nil || !got.HasPassword || got.Enabled {
		t.Fatalf("设置密码 = %+v, %v", got, err)
	}
	if err := desktop.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	reopened := remote.New(options)
	defer reopened.ServiceShutdown()
	if !reopened.State().HasPassword {
		t.Fatal("重启后丢失密码")
	}
}

func options(t *testing.T) remote.Options {
	t.Helper()
	var key []byte
	return remote.Options{
		StateDir: t.TempDir(), ComputerName: "测试电脑",
		Interfaces: func() []remote.Interface {
			return []remote.Interface{{Name: "测试网卡", IP: "127.0.0.1", Fingerprint: "测试网络"}}
		},
		Seal: func(secret []byte) ([]byte, error) {
			key = append([]byte(nil), secret...)
			return []byte("test-key-id"), nil
		},
		Open: func([]byte) ([]byte, error) { return append([]byte(nil), key...), nil },
	}
}

func start(t *testing.T, opt remote.Options) (*remote.Service, remote.State) {
	t.Helper()
	s := remote.New(opt)
	t.Cleanup(func() { s.ServiceShutdown() })
	if _, err := s.SetPassword("测试"); err != nil {
		t.Fatal(err)
	}
	state, err := s.SetEnabled(true)
	if err != nil || state.Running || len(state.Networks) != 1 || state.Networks[0].Address != "" {
		t.Fatalf("未授权网络不应监听 %+v %v", state, err)
	}
	state, err = s.AllowNetwork(state.Networks[0].ID, "remember")
	if err != nil || !state.Running || state.Networks[0].Address == "" {
		t.Fatalf("未能监听 %+v %v", state, err)
	}
	return s, state
}

type viewer struct {
	url    string
	client *http.Client
}

func connect(t *testing.T, state remote.State) viewer {
	t.Helper()
	addr := state.Networks[0].Address
	// No HTTP request or credential is sent before comparing the root.
	c, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	chain := c.ConnectionState().PeerCertificates
	if len(chain) != 2 {
		t.Fatalf("证书链长度 %d", len(chain))
	}
	// Android's trust manager stops building the path at a self-issued certificate.
	if bytes.Equal(chain[0].RawSubject, chain[0].RawIssuer) {
		t.Fatal("服务证书的主体名与签发者相同，Android 无法构建到电脑根证书的验证链")
	}
	hash := sha256.Sum256(chain[1].RawSubjectPublicKeyInfo)
	if len(state.Code) != 24 || strings.ReplaceAll(state.Code, "-", "") != strings.ToUpper(hex.EncodeToString(hash[:10])) {
		t.Fatalf("校验码不符 %q", state.Code)
	}
	roots := x509.NewCertPool()
	roots.AddCert(chain[1])
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	t.Cleanup(client.CloseIdleConnections)
	return viewer{"https://" + addr + "/v1/", client}
}

func (v viewer) fetch(t *testing.T, path, token, body string, status int) (http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest("POST", v.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		t.Fatalf("%s = %d %s, %v", path, resp.StatusCode, data, err)
	}
	return resp.Header, data
}

func (v viewer) post(t *testing.T, path, token, body string, status int) map[string]any {
	t.Helper()
	_, data := v.fetch(t, path, token, body, status)
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

const protocols = `{"connectionMin":1,"connectionMax":1,"readingMin":1,"readingMax":1}`

func TestHandshakeOnlyOnApprovedNetwork(t *testing.T) {
	s, state := start(t, options(t))
	v := connect(t, state)
	result := v.post(t, "hello", "", protocols, 200)
	if len(result) != 3 || result["connection"] != float64(1) || result["reading"] != float64(1) || result["compatibility"] != "ok" {
		t.Fatalf("握手字段 %v", result)
	}
	for _, path := range []string{"session", "catalog", "detail", "cover", "page", "open", "check", "close", "update/info", "update/apk", "logout"} {
		if got := v.post(t, path, "", "{}", 401); got["code"] != "unauthorized" {
			t.Errorf("%s = %v", path, got)
		}
	}
	stopped, err := s.SetEnabled(false)
	if err != nil || stopped.Running || stopped.Networks[0].Address != "" {
		t.Fatalf("停服 %+v %v", stopped, err)
	}
	if response, err := v.client.Post(v.url+"hello", "application/json", strings.NewReader(protocols)); err == nil {
		response.Body.Close()
		t.Fatal("停服后仍可访问")
	}
}

func (v viewer) login(t *testing.T, name string) string {
	t.Helper()
	result := v.post(t, "login", "", protocols[:len(protocols)-1]+`,"deviceName":"`+name+`","password":"测试"}`, 200)
	token, _ := result["token"].(string)
	if token == "" {
		t.Fatal("未发放凭证")
	}
	return token
}

func TestDesktopCanRevokeOneDeviceOrChangePasswordDuringUse(t *testing.T) {
	opt := options(t)
	s, state := start(t, opt)
	v := connect(t, state)
	wrong := protocols[:len(protocols)-1] + `,"deviceName":"手机","password":"错误"}`
	if got := v.post(t, "login", "", wrong, 401); got["code"] != "password" {
		t.Fatalf("错误密码结果 %v", got)
	}
	phone, tv := v.login(t, "手机"), v.login(t, "电视")
	if phone == tv {
		t.Fatal("不同设备凭证相同")
	}
	session := v.post(t, "session", phone, protocols, 200)
	if session["computerName"] != "测试电脑" || session["library"].(map[string]any)["workspaceId"] != "" {
		t.Fatalf("会话 %v", session)
	}
	s.ServiceShutdown()
	v.client.CloseIdleConnections()
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	again := reopened.State()
	if again.Code != state.Code || len(again.Devices) != 2 || !again.Running || again.Networks[0].Address != state.Networks[0].Address {
		t.Fatalf("恢复失败： %+v", again)
	}
	v.post(t, "session", phone, protocols, 200)
	for _, device := range again.Devices {
		if device.Name == "手机" {
			if _, err := reopened.RemoveDevice(device.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	v.post(t, "session", phone, protocols, 401)
	v.post(t, "session", tv, protocols, 200)
	phone = v.login(t, "重新登录")
	v.post(t, "logout", phone, "{}", 200)
	v.post(t, "session", phone, protocols, 401)
	if got, err := reopened.SetPassword("测试 2"); err != nil || len(got.Devices) > 0 {
		t.Fatalf("修改密码 %v, %v", got, err)
	}
	v.post(t, "session", tv, protocols, 401)
	v.post(t, "login", "", protocols[:len(protocols)-1]+`,"deviceName":"手机","password":"测试"}`, 401)
}

func TestProtocolCompatibilityAndLoginThrottle(t *testing.T) {
	_, state := start(t, options(t))
	v := connect(t, state)
	oldConnection := `{"connectionMin":0,"connectionMax":0,"readingMin":1,"readingMax":1}`
	newConnection := `{"connectionMin":2,"connectionMax":3,"readingMin":1,"readingMax":1}`
	for body, want := range map[string]string{oldConnection: "updateViewer", newConnection: "updateUCM"} {
		if got := v.post(t, "hello", "", body, 426); got["code"] != want {
			t.Fatal(got)
		}
		v.post(t, "login", "", body[:len(body)-1]+`,"deviceName":"电视","password":"测试"}`, 426)
	}
	token := v.login(t, "手机")
	for body, want := range map[string]string{
		`{"connectionMin":1,"connectionMax":1,"readingMin":0,"readingMax":0}`: "updateViewer",
		`{"connectionMin":1,"connectionMax":1,"readingMin":2,"readingMax":2}`: "updateUCM",
	} {
		got := v.post(t, "session", token, body, 200)
		if got["compatibility"] != want || got["reading"] != float64(0) {
			t.Fatal(got)
		}
		if failure := v.post(t, "catalog", token, "{}", 426); failure["code"] != want {
			t.Fatal(failure)
		}
		v.post(t, "update/info", token, "{}", 404)
	}
	v.post(t, "session", token, protocols, 200)
	v.post(t, "hello", "", "{}", 400)
	wrong := protocols[:len(protocols)-1] + `,"deviceName":"电视","password":"错误"}`
	for range 5 {
		v.post(t, "login", "", wrong, 401)
	}
	v.post(t, "login", "", wrong, 429)
	v.post(t, "session", token, protocols, 200)
}

func TestOnlyVerifiedBundledAPKCanBeExportedAndDownloaded(t *testing.T) {
	opt := options(t)
	opt.APK = []byte("abc")
	opt.Manifest = []byte(`{"applicationId":"com.ulleo.ucm.viewer","versionName":"0.1.1+20261229.1","versionCode":2,"preview":false,"notes":"手机和电视","size":3,"sha256":"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad","connectionMin":1,"connectionMax":1,"readingMin":1,"readingMax":1}`)
	path := filepath.Join(t.TempDir(), "viewer.apk")
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	opt.PickAPK = func(name string) (string, error) {
		if name != "ucm-viewer-0.1.1+20261229.1.apk" {
			t.Fatalf("内嵌包的默认文件名有误 %q", name)
		}
		return path, nil
	}
	s := remote.New(opt)
	if got, err := s.ExportAPK(); err != nil || got != path {
		t.Fatalf("导出 %s %v", got, err)
	}
	s.ServiceShutdown()
	expected, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(expected, opt.APK) {
		t.Fatal("导出内容有误")
	}
	_, state := start(t, opt)
	v := connect(t, state)
	token := v.login(t, "手机")
	if got := v.post(t, "session", token, protocols, 200); got["updateAvailable"] != true {
		t.Fatal(got)
	}
	if got := v.post(t, "update/info", token, "{}", 200); got["versionCode"] != float64(2) || got["notes"] != "手机和电视" {
		t.Fatal(got)
	}
	v.post(t, "update/apk", token, `{"versionCode":3}`, 409)
	v.post(t, "update/apk", token, `{"versionCode":2,"path":"fake.apk"}`, 400)
	req, err := http.NewRequest("POST", v.url+"update/apk", strings.NewReader(`{"versionCode":2}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := v.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 || resp.ContentLength != 3 || !bytes.Equal(data, expected) {
		t.Fatalf("下载错误 %s %v", data, err)
	}
	damaged := options(t)
	damaged.APK = []byte("abd")
	damaged.Manifest = opt.Manifest
	damaged.Books = opt.Books
	damaged.PickAPK = opt.PickAPK
	broken := remote.New(damaged)
	defer broken.ServiceShutdown()
	if _, err := broken.ExportAPK(); err == nil || broken.State().APK != nil {
		t.Fatal("不应导出摘要不符的 APK")
	}
}

func TestExportAPKUnsafeBundledVersion(t *testing.T) {
	opt := options(t)
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	defer opt.Books.ServiceShutdown()
	opt.APK = []byte("bundled")
	opt.PickAPK = func(name string) (string, error) {
		if name != "ucm-viewer-7.apk" {
			t.Fatalf("无效版本名应回退到构建号，得到 %q", name)
		}
		return filepath.Join(t.TempDir(), name), nil
	}
	p := publisher(t)
	for _, version := range []string{"../escape", `a\b`, "a:b", strings.Repeat("a", 241)} {
		opt.Manifest = p.manifest(t, opt.APK, 7, version, 1)
		s := remote.New(opt)
		_, err := s.ExportAPK()
		s.ServiceShutdown()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestRevokeInterruptsRunningDownload(t *testing.T) {
	opt := options(t)
	opt.APK = make([]byte, 16<<20)
	opt.Manifest = []byte(fmt.Sprintf(`{"applicationId":"com.ulleo.ucm.viewer","versionName":"0.1.1+20261229.1","versionCode":1,"size":%d,"sha256":"%x","connectionMin":1,"connectionMax":1,"readingMin":1,"readingMax":1}`, len(opt.APK), sha256.Sum256(opt.APK)))
	s, state := start(t, opt)
	v := connect(t, state)
	req, err := http.NewRequest("POST", v.url+"update/apk", strings.NewReader(`{"versionCode":1}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+v.login(t, "电视"))
	resp, err := v.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	if _, err := s.RemoveDevice(s.State().Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	if err == nil || n == int64(len(opt.APK)) {
		t.Fatalf("撤权后仍下载 %d 字节 %v", n, err)
	}
}

func TestNetworkGrantsFollowNetworkIdentityAndDiscovery(t *testing.T) {
	opt := options(t)
	var attached atomic.Pointer[remote.Interface]
	var visible atomic.Bool
	opt.Interfaces = func() []remote.Interface {
		if nic := attached.Load(); nic != nil {
			return []remote.Interface{*nic}
		}
		return nil
	}
	opt.Publish = func(nic remote.Interface, name string, port int) (func(), error) {
		if nic.IP != "127.0.0.1" || port == 0 || name != "测试电脑" {
			return nil, fmt.Errorf("wrong advertisement")
		}
		visible.Store(true)
		return func() { visible.Store(false) }, nil
	}
	home := remote.Interface{Name: "网卡", IP: "127.0.0.1", Fingerprint: "家"}
	attached.Store(&home)
	s, state := start(t, opt)
	if !visible.Load() {
		t.Fatal("已授权地址没有发现信息")
	}
	original := state.Networks[0]
	attached.Store(&remote.Interface{Name: "网卡", IP: "127.0.0.1", Fingerprint: "其他网络"})
	if _, err := s.AllowNetwork(original.ID, "once"); err == nil {
		t.Fatal("上次网络授权不可复用")
	}
	if state = s.State(); state.Running || visible.Load() {
		t.Fatal("换网未停止")
	}
	attached.Store(&remote.Interface{Name: "网卡", IP: "127.0.0.1"})
	network := s.State().Networks[0]
	if _, err := s.AllowNetwork(network.ID, "remember"); err == nil || network.Rememberable {
		t.Fatal("不应持久化不可辨认的网络")
	}
	if got, err := s.AllowNetwork(network.ID, "once"); err != nil || !got.Running {
		t.Fatal(got, err)
	}
	attached.Store(nil)
	deadline := time.Now().Add(4 * time.Second)
	for visible.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if visible.Load() {
		t.Fatal("断开连接后未自动撤下发现")
	}
	attached.Store(&remote.Interface{Name: "网卡", IP: "127.0.0.1"})
	if s.State().Running {
		t.Fatal("断网后沿用本次授权")
	}
	held, err := net.Listen("tcp", original.Address)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	attached.Store(&home)
	restored, err := s.Retry()
	if err != nil || !restored.Running || restored.Networks[0].Address == original.Address {
		t.Fatalf("未恢复或未更换端口 %+v %v", restored, err)
	}
	if _, err = s.AllowNetwork(restored.Networks[0].ID, "deny"); err != nil || visible.Load() {
		t.Fatal("撤下失败", err)
	}
}

func TestNetworkChoiceBeforePasswordSurvivesRestart(t *testing.T) {
	opt := options(t)
	s := remote.New(opt)
	defer s.ServiceShutdown()
	if _, err := s.AllowNetwork(s.State().Networks[0].ID, "remember"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	s.ServiceShutdown()
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	if _, err := reopened.SetPassword("测试"); err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.SetEnabled(true); err != nil || !got.Running {
		t.Fatalf("首次启动失败 %+v, %v", got, err)
	}
}
