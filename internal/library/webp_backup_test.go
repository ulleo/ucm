package library

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestWebPBackupRejectsSettingsRedirectedDuringScan(t *testing.T) {
	for _, historical := range []bool{false, true} {
		source, dir := t.TempDir(), filepath.Join(t.TempDir(), "profile")
		s := NewDesktop(nil, filepath.Join(dir, "desktop.yaml"))
		p := Paths{Database: filepath.Join(t.TempDir(), "work.db"), Download: source}
		if _, err := s.Configure(Setup{Mode: "create", Paths: p}); err != nil {
			t.Fatal(err)
		}
		if historical {
			p.Download = t.TempDir()
			if _, err := s.Configure(Setup{Mode: "save", Paths: p}); err != nil {
				t.Fatal(err)
			}
		}
		// Switch after writer admission, as if a long inventory had just ended.
		err := WithWritable(s, func(_ *sql.DB, paths Paths) error {
			if err := os.Rename(dir, dir+".old"); err != nil {
				return err
			}
			if err := os.Symlink(source, dir); err != nil {
				t.Skip(err)
			}
			if backups, err := s.openWebPBackups(paths, t.TempDir()); err == nil {
				backups.dir.Close()
				t.Error("设置路径已指向来源，仍接受了备份目录")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if files, err := os.ReadDir(source); err != nil || len(files) != 0 {
			t.Fatalf("设置写入了来源（历史=%v）：%v，%v", historical, files, err)
		}
	}
}
