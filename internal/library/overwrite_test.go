package library_test

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestWorkspaceBackupOverwrite(t *testing.T) {
	src, incoming := packSetup(t)
	incoming.DisableWebP = true
	if _, err := src.Configure(library.Setup{Mode: "save", Paths: incoming, Delay: new(2.5)}); err != nil {
		t.Fatal(err)
	}
	dst, old := packSetup(t)
	old.Network = library.Network{Cookie: "host-cookie", Proxy: "https://user:host-password@example.invalid:8080", Delay: 1.25}
	if _, err := dst.Configure(library.Setup{Mode: "save", Paths: old, Cookie: &old.Network.Cookie,
		Proxy: &old.Network.Proxy, Delay: &old.Network.Delay}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*library.Service{src, dst} {
		if _, err := s.Pack("ehv:42"); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Dir(old.Database)
	dir := filepath.Join(root, "profile")
	previous, err := dst.ExportBackup(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The automatic snapshot must include edits since the last manual backup.
	editPack(t, dst, `INSERT INTO manga(gid,title,source_path,status,created_at,updated_at)
		VALUES('ehv:43','旧库独有','','pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	original := readBytes(t, old.Database)
	file := exportWorkspace(t, src)
	untouched := map[string][]byte{}
	for _, path := range []string{file, previous, incoming.Database,
		filepath.Join(old.Kavita, ordinary), filepath.Join(incoming.Kavita, ordinary),
		filepath.Join(old.Download, "42-Book", "2.jpg"), filepath.Join(incoming.Download, "42-Book", "2.jpg")} {
		untouched[path] = readBytes(t, path)
	}
	preview, err := dst.PreviewBackup(file)
	if err != nil || preview.Total != 1 || preview.Current == nil || preview.Current.Total != 2 || preview.Current.Fingerprint == "" {
		t.Fatal(preview, err)
	}
	location, err := os.Stat(preview.Current.BackupDir)
	expected, statErr := os.Stat(dir)
	if err != nil || statErr != nil || !os.SameFile(location, expected) {
		t.Fatal("自动备份应保存在桌面设置目录", preview.Current.BackupDir, err, statErr)
	}
	p := preview.Paths
	p.Database = ""
	p.Translations = filepath.Join(t.TempDir(), "tags.json")
	page, err := dst.OverwriteBackup(file, preview.Fingerprint, preview.Current.Fingerprint, p)
	if err != nil || page == nil || !page.Writable || page.Total != 1 || page.Name != filepath.Base(old.Database) {
		t.Fatal(page, err)
	}
	if _, err := os.Lstat(preview.Paths.Database); !os.IsNotExist(err) {
		t.Fatal("覆盖时额外创建了建议的工作库副本", err)
	}
	want := incoming
	want.Database, want.Translations = old.Database, p.Translations
	want.Network = old.Network
	want.Network.Delay = 2.5
	reopened := desktop(t, root)
	if _, err := reopened.Resume(); err != nil || dst.Settings() != want || reopened.Settings() != want {
		t.Fatal("覆盖后没有保留当前库位置、本机凭据和核对过的设置", err)
	}
	d, err := reopened.Detail("ehv:42")
	if err != nil || d.SourcePath != filepath.Join(incoming.Download, "42-Book") || d.PackedPath != ordinary || d.Status != "packed" {
		t.Fatal(d, err)
	}
	if _, err := reopened.ExportBackup(old.Download); err == nil {
		t.Fatal("覆盖后丢失原来源保护")
	}
	for path, want := range untouched {
		if !bytes.Equal(readBytes(t, path), want) {
			t.Fatal("覆盖恢复改写了原件、CBZ 或已有备份", path)
		}
	}

	files, err := filepath.Glob(filepath.Join(dir, "ucm-before-overwrite-*.ucm-backup"))
	if err != nil || len(files) != 1 {
		t.Fatal("缺少覆盖前的自动备份", files, err)
	}
	data := readBytes(t, files[0])
	if bytes.Contains(data, []byte(old.Network.Cookie)) || bytes.Contains(data, []byte("host-password")) {
		t.Fatal("自动备份泄露本机凭据")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fs.ReadFile(z, "workspace.db"); err != nil || !bytes.Equal(got, original) {
		t.Fatal("自动备份不等于覆盖前的工作库", err)
	}
	restore, err := reopened.PreviewBackup(files[0])
	if err != nil || restore.Total != 2 {
		t.Fatal(restore, err)
	}
	old.Database = restore.Paths.Database
	if page, err := reopened.ImportBackup(files[0], restore.Fingerprint, restore.Paths); err != nil || page == nil || page.Total != 2 || reopened.Settings() != old {
		t.Fatal("无法通过副本恢复原工作库及其设置", page, err)
	}
}

func TestWorkspaceBackupOverwriteInitialWorkspace(t *testing.T) {
	src, _ := packSetup(t)
	file := exportWorkspace(t, src)
	root := t.TempDir()
	dst := desktop(t, root)
	if _, err := dst.Resume(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "profile", "workspace.db")
	preview, err := dst.PreviewBackup(file)
	if err != nil || preview.Current == nil || preview.Current.Total != 0 || dst.Settings().Database != path {
		t.Fatal("首次打开的空库应允许覆盖", preview, err)
	}
	p := preview.Paths
	p.Database = ""
	page, err := dst.OverwriteBackup(file, preview.Fingerprint, preview.Current.Fingerprint, p)
	if err != nil || page == nil || !page.Writable || page.Total != 1 || dst.Settings().Database != path {
		t.Fatal("未恢复至默认工作库", page, err)
	}
	editPack(t, dst, "UPDATE manga SET title='覆盖后编辑' WHERE gid='ehv:42'")
	reopened := desktop(t, root)
	page, err = reopened.Resume()
	if err != nil || page == nil || len(page.Items) != 1 || page.Items[0].Title != "覆盖后编辑" || reopened.Settings().Database != path {
		t.Fatal("重开后没有保留默认工作库的编辑", page, err)
	}
}

func TestWorkspaceBackupOverwriteRechecksPreview(t *testing.T) {
	src, _ := packSetup(t)
	for _, name := range []string{"指定其他库", "缺少当前库确认", "同本数修改", "换备份", "只读打开", "工作库变为只读",
		"日志占位", "替换为相同内容", "替换为链接", "书库指向原来源", "自动备份目录只读"} {
		t.Run(name, func(t *testing.T) {
			file := exportWorkspace(t, src)
			dst, old := packSetup(t)
			profile := filepath.Join(filepath.Dir(old.Database), "profile", "desktop.yaml")
			preview, err := dst.PreviewBackup(file)
			if err != nil || preview.Current == nil {
				t.Fatal(preview, err)
			}
			p, current := preview.Paths, preview.Current.Fingerprint
			p.Database = ""
			switch name {
			case "指定其他库":
				p.Database = preview.Paths.Database
			case "缺少当前库确认":
				current = ""
			case "同本数修改":
				info, err := os.Stat(old.Database)
				if err != nil {
					t.Fatal(err)
				}
				editPack(t, dst, "UPDATE manga SET title='Edit' WHERE gid='ehv:42'")
				if err := os.Chtimes(old.Database, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "换备份":
				if err := os.WriteFile(file, readBytes(t, exportWorkspace(t, dst)), 0600); err != nil {
					t.Fatal(err)
				}
			case "只读打开":
				dst = library.NewDesktop(func() (string, error) { return old.Database, nil }, profile)
				if _, err := dst.Open(); err != nil {
					t.Fatal(err)
				}
				if view, err := dst.PreviewBackup(file); err != nil || view.Current != nil {
					t.Fatal("只读模式应只允许恢复副本", view, err)
				}
			case "工作库变为只读":
				if err := os.Chmod(old.Database, 0444); err != nil {
					t.Skip(err)
				}
				defer os.Chmod(old.Database, 0600)
				if f, err := os.OpenFile(old.Database, os.O_RDWR, 0); err == nil {
					f.Close()
					t.Skip("工作库仍可写")
				}
				if view, err := dst.PreviewBackup(file); err != nil || view.Current != nil {
					t.Error("原库失去写权限后应只允许恢复副本", err)
				}
			case "日志占位":
				if err := os.WriteFile(old.Database+"-journal", nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "替换为相同内容", "替换为链接":
				moved := old.Database + ".moved"
				if err := os.Rename(old.Database, moved); err != nil {
					t.Fatal(err)
				}
				if name == "替换为链接" {
					if err := os.Symlink(moved, old.Database); err != nil {
						t.Skip(err)
					}
				} else if err := os.WriteFile(old.Database, readBytes(t, moved), 0600); err != nil {
					t.Fatal(err)
				}
			case "书库指向原来源":
				p.Kavita = old.Download
			case "自动备份目录只读":
				// Keep the database directory writable so staging can succeed.
				dir := preview.Current.BackupDir
				if err := os.Chmod(dir, 0500); err != nil {
					t.Skip(err)
				}
				defer os.Chmod(dir, 0700)
				if f, err := os.CreateTemp(dir, "probe"); err == nil {
					f.Close()
					t.Skip("目录仍可写")
				}
			}
			before := dst.Settings()
			db, settings := readBytes(t, old.Database), readBytes(t, profile)
			page, err := dst.OverwriteBackup(file, preview.Fingerprint, current, p)
			if err == nil || page != nil || dst.Settings() != before {
				t.Fatal("未拒绝不安全的覆盖", page, err)
			}
			if name == "自动备份目录只读" && !strings.Contains(err.Error(), "未能备份") {
				t.Fatal("应在备份当前工作库失败时停止", err)
			}
			if !bytes.Equal(db, readBytes(t, old.Database)) || !bytes.Equal(settings, readBytes(t, profile)) {
				t.Fatal("覆盖失败后改写了原工作库或设置")
			}
			if _, err := os.Lstat(preview.Paths.Database); !os.IsNotExist(err) {
				t.Fatal("覆盖失败后擅自恢复了副本", err)
			}
			if name == "日志占位" && len(readBytes(t, old.Database+"-journal")) != 0 {
				t.Fatal("覆盖失败后修改了日志")
			}
			if name == "替换为链接" {
				if target, err := os.Readlink(old.Database); err != nil || target != old.Database+".moved" {
					t.Fatal("覆盖失败后修改了链接", err)
				}
			}
		})
	}
}

func TestWorkspaceBackupOverwriteRollback(t *testing.T) {
	src, _ := packSetup(t)
	// Changing the target requires checking packed books. Fail only at commit.
	editPack(t, src, `UPDATE manga SET status='packed',packed_path='old.cbz' WHERE gid='ehv:42';
		CREATE TABLE fail(gid TEXT REFERENCES manga(gid) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER reject AFTER UPDATE OF status ON manga BEGIN INSERT INTO fail VALUES('missing'); END;`)
	file := exportWorkspace(t, src)
	dst, old := packSetup(t)
	profile := filepath.Join(filepath.Dir(old.Database), "profile", "desktop.yaml")
	db, settings := readBytes(t, old.Database), readBytes(t, profile)
	preview, err := dst.PreviewBackup(file)
	if err != nil || preview.Current == nil {
		t.Fatal(preview, err)
	}
	p := preview.Paths
	p.Database, p.Kavita = "", t.TempDir()
	if page, err := dst.OverwriteBackup(file, preview.Fingerprint, preview.Current.Fingerprint, p); err == nil || page != nil || dst.Settings() != old {
		t.Fatal("提交失败后切换了工作库", page, err)
	}
	if !bytes.Equal(db, readBytes(t, old.Database)) || !bytes.Equal(settings, readBytes(t, profile)) {
		t.Fatal("提交失败后没有回滚工作库和本机设置")
	}
	editPack(t, dst, "UPDATE manga SET title='仍可写' WHERE gid='ehv:42'")
}

func TestWorkspaceBackupChangeTarget(t *testing.T) {
	src, incoming := packSetup(t)
	if _, err := src.Pack("ehv:42"); err != nil {
		t.Fatal(err)
	}
	valid := exportWorkspace(t, src)
	editPack(t, src, `CREATE TRIGGER change_path AFTER UPDATE OF status ON manga
		BEGIN UPDATE manga SET packed_path='changed.cbz' WHERE gid=NEW.gid; END`)
	changed := exportWorkspace(t, src)
	for _, tc := range []struct {
		name, file string
		overwrite  bool
	}{
		{"副本回退状态", valid, false}, {"覆盖回退状态", valid, true},
		{"副本改写登记", changed, false}, {"覆盖改写登记", changed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst, old := packSetup(t)
			profile := filepath.Join(filepath.Dir(old.Database), "profile", "desktop.yaml")
			db, settings := readBytes(t, old.Database), readBytes(t, profile)
			view, err := dst.PreviewBackup(tc.file)
			if err != nil || view.Current == nil {
				t.Fatal(view, err)
			}
			p := view.Paths
			p.Kavita = t.TempDir()
			var page *library.Page
			if tc.overwrite {
				p.Database = ""
				page, err = dst.OverwriteBackup(tc.file, view.Fingerprint, view.Current.Fingerprint, p)
			} else {
				page, err = dst.ImportBackup(tc.file, view.Fingerprint, p)
			}
			if tc.file == changed {
				if err == nil || page != nil || dst.Settings() != old ||
					!bytes.Equal(db, readBytes(t, old.Database)) || !bytes.Equal(settings, readBytes(t, profile)) {
					t.Fatal("书库核验改写登记路径时应拒绝恢复并保留原库及设置", err)
				}
				if _, err := os.Lstat(view.Paths.Database); !os.IsNotExist(err) {
					t.Fatal("恢复失败后遗留副本", err)
				}
				return
			}
			if err != nil || page == nil || dst.Settings().Kavita != p.Kavita {
				t.Fatal("切换到空书库应允许恢复", err)
			}
			d, err := dst.Detail("ehv:42")
			if err != nil || d.Status != "organized" || d.PackedPath != ordinary || d.SourcePath != filepath.Join(incoming.Download, "42-Book") {
				t.Fatal("切换空书库应回退状态并保留原件和入库路径", d, err)
			}
		})
	}
}
