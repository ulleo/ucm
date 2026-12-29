package library

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestWebPBackupRejectsSettingsRedirectedDuringScan(t *testing.T) {
	for _, target := range []string{"当前来源", "历史来源", "工作库", "书库", "备份"} {
		source, dir := t.TempDir(), filepath.Join(t.TempDir(), "profile")
		s := NewDesktop(nil, filepath.Join(dir, "desktop.yaml"))
		p := Paths{Database: filepath.Join(t.TempDir(), "desktop.yaml"), Download: source, Kavita: t.TempDir()}
		if _, err := s.Configure(Setup{Mode: "create", Paths: p}); err != nil {
			t.Fatal(err)
		}
		redirect, backup := source, t.TempDir()
		switch target {
		case "历史来源":
			p.Download = t.TempDir()
			if _, err := s.Configure(Setup{Mode: "save", Paths: p}); err != nil {
				t.Fatal(err)
			}
		case "工作库":
			redirect = filepath.Dir(p.Database)
		case "书库":
			redirect = p.Kavita
		case "备份":
			redirect = backup
		}
		// Switch after writer admission, as if a long inventory had just ended.
		err := WithWritable(s, func(_ *sql.DB, paths Paths) error {
			if err := os.Rename(dir, dir+".old"); err != nil {
				return err
			}
			if err := os.Symlink(redirect, dir); err != nil {
				t.Skip(err)
			}
			if backups, err := s.openWebPBackups(paths, backup); err == nil {
				backups.dir.Close()
				t.Errorf("设置路径已指向%s，仍接受了备份目录", target)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if files, err := os.ReadDir(redirect); target != "工作库" && (err != nil || len(files) != 0) {
			t.Fatalf("设置写入了%s：%v，%v", target, files, err)
		}
		if _, err := s.List(1); err != nil {
			t.Fatal("设置覆盖了工作库", err)
		}
	}
}
