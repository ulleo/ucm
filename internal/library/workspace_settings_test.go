package library_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"go.yaml.in/yaml/v4"
)

func TestWorkspaceSettingsFollowDatabaseAndCredentialsStayOnHost(t *testing.T) {
	root := t.TempDir()
	s := desktop(t, root)
	a := library.Paths{
		Database: filepath.Join(root, "first.db"), Download: filepath.Join(root, "download"),
		Export: filepath.Join(root, "export.db"), Kavita: filepath.Join(root, "books"),
		Translations: filepath.Join(root, "translations.json"), DisableWebP: true,
		Network: library.Network{Cookie: "private-cookie", Proxy: "http://localhost:7890", Delay: 2.25},
	}
	if _, err := s.Configure(library.Setup{Mode: "create", Paths: a}); err != nil {
		t.Fatal(err)
	}
	profile := readBytes(t, filepath.Join(root, "profile", "desktop.yaml"))
	for _, key := range []string{"ehviewer_download:", "ehviewer_database:", "kavita_library:", "translations:", "disable_webp:", "delay:"} {
		if bytes.Contains(profile, []byte(key)) {
			t.Fatalf("本机设置仍保存工作库字段 %s", key)
		}
	}
	first := readBytes(t, a.Database)
	for _, private := range []string{a.Database, a.Network.Cookie, a.Network.Proxy} {
		if bytes.Contains(first, []byte(private)) {
			t.Fatal("工作库泄露本机路径或凭据")
		}
	}
	b := library.Paths{Database: filepath.Join(root, "second.db"), Kavita: t.TempDir()}
	if _, err := s.Configure(library.Setup{Mode: "create", Paths: b}); err != nil || !s.Settings().DisableWebP {
		t.Fatal("新建时未继承 WebP 偏好", err)
	}
	b.Network = library.Network{Cookie: "updated-cookie", Proxy: a.Network.Proxy, Delay: 0.25}
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: b, Delay: &b.Network.Delay, Cookie: &b.Network.Cookie}); err != nil {
		t.Fatal(err)
	}
	a.Network.Cookie = b.Network.Cookie
	second := readBytes(t, b.Database)
	for _, want := range []library.Paths{a, b, a} {
		if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: want.Database}}); err != nil || s.Settings() != want {
			t.Fatal("切换工作库后没有保留各库的路径、WebP 和间隔或本机凭据", err)
		}
		s = desktop(t, root)
		if _, err := s.Resume(); err != nil || s.Settings() != want {
			t.Fatal("重启后未保留工作库设置", err)
		}
	}
	if !bytes.Equal(first, readBytes(t, a.Database)) || !bytes.Equal(second, readBytes(t, b.Database)) {
		t.Fatal("普通切换或重开改写了数据库")
	}

	// A new computer gets the catalog's paths and timing but no credentials.
	other := t.TempDir()
	s = desktop(t, other)
	a.Network.Cookie, a.Network.Proxy = "", ""
	if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: a.Database}}); err != nil || s.Settings() != a {
		t.Fatal("仅打开工作库时混入原机器的设置", err)
	}
	for _, source := range []string{a.Download, a.Export} {
		unknown := desktop(t, t.TempDir())
		if _, err := unknown.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: a.Database, Kavita: source}}); err == nil {
			t.Fatal("首次打开并覆盖路径时允许写入未扫描的下载根或导出库")
		}
	}
	a.Download, a.Export, a.Translations, a.Kavita = "", "", "", t.TempDir()
	if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: a.Database, Kavita: a.Kavita}}); err != nil {
		t.Fatal(err)
	}
	s = desktop(t, other)
	if _, err := s.Resume(); err != nil || s.Settings() != a {
		t.Fatal("显式覆盖后未清空其余路径或丢失了 WebP 和请求间隔", err)
	}
}

func TestWorkspaceSettingsLegacyProfileReadOnlyUntilSave(t *testing.T) {
	root := t.TempDir()
	s := desktop(t, root)
	p := library.Paths{Database: filepath.Join(root, "work.db"), Download: t.TempDir(), Kavita: t.TempDir(),
		DisableWebP: true, Network: library.Network{Delay: 1.25, Cookie: "legacy-cookie"}}
	if _, err := s.Configure(library.Setup{Mode: "create", Paths: p}); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "DELETE FROM config WHERE key='desktop.workspace_settings'")
	old, err := yaml.Marshal(map[string]any{"desktop": true, "paths": p})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "profile", "desktop.yaml")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	before := readBytes(t, p.Database)
	s = desktop(t, root)
	if _, err := s.Resume(); err != nil || s.Settings() != p || !bytes.Equal(before, readBytes(t, p.Database)) || !bytes.Equal(old, readBytes(t, path)) {
		t.Fatal("旧版配置未正常读取或重开已改写数据", err)
	}
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(readBytes(t, p.Database), []byte("desktop.workspace_settings")) || bytes.Contains(readBytes(t, path), []byte("kavita_library:")) {
		t.Fatal("主动保存后未迁移库设置")
	}
	s = desktop(t, root)
	if _, err := s.Resume(); err != nil || s.Settings() != p {
		t.Fatal("迁移后重开失败", err)
	}
}

func TestWorkspaceSettingsImportWithoutPriorDestination(t *testing.T) {
	s, p := packSetup(t)
	p.Kavita = ""
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "UPDATE manga SET status='packed',packed_path='old.cbz' WHERE gid='ehv:42'")
	dest := library.Paths{Database: filepath.Join(t.TempDir(), "restored.db"), Kavita: t.TempDir()}
	next := desktop(t, t.TempDir())
	page, err := next.Configure(library.Setup{Mode: "import", LegacyDatabase: p.Database, Paths: dest})
	if err != nil || page.Stats.Packed != 1 {
		t.Fatal("导入没有原目标的工作库时擅自回退已入库状态", err)
	}
}

func TestWorkspaceSettingsRejectCorruptionWithoutBlockingOtherCatalogs(t *testing.T) {
	for _, reason := range []string{"损坏", "日志", "离线"} {
		t.Run(reason, func(t *testing.T) {
			s, p := packSetup(t)
			switch reason {
			case "损坏":
				editPack(t, s, `UPDATE config SET value='{"version":1,"kavita_library":"../bad"}' WHERE key='desktop.workspace_settings'`)
			case "日志":
				if err := os.WriteFile(p.Database+"-journal", []byte("pending"), 0600); err != nil {
					t.Fatal(err)
				}
			case "离线":
				if err := os.Rename(p.Database, p.Database+".offline"); err != nil {
					t.Fatal(err)
				}
			}
			next := desktop(t, filepath.Dir(p.Database))
			if page, err := next.Resume(); err == nil || page != nil {
				t.Fatal("原工作库无法安全读取时仍允许打开")
			}
			_, other := packSetup(t)
			if _, err := next.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: other.Database}}); err != nil || next.Settings() != other {
				t.Fatal("找回其他工作库依赖原库可用", err)
			}
		})
	}
}

func TestWorkspaceSettingsSwitchRollsBackOnConfigFailure(t *testing.T) {
	s, p := packSetup(t)
	editPack(t, s, "UPDATE manga SET status='packed',packed_path='old.cbz' WHERE gid='ehv:42'")
	editPack(t, s, `CREATE TRIGGER deny_settings BEFORE UPDATE ON config WHEN NEW.key='desktop.workspace_settings'
	    BEGIN SELECT RAISE(ABORT,'cannot save preferences'); END`)
	next := p
	next.Kavita = t.TempDir()
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: next}); err == nil {
		t.Fatal("工作库设置写入失败仍切换书库")
	}
	s = desktop(t, filepath.Dir(p.Database))
	if page, err := s.Resume(); err != nil || page.Stats.Packed != 1 || s.Settings() != p {
		t.Fatal("目标目录与已入库状态没有同步回滚", err)
	}
}

func TestWorkspaceSettingsOpenRollsBackHostProfileOnFailedCommit(t *testing.T) {
	s, p := packSetup(t)
	editPack(t, s, `UPDATE manga SET status='packed',packed_path='old.cbz' WHERE gid='ehv:42';
		CREATE TABLE fail(gid TEXT REFERENCES manga(gid) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER reject AFTER UPDATE OF status ON manga BEGIN INSERT INTO fail VALUES('missing'); END;`)
	for _, existing := range []bool{false, true} {
		root := t.TempDir()
		profile := filepath.Join(root, "profile", "desktop.yaml")
		var before []byte
		if existing {
			if _, err := desktop(t, root).Resume(); err != nil {
				t.Fatal(err)
			}
			before = readBytes(t, profile)
		}
		next := desktop(t, root)
		req := library.Setup{Mode: "open", Paths: library.Paths{Database: p.Database, Kavita: t.TempDir()}}
		if _, err := next.Configure(req); err == nil {
			t.Fatal("切换时漏掉了异库核验或未回滚")
		}
		if existing {
			if !bytes.Equal(before, readBytes(t, profile)) {
				t.Fatal("未恢复原有本机配置")
			}
		} else if _, err := os.Lstat(profile); !os.IsNotExist(err) {
			t.Fatal("提交失败后残留了无效配置")
		}
	}
}

func TestWorkspaceSettingsLegacyYAMLAfterFirstLaunch(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	makeLegacy(t, root, "")
	config := filepath.Join(root, "legacy.yaml")
	if err := os.WriteFile(config, []byte("paths:\n  database: legacy.db\nexhentai:\n  cookie: old-cookie\n  proxy: http://localhost:8080\n  delay: 3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := desktop(t, root)
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	setup, err := s.Preview(config)
	if err != nil {
		t.Fatal(err)
	}
	setup.Paths.Database = filepath.Join(root, "imported.db")
	if _, err := s.Configure(setup); err != nil {
		t.Fatal(err)
	}
	next := desktop(t, root)
	want := library.Network{Cookie: "old-cookie", Proxy: "http://localhost:8080", Delay: 3}
	if _, err := next.Resume(); err != nil || next.NetworkSettings() != want {
		t.Fatal("首次自动建库后导入旧版 YAML 丢失网络配置", err)
	}
}
