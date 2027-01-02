package library

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Model a receipt issued before external rollback candidates went through
// the scanner. The historical path and version are real, not stale.
func TestEHExportHistoryChecksExternalVersionOnce(t *testing.T) {
	for _, tc := range []struct {
		table string
		valid bool
	}{{"downloads", true}, {"unrelated", false}} {
		t.Run(tc.table, func(t *testing.T) {
			dir := t.TempDir()
			makeDB := func(name, table string) string {
				t.Helper()
				path := filepath.Join(dir, name+".db")
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("CREATE TABLE " + table + "(gid)"); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				return path
			}
			x := makeDB("external", tc.table)
			p := Paths{Database: filepath.Join(dir, "work.db"), Download: t.TempDir(), Export: makeDB("current", "downloads")}
			s := NewDesktop(nil, filepath.Join(dir, "desktop.yaml"))
			if _, err := s.Configure(Setup{Mode: "create", Paths: p}); err != nil {
				t.Fatal(err)
			}
			scope, err := EHSource(s)
			if err != nil {
				t.Fatal(err)
			}
			r := ehExportRecord{Key: "legacy", EHExportReceipt: EHExportReceipt{Scope: scope, Path: p.Export, Previous: x}}
			if r.Rollback, err = exportInputStamp(x); err != nil {
				t.Fatal(err)
			}
			if r.Published, err = exportInputStamp(p.Export); err != nil {
				t.Fatal(err)
			}
			if err := Write(s, func(tx *sql.Tx, _ Paths) error { return setLocalConfig(tx, ehExportKey, r) }); err != nil {
				t.Fatal(err)
			}
			oldKey := s.historyKey(r, x)
			first, err := s.EHHistory()
			check := s.ehExportCheck.Load()
			if err != nil || check == nil || check.valid != tc.valid || (first.Previous == x) != tc.valid {
				t.Fatal("回退资格与读取结果不一致", first, err)
			}
			for range 20 {
				if h, err := s.EHHistory(); err != nil || h != first || check != s.ehExportCheck.Load() {
					t.Fatal("详情重复解析未变化的外部文件", h, err)
				}
			}
			if err := os.WriteFile(x+"-wal", []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
			if h, err := s.EHHistory(); err != nil || !h.Pending || h.Previous != "" {
				t.Fatal("不能用缓存绕过临时占用检查", h, err)
			}
			if err := os.Remove(x + "-wal"); err != nil {
				t.Fatal(err)
			}
			if h, err := s.EHHistory(); err != nil || h != first {
				t.Fatal("占用解除后未恢复原判断", h, err)
			}
			if !tc.valid {
				checkLegacyPending(t, s, r)
			}
			p.Export = x
			_, err = s.Configure(Setup{Mode: "save", Paths: p, RollbackKey: &oldKey, ExpectedExport: &r.Path})
			if tc.valid && err != nil || !tc.valid && !errors.Is(err, errEHRollback) {
				t.Fatal("旧回退操作未复核可用性", err)
			}
		})
	}
}

func checkLegacyPending(t *testing.T, s *Service, r ehExportRecord) {
	t.Helper()
	meta := EHExport{Bytes: r.Published.Bytes, SHA256: ehDigest("repeat")}
	repeat := func() (ehRollbackPlan, error) {
		return planRollback(t.Context(), s, r.Scope, r.Path, r.Published, true, meta)
	}
	if plan, err := repeat(); err != nil || plan.previous != "" {
		t.Fatal("重复同步不能重新启用无效历史", plan.previous, err)
	}
	// A local copy from before the legacy receipt is still pending. Its
	// age alone cannot establish that another usable version replaced it.
	dir, err := exportDirectory(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ehDigest("older")+".db")
	data, err := os.ReadFile(r.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	owned, err := exportStamp(path)
	if err != nil {
		t.Fatal(err)
	}
	owned.DatabaseID = r.Scope.DatabaseID
	_, owned.DirectoryID = viewerLocation(dir, true, nil)
	if owned.SHA256, err = hashExportFile(t.Context(), path, owned); err != nil {
		t.Fatal(err)
	}
	if err := s.rememberPublished(ehExportRecord{EHExportReceipt: EHExportReceipt{Path: path}, Published: owned}); err != nil {
		t.Fatal(err)
	}
	h, err := s.EHHistory()
	if err != nil || !h.Pending || h.Previous != "" || !errors.Is(s.RetryEHHistory(h.Key), errExportHistory) {
		t.Fatal("不可凭无效的旧回执清理待核实的副本", h, err)
	}
	if _, err := repeat(); !errors.Is(err, ErrEHExportUnavailable) || !owned.matches(path) {
		t.Fatal("重复同步不可挤掉待核实的副本", err)
	}
}
