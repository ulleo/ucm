package acceptance_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func desktopExecutable(_ *testing.T) string {
	return `..\build\ucm.exe`
}

func prepareWebView(t *testing.T, home string) {
	// Wails uses APPDATA/<exe name> even when it ignores WebView2 overrides.
	// Both launches share this profile. Clean it before t.TempDir removes home.
	profile := filepath.Join(home, filepath.Base(desktopExecutable(t)))
	t.Setenv("WEBVIEW2_USER_DATA_FOLDER", profile)
	t.Cleanup(func() {
		check(t, removeWebViewProfile(func() error { return os.RemoveAll(profile) }))
	})
}

func removeWebViewProfile(remove func() error) error {
	// The browser process can still flush files after ucm.exe exits.
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := remove()
		if err == nil || !time.Now().Before(deadline) {
			return err
		}
		if !errors.Is(err, windows.ERROR_DIR_NOT_EMPTY) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) &&
			!errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestWebViewProfileCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := []error{windows.ERROR_DIR_NOT_EMPTY, windows.ERROR_SHARING_VIOLATION, windows.ERROR_ACCESS_DENIED}
		attempts := 0
		err := removeWebViewProfile(func() error {
			attempts++
			if attempts > len(busy) {
				return nil
			}
			return &os.PathError{Op: "unlinkat", Err: busy[attempts-1]}
		})
		if err != nil || attempts != len(busy)+1 {
			t.Fatalf("临时占用解除后应清理成功，尝试 %d 次，错误 %v", attempts, err)
		}
		start := time.Now()
		err = removeWebViewProfile(func() error { return windows.ERROR_INVALID_NAME })
		if err != windows.ERROR_INVALID_NAME || time.Since(start) != 0 {
			t.Fatal("非占用错误应立即返回")
		}
		err = removeWebViewProfile(func() error { return windows.ERROR_DIR_NOT_EMPTY })
		if err != windows.ERROR_DIR_NOT_EMPTY || time.Since(start) != 5*time.Second {
			t.Fatal("持续占用应限时返回原错误")
		}
	})
}

func checkPackageVersion(t *testing.T, version, short, build string) {
	t.Helper()
	path := desktopExecutable(t)
	size, err := windows.GetFileVersionInfoSize(path, nil)
	check(t, err)
	data := make([]byte, size)
	block := unsafe.Pointer(&data[0])
	check(t, windows.GetFileVersionInfo(path, 0, size, block))
	var fixed *windows.VS_FIXEDFILEINFO
	var length uint32
	check(t, windows.VerQueryValue(block, `\`, unsafe.Pointer(&fixed), &length))
	number := func(ms, ls uint32) string {
		return fmt.Sprintf("%d.%d.%d.%d", ms>>16, uint16(ms), ls>>16, uint16(ls))
	}
	file := number(fixed.FileVersionMS, fixed.FileVersionLS)
	product := number(fixed.ProductVersionMS, fixed.ProductVersionLS)
	if want := short + "." + build; file != want || product != want {
		t.Fatalf("文件版本 %q、产品版本 %q 均应为 %q", file, product, want)
	}
	// package.mjs writes neutral-language UTF-16 strings (code page 1200).
	for _, key := range []string{"FileVersion", "ProductVersion"} {
		var value *uint16
		check(t, windows.VerQueryValue(block, `\StringFileInfo\000004b0\`+key, unsafe.Pointer(&value), &length))
		if got := windows.UTF16PtrToString(value); got != version {
			t.Fatalf("%s 为 %q，应为 %q", key, got, version)
		}
	}
}

func requestClose(t *testing.T, app *os.Process, done <-chan struct{}) {
	t.Helper()
	user := windows.NewLazySystemDLL("user32.dll")
	find := user.NewProc("FindWindowExW")
	post := user.NewProc("PostMessageW")
	title, err := windows.UTF16PtrFromString("ucm")
	check(t, err)
	// Allow up to 75s from launch for a cold WebView2 start, including the initial 10s.
	timeout := time.After(65 * time.Second)
	for {
		var window uintptr
		for {
			window, _, _ = find.Call(0, window, 0, uintptr(unsafe.Pointer(title)))
			if window == 0 {
				break
			}
			// Ignore Wails' hidden single-instance window and all other processes.
			var pid uint32
			hwnd := windows.HWND(window)
			_, err := windows.GetWindowThreadProcessId(hwnd, &pid)
			if err != nil || pid != uint32(app.Pid) || !windows.IsWindowVisible(hwnd) {
				continue
			}
			const wmClose = 0x0010
			if ok, _, err := post.Call(window, wmClose, 0, 0); ok == 0 {
				t.Fatal("关闭窗口失败", err)
			}
			return
		}
		select {
		case <-done:
			t.Fatal("等待可见主窗口时桌面进程已退出")
		case <-timeout:
			t.Fatal("未找到 ucm 可见主窗口")
		case <-time.After(500 * time.Millisecond):
		}
	}
}
