package library_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func exportWorkspace(t *testing.T, s *library.Service) string {
	t.Helper()
	path, err := s.ExportBackup(t.TempDir())
	if err != nil || filepath.Ext(path) != ".ucm-backup" {
		t.Fatal(path, err)
	}
	return path
}

func TestWorkspaceBackupRoundTrip(t *testing.T) {
	src, p := packSetup(t)
	p.DisableWebP = true
	p.Translations = filepath.Join(t.TempDir(), "tags.json")
	if _, err := src.Configure(library.Setup{Mode: "save", Paths: p, Delay: new(2.5),
		Cookie: new("private-source-cookie"), Proxy: new("https://user:private-proxy-password@example.invalid:8080")}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Pack("ehv:42"); err != nil {
		t.Fatal(err)
	}
	original := readBytes(t, p.Database)
	profile := filepath.Join(filepath.Dir(p.Database), "profile", "desktop.yaml")
	settings := readBytes(t, profile)
	book := filepath.Join(p.Kavita, ordinary)
	cbz := readBytes(t, book)
	file := exportWorkspace(t, src)
	data := readBytes(t, file)
	for _, secret := range []string{"private-source-cookie", "private-proxy-password", "example.invalid"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("备份包含原电脑的网络设置")
		}
	}

	// The new computer already has the empty workspace created at startup.
	root := t.TempDir()
	dst := desktop(t, root)
	if _, err := dst.Resume(); err != nil {
		t.Fatal(err)
	}
	host := dst.Settings()
	host.Download = t.TempDir()
	if _, err := dst.Configure(library.Setup{Mode: "save", Paths: host, Cookie: new("host-cookie"), Proxy: new("socks5://127.0.0.1:1080")}); err != nil {
		t.Fatal(err)
	}
	old := readBytes(t, host.Database)
	preview, err := dst.PreviewBackup(file)
	if err != nil || preview.Fingerprint == "" || preview.Total != 1 || preview.Delay != 2.5 || preview.Paths.Database == "" ||
		preview.Paths.Database == host.Database || preview.Paths.Database == p.Database {
		t.Fatal(preview, err)
	}
	p.Database = preview.Paths.Database
	if preview.Paths != p || dst.Settings().Database != host.Database {
		t.Fatal("预览丢失路径、带有凭据或提前切换工作库")
	}
	page, err := dst.ImportBackup(file, preview.Fingerprint, preview.Paths)
	if err != nil || page == nil || !page.Writable || page.Total != 1 {
		t.Fatal(page, err)
	}
	p.Network = library.Network{Cookie: "host-cookie", Proxy: "socks5://127.0.0.1:1080", Delay: 2.5}
	reopened := desktop(t, root)
	if _, err := reopened.Resume(); err != nil || dst.Settings() != p || reopened.Settings() != p {
		t.Fatal("恢复后未保存正确的工作库、偏好或本机网络凭据", err)
	}
	d, err := reopened.Detail("ehv:42")
	if err != nil || d.GID != "ehv:42" || d.SourcePath != filepath.Join(p.Download, "42-Book") ||
		d.PackedPath != ordinary || d.Status != "packed" {
		t.Fatal(d, err)
	}
	if _, err := reopened.ExportBackup(host.Download); err == nil {
		t.Fatal("恢复后丢失本机原有的来源保护")
	}
	for path, want := range map[string][]byte{file: data, src.Settings().Database: original, profile: settings, book: cbz, host.Database: old} {
		if !bytes.Equal(readBytes(t, path), want) {
			t.Fatal("备份或恢复修改了原文件", path)
		}
	}
}

func TestWorkspaceBackupProtectsSourcesAndExistingFiles(t *testing.T) {
	src, p := packSetup(t)
	historical := t.TempDir()
	source, err := src.SaveLocalSource(local.Source{Name: "合成来源", Root: historical})
	if err != nil {
		t.Fatal(err)
	}
	source.Root = t.TempDir()
	if _, err := src.SaveLocalSource(source); err != nil {
		t.Fatal(err)
	}
	file := exportWorkspace(t, src)
	dst := desktop(t, t.TempDir())
	if _, err := dst.Resume(); err != nil {
		t.Fatal(err)
	}
	preview, err := dst.PreviewBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	// Clearing a proposed path cannot make an imported source writable.
	preview.Paths.Download = ""
	active := dst.Settings()
	reject := func(t *testing.T, path string) {
		t.Helper()
		before, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		target := preview.Paths
		target.Database = path
		if page, err := dst.ImportBackup(file, preview.Fingerprint, target); err == nil || page != nil || dst.Settings() != active {
			t.Fatal("不应恢复到此位置或切换工作库", path, err)
		}
		if before == nil {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatal("恢复失败后创建了文件", path, err)
			}
		} else if !bytes.Equal(before, readBytes(t, path)) {
			t.Fatal("覆盖已有文件", path)
		}
	}
	for _, path := range []string{file, active.Database, active.Database + "-wal", active.Database + "-shm", active.Database + "-journal", p.Database, filepath.Join(filepath.Dir(active.Database), "desktop.yaml")} {
		reject(t, path)
	}
	for _, dir := range []string{p.Download, source.Root, historical} {
		if _, err := src.ExportBackup(dir); err == nil {
			t.Fatal("备份写入来源", dir)
		}
		reject(t, filepath.Join(dir, "unsafe.db"))
	}
	t.Run("链接到历史来源", func(t *testing.T) {
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(historical, alias); err != nil {
			t.Skip(err)
		}
		if _, err := src.ExportBackup(alias); err == nil {
			t.Fatal("备份经别名写入历史来源")
		}
		reject(t, filepath.Join(alias, "unsafe.db"))
	})
}

func TestWorkspaceBackupProtectsPreviousDirectories(t *testing.T) {
	src, original := packSetup(t)
	dst, saved := packSetup(t)
	file := exportWorkspace(t, src)
	preview, err := dst.PreviewBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	preview.Paths.Kavita = t.TempDir()
	// The marker survives a directory move or a change of desktop profile.
	webp := t.TempDir()
	if err := os.WriteFile(filepath.Join(webp, ".ucm-webp-backups"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	batch := filepath.Join(webp, "batch")
	for _, dir := range []string{original.Kavita, saved.Kavita, batch} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, dir := range map[string]string{
		"备份中的原书库": original.Kavita, "本机原书库": saved.Kavita,
		"新书库": preview.Paths.Kavita, "旧转换备份": batch,
	} {
		t.Run(name, func(t *testing.T) {
			before := dst.Settings()
			target := preview.Paths
			target.Database = filepath.Join(dir, "unsafe.db")
			if _, err := dst.ImportBackup(file, preview.Fingerprint, target); err == nil || dst.Settings() != before {
				t.Fatal("恢复未保护书库或转换备份", err)
			}
			if _, err := os.Lstat(target.Database); !os.IsNotExist(err) {
				t.Fatal("恢复后遗留文件", err)
			}
		})
	}
	for _, dir := range []string{webp, batch} {
		if _, err := src.ExportBackup(dir); err == nil {
			t.Fatal("导出未保护旧转换备份", dir)
		}
	}
}

func TestWorkspaceBackupRecoverAfterSettingsCorruption(t *testing.T) {
	src, p := packSetup(t)
	file := exportWorkspace(t, src)
	editPack(t, src, "UPDATE config SET value='broken' WHERE key='desktop.workspace_settings'")
	broken := readBytes(t, p.Database)
	dst := desktop(t, filepath.Dir(p.Database))
	if _, err := dst.Resume(); err == nil {
		t.Fatal("工作库损坏后仍能启动")
	}
	preview, err := dst.PreviewBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	other := preview.Paths
	other.Database = filepath.Join(t.TempDir(), "custom.db")
	if _, err := dst.ImportBackup(file, preview.Fingerprint, other); err == nil {
		t.Fatal("原目标书库未知时应避免写入自选目录")
	}
	page, err := dst.ImportBackup(file, preview.Fingerprint, preview.Paths)
	if err != nil || page == nil || page.Total != 1 || dst.Settings().Database != preview.Paths.Database {
		t.Fatal("原库设置损坏时仍应能恢复到默认位置", err)
	}
	if !bytes.Equal(broken, readBytes(t, p.Database)) {
		t.Fatal("覆盖了损坏的数据库")
	}
}

func TestWorkspaceBackupRecheckBeforeImport(t *testing.T) {
	s, p := packSetup(t)
	file := exportWorkspace(t, s)
	preview, err := s.PreviewBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p, Delay: new(3.5)}); err != nil {
		t.Fatal(err)
	}
	// A second valid backup can contain an identical database but new settings.
	if err := os.WriteFile(file, readBytes(t, exportWorkspace(t, s)), 0600); err != nil {
		t.Fatal(err)
	}
	if page, err := s.ImportBackup(file, preview.Fingerprint, preview.Paths); err == nil || page != nil || s.Settings().Database != p.Database {
		t.Fatal("未拒绝预览后替换的备份", err)
	}
	if _, err := os.Lstat(preview.Paths.Database); !os.IsNotExist(err) {
		t.Fatal("核对预览前已创建文件", err)
	}
	// Re-previewing on this same machine must restore a separate copy.
	original := readBytes(t, p.Database)
	preview, err = s.PreviewBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportBackup(file, preview.Fingerprint, preview.Paths); err != nil ||
		s.Settings().Database == p.Database || !bytes.Equal(original, readBytes(t, p.Database)) {
		t.Fatal("未按新预览在独立副本恢复工作库", err)
	}
}

func TestWorkspaceBackupFailureKeepsOriginal(t *testing.T) {
	src, _ := packSetup(t)
	file := exportWorkspace(t, src)
	root := t.TempDir()
	dst := desktop(t, root)
	if _, err := dst.Resume(); err != nil {
		t.Fatal(err)
	}
	old := dst.Settings()
	preview, err := dst.PreviewBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "profile")
	preview.Paths.Database = filepath.Join(t.TempDir(), "restored.db")
	if err := os.Chmod(dir, 0500); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(dir, 0700)
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		t.Skip("目录仍可写")
	}
	if page, err := dst.ImportBackup(file, preview.Fingerprint, preview.Paths); err == nil || page != nil || dst.Settings() != old {
		t.Fatal("设置未保存时切换了工作库", err)
	}
	if _, err := os.Lstat(preview.Paths.Database); !os.IsNotExist(err) {
		t.Fatal("遗留未激活的新工作库", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.Resume(); err != nil || dst.Settings() != old {
		t.Fatal("原工作库不能恢复", err)
	}
}
