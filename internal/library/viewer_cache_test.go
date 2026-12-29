package library_test

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

func cacheAt(t *testing.T, path string) *library.ViewerSettings {
	t.Helper()
	d, err := library.NewViewerSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestViewerCacheSurvivesRestartWithoutLibrary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile", "viewer")
	d := cacheAt(t, path)
	if apk, info, err := d.LoadViewerAPK(false); err != nil || apk != nil || info != nil {
		t.Fatal("无缓存", err)
	}
	if checked, err := d.LoadViewerCheck(); err != nil || !checked.IsZero() {
		t.Fatal("无检查记录", checked, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("仅读取时不应创建设置目录")
	}

	at := time.Now()
	var wg sync.WaitGroup
	for _, save := range []func() error{
		func() error { return d.SaveRemote(body{"Enabled": false}) },
		func() error { return d.SaveViewerCheck(at) },
		func() error { return d.SaveViewerAPK(false, []byte("apk"), []byte("signed\n")) },
		func() error { return d.SaveViewerAPK(true, []byte("preview"), []byte("preview-info")) },
	} {
		wg.Go(func() {
			if err := save(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	d = cacheAt(t, path)
	if checked, err := d.LoadViewerCheck(); err != nil || !checked.Equal(at) {
		t.Fatal(checked, err)
	}
	if apk, info, err := d.LoadViewerAPK(false); err != nil || string(apk) != "apk" || string(info) != "signed\n" {
		t.Fatal(apk, info, err)
	}
	if err := d.SaveViewerAPK(false, []byte("new"), []byte("new-info")); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveViewerAPK(false, []byte("bad"), make([]byte, library.MaxViewerManifestSize+1)); err == nil {
		t.Fatal("允许清单超限")
	}
	if apk, info, err := d.LoadViewerAPK(false); err != nil || string(apk) != "new" || string(info) != "new-info" {
		t.Fatal("未保留原包", apk, info, err)
	}
	if apk, info, err := d.LoadViewerAPK(true); err != nil || string(apk) != "preview" || string(info) != "preview-info" {
		t.Fatal("预览包被稳定版替换", err)
	}
	if remote, err := d.LoadRemote(); err != nil || len(remote) == 0 {
		t.Fatal(remote, err)
	}
}

func TestViewerCacheRecoveryAndOwnership(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "update.cache")
	d := cacheAt(t, dir)
	save := func() error { return d.SaveViewerAPK(false, []byte("apk"), []byte("signed")) }
	if err := save(); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, int64(len(readBytes(t, path))-3)); err != nil {
		t.Fatal(err)
	}
	d = cacheAt(t, dir)
	if _, _, err := d.LoadViewerAPK(false); err == nil {
		t.Fatal("接受截断缓存")
	}
	if err := save(); err != nil {
		t.Fatal("无法替换已识别的损坏缓存", err)
	}
	other := []byte("other file")
	if err := os.WriteFile(path, other, 0600); err != nil {
		t.Fatal(err)
	}
	if save() == nil || !bytes.Equal(readBytes(t, path), other) {
		t.Fatal("覆盖了读取后被修改的文件")
	}
	d = cacheAt(t, dir)
	if _, _, err := d.LoadViewerAPK(false); err == nil || save() == nil || !bytes.Equal(readBytes(t, path), other) {
		t.Fatal("将同名普通文件当作缓存")
	}
	if err := d.SaveRemote(body{"Enabled": false}); err != nil {
		t.Fatal("异常缓存影响设置保存", err)
	}
}

func TestViewerCacheRefusesAliasesAndReplacement(t *testing.T) {
	for name, link := range map[string]func(string, string) error{"hard": os.Link, "symbolic": os.Symlink} {
		t.Run(name, func(t *testing.T) {
			dir, other := t.TempDir(), t.TempDir()
			d := cacheAt(t, dir)
			if err := cacheAt(t, other).SaveViewerCheck(time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := link(filepath.Join(other, "update.check"), filepath.Join(dir, "update.check")); err != nil {
				t.Skip(err)
			}
			if _, err := d.LoadViewerCheck(); err == nil || d.SaveViewerCheck(time.Now()) == nil {
				t.Fatal("允许从链接读写检查记录")
			}
		})
	}
	dir := filepath.Join(t.TempDir(), "viewer")
	d := cacheAt(t, dir)
	if err := d.SaveViewerCheck(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if d.SaveViewerAPK(false, []byte("apk"), []byte("signed")) == nil {
		t.Fatal("允许在被替换的目录写入缓存")
	}
}
