//go:build !windows

package acceptance_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

const appBundle = "../build/ucm.app"

func prepareWebView(*testing.T, string) {}

func bundleInfo(t *testing.T, key string) string {
	t.Helper()
	value, err := exec.Command("plutil", "-extract", key, "raw", "-o", "-", filepath.Join(appBundle, "Contents", "Info.plist")).Output()
	check(t, err)
	return strings.TrimSpace(string(value))
}

func checkPackageVersion(t *testing.T, _ string, short, build string) {
	t.Helper()
	if got := bundleInfo(t, "CFBundleShortVersionString"); got != short {
		t.Fatalf("CFBundleShortVersionString 为 %q，应为 %q", got, short)
	}
	if got := bundleInfo(t, "CFBundleVersion"); got != build {
		t.Fatalf("CFBundleVersion 为 %q，应为 %q", got, build)
	}
}

func desktopExecutable(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Fatal("桌面启动验收仅支持 macOS 和 Windows")
	}
	binary := filepath.Join(appBundle, "Contents", "MacOS", bundleInfo(t, "CFBundleExecutable"))
	minimum := bundleInfo(t, "LSMinimumSystemVersion")
	versions, err := exec.Command("xcrun", "vtool", "-show-build", binary).Output()
	check(t, err)
	if !regexp.MustCompile(`(?m)^\s*minos\s+` + regexp.QuoteMeta(minimum) + `\s*$`).Match(versions) {
		t.Fatalf("可执行文件与 Info.plist 的最低系统版本 %s 不符", minimum)
	}
	check(t, exec.Command("codesign", "--verify", "--strict", appBundle).Run())
	return binary
}

func requestClose(t *testing.T, app *os.Process, done <-chan struct{}, log launchLog) {
	t.Helper()
	check(t, log.waitForRestore(done, func() bool { return true }))
	check(t, app.Signal(syscall.SIGTERM)) // Wails handles SIGTERM via app.Quit.
}
