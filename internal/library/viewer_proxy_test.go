package library_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

func TestViewerUpdateProxyFollowsSavedProfileWithoutWaitingForLibrary(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first.db")
	s := library.NewDesktop(func() (string, error) { return first, nil }, filepath.Join(root, "desktop.yaml"))
	defer s.ServiceShutdown()
	for _, tc := range []struct{ path, proxy string }{
		{first, "https://localhost:8080"},
		{filepath.Join(root, "second.db"), "socks5h://localhost:1080"},
	} {
		_, err := s.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: tc.path}, Proxy: &tc.proxy})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := library.ViewerUpdateProxy(s); err != nil || got.String() != tc.proxy {
			t.Fatal("未读取最近保存的工作库代理", err)
		}
	}
	err := library.WithWritable(s, func(*sql.DB, library.Paths) error {
		done := make(chan error, 1)
		go func() {
			_, err := library.ViewerUpdateProxy(s)
			done <- err
		}()
		select {
		case err := <-done:
			return err
		case <-time.After(2 * time.Second):
			return errors.New("检查代理时等待了工作库写锁")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if page, err := s.Open(); err != nil || page.Writable {
		t.Fatal("只读打开失败", err)
	}
	if got, err := library.ViewerUpdateProxy(s); err != nil || got.Scheme != "socks5h" {
		t.Fatal("只读打开不应更换已保存的代理", err)
	}
}
