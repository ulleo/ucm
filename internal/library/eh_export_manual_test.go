package library_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

// A normal path choice carries no explicit rollback intent.
func chooseExportManually(t *testing.T, s *library.Service, path string) {
	t.Helper()
	p := s.Settings()
	before := p.Export
	p.Export = path
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p, ExpectedExport: &before}); err != nil {
		t.Fatal(err)
	}
	if s.Settings() != p {
		t.Fatal("手选导出库修改了其他设置")
	}
}

func manualHistory(t *testing.T, s *library.Service) library.EHHistoryState {
	t.Helper()
	h, err := s.EHHistory()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestEHExportManualSameContentKeepsRollback(t *testing.T) {
	for _, when := range []string{"immediate", "restart"} {
		t.Run(when, func(t *testing.T) {
			s, _ := ehSetup(t)
			a := database(t, "CREATE TABLE downloads(gid); INSERT INTO downloads VALUES(1)")
			original := readBytes(t, a)
			chooseExportManually(t, s, a)
			b := applyExport(t, s, syntheticExport(t, 2))
			cdata := syntheticExport(t, 3)
			c := applyExport(t, s, cdata)
			before := manualHistory(t, s)
			if before.Previous != b.Path || before.Key == "" {
				t.Fatal(before)
			}
			chooseExportManually(t, s, a)
			if when == "restart" {
				s = reopenExport(t, s)
			}
			if _, err := s.Configure(rollbackRequest(t, s, b.Path, before.Key)); err == nil {
				t.Fatal("手选 A 后仍可使用旧回执回退到 B")
			}
			reuse := applyExport(t, s, original)
			h := manualHistory(t, s)
			_, bErr := os.Stat(b.Path)
			_, cErr := os.Stat(c.Path)
			if reuse.Path != a || reuse.Previous != c.Path || h.Previous != c.Path || h.Key == "" || cErr != nil {
				t.Fatalf("手选 A 后同内容同步，回执保留 C=%v，设置可回退 C=%v，B 存在=%v，C 存在=%v，A 字节不变=%v", reuse.Previous == c.Path, h.Previous == c.Path, bErr == nil, cErr == nil, bytes.Equal(readBytes(t, a), original))
			}
			if !bytes.Equal(original, readBytes(t, a)) || !bytes.Equal(cdata, readBytes(t, c.Path)) {
				t.Fatal("改写了 A 或 C")
			}
			s = reopenExport(t, s)
			repeat := applyExport(t, s, original)
			if repeat.Path != a || repeat.Previous != c.Path {
				t.Fatal("重复同步 A 挤掉了 C")
			}
			if _, err := s.Configure(rollbackRequest(t, s, c.Path, h.Key)); err == nil {
				t.Fatal("同路径新回执不得沿用旧回退确认")
			}
			if _, err := s.Configure(rollbackRequest(t, s, c.Path, manualHistory(t, s).Key)); err != nil {
				t.Fatal(err)
			}
			s = reopenExport(t, s)
			if s.Settings().Export != c.Path || s.PreviousEHExport() != a {
				t.Fatal("回退后应使用 C 并可回到 A")
			}
			if repeated := applyExport(t, s, cdata); repeated.Path != c.Path || repeated.Previous != a {
				t.Fatal("回退后同步 C 挤掉了 A")
			}
			if !bytes.Equal(original, readBytes(t, a)) {
				t.Fatal("外部 A 已被改写")
			}
		})
	}
}

func TestEHExportManualKeepsCleanupPending(t *testing.T) {
	for _, mode := range []string{"clear", "external"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := ehSetup(t)
			a := applyExport(t, s, syntheticExport(t, 1))
			bdata, cdata := syntheticExport(t, 2), syntheticExport(t, 3)
			b := applyExport(t, s, bdata)
			hold := a.Path + "-wal"
			if err := os.WriteFile(hold, []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
			c := applyExport(t, s, cdata)
			old := manualHistory(t, s)
			if old.Key == "" || !old.Pending || old.Previous != b.Path || c.Warning == "" {
				t.Fatal("未复现 A 清理受阻", old)
			}
			var path string
			var original []byte
			if mode == "external" {
				path = database(t, "CREATE TABLE downloads(gid); INSERT INTO downloads VALUES(4)")
				original = readBytes(t, path)
			}
			chooseExportManually(t, s, path)
			h := manualHistory(t, s)
			s = reopenExport(t, s)
			reopened := manualHistory(t, s)
			if !h.Pending || !reopened.Pending || reopened.Key == "" || reopened.Key == old.Key {
				t.Fatalf("原待清理=%v，手选后待清理=%v，重启后待清理=%v，重启后可重试=%v", old.Pending, h.Pending, reopened.Pending, reopened.Key != "")
			}
			if err := s.RetryEHHistory(reopened.Key); err == nil || !manualHistory(t, s).Pending {
				t.Fatal("原占用未解除不能宣告成功", err)
			}
			if err := os.Remove(hold); err != nil {
				t.Fatal(err)
			}
			if err := s.RetryEHHistory(old.Key); !errors.Is(err, library.ErrEHScope) {
				t.Fatal("旧入口未失效", err)
			}
			if _, err := os.Stat(a.Path); err != nil {
				t.Fatal("旧入口误删了 A", err)
			}
			if path != "" {
				if err := os.Rename(path, path+".offline"); err != nil {
					t.Fatal(err)
				}
				if err := s.RetryEHHistory(reopened.Key); err == nil || !manualHistory(t, s).Pending {
					t.Fatal("手选 D 暂时不可用时不能清理 A", err)
				}
				if err := os.Rename(path+".offline", path); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.RetryEHHistory(reopened.Key); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
				t.Fatal("未清理原先受阻的 A", err)
			}
			s = reopenExport(t, s)
			if s.Settings().Export != path || manualHistory(t, s).Pending || library.EHExportHistoryPending(s) {
				t.Fatal("重试不应改变当前配置，也不应留下过期提醒")
			}
			if !bytes.Equal(readBytes(t, b.Path), bdata) || !bytes.Equal(readBytes(t, c.Path), cdata) {
				t.Fatal("重试误清理了最近的 B 或 C")
			}
			if path != "" && !bytes.Equal(readBytes(t, path), original) {
				t.Fatal("外部 D 已被改写")
			}
		})
	}
}

func TestEHExportManualUnavailableRollback(t *testing.T) {
	s, _ := ehSetup(t)
	a := database(t, "CREATE TABLE downloads(gid); INSERT INTO downloads VALUES(1)")
	original := readBytes(t, a)
	chooseExportManually(t, s, a)
	bdata, cdata := syntheticExport(t, 2), syntheticExport(t, 3)
	b := applyExport(t, s, bdata)
	c := applyExport(t, s, cdata)
	chooseExportManually(t, s, a)
	hold := c.Path + "-wal"
	if err := os.WriteFile(hold, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	reused := applyExport(t, s, original)
	if reused.Path != a || reused.Warning == "" {
		t.Fatal("复用 A 时仍须提醒未核实的历史版本")
	}
	s = reopenExport(t, s)
	h := manualHistory(t, s)
	if h.Key == "" || !h.Pending || h.Previous == c.Path || s.PreviousEHExport() == c.Path {
		t.Fatal("不得提供暂时无法核实的 C，且提醒应在重启后保留", h)
	}
	if err := s.RetryEHHistory(h.Key); err == nil || !manualHistory(t, s).Pending {
		t.Fatal("尚未核实 C 时不应结束历史清理", err)
	}
	if !bytes.Equal(readBytes(t, b.Path), bdata) || !bytes.Equal(readBytes(t, c.Path), cdata) {
		t.Fatal("C 占用期间必须保留 B 和 C")
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	s = reopenExport(t, s)
	available := manualHistory(t, s)
	if available.Previous != c.Path {
		t.Fatal("解除占用后未恢复 C 回退入口", available)
	}
	if available.Pending {
		if err := s.RetryEHHistory(available.Key); err != nil {
			t.Fatal(err)
		}
	}
	if h := manualHistory(t, s); h.Pending || h.Previous != c.Path || s.Settings().Export != a {
		t.Fatal("清理后应继续使用 A，保留 C", h)
	}
	if !bytes.Equal(readBytes(t, a), original) || !bytes.Equal(readBytes(t, c.Path), cdata) {
		t.Fatal("外部 A 或回退 C 已被改写")
	}
}

func TestEHExportManualCleanupProtectsCurrent(t *testing.T) {
	for _, mode := range []string{"direct", "alias"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := ehSetup(t)
			adata, bdata, cdata := syntheticExport(t, 1), syntheticExport(t, 2), syntheticExport(t, 3)
			a := applyExport(t, s, adata)
			b := applyExport(t, s, bdata)
			hold := a.Path + "-wal"
			if err := os.WriteFile(hold, []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
			c := applyExport(t, s, cdata)
			old := manualHistory(t, s)
			if !old.Pending || old.Key == "" {
				t.Fatal("未复现 A 的清理障碍", old)
			}
			path := a.Path
			if mode == "alias" {
				path = filepath.Join(t.TempDir(), "selected.db")
				if err := os.Symlink(a.Path, path); err != nil {
					t.Skip(err)
				}
			}
			chooseExportManually(t, s, path)
			if err := os.Remove(hold); err != nil {
				t.Fatal(err)
			}
			s = reopenExport(t, s)
			if err := s.RetryEHHistory(old.Key); !errors.Is(err, library.ErrEHScope) {
				t.Fatal("迟到的清理操作未失效", err)
			}
			if h := manualHistory(t, s); h.Pending && h.Key != "" {
				// The path can still be flagged as a protected alias. A retry
				// must never reclaim the newly selected DB or either receipt.
				_ = s.RetryEHHistory(h.Key)
			}
			if s.Settings().Export != path || !bytes.Equal(readBytes(t, path), adata) ||
				!bytes.Equal(readBytes(t, b.Path), bdata) || !bytes.Equal(readBytes(t, c.Path), cdata) {
				t.Fatal("历史重试误清理了手选 A 或最近的 B、C")
			}
		})
	}
}

func TestEHExportManualHistoryOrder(t *testing.T) {
	for _, mode := range []string{"copy", "symlink", "cleared", "rolled back", "deleted", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := ehSetup(t)
			first, last := syntheticExport(t, 2), syntheticExport(t, 3)
			b := applyExport(t, s, first)
			c := applyExport(t, s, last)
			path := filepath.Join(t.TempDir(), "manual.db")
			data := last
			switch mode {
			case "rolled back":
				if _, err := s.Configure(rollbackRequest(t, s, b.Path, manualHistory(t, s).Key)); err != nil {
					t.Fatal(err)
				}
				chooseExportManually(t, s, "")
				data = syntheticExport(t, 4)
			case "deleted", "replaced":
				data = syntheticExport(t, 4)
				if err := os.Rename(c.Path, filepath.Join(filepath.Dir(c.Path), "moved.db")); err != nil {
					t.Fatal(err)
				}
				if mode == "replaced" {
					if err := os.WriteFile(c.Path, last, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			switch mode {
			case "cleared":
				path = ""
			case "symlink":
				if err := os.Symlink(c.Path, path); err != nil {
					t.Skip(err)
				}
			default:
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			chooseExportManually(t, s, path)
			s = reopenExport(t, s)
			if mode == "rolled back" && manualHistory(t, s).Previous != b.Path {
				t.Fatal("离开回退版本后重启应记得最近用过 B")
			}
			for range 2 {
				r := applyExport(t, s, data)
				s = reopenExport(t, s)
				h := manualHistory(t, s)
				if path != "" && r.Path != path || r.Previous != b.Path || h.Previous != b.Path ||
					h.Pending != (mode == "replaced") || (r.Warning != "") != h.Pending {
					t.Fatalf("回退与清理须保留 B，回执 %v，历史 %v", r, h)
				}
				path = r.Path
			}
			if !bytes.Equal(readBytes(t, path), data) || !bytes.Equal(readBytes(t, b.Path), first) {
				t.Fatal("当前或回退版本已改变")
			}
			if mode == "symlink" || mode == "replaced" {
				if !bytes.Equal(readBytes(t, c.Path), last) {
					t.Fatal("链接目标和被替换的文件必须保留")
				}
			} else if _, err := os.Stat(c.Path); !os.IsNotExist(err) {
				t.Fatal("仅保留一个不同的有效历史版本", err)
			}
		})
	}
}

func TestEHExportManualDuplicateOfExternalRollback(t *testing.T) {
	s, _ := ehSetup(t)
	a := database(t, "CREATE TABLE downloads(gid, payload); INSERT INTO downloads VALUES(1,zeroblob(32768))")
	original := readBytes(t, a)
	chooseExportManually(t, s, a)
	b := applyExport(t, s, syntheticExport(t, 2))
	if _, err := s.Configure(rollbackRequest(t, s, a, manualHistory(t, s).Key)); err != nil {
		t.Fatal(err)
	}
	duplicate := filepath.Join(t.TempDir(), "copy.db")
	if err := os.WriteFile(duplicate, original, 0600); err != nil {
		t.Fatal(err)
	}
	chooseExportManually(t, s, duplicate)
	s = reopenExport(t, s)
	// Detach the enclosing volume without changing the file's version.
	volume := filepath.Dir(a)
	if err := os.Rename(volume, volume+".offline"); err != nil {
		t.Fatal(err)
	}
	scope, err := library.EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := library.BeginEH(s, scope.ID, ehBatch); err != nil {
		t.Fatal(err)
	}
	meta := exportMeta(original)
	r, receiveErr := library.ReceiveEHExport(t.Context(), s, scope, ehBatch, meta, nil, bytes.NewReader(original), t.Context().Err)
	if err := library.CleanupEHExport(s, scope, ehBatch, meta); err != nil {
		t.Fatal(err)
	}
	library.EndEH(s, ehBatch)
	if !errors.Is(receiveErr, library.ErrEHExportUnavailable) || r.Path != "" || s.Settings().Export != duplicate || !manualHistory(t, s).Pending {
		t.Fatal("无法核实是否为同一份历史时不应切换回执", receiveErr)
	}
	if err := os.Rename(volume+".offline", volume); err != nil {
		t.Fatal(err)
	}
	reused := applyExport(t, s, original)
	if reused.Path != duplicate || reused.Previous != b.Path || manualHistory(t, s).Previous != b.Path {
		t.Fatal("内容相同的外部导出库挤掉了可回退的 B")
	}
	if !bytes.Equal(original, readBytes(t, a)) || !bytes.Equal(original, readBytes(t, duplicate)) {
		t.Fatal("外部导出库发生变化")
	}
}
