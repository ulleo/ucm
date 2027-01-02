package library_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func rollbackRequest(t *testing.T, s *library.Service, target, key string) library.Setup {
	t.Helper()
	p := s.Settings()
	expected := p.Export
	p.Export = target
	req := library.Setup{Mode: "save", ExpectedExport: &expected, Paths: p}
	data, err := json.Marshal(map[string]string{"ehviewer_rollback_key": key})
	if err != nil || json.Unmarshal(data, &req) != nil {
		t.Fatal("不能传递回退意图")
	}
	return req
}

func TestEHExportRollbackChecksAtSave(t *testing.T) {
	for _, mode := range []string{"deleted", "interleaved", "same receipt path", "changed alias", "replaced", "other workspace", "normal"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := ehSetup(t)
			var a string
			if mode == "changed alias" {
				a = filepath.Join(t.TempDir(), "external.db")
				if err := os.Symlink(database(t, "CREATE TABLE downloads(gid)"), a); err != nil {
					t.Skip(err)
				}
				p := s.Settings()
				p.Export = a
				if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
					t.Fatal(err)
				}
			} else {
				a = applyExport(t, s, syntheticExport(t, 1)).Path
			}
			data := syntheticExport(t, 2)
			b := applyExport(t, s, data)
			h, err := s.EHHistory()
			if err != nil || h.Key == "" || h.Previous != a || s.PreviousEHExport() != a {
				t.Fatal(h, err)
			}
			switch mode {
			case "deleted":
				if err := os.Remove(a); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				data := readBytes(t, a)
				if err := os.Rename(a, a+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(a, data, 0600); err != nil {
					t.Fatal(err)
				}
			case "other workspace":
				other := library.Paths{Database: filepath.Join(filepath.Dir(s.Settings().Database), "other.db"), Download: t.TempDir(), Export: b.Path}
				if _, err := s.Configure(library.Setup{Mode: "create", Paths: other}); err != nil {
					t.Fatal(err)
				}
			case "interleaved":
				applyExport(t, s, syntheticExport(t, 3))
				if _, err := os.Stat(a); !os.IsNotExist(err) {
					t.Fatal("未复现 A 已经清理")
				}
			case "same receipt path":
				if got := applyExport(t, s, data); got.Path != b.Path {
					t.Fatal(got)
				}
			case "changed alias":
				if err := os.Remove(a); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(database(t, "CREATE TABLE downloads(gid)"), a); err != nil {
					t.Fatal(err)
				}
			}
			current, previous := s.Settings(), s.PreviousEHExport()
			state, err := s.EHHistory()
			if err != nil || state.Previous != previous {
				t.Fatal(err)
			}
			req := rollbackRequest(t, s, a, h.Key)
			if mode == "replaced" {
				req.Paths.Kavita = t.TempDir()
			}
			_, err = s.Configure(req)
			if mode == "normal" {
				if err != nil {
					t.Fatal(err)
				}
				s = reopenExport(t, s)
				if s.Settings().Export != a || s.PreviousEHExport() != b.Path {
					t.Fatal("重启后回退未生效")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "上一份") {
				t.Fatal("失效草稿仍可保存或未提示重选上一份", err)
			}
			s = reopenExport(t, s)
			if after, err := s.EHHistory(); err != nil || after != state || s.Settings() != current || s.PreviousEHExport() != previous {
				t.Fatal("拒绝回退后配置或历史变化", after, err)
			}
			if mode == "interleaved" {
				if previous != b.Path {
					t.Fatal("最新回退错误")
				}
				if _, err := s.Configure(rollbackRequest(t, s, b.Path, state.Key)); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "deleted" {
				// Explicitly picking or typing a missing timestamped path is
				// still a normal path edit, not an implicit rollback request.
				p := s.Settings()
				p.Export = a
				if _, err := s.Configure(library.Setup{Mode: "save", ExpectedExport: &current.Export, Paths: p}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
