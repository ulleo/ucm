package library_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
	"go.yaml.in/yaml/v4"
)

type onEHRead struct {
	*bytes.Reader
	first func()
}

func (r *onEHRead) Read(p []byte) (int, error) {
	if r.first != nil {
		r.first()
		r.first = nil
	}
	return r.Reader.Read(p)
}

func TestEHStageReservedAgainstSourceChanges(t *testing.T) {
	for _, when := range []string{"upload", "pending cleanup"} {
		for _, change := range []string{"add", "redirect", "alias", "download"} {
			t.Run(when+"/"+change, func(t *testing.T) {
				root := t.TempDir()
				parent := t.TempDir()
				dest := filepath.Join(parent, "download")
				if err := os.Mkdir(dest, 0700); err != nil {
					t.Fatal(err)
				}
				p := library.Paths{Database: filepath.Join(root, "work.db"), Download: dest}
				s := scanLibrary(t, p)
				src := local.Source{Name: "合成来源", Root: t.TempDir()}
				if change == "redirect" {
					var err error
					src, err = s.SaveLocalSource(src)
					if err != nil {
						t.Fatal(err)
					}
				}
				src.Root = parent
				if change == "alias" {
					src.Root = filepath.Join(t.TempDir(), "alias")
					if err := os.Symlink(parent, src.Root); err != nil {
						t.Skip(err)
					}
				}
				scope, err := library.EHSource(s)
				if err != nil {
					t.Fatal(err)
				}
				ehBegin(t, s, scope)
				var tried bool
				changeRoot := func() {
					tried = true
					var err error
					if change == "download" {
						replacement := p
						replacement.Download = parent
						_, err = s.Configure(library.Setup{Mode: "save", Paths: replacement})
					} else {
						_, err = s.SaveLocalSource(src)
					}
					if err == nil {
						t.Error("暂存目录仍在使用时允许了重叠来源")
					}
				}
				body := &onEHRead{Reader: ehZip(t, "84/1.jpg")}
				if when == "upload" {
					body.first = changeRoot
				}
				err = library.ReceiveEH(t.Context(), s, scope, ehBatch, ehNew("84"), body, t.Context().Err)
				if when == "pending cleanup" {
					changeRoot()
				}
				if !tried || err != nil {
					t.Fatal("拒绝冲突配置不应干扰已获授权的接收", err)
				}
				ehClean(t, s, scope, "84")
				library.EndEH(s, ehBatch)
				if _, err := s.SaveLocalSource(src); err != nil {
					t.Fatal("清理结束后未释放暂存范围", err)
				}
			})
		}
	}
}

func TestEHReadOnlySwitchPreservesLegacyProfile(t *testing.T) {
	for _, name := range []string{"no batch", "active", "saved"} {
		active := name != "no batch"
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			p := library.Paths{Database: filepath.Join(root, "old.db"), Download: t.TempDir(), Kavita: t.TempDir(),
				Export: filepath.Join(t.TempDir(), "export.db"), DisableWebP: true, Network: library.Network{Delay: 1.25, Cookie: "test"}}
			old := scanLibrary(t, p)
			editPack(t, old, "DELETE FROM config WHERE key='desktop.workspace_settings'")
			profile := filepath.Join(root, "profile", "desktop.yaml")
			data, err := yaml.Marshal(map[string]any{"desktop": true, "paths": p, "future_key": "keep-me"})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(profile, data, 0600); err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(t.TempDir(), "other.db")
			scanLibrary(t, library.Paths{Database: other})
			s := library.NewDesktop(func() (string, error) { return other, nil }, profile)
			v, err := library.NewViewer(s, filepath.Join(root, "viewer"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Resume(); err != nil || s.Settings() != p {
				t.Fatal("无法加载旧设置", err)
			}
			before := readBytes(t, p.Database)
			scope, err := library.EHSource(s)
			if err != nil {
				t.Fatal(err)
			}
			if name == "active" {
				ehBegin(t, s, scope)
			} else if name == "saved" {
				if err := v.SaveEHSync(0, map[string]string{"batch": ehBatch}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Open(); err != nil {
				t.Fatal(err)
			}
			after := readBytes(t, profile)
			if !active && !bytes.Equal(data, after) {
				t.Error("无同步记录时只读切库改写了配置")
			}
			if !bytes.Contains(after, []byte("keep-me")) {
				t.Error("丢弃其他旧版设置")
			}
			if _, err := s.Resume(); err != nil {
				t.Fatal(err)
			}
			afterBrowse, err := library.EHSource(s)
			if err != nil {
				t.Fatal(err)
			}
			next := desktop(t, root)
			if _, err := next.Resume(); err != nil || next.Settings() != p || !bytes.Equal(before, readBytes(t, p.Database)) {
				t.Fatal("重开原库后丢失旧配置或改写原库", err)
			}
			if reopened, err := library.EHSource(next); err != nil || reopened.ID != afterBrowse.ID {
				t.Fatal("切回后新授权无法跨重启", err)
			}
			if active && library.BeginEH(next, scope.ID, ehBatch) == nil {
				t.Fatal("只读切库后旧授权复活")
			}
		})
	}
}

func TestEHHistoryWritePreservesLegacyProfile(t *testing.T) {
	root := t.TempDir()
	p := library.Paths{Database: filepath.Join(root, "old.db"), Download: t.TempDir(), Kavita: t.TempDir(),
		DisableWebP: true, Network: library.Network{Delay: 1.25}}
	old := scanLibrary(t, p)
	if _, err := old.SaveLocalSource(local.Source{Name: "本地来源", Root: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	editPack(t, old, "DELETE FROM config WHERE key='desktop.workspace_settings'")
	profile := filepath.Join(root, "profile", "desktop.yaml")
	data, err := yaml.Marshal(map[string]any{"desktop": true, "paths": p, "future_key": "keep-me"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profile, data, 0600); err != nil {
		t.Fatal(err)
	}
	s := desktop(t, root)
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	scope, err := library.EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	ehBegin(t, s, scope)
	if err := library.ReceiveEH(t.Context(), s, scope, ehBatch, ehNew("84"), ehZip(t, "84/1.jpg"), t.Context().Err); err != nil {
		t.Fatal(err)
	}
	ehClean(t, s, scope, "84")
	next := desktop(t, root)
	if _, err := next.Resume(); err != nil || next.Settings() != p || !bytes.Contains(readBytes(t, profile), []byte("keep-me")) {
		t.Fatal("保存历史来源时覆盖了旧工作库配置", err)
	}
}

func TestEHHistoricalLocalRootCannotBecomeDownload(t *testing.T) {
	for _, mode := range []string{"same", "alias", "old-profile", "old-profile-mixed"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			localRoot := t.TempDir()
			if err := os.WriteFile(filepath.Join(localRoot, "001.jpg"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			dest := localRoot
			if mode == "alias" {
				dest = filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(localRoot, dest); err != nil {
					t.Skip(err)
				}
			}
			a := library.Paths{Database: filepath.Join(root, "A.db")}
			s := scanLibrary(t, a)
			if _, err := s.SaveLocalSource(local.Source{Name: "原本", Root: localRoot}); err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(root, "viewer")
			if _, err := library.NewViewer(s, folder); err != nil {
				t.Fatal(err)
			}
			legacy := func() {
				t.Helper()
				profile := filepath.Join(root, "profile", "desktop.yaml")
				var yamlMap map[string]any
				if err := yaml.Unmarshal(readBytes(t, profile), &yamlMap); err != nil {
					t.Fatal(err)
				}
				delete(yamlMap, "protected_local_roots")
				data, err := yaml.Marshal(yamlMap)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(profile, data, 0600); err != nil {
					t.Fatal(err)
				}
				s = desktop(t, root)
				if _, err := library.NewViewer(s, folder); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "old-profile" {
				legacy()
			}
			if _, err := s.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(root, "B.db"), Download: dest}}); err != nil {
				t.Fatal(err)
			}
			if mode == "old-profile-mixed" {
				legacy()
				if _, err := s.Resume(); err != nil {
					t.Fatal(err)
				}
			}
			check := func() {
				t.Helper()
				if scope, err := library.EHSource(s); err == nil {
					t.Error("历史本地来源被识别为可接收")
					if err := library.BeginEH(s, scope.ID, ehBatch); err == nil {
						if err := library.ReceiveEH(t.Context(), s, scope, ehBatch, ehNew("84"), ehZip(t, "84/1.jpg"), t.Context().Err); err == nil {
							t.Error("历史来源被追加")
						}
						ehClean(t, s, scope, "84")
					}
				}
				if entries, err := os.ReadDir(localRoot); err != nil || len(entries) != 1 {
					t.Error("本地来源已修改", err)
				}
			}
			check()
			s = desktop(t, root)
			if _, err := library.NewViewer(s, folder); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Resume(); err != nil {
				t.Fatal(err)
			}
			check()
		})
	}
}

func TestEHPreviewSkipsKnownPageGaps(t *testing.T) {
	s, scope := ehSetup(t)
	for gid, names := range map[string][]string{
		"1": {"001.jpg", "003.png"}, "2": {"0.png", "01.jpg", "02.jpg"}, "3": {"01.jpg", "1.jpg"},
		"4": {"01.jpg", "illustration.jpg"}, "5": {"1.jpg", "3.jpg"}, "6": {"1.jpg", "3.jpg"}, "7": {"2.jpg"},
		"8": {"-1.jpg", "1.jpg"}, "9": {"202501010001.jpg"},
	} {
		dir := filepath.Join(scope.Download, gid)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("page"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	seedScanRows(t, s, `INSERT INTO manga(gid,title,source_path,status,packed_path,created_at,updated_at)
		VALUES ('ehv:5','已有',?,'pending',NULL,'old','old'),('ehv:6','已打包',?,'packed','6.cbz','old','old')`, filepath.Join(scope.Download, "5"), filepath.Join(scope.Download, "6"))
	if err := os.WriteFile(filepath.Join(s.Settings().Kavita, "6.cbz"), []byte("archive"), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := library.PreviewEH(s, scope.ID, []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range preview {
		if m.GID == "2" || m.GID == "4" || m.GID == "9" {
			if m.Kind != "register" {
				t.Error(m)
			}
		} else if m.Kind != "skip" || !strings.Contains(m.Reason, "页码") {
			t.Error(m)
		}
	}
}

func TestEHReservedThroughCleanupFailureAndSourceRecheck(t *testing.T) {
	root := t.TempDir()
	parent := t.TempDir()
	dest := filepath.Join(parent, "download")
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	s := scanLibrary(t, library.Paths{Database: filepath.Join(root, "work.db"), Download: dest})
	scope, err := library.EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	ehBegin(t, s, scope)
	if err := library.ReceiveEH(t.Context(), s, scope, ehBatch, ehNew("91"), ehZip(t, "91/1.jpg"), t.Context().Err); err != nil {
		t.Fatal(err)
	}
	found, err := filepath.Glob(filepath.Join(parent, ".ucm-eh-*"))
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	foreign := filepath.Join(found[0], "foreign")
	if err := os.WriteFile(foreign, []byte("unowned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := library.CleanupEH(s, scope, ehBatch, "91"); err == nil {
		t.Fatal("未知文件未阻止清理")
	}
	library.EndEH(s, ehBatch)
	src := local.Source{Name: "新增来源", Root: parent}
	if _, err := s.SaveLocalSource(src); err == nil {
		t.Fatal("清理失败后提前释放暂存范围")
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	// A fresh process might have configured a new source before it loads
	// the interrupted batch. Its protected paths take priority over cleanup.
	next := desktop(t, root)
	if _, err := next.Resume(); err != nil {
		t.Fatal(err)
	}
	if _, err := next.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	before := readBytes(t, filepath.Join(found[0], "received.zip"))
	if err := library.CleanupEH(next, scope, ehBatch, "91"); err == nil {
		t.Fatal("重启清理触及新来源")
	}
	if !bytes.Equal(before, readBytes(t, filepath.Join(found[0], "received.zip"))) {
		t.Fatal("重启清理改写受保护文件")
	}
}

func TestEHHistoricalLocalRoleSurvivesBackup(t *testing.T) {
	root := t.TempDir()
	origin := t.TempDir()
	s := scanLibrary(t, library.Paths{Database: filepath.Join(root, "A.db")})
	if _, err := s.SaveLocalSource(local.Source{Root: origin, Name: "曾用来源"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(root, "B.db"), Download: origin}}); err != nil {
		t.Fatal(err)
	}
	file := exportWorkspace(t, s)
	host := t.TempDir()
	dst := desktop(t, host)
	if _, err := dst.Resume(); err != nil {
		t.Fatal(err)
	}
	preview, err := dst.PreviewBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dst.ImportBackup(file, preview.Fingerprint, preview.Paths); err != nil {
		t.Fatal(err)
	}
	next := desktop(t, host)
	if _, err := library.NewViewer(next, filepath.Join(host, "viewer")); err != nil {
		t.Fatal(err)
	}
	if _, err := next.Resume(); err != nil {
		t.Fatal(err)
	}
	if _, err := library.EHSource(next); err == nil {
		t.Fatal("恢复后丢失来源角色")
	}
}

func TestEHRejectUploadedPageGap(t *testing.T) {
	s, scope := ehSetup(t)
	ehBegin(t, s, scope)
	item := ehNew("13")
	item.Files, item.Bytes = 2, 8
	err := library.ReceiveEH(t.Context(), s, scope, ehBatch, item, ehZip(t, "13/001.jpg", "13/003.jpg"), t.Context().Err)
	if err == nil || !strings.Contains(err.Error(), "页码") {
		t.Fatal("未拒绝缺页接收包", err)
	}
	ehClean(t, s, scope, "13")
	if entries, err := os.ReadDir(scope.Download); err != nil || len(entries) > 0 {
		t.Fatal(entries, err)
	}
}

func TestEHExportLegacySettingsAndReturnToSamePath(t *testing.T) {
	root := t.TempDir()
	oldPath := database(t, "CREATE TABLE downloads(gid,title); INSERT INTO downloads VALUES(1,'旧')")
	p := library.Paths{Database: filepath.Join(root, "legacy.db"), Download: t.TempDir(), Export: oldPath, Kavita: t.TempDir(), DisableWebP: true, Network: library.Network{Delay: 1.25, Cookie: "test"}}
	old := scanLibrary(t, p)
	editPack(t, old, "DELETE FROM config WHERE key='desktop.workspace_settings'")
	profile := filepath.Join(root, "profile", "desktop.yaml")
	data, err := yaml.Marshal(map[string]any{"desktop": true, "paths": p, "future_key": "keep-me"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profile, data, 0600); err != nil {
		t.Fatal(err)
	}
	s := desktop(t, root)
	if _, err := s.Resume(); err != nil || s.Settings() != p {
		t.Fatal(err)
	}
	receipt := applyExport(t, s, syntheticExport(t, 2))
	p.Export = receipt.Path
	if s.Settings() != p || s.PreviousEHExport() != oldPath {
		t.Fatal("更新影响了其他工作库设置")
	}
	if !strings.Contains(string(readBytes(t, profile)), "keep-me") {
		t.Fatal("旧版配置被覆盖")
	}
	s.ServiceShutdown()
	s = desktop(t, root)
	if _, err := s.Resume(); err != nil || s.Settings() != p || s.PreviousEHExport() != oldPath {
		t.Fatal("重启后没有恢复切换", err)
	}
	if err := library.VerifyEHSource(s, receipt.Scope); err != nil {
		t.Fatal(err)
	}
	stale := p
	stale.Export = oldPath
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: stale, ExpectedExport: &oldPath}); err == nil || s.Settings() != p {
		t.Fatal("旧设置覆盖了刚完成的切换")
	}
	for _, paths := range []library.Paths{stale, p} {
		if _, err := s.Configure(library.Setup{Mode: "save", Paths: paths}); err != nil {
			t.Fatal(err)
		}
	}
	s.ServiceShutdown()
	s = desktop(t, root)
	if _, err := s.Resume(); err != nil || s.Settings() != p {
		t.Fatal(err)
	}
	if err := library.VerifyEHSource(s, receipt.Scope); err != library.ErrEHScope {
		t.Fatal("手动切回同一路径复用了旧授权", err)
	}
}
