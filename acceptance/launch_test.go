package acceptance_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
	"time"
)

func launchDesktop(t *testing.T, home string, round int) {
	t.Helper()
	binary, err := filepath.Abs(desktopExecutable(t))
	check(t, err)
	app := exec.Command(binary)
	app.Dir = home
	app.Env = append(app.Environ(), "CFFIXED_USER_HOME="+home, "TMPDIR="+home)
	log, err := os.Create(filepath.Join(home, "stderr.log"))
	check(t, err)
	defer log.Close()
	app.Stderr = log
	activity := markLaunch(t, activityPath(home))
	started := time.Now()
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
			t.Logf("第 %d 次启动，已耗时 %v", round, time.Since(started).Round(time.Millisecond))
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
	requestClose(t, app.Process, done, activity)
	select {
	case <-done:
		check(t, waitErr)
	case <-time.After(30 * time.Second):
		t.Fatal("桌面进程未在 30 秒内退出")
	}
}

func activityPath(home string) string {
	if runtime.GOOS == "darwin" {
		home = filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(home, "ucm", "logs", "activity.jsonl")
}

type activityEntry struct {
	Session, Event string
	Data           struct{ Name, Outcome, Version string }
}

type launchLog struct {
	path   string
	offset int64
}

func markLaunch(t *testing.T, path string) launchLog {
	t.Helper()
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return launchLog{path: path}
	}
	check(t, err)
	return launchLog{path: path, offset: info.Size()}
}

// The isolated fixture log is small. Do not hold a handle across polls or
// interpret a partially written JSON line as a completed bridge call.
func (log launchLog) pending() (string, error) {
	data, err := os.ReadFile(log.path)
	if os.IsNotExist(err) {
		return "未记录 app_start", nil
	}
	if err != nil || int64(len(data)) < log.offset {
		return "", errors.New("无法读取本轮启动日志")
	}
	var session string
	var resumed bool
	for line := range bytes.Lines(data[log.offset:]) {
		if line[len(line)-1] != '\n' {
			break
		}
		var entry activityEntry
		if json.Unmarshal(line, &entry) != nil {
			return "", errors.New("启动日志格式错误")
		}
		if entry.Event == "app_start" {
			if session != "" && session != entry.Session {
				return "", errors.New("单次启动记录了多个会话")
			}
			session = entry.Session
		}
		if session != "" && entry.Session == session && entry.Event == "action" && entry.Data.Name == "Resume" {
			switch entry.Data.Outcome {
			case "ok":
				resumed = true
			case "cancelled", "error", "busy", "permission", "not_found", "conflict", "invalid", "network", "database", "disk_full", "partial":
				return "", errors.New("本轮 Resume 失败，类别 " + entry.Data.Outcome)
			default:
				return "", errors.New("本轮 Resume 失败")
			}
		}
	}
	if session == "" {
		return "未记录 app_start", nil
	}
	if !resumed {
		return "未收到本轮 Resume 结果", nil
	}
	return "", nil
}

func (log launchLog) waitForRestore(done <-chan struct{}, visible func() bool) error {
	// Windows has already waited 10s. Keep the 75s cold WebView2 budget.
	timeout := time.After(65 * time.Second)
	for {
		missing, err := log.pending()
		if err != nil {
			return err
		}
		if missing == "" {
			if visible() {
				select {
				case <-done:
					return errors.New("请求关闭前桌面进程已提前退出")
				default:
					return nil
				}
			}
			missing = "未找到 ucm 可见主窗口"
		}
		select {
		case <-done:
			return errors.New("等待恢复时桌面进程提前退出")
		case <-timeout:
			return errors.New("等待超时，" + missing)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func checkLaunches(t *testing.T, home string) {
	t.Helper()
	log, err := os.Open(activityPath(home))
	check(t, err)
	defer log.Close()
	starts, resumes := map[string]bool{}, map[string]bool{}
	version := os.Getenv("UCM_EXPECT_VERSION")
	lines := bufio.NewScanner(log)
	for lines.Scan() {
		var entry activityEntry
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
