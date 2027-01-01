package acceptance_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitForRestore(t *testing.T) {
	const (
		start  = `{"session":"b","event":"app_start"}` + "\n"
		resume = `{"session":"b","event":"action","data":{"name":"Resume","outcome":"ok"}}` + "\n"
	)
	path := filepath.Join(t.TempDir(), "activity.jsonl")
	previous := strings.ReplaceAll(start+resume, `"b"`, `"a"`)
	write := func(t *testing.T, events string) {
		check(t, os.WriteFile(path, []byte(previous+events), 0600))
	}
	write(t, "")
	log := markLaunch(t, path)
	synctest.Test(t, func(t *testing.T) {
		// A visible window and the previous session's success are insufficient.
		write(t, start+strings.TrimSuffix(resume, "\n"))
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		check(t, err)
		defer file.Close()
		begin := time.Now()
		go func() {
			time.Sleep(750 * time.Millisecond)
			if _, err := file.WriteString("\n"); err != nil {
				t.Error(err)
			}
		}()
		check(t, log.waitForRestore(make(chan struct{}), func() bool { return true }))
		if elapsed := time.Since(begin); elapsed != time.Second {
			t.Fatalf("应等到本轮恢复记录完整写入，实际等待 %v", elapsed)
		}
	})
	for _, tc := range []struct {
		name, events, want string
		wait               time.Duration
	}{
		{"missing start", "", "app_start", 65 * time.Second},
		{"other session", start + strings.Replace(resume, `"b"`, `"a"`, 1), "Resume", 65 * time.Second},
		{"missing window", start + resume, "可见主窗口", 65 * time.Second},
		{"failed restore", start + strings.Replace(resume, `"ok"`, `"error"`, 1), "Resume 失败，类别 error", 0},
		{"early exit", start + resume, "提前退出", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, tc.events)
			synctest.Test(t, func(t *testing.T) {
				done := make(chan struct{})
				if tc.name == "early exit" {
					close(done)
				}
				begin := time.Now()
				err := log.waitForRestore(done, func() bool { return tc.name != "missing window" })
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("期望 %q，实际 %v", tc.want, err)
				}
				if elapsed := time.Since(begin); elapsed != tc.wait {
					t.Fatalf("等待时间为 %v，应为 %v", elapsed, tc.wait)
				}
			})
		})
	}
}
