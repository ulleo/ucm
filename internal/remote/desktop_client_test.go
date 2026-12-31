package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"golang.org/x/net/dns/dnsmessage"
)

func desktopTestVault() credentialStore {
	secrets := make(map[string][]byte)
	return credentialStore{
		seal: func(data []byte) ([]byte, error) {
			id := rand.Text()
			secrets[id] = bytes.Clone(data)
			return []byte(id), nil
		},
		open: func(id []byte) ([]byte, error) {
			data, ok := secrets[string(id)]
			if !ok {
				return nil, errVault
			}
			return bytes.Clone(data), nil
		},
		remove: func(id []byte) { delete(secrets, string(id)) },
	}
}

func desktopTestClient(t *testing.T, profile string, vault credentialStore) *DesktopClient {
	t.Helper()
	books := library.NewDesktop(nil, filepath.Join(profile, "desktop.yaml"))
	if _, err := library.NewViewer(books, filepath.Join(profile, "viewer")); err != nil {
		t.Fatal(err)
	}
	c := newDesktopClient(books, vault)
	t.Cleanup(func() {
		if current := c.state.Load().active; current != nil {
			current.close()
		}
		books.ServiceShutdown()
	})
	return c
}

// NewTestDesktopClient lets the external HTTPS tests reuse their real CBZ
// fixture without ever opening the user's credential store.
func NewTestDesktopClient(t *testing.T, expired func()) *DesktopClient {
	t.Helper()
	client := desktopTestClient(t, t.TempDir(), desktopTestVault())
	client.expired = expired
	return client
}

const desktopTestPassword = "桌面客户端测试密码"

func desktopTestHost(t *testing.T) (*Service, string) {
	t.Helper()
	books := library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	store := desktopTestVault()
	s := New(Options{
		StateDir: t.TempDir(), ComputerName: "测试主机", Books: books, Seal: store.seal, Open: store.open,
		Interfaces: func() []Interface { return []Interface{{Name: "测试网卡", IP: "127.0.0.1"}} },
	})
	t.Cleanup(func() { s.ServiceShutdown(); books.ServiceShutdown() })
	if _, err := books.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(t.TempDir(), "库.db"), Kavita: t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPassword(desktopTestPassword); err != nil {
		t.Fatal(err)
	}
	state, err := s.SetEnabled(true)
	if err != nil {
		t.Fatal(err)
	}
	state, err = s.AllowNetwork(state.Networks[0].ID, "once")
	if err != nil || !state.Running {
		t.Fatalf("开启测试服务失败 %v %v", state, err)
	}
	return s, state.Networks[0].Address
}

func desktopPair(t *testing.T, c *DesktopClient, address string) HostInfo {
	t.Helper()
	host, err := c.Probe(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	paired, err := c.Pair(t.Context(), address, host.Code, desktopTestPassword)
	if err != nil {
		t.Fatal(err)
	}
	return paired
}

func desktopTLSServer(t *testing.T, id *identity, ip string, handler http.HandlerFunc) string {
	t.Helper()
	cert, err := id.certificate(net.ParseIP(ip))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "https://")
}

func TestDesktopClientPairRouteReconnectAndForget(t *testing.T) {
	ctx := t.Context()
	profile, vault := t.TempDir(), desktopTestVault()
	c := desktopTestClient(t, profile, vault)
	s, address := desktopTestHost(t)
	code := s.State().Code
	if _, err := c.Pair(ctx, address, code, desktopTestPassword); err == nil {
		t.Fatal("未探测身份就发送密码")
	}
	probe, err := c.Probe(ctx, "https://"+address+"/")
	if err != nil || probe.Code != code || len(probe.ID) != 64 {
		t.Fatalf("校验码不一致 %v %v", probe, err)
	}
	if _, err := c.Pair(ctx, address, "错误校验码", desktopTestPassword); err == nil || len(s.State().Devices) != 0 {
		t.Fatal("校验码不符仍登录")
	}
	if _, err := c.Pair(ctx, address, code, "错误密码"); err == nil || !strings.Contains(err.Error(), "密码") {
		t.Fatal("未提示密码错误", err)
	}
	host, err := c.Pair(ctx, address, code, desktopTestPassword)
	if err != nil || host.Name != "测试主机" || host.ID != probe.ID || host.Library.Epoch == "" {
		t.Fatalf("登录失败 %v %v", host, err)
	}
	if status, _, body, err := c.PostFor(ctx, host.ID, "/v1/catalog", []byte("{}")); err != nil || status != 200 || !json.Valid(body) {
		t.Fatalf("未能读取书架 %d %s %v", status, body, err)
	}
	if _, _, _, err := c.PostFor(ctx, "旧主机", "/v1/catalog", []byte("{}")); err == nil {
		t.Fatal("旧主机请求被发送到新主机")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, err := c.PostFor(cancelled, host.ID, "/v1/catalog", []byte("{}")); !errors.Is(err, context.Canceled) {
		t.Fatal("已取消的请求被发送", err)
	}
	if _, _, _, err := c.PostFor(ctx, host.ID, "/v1/logout", []byte("{}")); err == nil {
		t.Fatal("书架请求不允许退出登录")
	}
	server := desktopTLSServer(t, s.identity, "127.0.0.1", s.handle)
	via, err := c.SwitchAddress(ctx, server, true)
	if err != nil || via.Address != server || via.BackupAddress != server || via.PrimaryAddress != address || via.ID != host.ID || via.Library != host.Library {
		t.Fatalf("切换线路失败 %v %v", via, err)
	}
	path := filepath.Join(profile, "viewer", "desktop-client.json")
	file, err := os.ReadFile(path)
	if err != nil || bytes.Contains(file, []byte(desktopTestPassword)) || bytes.Contains(file, []byte(c.state.Load().active.token)) {
		t.Fatal("应只保存受保护的凭据", err)
	}
	if _, err := os.Stat(filepath.Join(profile, "desktop.yaml")); !os.IsNotExist(err) {
		t.Fatal("纯阅读客户端初始化了工作库")
	}
	c = desktopTestClient(t, profile, vault)
	if c.Saved().Address != server || c.Saved().Library.Epoch != "" {
		t.Fatal("重启未记住线路或沿用过期书库")
	}
	if got, err := c.Reconnect(ctx); err != nil || got != via || len(s.State().Devices) != 1 {
		t.Fatalf("自动重连失败 %v %v", got, err)
	}
	if got := desktopPair(t, c, server); got.PrimaryAddress != address || got.BackupAddress != server || got.Address != server {
		t.Fatal("通过已选的备用地址重新配对，原地址和当前线路应保持不变", got)
	}
	if got, err := c.SwitchAddress(ctx, address, false); err != nil || got.BackupAddress != server || got.Address != address {
		t.Fatalf("切回原地址丢失备用线路 %v %v", got, err)
	}
	previous := c.state.Load().Sealed
	if got := desktopPair(t, c, address); got.BackupAddress != server || len(s.State().Devices) != 1 {
		t.Fatal("同一身份重新配对应保留备用线路、替换旧授权", got)
	}
	if _, err := vault.open(previous); err == nil {
		t.Fatal("未移除旧凭据")
	}
	key := c.state.Load().Sealed
	if err := c.Forget(ctx); err != nil || c.Saved() != (HostInfo{}) || len(s.State().Devices) != 1 {
		t.Fatal("忘记仅清本机", err)
	}
	if _, err := vault.open(key); err == nil || desktopTestClient(t, profile, vault).Saved() != (HostInfo{}) {
		t.Fatal("重启后仍能使用已忘记的连接")
	}
}

func TestDesktopClientPairSavedBackupChecksPrimaryIP(t *testing.T) {
	c := desktopTestClient(t, t.TempDir(), desktopTestVault())
	s, _ := desktopTestHost(t)
	// Only the loopback route is reachable. Its certificate carries the
	// original LAN address, not the forwarding server's address.
	const primary = "192.0.2.1:7788"
	backup := desktopTLSServer(t, s.identity, "192.0.2.1", s.handle)
	h := HostInfo{Address: backup, PrimaryAddress: primary, BackupAddress: backup,
		ID: desktopID(s.identity.root), Code: checksum(s.identity.root.Raw)}
	if err := c.commit(desktopRecord{Host: h}, nil); err != nil {
		t.Fatal(err)
	}
	if got := desktopPair(t, c, backup); got.Address != backup || got.PrimaryAddress != primary || got.BackupAddress != backup {
		t.Fatal("已保存的备用线路重配后需要保留原地址", got)
	}
}

func TestDesktopClientRejectsChangedIdentityAndPreservesPreviousGrant(t *testing.T) {
	ctx := t.Context()
	profile, vault := t.TempDir(), desktopTestVault()
	c := desktopTestClient(t, profile, vault)
	s, address := desktopTestHost(t)
	original := desktopPair(t, c, address)
	other, err := generateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	forbidden := func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }
	wrongIP := desktopTLSServer(t, s.identity, "192.0.2.1", forbidden)
	foreign := desktopTLSServer(t, other, "127.0.0.1", forbidden)
	if _, err := c.Probe(ctx, wrongIP); !errors.Is(err, errDesktopHost) {
		t.Fatal("首次握手未核对 IP", err)
	}
	for _, candidate := range []string{wrongIP, foreign} {
		if _, err := c.SwitchAddress(ctx, candidate, true); !errors.Is(err, errDesktopHost) || c.Saved() != original {
			t.Fatal("切换线路未核对证书或覆盖了旧地址", err)
		}
	}
	probe, err := c.Probe(ctx, foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Pair(ctx, foreign, original.Code, desktopTestPassword); err == nil || probe.ID == original.ID || requests.Load() != 0 {
		t.Fatal("校验身份前发送了 HTTP 请求")
	}
	if _, err := c.Probe(ctx, address); err != nil {
		t.Fatal(err)
	}
	c.store.seal = func([]byte) ([]byte, error) { return nil, errVault }
	if _, err := c.Pair(ctx, address, original.Code, desktopTestPassword); !errors.Is(err, errVault) || len(s.State().Devices) != 1 || c.Saved() != original {
		t.Fatal("凭据保存失败后丢失旧授权或残留新授权", err)
	}
	if _, err := s.RemoveDevice(s.State().Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	if status, _, _, err := c.PostFor(ctx, original.ID, "/v1/catalog", []byte("{}")); err != nil || status != 401 {
		t.Fatal(status, err)
	}
	c = desktopTestClient(t, profile, vault)
	if _, err := c.Reconnect(ctx); !errors.Is(err, errDesktopLogin) || c.Saved().Address != address || len(c.state.Load().Sealed) != 0 {
		t.Fatal("撤权后应清除凭据并保留地址", err)
	}
}

func TestDesktopClientForgetsInFlightResponsesAndProtectsSettings(t *testing.T) {
	ctx := t.Context()
	profile := t.TempDir()
	c := desktopTestClient(t, profile, desktopTestVault())
	s, address := desktopTestHost(t)
	host := desktopPair(t, c, address)
	started := make(chan struct{})
	route := desktopTLSServer(t, s.identity, "127.0.0.1", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/catalog" {
			_, _ = io.Copy(io.Discard, r.Body)
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		s.handle(w, r)
	})
	if _, err := c.SwitchAddress(ctx, route, true); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, _, err := c.PostFor(ctx, host.ID, "/v1/catalog", []byte("{}"))
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("未发起旧请求")
	}
	if _, err := c.SwitchAddress(ctx, address, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("旧连接仍返回数据")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("旧连接未取消")
	}
	path := filepath.Join(profile, "viewer", "desktop-client.json")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.Forget(ctx); err == nil || c.Saved().Address != address {
		t.Fatal("覆盖被替换的设置文件")
	}
	if desktopTestClient(t, profile, desktopTestVault()).Saved().Issue == "" {
		t.Fatal("重启后把未知设置文件当成空登录")
	}
}

func TestDesktopClientDiscovery(t *testing.T) {
	for _, raw := range []string{"127.0.0.1:0", "localhost:9999", "http://127.0.0.1:9999", "127.0.0.1:1/path", "127.0.0.1:1@127.0.0.1:2", "224.0.0.251:5353"} {
		if _, err := desktopAddress(raw); err == nil {
			t.Error("错误接受远程地址", raw)
		}
	}
	var entries desktopAnnouncements
	var asked []dnsmessage.Type
	add := func(name string, body dnsmessage.ResourceBody) {
		record := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(name), TTL: 120}, Body: body}
		entries.add(dnsmessage.Message{Answers: []dnsmessage.Resource{record}}, func(q dnsmessage.Question) { asked = append(asked, q.Type) })
	}
	add("_other._tcp.local.", &dnsmessage.PTRResource{PTR: dnsmessage.MustNewName("Other._other._tcp.local.")})
	add(desktopService, &dnsmessage.PTRResource{PTR: dnsmessage.MustNewName("Other." + desktopService)})
	add("other."+desktopService, &dnsmessage.SRVResource{Target: dnsmessage.MustNewName("Host.local."), Port: 3040})
	add("host.local.", &dnsmessage.AResource{A: [4]byte{192, 0, 2, 3}})
	if !slices.Equal(asked, []dnsmessage.Type{dnsmessage.TypeSRV, dnsmessage.TypeA}) || !slices.Equal(entries.addresses(), []string{"192.0.2.3:3040"}) {
		t.Fatalf("发现结果 %v %v", asked, entries.addresses())
	}
}
