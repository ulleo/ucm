package remote_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

func stageTrial(t *testing.T, dir string, data, manifest []byte) {
	t.Helper()
	apk := filepath.Join(dir, fmt.Sprintf("%x.apk", sha256.Sum256(data)))
	if err := os.WriteFile(apk, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "current.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLocalTrialOptInAndAuthenticatedUpdate(t *testing.T) {
	opt := options(t)
	opt.TrialDir = t.TempDir()
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	defer opt.Books.ServiceShutdown()
	export := filepath.Join(t.TempDir(), "viewer.apk")
	p := publisher(t)
	p.desktop(t, &opt)
	opt.PickAPK = func(name string) (string, error) {
		if name != "ucm-viewer-0.1.0-dev+20261230.1.apk" {
			t.Fatalf("试用包的默认文件名有误 %q", name)
		}
		// A new trial lands while the save dialog is open.
		next := []byte("another trial")
		stageTrial(t, opt.TrialDir, next, p.manifest(t, next, 5, "0.1.0-dev+20261230.2", 1))
		return export, nil
	}
	const tag = "android-0.1.0-1"
	stable := []byte("published")
	opt.UpdateTransport = feed(t, []string{release(tag, 2)}, map[string][]byte{
		tag + "/ucm-viewer.json": p.manifest(t, stable, 2, opt.Version, 1),
		tag + "/ucm-viewer.apk":  stable,
	})
	local := []byte("trial one")
	stageTrial(t, opt.TrialDir, local, p.manifest(t, local, 3, "0.1.0-dev+20261230.9", 1))
	s, st := start(t, opt)
	v := connect(t, st)
	token := v.login(t, "手机")
	if got := checked(t, s); got.ViewerTrials || got.APK.VersionCode != 2 || got.TrialStatus != "" {
		t.Fatal(got)
	}
	v.post(t, "update/info", "", "{}", 401)
	if got, err := s.SetViewerTrials(true); err != nil || !got.ViewerTrials || got.APK.VersionCode != 3 {
		t.Fatal(got, err)
	}
	if got := v.post(t, "update/info", token, "{}", 200); got["versionCode"] != float64(3) {
		t.Fatal(got)
	}
	local = []byte("next test")
	stageTrial(t, opt.TrialDir, local, p.manifest(t, local, 4, "0.1.0-dev", 1))
	// The Viewer checks without an intervening desktop status poll.
	v.post(t, "update/apk", token, `{"versionCode":3}`, 409)
	_, got := v.fetch(t, "update/apk", token, `{"versionCode":4}`, 200)
	if !bytes.Equal(got, local) {
		t.Fatal("未取到新试用包")
	}
	if _, err := s.ExportAPK(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(export); err != nil || !bytes.Equal(got, local) {
		t.Fatal("导出与试用包不一致", err)
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	opt.PickAPK = func(name string) (string, error) {
		if name != "ucm-viewer-0.1.0+20261230.1.apk" {
			t.Fatalf("公开包的默认文件名有误 %q", name)
		}
		return export, nil
	}
	restarted := remote.New(opt)
	defer restarted.ServiceShutdown()
	if got := restarted.State(); !got.ViewerTrials || got.APK.VersionCode != 5 {
		t.Fatal(got)
	}
	if _, err := restarted.SetViewerTrials(false); err != nil {
		t.Fatal(err)
	}
	export = filepath.Join(t.TempDir(), "published.apk")
	if _, err := restarted.ExportAPK(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(export); err != nil || !bytes.Equal(got, stable) {
		t.Fatal("关闭试用后未恢复缓存的公开版", err)
	}
}

func TestLocalTrialRejectsInvalidOrOlderPackages(t *testing.T) {
	opt := options(t)
	p := publisher(t)
	p.desktop(t, &opt)
	opt.TrialDir = t.TempDir()
	const tag = "android-0.1.0-2"
	released := []byte("release")
	opt.UpdateTransport = feed(t, []string{release(tag, 2)}, map[string][]byte{
		tag + "/ucm-viewer.json": p.manifest(t, released, 1000, opt.Version, 1),
		tag + "/ucm-viewer.apk":  released,
	})
	s := remote.New(opt)
	defer s.ServiceShutdown()
	if state, err := s.SetViewerTrials(true); err != nil || state.APK.VersionCode != 1 || state.TrialStatus == "" {
		t.Fatal(state, err)
	}
	apk := []byte("test")
	const version = "0.1.0-dev"
	valid := p.manifest(t, apk, 3, version, 1)
	for name, manifest := range map[string][]byte{
		"清单破损":    []byte("{"),
		"篡改":      bytes.ReplaceAll(valid, []byte("电视"), []byte("TV")),
		"错误证书":    publisher(t).manifest(t, apk, 3, version, 1),
		"错误协议":    p.manifest(t, apk, 3, version, 2),
		"错误包":     p.manifest(t, []byte("fake"), 3, version, 1),
		"公开版":     p.manifest(t, apk, 3, "0.1.0", 1),
		"预览版":     p.manifest(t, apk, 3, "0.1.0-preview.1", 1),
		"占用公开构建号": p.manifest(t, apk, 1000, version, 1),
	} {
		stageTrial(t, opt.TrialDir, apk, manifest)
		if got := s.State(); got.APK.VersionCode != 1 || !strings.Contains(got.TrialStatus, "无法核验") {
			t.Fatal(name, got)
		}
	}
	stageTrial(t, opt.TrialDir, apk, valid)
	if got := s.State(); got.APK.VersionCode != 3 {
		t.Fatal(got)
	}
	if err := s.CheckViewerUpdate(); err != nil {
		t.Fatal(err)
	}
	if got := checked(t, s); got.APK.VersionCode != 1000 || !got.ViewerTrials {
		t.Fatal("试用中也应更新到较新的公开包", got)
	}
}
