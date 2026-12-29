package remote_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

func TestRemoteContentFollowsLibraryAndRejectsPreviousEpoch(t *testing.T) {
	opt := options(t)
	books := library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	opt.Books = books
	s, state := start(t, opt)
	if state.Status != "等待打开工作库" {
		t.Fatalf("未打开工作库时 %+v", state)
	}
	v := connect(t, state)
	token := v.login(t, "手机")
	v.post(t, "session", token, protocols, 200)
	v.post(t, "catalog", token, "{}", 503)
	p := library.Paths{Database: filepath.Join(t.TempDir(), "库.db"), Kavita: t.TempDir()}
	if _, err := books.Configure(library.Setup{Mode: "create", Paths: p}); err != nil {
		t.Fatal(err)
	}
	if got := s.State(); got.Status != "运行中" {
		t.Fatalf("已打开工作库时 %+v", got)
	}
	current := v.post(t, "session", token, protocols, 200)["library"].(map[string]any)
	if current["workspaceId"] == "" || current["targetId"] == "" || current["epoch"] == "" {
		t.Fatal(current)
	}
	catalog := fmt.Sprintf(`{"epoch":"%s"}`, current["epoch"])
	v.post(t, "catalog", token, catalog, 200)
	v.post(t, "Settings", token, "{}", 404)
	p.Kavita = t.TempDir()
	if _, err := books.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	if got := v.post(t, "catalog", token, catalog, 409); got["code"] != "changed" {
		t.Fatalf("旧代次 %v", got)
	}
	next := v.post(t, "session", token, protocols, 200)["library"].(map[string]any)
	if current["workspaceId"] != next["workspaceId"] || current["targetId"] == next["targetId"] {
		t.Fatal(next)
	}
	if _, err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	v.client.CloseIdleConnections()
	if _, err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if got := v.post(t, "session", token, protocols, 200)["library"].(map[string]any); got["epoch"] == next["epoch"] {
		t.Fatal("重启后沿用旧代次")
	}
	s.ServiceShutdown()
	v.client.CloseIdleConnections()
	restarted := remote.New(opt)
	defer restarted.ServiceShutdown()
	if got := v.post(t, "catalog", token, catalog, 409); got["code"] != "changed" {
		t.Fatal("电脑重启后应提示仍在运行的客户端重新协商", got)
	}
	fresh := v.post(t, "session", token, protocols, 200)["library"].(map[string]any)
	v.post(t, "catalog", token, fmt.Sprintf(`{"epoch":"%s"}`, fresh["epoch"]), 200)
}

func TestRevocationAndStopDoNotWaitForLibraryWriter(t *testing.T) {
	opt := options(t)
	books := library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	opt.Books = books
	s, state := start(t, opt)
	v := connect(t, state)
	v.login(t, "手机")
	if _, err := books.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(t.TempDir(), "库.db")}}); err != nil {
		t.Fatal(err)
	}
	device := s.State().Devices[0]
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- library.WithWritable(books, func(*sql.DB, library.Paths) error {
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case err := <-done:
		t.Fatal(err)
	case <-held:
	}
	defer func() {
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	result := make(chan error, 1)
	go func() {
		if _, err := s.RemoveDevice(device.ID); err != nil {
			result <- err
			return
		}
		if _, err := s.SetPassword("测试 2"); err != nil {
			result <- err
			return
		}
		_, err := s.SetEnabled(false)
		result <- err
	}()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("远程设置等待了工作库写锁")
	}
}

func TestRemoteConfigurationRejectsReplacedDirectory(t *testing.T) {
	for _, initial := range []bool{true, false} {
		t.Run(fmt.Sprintf("first-save-%t", initial), func(t *testing.T) {
			opt := options(t)
			parent := opt.StateDir
			opt.StateDir = filepath.Join(parent, "viewer")
			opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
			service := remote.New(opt)
			defer service.ServiceShutdown()
			swap := parent
			if !initial {
				if _, err := service.SetPassword("before"); err != nil {
					t.Fatal(err)
				}
				swap = opt.StateDir
			}
			original := filepath.Join(t.TempDir(), "original")
			if err := os.Rename(swap, original); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(swap, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := service.SetPassword("after"); err == nil {
				t.Error("设置目录已更换，仍允许保存密码")
			}
			if entries, err := os.ReadDir(swap); err != nil || len(entries) != 0 {
				t.Fatalf("写入了替换目录 %v %v", entries, err)
			}
		})
	}
}

func TestRemoteFirstPasswordAfterDesktopResume(t *testing.T) {
	opt := options(t)
	profile := filepath.Join(opt.StateDir, "EHV Organizer")
	opt.StateDir = filepath.Join(profile, "viewer")
	opt.Books = library.NewDesktop(nil, filepath.Join(profile, "desktop.yaml"))
	library.EnableDiagnostics(opt.Books)
	defer opt.Books.ServiceShutdown()
	service := remote.New(opt)
	defer service.ServiceShutdown()
	if _, err := opt.Books.Resume(); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetPassword("first"); err != nil {
		t.Fatal(err)
	}
	service.ServiceShutdown()
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	if !reopened.State().HasPassword {
		t.Fatal("首次启动创建日志目录后未能保存访问密码")
	}
}

func TestRemoteFirstPasswordRejectsRedirectedProfile(t *testing.T) {
	opt := options(t)
	profile := filepath.Join(opt.StateDir, "EHV Organizer")
	opt.StateDir = filepath.Join(profile, "viewer")
	opt.Books = library.NewDesktop(nil, filepath.Join(profile, "desktop.yaml"))
	service := remote.New(opt)
	defer service.ServiceShutdown()
	other := t.TempDir()
	if err := os.Symlink(other, profile); err != nil {
		t.Skip(err)
	}
	if _, err := service.SetPassword("first"); err == nil {
		t.Error("首次设置密码时不能跟随设置目录链接")
	}
	if entries, err := os.ReadDir(other); err != nil || len(entries) != 0 {
		t.Fatalf("写入了链接目标 %v %v", entries, err)
	}
}
