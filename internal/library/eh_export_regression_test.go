package library_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ulleo/ucm/internal/library"
)

func TestEHExportUnverifiableCurrentKeepsHistory(t *testing.T) {
	s, _ := ehSetup(t)
	a := applyExport(t, s, syntheticExport(t, 1))
	bdata := syntheticExport(t, 2)
	b := applyExport(t, s, bdata)
	if err := os.WriteFile(b.Path+"-wal", []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	s = reopenExport(t, s)
	scope, err := library.EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	batch := uuid.NewString()
	if err := library.BeginEH(s, scope.ID, batch); err != nil {
		t.Fatal(err)
	}
	meta := exportMeta(bdata)
	r, receiveErr := library.ReceiveEHExport(t.Context(), s, scope, batch, meta, nil, bytes.NewReader(bdata), t.Context().Err)
	if err := library.CleanupEHExport(s, scope, batch, meta); err != nil {
		t.Fatal(err)
	}
	library.EndEH(s, batch)
	if receiveErr == nil || errors.Is(receiveErr, library.ErrEHExportInvalid) || r.Scope.ID != "" ||
		s.Settings().Export != b.Path || s.PreviousEHExport() != a.Path {
		t.Fatal("当前副本存在未核实日志时挤掉了 A", receiveErr, r.Path, r.Previous, s.PreviousEHExport())
	}
	s = reopenExport(t, s)
	if err := os.Remove(b.Path + "-wal"); err != nil {
		t.Fatal(err)
	}
	if err := library.RetryEHExportCleanup(s, b.Scope); err != nil {
		t.Fatal(err)
	}
	repeated := applyExport(t, s, bdata)
	if repeated.Path != b.Path || repeated.Previous != a.Path || s.PreviousEHExport() != a.Path {
		t.Fatal(repeated)
	}
	if err := os.Remove(b.Path); err != nil {
		t.Fatal(err)
	}
	replacement := applyExport(t, s, bdata)
	if replacement.Previous != a.Path || s.PreviousEHExport() != a.Path {
		t.Fatal("用户已删除的 B 不可作为回退目标", replacement)
	}
}

func TestEHExportExternalSymlinkRollback(t *testing.T) {
	s, _ := ehSetup(t)
	original := database(t, "CREATE TABLE downloads(gid)")
	alias := filepath.Join(t.TempDir(), "selected.db")
	if err := os.Symlink(original, alias); err != nil {
		t.Skip(err)
	}
	p := s.Settings()
	p.Export = alias
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	a := applyExport(t, s, syntheticExport(t, 1))
	s = reopenExport(t, s)
	if a.Previous != alias || s.PreviousEHExport() != alias {
		t.Fatal("旧软链接不能回退", a.Previous, s.PreviousEHExport())
	}
	for _, path := range []string{alias, original} {
		if err := os.WriteFile(path+"-wal", []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		if s.PreviousEHExport() != "" {
			t.Fatal("软链接或实际目标有日志时仍允许回退")
		}
		if err := os.Remove(path + "-wal"); err != nil {
			t.Fatal(err)
		}
		if s.PreviousEHExport() != alias {
			t.Fatal("日志移除后未恢复回退入口")
		}
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(database(t, "CREATE TABLE downloads(gid)"), alias); err != nil {
		t.Fatal(err)
	}
	if s.PreviousEHExport() != "" {
		t.Fatal("链接改指后不能沿用旧回退路径")
	}
}

func TestEHExportReusePinsManagedDirectory(t *testing.T) {
	s, _ := ehSetup(t)
	a := applyExport(t, s, syntheticExport(t, 1))
	data := syntheticExport(t, 2)
	b := applyExport(t, s, data)
	applyExport(t, s, data)
	s = reopenExport(t, s)
	dir := filepath.Dir(b.Path)
	if err := os.Rename(dir, dir+".offline"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	scope, err := library.EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	batch := uuid.NewString()
	if err := library.BeginEH(s, scope.ID, batch); err != nil {
		t.Fatal(err)
	}
	meta := exportMeta(data)
	r, receiveErr := library.ReceiveEHExport(t.Context(), s, scope, batch, meta, nil, bytes.NewReader(data), t.Context().Err)
	if err := library.CleanupEHExport(s, scope, batch, meta); err != nil {
		t.Fatal(err)
	}
	library.EndEH(s, batch)
	if !errors.Is(receiveErr, library.ErrEHExportUnavailable) || r.Scope.ID != "" || s.Settings().Export != b.Path {
		t.Fatal("相同 DB 复用后丢失目录绑定", r, receiveErr)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".offline", dir); err != nil {
		t.Fatal(err)
	}
	if s.PreviousEHExport() != a.Path {
		t.Fatal("原目录恢复后历史不可用")
	}
}

func TestEHExportHistoryIndependentOfLastBatch(t *testing.T) {
	s, _ := ehSetup(t)
	if h, err := s.EHHistory(); err != nil || h.Pending {
		t.Fatal("没有归属记录不应出现待清理状态", h, err)
	}
	p := s.Settings()
	a := applyExport(t, s, syntheticExport(t, 1))
	applyExport(t, s, syntheticExport(t, 2))
	if err := os.WriteFile(a.Path+"-wal", []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	c := applyExport(t, s, syntheticExport(t, 3))
	if c.Warning == "" {
		t.Fatal("未记录清理障碍")
	}
	stale, err := s.EHHistory()
	if err != nil || !stale.Pending || stale.Key == "" {
		t.Fatal(stale, err)
	}
	if err := s.RetryEHHistory(stale.Key); err == nil {
		t.Fatal("占用未解除时不可返回成功")
	}
	// A same-content batch has a new receipt even when the path is unchanged.
	applyExport(t, s, readBytes(t, c.Path))
	if err := s.RetryEHHistory(stale.Key); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("旧回执仍能执行清理", err)
	}
	old, _ := s.EHHistory()
	q := library.Paths{Database: filepath.Join(t.TempDir(), "other.db"), Download: t.TempDir()}
	if _, err := s.Configure(library.Setup{Mode: "create", Paths: q}); err != nil {
		t.Fatal(err)
	}
	other := applyExport(t, s, syntheticExport(t, 4))
	otherState, err := s.EHHistory()
	if err != nil || otherState.Pending || otherState.Key == old.Key {
		t.Fatal(otherState, err)
	}
	if err := s.RetryEHHistory(old.Key); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("跨库重试未拒绝", err)
	}
	if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: p.Database}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(a.Path + "-wal"); err != nil {
		t.Fatal(err)
	}
	if err := library.RetryEHExportCleanup(s, other.Scope); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("最近批次不属于当前库", err)
	}
	s = reopenExport(t, s)
	if err := s.RetryEHHistory(old.Key); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("切换后旧窗口仍能执行清理", err)
	}
	if err := s.RetryEHHistory(otherState.Key); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("乙库窗口可操作甲库", err)
	}
	h, err := s.EHHistory()
	if err != nil || !h.Pending || h.Key == "" {
		t.Fatal(h, err)
	}
	if err := s.RetryEHHistory(h.Key); err != nil {
		t.Fatal(err)
	}
	if got, err := s.EHHistory(); err != nil || got.Pending || library.EHExportHistoryPending(s) {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
		t.Fatal("阻碍解除后甲库未清理", err)
	}
	if _, err := os.Stat(other.Path); err != nil || s.Settings().Export != c.Path {
		t.Fatal("乙库文件或甲库配置被改变", err)
	}
}

func TestEHExportScanPreservesOmittedColumns(t *testing.T) {
	for _, tc := range []struct {
		name, script, category string
		token                  bool
	}{
		{"minimal", "CREATE TABLE downloads(gid,title); INSERT INTO downloads VALUES(1,'更新')", "Manga", true},
		{"split", "CREATE TABLE downloads(gid,title); INSERT INTO downloads VALUES(1,'更新'); CREATE TABLE galleries(gid,category); INSERT INTO galleries VALUES(1,1)", "Doujinshi", true},
		{"split-empty", "CREATE TABLE downloads(gid,title); INSERT INTO downloads VALUES(1,'更新'); CREATE TABLE galleries(gid,token); INSERT INTO galleries VALUES(1,NULL)", "Manga", false},
		{"full-null", "CREATE TABLE downloads(gid,title,token,category,title_jpn,simple_language); INSERT INTO downloads VALUES(1,'更新',NULL,NULL,NULL,NULL)", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, scope := ehSetup(t)
			folder := filepath.Join(scope.Download, "1")
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			seedScanRows(t, s, "INSERT INTO manga(gid,title,token,category,status,source_path,created_at,updated_at) VALUES('ehv:1','已有','0123456789','Manga','pending',?,'2026-01-01','2026-01-01')", folder)
			applyExport(t, s, readBytes(t, database(t, tc.script)))
			for range 2 {
				if got := scan(t, s); got.Status != "completed" {
					t.Fatal(got)
				}
				d, err := s.Detail("ehv:1")
				if err != nil || d.Title != "更新" || d.Category != tc.category || d.HasToken != tc.token {
					t.Fatal("快速扫描错误地改写原有字段", d.Category, d.HasToken, err)
				}
			}
			got := fetchTags(t, s, []string{"ehv:1"})
			if got.Result.Skipped != 1 || !strings.Contains(strings.Join(got.Result.Warnings, " "), "令牌") {
				t.Fatal(got.Result)
			}
			d, err := s.Detail("ehv:1")
			if err != nil || d.Category != tc.category || d.HasToken != tc.token {
				t.Fatal(d, err)
			}
		})
	}
}
