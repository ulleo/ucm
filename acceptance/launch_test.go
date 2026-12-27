package acceptance_test

import (
	"bufio"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
	"time"
)

func launchDesktop(t *testing.T, home string) {
	t.Helper()
	binary, err := filepath.Abs(desktopExecutable(t))
	check(t, err)
	app := exec.Command(binary)
	app.Dir = home
	app.Env = append(app.Environ(), "CFFIXED_USER_HOME="+home, "TMPDIR="+home,
		"WEBVIEW2_USER_DATA_FOLDER="+filepath.Join(home, "webview"))
	log, err := os.Create(filepath.Join(home, "stderr.log"))
	check(t, err)
	defer log.Close()
	app.Stderr = log
	check(t, app.Start())
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = app.Wait()
		close(done)
	}()
	defer func() {
		select {
		case <-done:
		default:
			app.Process.Kill()
			<-done
		}
		if t.Failed() {
			// Report only known categories, never raw paths, accounts or stack traces.
			data, _ := os.ReadFile(log.Name())
			markers := regexp.MustCompile(`\[WebView2 Error\]|Environment created successfully|error starting service|panic:|fatal error:` +
				`|WebView2 controller did not complete initialisation within [0-9.ms]+` +
				`|error creating controller with [0-9a-f]+|failed to create WebView2 environment: HRESULT 0x[0-9a-f]+` +
				`|The parameter is incorrect\.|Access is denied\.`)
			t.Logf("启动诊断 %q", markers.FindAll(data, -1))
		}
	}()
	select {
	case <-done:
		t.Fatalf("桌面进程提前退出，退出码 %d", app.ProcessState.ExitCode())
	case <-time.After(10 * time.Second):
	}
	requestClose(t, app.Process, done)
	select {
	case <-done:
		check(t, waitErr)
	case <-time.After(30 * time.Second):
		t.Fatal("桌面进程未在 30 秒内退出")
	}
}

func checkLaunches(t *testing.T, home string) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		home = filepath.Join(home, "Library", "Application Support")
	}
	log, err := os.Open(filepath.Join(home, "EHV Organizer", "logs", "activity.jsonl"))
	check(t, err)
	defer log.Close()
	starts, resumes := map[string]bool{}, map[string]bool{}
	version := os.Getenv("UCM_EXPECT_VERSION")
	lines := bufio.NewScanner(log)
	for lines.Scan() {
		var entry struct {
			Session, Event string
			Data           struct{ Name, Outcome, Version string }
		}
		check(t, json.Unmarshal(lines.Bytes(), &entry))
		if entry.Event == "app_start" {
			if entry.Data.Version == "" {
				t.Fatal("app_start 缺少版本")
			}
			if version != "" && entry.Data.Version != version {
				t.Fatalf("app_start 版本为 %q，应为 %q", entry.Data.Version, version)
			}
			version = entry.Data.Version
			starts[entry.Session] = true
		}
		if entry.Event == "action" && entry.Data.Name == "Resume" && entry.Data.Outcome == "ok" {
			resumes[entry.Session] = true
		}
	}
	check(t, lines.Err())
	if len(starts) != 2 || starts[""] || !maps.Equal(starts, resumes) {
		t.Fatalf("两次启动都应由 WebView 成功调用 Resume，启动 %d 个会话，恢复 %d 个会话", len(starts), len(resumes))
	}
	if regexp.MustCompile(`^dev(-[0-9a-f]{7}(-dirty)?)?$`).MatchString(version) {
		checkPackageVersion(t, version, "0.0.0", "1")
		return
	}
	release := regexp.MustCompile(`^(\d+\.\d+\.\d+)(?:-preview\.([1-9]\d*))?$`).FindStringSubmatch(version)
	if release == nil {
		t.Fatalf("app_start 版本格式错误 %q", version)
	}
	build := release[2]
	if build == "" {
		build = "9999"
	}
	checkPackageVersion(t, version, release[1], build)
}
