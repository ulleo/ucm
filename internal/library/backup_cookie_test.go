package library_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestWorkspaceBackupCookie(t *testing.T) {
	const (
		cookie     = "session=synthetic-source-cookie"
		hostCookie = "session=synthetic-host-cookie"
		password   = "  合成密码 with spaces  "
		hostProxy  = "socks5://127.0.0.1:1080"
	)
	src, p := packSetup(t)
	rejectExport := func(key string) {
		t.Helper()
		dir := t.TempDir()
		if path, err := src.ExportBackupWithCookie(dir, key); err == nil || path != "" {
			t.Fatal("缺少 Cookie 或密码仍导出了备份")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal("导出失败后遗留文件", err)
		}
	}
	rejectExport(password)
	if _, err := src.Configure(library.Setup{Mode: "save", Paths: p, Cookie: new(cookie), Delay: new(2.5),
		Proxy: new("https://user:private-source-proxy@example.invalid:8080")}); err != nil {
		t.Fatal(err)
	}
	rejectExport("")
	rejectExport(" \t ")
	plain := exportWorkspace(t, src)
	encrypted, err := src.ExportBackupWithCookie(t.TempDir(), password)
	if err != nil {
		t.Fatal(err)
	}
	checkSecrets := func(t *testing.T, data []byte) {
		t.Helper()
		for _, secret := range []string{cookie, hostCookie, strings.TrimSpace(password), "private-source-proxy", hostProxy} {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatal("备份、预览或工作库泄露了明文 Cookie、密码或代理")
			}
		}
	}
	checkSecrets(t, readBytes(t, plain))
	checkSecrets(t, readBytes(t, encrypted))

	for _, tc := range []struct {
		name, file string
		overwrite  bool
		useCookie  bool
	}{
		{"普通备份恢复副本", plain, false, false},
		{"普通备份覆盖", plain, true, false},
		{"副本跳过 Cookie", encrypted, false, false},
		{"覆盖跳过 Cookie", encrypted, true, false},
		{"副本恢复 Cookie", encrypted, false, true},
		{"覆盖恢复 Cookie", encrypted, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dst := desktop(t, root)
			host := library.Paths{Database: filepath.Join(root, "host.db"), Network: library.Network{Cookie: hostCookie, Proxy: hostProxy}}
			if _, err := dst.Configure(library.Setup{Mode: "create", Paths: host}); err != nil {
				t.Fatal(err)
			}
			view, err := dst.PreviewBackup(tc.file)
			if err != nil || view.Current == nil || view.HasCookie != (tc.file == encrypted) {
				t.Fatal("未正确识别备份中的 Cookie", err)
			}
			data, err := json.Marshal(view)
			if err != nil {
				t.Fatal(err)
			}
			checkSecrets(t, data)
			target, current, database := view.Paths, "", view.Paths.Database
			target.Translations = filepath.Join(root, "tags.json")
			if tc.overwrite {
				target.Database, current, database = "", view.Current.Fingerprint, host.Database
			}
			var page *library.Page
			want := library.Network{Cookie: hostCookie, Proxy: hostProxy, Delay: 2.5}
			switch {
			case tc.useCookie:
				profile := filepath.Join(root, "profile", "desktop.yaml")
				before, settings := readBytes(t, host.Database), readBytes(t, profile)
				// Trimming the password would silently accept a different key.
				for _, key := range []string{"", " \t ", strings.TrimSpace(password)} {
					if page, err := dst.RestoreBackupWithCookie(tc.file, view.Fingerprint, current, target, key); err == nil || page != nil {
						t.Fatal("错误或空白密码仍完成了恢复")
					}
					if dst.Settings() != host || !bytes.Equal(before, readBytes(t, host.Database)) || !bytes.Equal(settings, readBytes(t, profile)) {
						t.Fatal("密码验证失败后改写了当前工作库或本机配置")
					}
					if _, err := os.Lstat(view.Paths.Database); !os.IsNotExist(err) {
						t.Fatal("密码验证失败后留下工作库副本", err)
					}
				}
				want.Cookie = cookie
				page, err = dst.RestoreBackupWithCookie(tc.file, view.Fingerprint, current, target, password)
			case tc.overwrite:
				page, err = dst.OverwriteBackup(tc.file, view.Fingerprint, current, target)
			default:
				page, err = dst.ImportBackup(tc.file, view.Fingerprint, target)
			}
			if err != nil || page == nil || page.Total != 1 || dst.Settings().Database != database ||
				dst.Settings().Translations != target.Translations || dst.NetworkSettings() != want {
				t.Fatal("恢复结果与选定的工作库、Cookie 或本机代理不符", err)
			}
			checkSecrets(t, readBytes(t, database))
			reopened := desktop(t, root)
			if _, err := reopened.Resume(); err != nil || reopened.Settings().Database != database || reopened.NetworkSettings() != want {
				t.Fatal("重启后未保留恢复结果", err)
			}
			if tc.overwrite {
				files, err := filepath.Glob(filepath.Join(view.Current.BackupDir, "ucm-before-overwrite-*.ucm-backup"))
				if err != nil || len(files) != 1 {
					t.Fatal("覆盖前的自动备份数量错误", files, err)
				}
				checkSecrets(t, readBytes(t, files[0]))
				if rollback, err := reopened.PreviewBackup(files[0]); err != nil || rollback.HasCookie {
					t.Fatal("自动备份不应包含 Cookie", err)
				}
			}
		})
	}
}
