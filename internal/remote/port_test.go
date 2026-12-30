package remote_test

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ulleo/ucm/internal/remote"
)

func holdPort(t *testing.T, address string) (net.Listener, int) {
	t.Helper()
	ln, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln, ln.Addr().(*net.TCPAddr).Port
}

func TestSetPortKeepsIdentityAndWorkingListener(t *testing.T) {
	opt := options(t)
	var published, publishes atomic.Int32
	opt.Publish = func(_ remote.Interface, _ string, port int) (func(), error) {
		publishes.Add(1)
		published.Store(int32(port))
		return func() { published.Store(0) }, nil
	}
	s, original := start(t, opt)
	v := connect(t, original)
	token := v.login(t, "手机")
	if original.FixedPort != 0 {
		t.Fatal("默认应自动分配")
	}
	current := int(published.Load())
	fixed, err := s.SetPort(current)
	if err != nil || fixed.FixedPort != current || publishes.Load() != 1 {
		t.Fatalf("固定当前端口不应重启监听 %+v %v", fixed, err)
	}
	held, port := holdPort(t, "127.0.0.1:0")
	if _, err := s.SetPort(port); err == nil || !strings.Contains(err.Error(), strconv.Itoa(port)) {
		t.Fatalf("未报告端口冲突 %v", err)
	}
	if got := s.State(); got.FixedPort != current || got.Networks[0].Address != original.Networks[0].Address || publishes.Load() != 1 {
		t.Fatalf("冲突后未保留原监听 %+v", got)
	}
	v.post(t, "session", token, protocols, 200)

	addr := held.Addr().String()
	held.Close()
	changed, err := s.SetPort(port)
	if err != nil || changed.Code != original.Code || changed.FixedPort != port ||
		changed.Networks[0].Address != addr || int(published.Load()) != port {
		t.Fatalf("切换端口或更新自动发现失败 %+v %v", changed, err)
	}
	connect(t, changed).post(t, "session", token, protocols, 200)
	holdPort(t, original.Networks[0].Address)
	if got, err := s.SetPassword("新密码"); err != nil || got.FixedPort != port || got.Networks[0].Address != addr {
		t.Fatalf("改密后端口变化 %+v %v", got, err)
	}
	if got, err := s.SetEnabled(false); err != nil || got.Running || got.FixedPort != port {
		t.Fatalf("停服后丢失固定端口 %+v %v", got, err)
	}
	if got, err := s.SetEnabled(true); err != nil || got.FixedPort != port || got.Networks[0].Address != addr {
		t.Fatalf("重新开启后端口变化 %+v %v", got, err)
	}
	connect(t, s.State())
	s.ServiceShutdown()
	occupied, _ := holdPort(t, addr)
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	if got := reopened.State(); got.FixedPort != port || got.Running || got.Networks[0].Address != "" ||
		!strings.Contains(got.Networks[0].Issue, strconv.Itoa(port)) || published.Load() != 0 {
		t.Fatalf("固定端口重启被占用时不应改用其他端口 %+v", got)
	}
	occupied.Close()
	if got, err := reopened.Retry(); err != nil || !got.Running || got.Networks[0].Address != addr || got.Networks[0].Issue != "" {
		t.Fatalf("释放后未恢复原端口 %+v %v", got, err)
	}
}

func TestSetPortOfflineAndReturnToAutomatic(t *testing.T) {
	opt := options(t)
	s := remote.New(opt)
	defer s.ServiceShutdown()
	for _, port := range []int{-1, 65536} {
		if _, err := s.SetPort(port); err == nil {
			t.Fatalf("不应接受 %d", port)
		}
	}
	for _, port := range []int{1, 65535} {
		if got, err := s.SetPort(port); err != nil || got.FixedPort != port || got.Enabled || got.Running {
			t.Fatalf("关闭时设置端口 %+v %v", got, err)
		}
	}
	held, port := holdPort(t, "127.0.0.1:0")
	if _, err := s.SetPort(port); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPassword("测试"); err != nil {
		t.Fatal(err)
	}
	on, err := s.SetEnabled(true)
	if err != nil || on.Running || on.Networks[0].Issue != "" || on.Networks[0].Mode != "deny" {
		t.Fatalf("未授权前不应监听或检测占用 %+v %v", on, err)
	}
	if got, err := s.AllowNetwork(on.Networks[0].ID, "remember"); err != nil || got.Running || got.Networks[0].Issue == "" {
		t.Fatalf("授权后应提示占用 %+v %v", got, err)
	}
	auto, err := s.SetPort(0)
	if err != nil || auto.FixedPort != 0 || !auto.Running || auto.Networks[0].Address == held.Addr().String() {
		t.Fatalf("切换自动时未另选端口 %+v %v", auto, err)
	}
	connect(t, auto)
	s.ServiceShutdown()
	// Automatic settings use the legacy format, with just the last chosen Port.
	holdPort(t, auto.Networks[0].Address)
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	if got := reopened.State(); got.FixedPort != 0 || !got.Running || got.Networks[0].Address == auto.Networks[0].Address {
		t.Fatalf("重启不应将上次自动分配的端口视为固定端口 %+v", got)
	}
}

func TestSetPortSaveFailureReleasesReservation(t *testing.T) {
	opt := options(t)
	s, state := start(t, opt)
	if err := os.Rename(filepath.Join(opt.StateDir, "remote.json"), filepath.Join(opt.StateDir, "previous.json")); err != nil {
		t.Fatal(err)
	}
	ln, port := holdPort(t, "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	if _, err := s.SetPort(port); err == nil {
		t.Fatal("设置遭外部替换后不应覆盖")
	}
	holdPort(t, addr)
	if got := s.State(); got.FixedPort != 0 || got.Networks[0].Address != state.Networks[0].Address {
		t.Fatalf("保存失败后丢失原监听 %+v", got)
	}
	connect(t, state)
}

func TestSetPortAcrossApprovedAddresses(t *testing.T) {
	// A second loopback address works without changing the host's network settings.
	held, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip("需要 IPv6 回环地址")
	}
	defer held.Close()
	port := held.Addr().(*net.TCPAddr).Port
	opt := options(t)
	opt.Interfaces = func() []remote.Interface {
		return []remote.Interface{
			{Name: "一", IP: "127.0.0.1"},
			{Name: "二", IP: "::1"},
		}
	}
	s := remote.New(opt)
	defer s.ServiceShutdown()
	if _, err := s.SetPassword("测试"); err != nil {
		t.Fatal(err)
	}
	before, err := s.SetEnabled(true)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range before.Networks {
		before, err = s.AllowNetwork(n.ID, "once")
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetPort(port); err == nil {
		t.Fatal("一个地址的端口被占用时不应切换其他地址")
	}
	after := s.State()
	for i, n := range after.Networks {
		if n.Address == "" || n.Address != before.Networks[i].Address {
			t.Fatalf("原地址变化 %+v", after)
		}
	}
	held.Close()
	fixed, err := s.SetPort(port)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range fixed.Networks {
		if n.Mode != "once" || n.Address != net.JoinHostPort(n.IP, strconv.Itoa(port)) {
			t.Fatalf("地址或本次授权不符 %+v", n)
		}
	}
}
