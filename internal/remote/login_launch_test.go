package remote_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

func TestLoginLaunchDefersLibraryUntilCompatibleSession(t *testing.T) {
	t.Run("登录自启", func(t *testing.T) { checkDeferredRestore(t, true) })
	t.Run("前台远程书架", func(t *testing.T) { checkDeferredRestore(t, false) })
}

func checkDeferredRestore(t *testing.T, login bool) {
	opt := options(t)
	profile := filepath.Join(opt.StateDir, "desktop.yaml")
	opt.StateDir = filepath.Join(opt.StateDir, "viewer")
	opt.SetLoginItem = func(bool, func(string) error) error { return nil }
	opt.Books = library.NewDesktop(nil, profile)
	s, state := start(t, opt)
	want := packRemoteBook(t, opt.Books)
	target := opt.Books.Settings().Kavita
	if _, err := s.SetBackground(true, true); err != nil {
		t.Fatal(err)
	}
	v := connect(t, state)
	token := v.login(t, "手机")
	session := func() map[string]any {
		t.Helper()
		return v.post(t, "session", token, protocols, 200)["library"].(map[string]any)
	}
	original := session()
	if original["workspaceId"] == "" || original["targetId"] == "" {
		t.Fatal(original)
	}
	catalog := v.post(t, "catalog", token, fmt.Sprintf(`{"epoch":%q}`, original["epoch"]), 200)
	card := catalog["cards"].([]any)[0].(map[string]any)
	member := card["members"].([]any)[0].(map[string]any)
	s.ServiceShutdown()
	if err := opt.Books.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}

	offline := filepath.Join(t.TempDir(), "离线")
	if err := os.Rename(target, offline); err != nil {
		t.Fatal(err)
	}
	opt.LoginLaunch = login
	// The desktop can upgrade the Viewer without waiting for the target disk.
	p := publisher(t)
	p.desktop(t, &opt)
	apk := []byte("standalone")
	const tag = "android-0.1.0-1"
	opt.UpdateTransport = feed(t, []string{release(tag, 2)}, map[string][]byte{
		tag + "/ucm-viewer.json": p.manifest(t, apk, 2, opt.Version, 1),
		tag + "/ucm-viewer.apk":  apk,
	})
	books := library.NewDesktop(nil, profile)
	library.EnableDiagnostics(books)
	defer books.ServiceShutdown()
	opt.Books = books
	restarted := remote.New(opt)
	defer restarted.ServiceShutdown()
	if background, enabled, _ := remote.TrayState(restarted); !background || !enabled {
		t.Fatal("登录启动未恢复常驻与远程阅读开关")
	}
	state = checked(t, restarted)
	if !state.Running {
		t.Fatal("目标盘离线时未恢复监听", state.Status)
	}
	v = connect(t, state)
	v.post(t, "hello", "", protocols, 200)
	v.post(t, "session", "", protocols, 401)
	v.post(t, "session", token, `{"connectionMin":1,"connectionMax":1,"readingMin":2,"readingMax":2}`, 200)
	if got := v.post(t, "update/info", token, "{}", 200); got["versionCode"] != float64(2) {
		t.Fatal(got)
	}
	if _, got := v.fetch(t, "update/apk", token, `{"versionCode":2}`, 200); !bytes.Equal(got, apk) {
		t.Fatal("外置盘离线时未提供最新 Viewer")
	}
	if books.Settings().Database != "" {
		t.Fatal("协议兼容的授权会话到来前不应打开工作库")
	}
	if got := session(); got["targetId"] != "" {
		t.Fatal("目标盘离线时仍提供目标书库", got)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("不能为离线目标创建替身目录", err)
	}
	if err := os.Rename(offline, target); err != nil {
		t.Fatal(err)
	}
	restored := session()
	if restored["workspaceId"] != original["workspaceId"] || restored["targetId"] != original["targetId"] {
		t.Fatal("目标盘重连后未恢复原书库", restored)
	}
	// Open from the cached catalog, then continue this same reading session
	// after the desktop window attaches to the restored working copy.
	epoch := restored["epoch"]
	open := fmt.Sprintf(`{"epoch":%q,"bookId":%q,"pathId":%q}`, epoch, member["bookId"], member["pathId"])
	book := v.post(t, "open", token, open, 200)
	if page, err := books.Resume(); err != nil || page == nil || !page.Writable {
		t.Fatal("桌面未恢复可写工作库", err)
	}
	if got := session(); got["epoch"] != epoch {
		t.Fatal("打开桌面主窗打断了远程阅读", got)
	}
	library.ReopeningWindow(books)
	if page, err := books.Resume(); err != nil || page == nil || !page.Writable {
		t.Fatal("重建主窗未恢复可写工作库", err)
	}
	if got := session(); got["epoch"] != epoch {
		t.Fatal("重建桌面主窗打断了远程阅读", got)
	}
	request := fmt.Sprintf(`{"epoch":%q,"session":%q,"packageVersion":%q,"page":2,"operation":"display"}`,
		epoch, book["session"], book["packageVersion"])
	if _, data := v.fetch(t, "page", token, request, 200); !bytes.Equal(data, want) {
		t.Fatal("打开桌面主窗后未能读到原 CBZ 的第二页")
	}
}
