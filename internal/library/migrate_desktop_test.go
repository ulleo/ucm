package library

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v4"
)

func previousDesktop(t *testing.T) (*Service, Paths, string) {
	t.Helper()
	base := t.TempDir()
	old := filepath.Join(base, "EHV Organizer")
	p := Paths{Database: filepath.Join(base, "outside.db"), Download: filepath.Join(base, "downloads"),
		Export: filepath.Join(base, "export.db"), Kavita: filepath.Join(base, "books"), DisableWebP: true,
		Translations: filepath.Join(base, "translations.json"), Network: Network{Delay: 2.25, Cookie: "host-only", Proxy: "http://localhost:8099"}}
	if err := createDatabase(p); err != nil {
		t.Fatal(err)
	}
	db, err := openWritable(p.Database)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO manga(gid,title,source_path,packed_path,status,created_at,updated_at)
		VALUES ('ehv:42','示例',?,'sample.cbz','packed','2020-01-01','2020-01-01')`, filepath.Join(p.Download, "42-book"))
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(old, "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "logs", activeLog), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := yaml.Marshal(profile{Desktop: true, Paths: p, WebPBackup: filepath.Join(base, "webp"), ResolvedRoots: true,
		Sources: []string{filepath.Join(base, "previous")}})
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(old, "desktop.yaml")
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	return NewDesktop(nil, filepath.Join(base, "ucm", "desktop.yaml")), p, config
}

func TestMigrateDesktopPreservesOriginalAndResumesCopy(t *testing.T) {
	s, p, settings := previousDesktop(t)
	oldDB, _ := digest(p.Database)
	oldProfile, _ := digest(settings)
	if err := PrepareDesktop(s); err != nil {
		t.Fatal(err)
	}
	want := p
	root := filepath.Dir(s.settingsFile)
	want.Database = filepath.Join(root, "workspace.db")
	if !sameContents(want.Database+".backup", p.Database) || !sameContents(filepath.Join(root, "logs", activeLog), filepath.Join(filepath.Dir(settings), "logs", activeLog)) {
		t.Fatal("原样备份或日志丢失")
	}
	page, err := s.Resume()
	if err != nil || page == nil || !page.Writable || page.Total != 1 || s.Settings() != want {
		t.Fatal("未接回旧工作库及偏好", err)
	}
	if s.webPBackup != filepath.Join(filepath.Dir(p.Database), "webp") {
		t.Fatal("丢失手动选择的 WebP 备份目录")
	}
	if _, err := s.snapshot(want).check(filepath.Join(filepath.Dir(p.Database), "previous", "bad.db")); err == nil {
		t.Fatal("丢失历史来源保护")
	}
	raw, err := os.ReadFile(want.Database)
	if err != nil || bytes.Contains(raw, []byte("host-only")) || bytes.Contains(raw, []byte("localhost:8099")) {
		t.Fatal("本机凭据写入工作库")
	}
	if data, err := os.ReadFile(s.settingsFile); err != nil || bytes.Contains(data, []byte(p.Kavita)) {
		t.Fatal("目标书库仍存储于桌面配置")
	}
	want.Network.Delay = 3
	if _, err := s.Configure(Setup{Mode: "save", Paths: want, Delay: &want.Network.Delay}); err != nil {
		t.Fatal(err)
	}
	reopened := NewDesktop(nil, s.settingsFile)
	if err := PrepareDesktop(reopened); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Resume(); err != nil || reopened.Settings() != want {
		t.Fatal("重启重复覆盖了新设置", err)
	}
	if got, err := digest(p.Database); err != nil || got != oldDB {
		t.Fatal("迁移改动了旧库")
	}
	if got, err := digest(settings); err != nil || got != oldProfile {
		t.Fatal("迁移改动了旧配置")
	}
}

func TestMigrateDesktopOfflineRetry(t *testing.T) {
	s, p, _ := previousDesktop(t)
	if err := os.Rename(p.Database, p.Database+".offline"); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDesktop(s); err == nil {
		t.Fatal("离线库不应创建空副本")
	}
	if page, err := s.Resume(); page != nil || err == nil {
		t.Fatal("离线时自动建库")
	}
	if _, err := os.Lstat(filepath.Dir(s.settingsFile)); !os.IsNotExist(err) {
		t.Fatal("失败后发布了新目录")
	}
	if err := os.Rename(p.Database+".offline", p.Database); err != nil {
		t.Fatal(err)
	}
	if page, err := s.Resume(); page == nil || err != nil || page.Total != 1 {
		t.Fatal("联机后无法重试", err)
	}
}

func TestMigrateDesktopStopsBeforePublishing(t *testing.T) {
	for _, reason := range []string{"目标属于来源", "目标链接", "旧库有日志", "设置损坏", "改写来源的触发器", "损坏的 Viewer 配置"} {
		t.Run(reason, func(t *testing.T) {
			s, p, cfg := previousDesktop(t)
			dest := filepath.Dir(s.settingsFile)
			var err error
			switch reason {
			case "目标属于来源":
				changed, _ := yaml.Marshal(profile{Desktop: true, Paths: p, ResolvedRoots: true, Sources: []string{dest}})
				err = os.WriteFile(cfg, changed, 0600)
			case "目标链接":
				if err = os.Symlink(t.TempDir(), dest); err != nil {
					t.Skip(err)
				}
			case "旧库有日志":
				err = os.WriteFile(p.Database+"-wal", []byte("keep"), 0600)
			case "设置损坏":
				err = os.WriteFile(cfg, []byte("invalid"), 0600)
			case "改写来源的触发器":
				db, openErr := openWritable(p.Database)
				if openErr != nil {
					t.Fatal(openErr)
				}
				_, err = db.Exec("CREATE TRIGGER tamper AFTER INSERT ON config BEGIN UPDATE manga SET source_path='bad'; END")
				db.Close()
			case "损坏的 Viewer 配置":
				dir := filepath.Join(filepath.Dir(cfg), "viewer")
				if err = os.Mkdir(dir, 0700); err == nil {
					err = os.WriteFile(filepath.Join(dir, "remote.json"), []byte("broken"), 0600)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			before, _ := digest(p.Database)
			if err := PrepareDesktop(s); err == nil {
				t.Fatal("迁移未被阻止")
			}
			if _, err := os.Lstat(s.settingsFile); !os.IsNotExist(err) {
				t.Fatal("误发布了配置")
			}
			if got, _ := digest(p.Database); got != before {
				t.Fatal("原库发生变化")
			}
			if files, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), ".ucm-*")); len(files) > 0 {
				t.Fatal("遗留临时目录")
			}
		})
	}
}

func TestWorkspaceBackupLegacyManifestMigratesOnlyNewCopy(t *testing.T) {
	s, p, _ := previousDesktop(t)
	original, err := os.ReadFile(p.Database)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := writeBackupArchive(&archive, bytes.NewReader(original), backupSettings{Paths: p, Delay: 3.5}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "previous.ucm-backup")
	if err := os.WriteFile(path, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDesktop(s); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewBackup(path)
	if err != nil {
		t.Fatal(err)
	}
	preview.Paths.Kavita = filepath.Join(t.TempDir(), "new-books")
	if _, err := s.ImportBackup(path, preview.Fingerprint, preview.Paths); err != nil {
		t.Fatal(err)
	}
	next := NewDesktop(nil, s.settingsFile)
	if _, err := next.Resume(); err != nil {
		t.Fatal(err)
	}
	want := p
	want.Database = preview.Paths.Database
	want.Kavita = preview.Paths.Kavita
	want.Network.Delay = 3.5
	if next.Settings() != want {
		t.Fatal("未将预览调整后的目录或旧备份中的设置写入副本")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(archive.Bytes(), data) {
		t.Fatal("恢复改写了备份文件")
	}
	if data, err := os.ReadFile(p.Database); err != nil || !bytes.Equal(original, data) {
		t.Fatal("恢复改写了原数据库")
	}
}
