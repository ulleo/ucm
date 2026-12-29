package library

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/tasks"
)

// Pause the real worker at a progress boundary so even a very fast laptop
// exercises the read while the scan transaction or pack batch is still active.
func TestBrowseDuringTask(t *testing.T) {
	for _, test := range []struct {
		phase string
		wal   bool
	}{{"scanning", false}, {"deep_scanning", false}, {"packing", false}, {"packing", true}} {
		name := test.phase
		if test.wal {
			name += "_WAL"
		}
		t.Run(name, func(t *testing.T) {
			download := t.TempDir()
			for _, name := range []string{"1-First", "2-Second"} {
				dir := filepath.Join(download, name)
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "1.jpg"), []byte("page"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			s := benchmarkLibrary(t, download, 2)
			path := s.Settings().Database
			s.chooseFile = func() (string, error) { return path, nil }
			if test.wal {
				err := WithWritable(s, func(db *sql.DB, _ Paths) error {
					var mode string
					if err := db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
						return err
					}
					if mode != "wal" {
						return fmt.Errorf("journal_mode=%s", mode)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				checkNoSidecars(t, path)
			}
			if test.phase != "packing" {
				if err := os.Mkdir(filepath.Join(download, "0-New"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			started, resume := make(chan struct{}), make(chan struct{})
			finished := make(chan struct{})
			id, err := s.startTask(test.phase, func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
				defer close(finished)
				paused := false
				pause := func(i, total int, message string) {
					report(i, total, message)
					if i == 2 && !paused {
						close(started)
						<-resume
						paused = true
					}
				}
				if test.phase != "packing" {
					// Exercise cache pressure without creating thousands of books.
					if _, err := db.Exec("PRAGMA cache_size=1"); err != nil {
						return tasks.Result{}, err
					}
					return s.scan(db, p, pause, scanMode(test.phase), false)
				}
				return packBatch(db, p, pause, []string{"ehv:1", "ehv:2"})
			})
			if err != nil {
				t.Fatal(err)
			}
			release := sync.OnceFunc(func() { close(resume) })
			defer func() { release(); s.tasks.Wait() }()
			select {
			case <-started:
			case <-finished:
				s.tasks.Wait()
				progress, _ := s.TaskProgress(id)
				t.Fatalf("任务未到暂停点 %+v", progress)
			case <-time.After(5 * time.Second):
				t.Fatal("worker did not start")
			}
			other := Setup{Mode: "create", Paths: Paths{Database: filepath.Join(t.TempDir(), "other.db")}}
			done := make(chan error, 1)
			go func() {
				done <- checkPausedTask(s, id, test.phase, other)
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("浏览或写入请求被后台任务阻塞", id)
			}
			if _, err := os.Stat(other.Paths.Database); !os.IsNotExist(err) || s.Settings().Database != path {
				t.Fatal("任务期间创建或切换了工作库", err)
			}
			if test.wal {
				holdWALSnapshot(t, s, release, finished)
			}
			release()
			s.tasks.Wait()
			p, err := s.TaskProgress(id)
			if err != nil || p.Status != "completed" || p.Result == nil {
				t.Fatal(p, err)
			}
			checkNoSidecars(t, path)
			page, err := s.List(1)
			if err != nil {
				t.Fatal(err)
			}
			if test.phase != "packing" {
				if p.Result.New != 1 || p.Result.Updated != 2 || page.Stats.Total != 3 || page.Stats.Pending != 1 {
					t.Fatal(p.Result, page.Stats)
				}
			} else if p.Result.Success != 2 || p.Result.Failed != 0 || page.Stats.Packed != 2 {
				t.Fatal(p.Result, page.Stats)
			}
			if d, err := s.SaveManga("ehv:1", MangaEdit{Notes: new("已恢复")}); err != nil || d.Notes != "已恢复" {
				t.Fatal(d, err)
			}
			if _, err := s.Series(-1); !errors.Is(err, missingSeries) {
				t.Fatalf("不存在的系列应当查询失败，实际为 %v", err)
			}
			if page, err := s.Configure(other); err != nil || page.Total != 0 || s.Settings().Database != other.Paths.Database {
				t.Fatal("任务结束后未能切库", page, err)
			}
		})
	}
}

func checkPausedTask(s *Service, id, phase string, other Setup) error {
	// The scan has inserted ehv:0 without committing. The batch has already
	// committed ehv:1, but has not started ehv:2.
	status, packed := "organized", 0
	if phase == "packing" {
		status, packed = "packed", 1
	}
	page, err := s.Search(1, "First", status)
	if err != nil || page.Total != 1 || page.Stats.Total != 2 || page.Stats.Packed != packed || len(page.Items) != 1 || page.Items[0].GID != "ehv:1" {
		return fmt.Errorf("搜索未返回已提交的状态 %+v %v", page, err)
	}
	d, err := s.Detail("ehv:1")
	if err != nil || d.Status != status || !d.SourceExists || d.Notes != "" {
		return fmt.Errorf("详情未返回已提交的状态 %+v %v", d, err)
	}
	tree, err := s.Tree()
	if err != nil || len(tree) != 2 || len(tree[0].Children) != 0 || len(tree[1].Children) != 2 {
		return fmt.Errorf("目录树不符合已提交的分组 %+v %v", tree, err)
	}
	_, save := s.SaveManga("ehv:1", MangaEdit{Notes: new("禁止写入")})
	_, pack := s.Pack("ehv:2")
	_, scan := s.StartScan()
	_, deep := s.StartDeepScan()
	_, target := s.StartTargetScan()
	_, localPreview := s.StartLocalPreview("busy")
	_, localApply := s.StartLocalApply("busy", "", nil)
	confirm := s.ConfirmSource(tasks.SourceCandidate{})
	_, configure := s.Configure(other)
	_, open := s.Open()
	resumed, err := s.Resume()
	if err != nil || resumed == nil || !resumed.Writable || resumed.Stats != page.Stats {
		return fmt.Errorf("重新打开窗口未恢复运行中的工作库 %+v %v", resumed, err)
	}
	for action, err := range map[string]error{"save": save, "pack": pack, "scan": scan, "deep scan": deep, "target scan": target, "local preview": localPreview, "local apply": localApply, "confirm source": confirm, "configure": configure, "open": open} {
		if !errors.Is(err, errRunning) {
			return fmt.Errorf("任务期间未拒绝 %s %v", action, err)
		}
	}
	if s.TaskSeen(id) {
		return errors.New("运行中的任务被标为已读")
	}
	return nil
}

func TestLocalApplyProgressAllowsBrowsingUncommittedBatch(t *testing.T) {
	root := t.TempDir()
	s := withDiagnostics(t, root)
	if _, err := s.Configure(Setup{Mode: "create", Paths: Paths{Database: filepath.Join(root, "work.db")}}); err != nil {
		t.Fatal(err)
	}
	src, err := s.SaveLocalSource(local.Source{Name: "private-source", Root: sampleBooks(t, 2)})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.StartLocalPreview(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.tasks.Wait()
	preview, err := s.LocalPreviewResult(id)
	if err != nil || len(preview.Items) != 2 {
		t.Fatal(preview, err)
	}
	choices := []LocalChoice{{Path: "1-Book1", Action: "import"}, {Path: "2-Book2", Action: "import"}}
	var rechecked, writing bool
	id, err = s.startTask("local_apply", func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		return s.applyLocal(db, p, src.ID, preview.Token, choices, s.preview.Load(), func(current, total int, message string) {
			report(current, total, message)
			if !strings.Contains(message, src.Name) {
				t.Errorf("进度缺少来源名称 %q", message)
			}
			if strings.Contains(message, "复核") && current > 0 && total == 2 {
				rechecked = true
			}
			if strings.Contains(message, "写入") && current == 1 && total == 2 {
				writing = true
				if page, err := s.List(1); err != nil || page.Total != 0 {
					t.Errorf("确认过程中读到了未提交的作品 %+v %v", page, err)
				}
				if _, err := s.StartScan(); !errors.Is(err, errRunning) {
					t.Errorf("允许启动其他任务 %v", err)
				}
				if _, err := s.Configure(Setup{}); !errors.Is(err, errRunning) {
					t.Errorf("允许更改工作库 %v", err)
				}
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s.tasks.Wait()
	if got, err := s.TaskProgress(id); err != nil || got.Status != "completed" || !rechecked || !writing {
		t.Fatal(got, err, rechecked, writing)
	}
	if page, err := s.List(1); err != nil || page.Total != 2 {
		t.Fatal(page, err)
	}
	log := string(readActivity(t, filepath.Join(s.activity.directory(), activeLog)))
	for _, private := range []string{src.Name, src.ID, src.Root, "Book1", preview.Token} {
		if strings.Contains(log, private) {
			t.Fatalf("日志泄露预览内容 %q", private)
		}
	}
	if !strings.Contains(log, "local_preview") || !strings.Contains(log, "local_apply") {
		t.Fatal("诊断日志缺少本地任务阶段")
	}
}

// Keep a live reader across the last commit. Its view must stay on the first
// book until it closes, then the writer can checkpoint and remove the WAL.
func holdWALSnapshot(t *testing.T, s *Service, release func(), finished <-chan struct{}) {
	t.Helper()
	_, err := readSnapshot(s, func(view sqliteReader) (struct{}, error) {
		check := func() {
			var count int
			if err := view.QueryRow("SELECT count(*) FROM manga WHERE status='packed'").Scan(&count); err != nil || count != 1 {
				t.Fatal("单次读取跨越了两个提交版本", count, err)
			}
		}
		check()
		release()
		select {
		case <-finished:
			check()
		case <-time.After(5 * time.Second):
			t.Fatal("WAL 读事务阻塞了提交")
		}
		return struct{}{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func checkNoSidecars(t *testing.T, path string) {
	t.Helper()
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			t.Fatalf("工作库残留 %s %v", suffix, err)
		}
	}
}
