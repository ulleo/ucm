package library

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceBackupOverwritePublication(t *testing.T) {
	for _, name := range []string{"备份被删除", "备份被替换", "备份转向来源", "发布时只读", "设置目录转向来源", "自动备份前更换目录", "自动备份前来源别名变化"} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, "settings")
			s := NewDesktop(nil, filepath.Join(dir, "desktop.yaml"))
			if _, err := s.Resume(); err != nil {
				t.Fatal(err)
			}
			p := s.current
			source := filepath.Join(base, "source")
			if err := os.Mkdir(source, 0700); err != nil {
				t.Fatal(err)
			}
			s.remember(source)
			current := s.currentBackup("preview")
			if current == nil {
				t.Fatal("缺少覆盖预览")
			}
			target, err := s.pinOverwrite(current)
			if err != nil {
				t.Fatal(err)
			}
			defer target.dir.Close()
			incoming := &Service{}
			switch name {
			case "自动备份前更换目录":
				if err := os.Rename(dir, dir+".old"); err != nil {
					t.Skip(err)
				}
				if err := os.CopyFS(dir, os.DirFS(dir+".old")); err != nil {
					t.Fatal(err)
				}
			case "自动备份前来源别名变化":
				alias := filepath.Join(base, "incoming-source")
				incoming.remember(alias)
				if err := os.Symlink(dir, alias); err != nil {
					t.Skip(err)
				}
			}
			if name == "自动备份前更换目录" || name == "自动备份前来源别名变化" {
				if err := target.saveBackup(s, incoming, p); err == nil {
					t.Fatal("目录或来源变化后仍允许自动备份")
				}
				if _, err := os.Lstat(target.backup); !os.IsNotExist(err) {
					t.Fatal("在替换目录或来源中留下了自动备份", err)
				}
				return
			}
			if err := target.saveBackup(s, incoming, p); err != nil {
				t.Fatal(err)
			}
			target.verified, err = os.Stat(target.backup)
			if err != nil {
				t.Fatal(err)
			}
			stage := filepath.Join(dir, "stage.db")
			if err := copyVerified(p.Database, stage); err != nil {
				t.Fatal(err)
			}
			file, err := os.Stat(stage)
			if err != nil {
				t.Fatal(err)
			}
			before, err := target.dir.ReadFile(target.name)
			if err != nil {
				t.Fatal(err)
			}
			updated, err := target.write(s, p, target.original, []byte("synthetic profile"))
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "备份被删除":
				if err := os.Remove(target.backup); err != nil {
					t.Fatal(err)
				}
			case "备份被替换":
				if err := os.Rename(target.backup, target.backup+".previous"); err != nil {
					t.Fatal(err)
				}
				if err := copyVerified(target.backup+".previous", target.backup); err != nil {
					t.Fatal(err)
				}
			case "备份转向来源":
				if err := os.Remove(target.backup); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(source, target.backup); err != nil {
					t.Skip(err)
				}
			case "发布时只读":
				if err := os.Chmod(p.Database, 0444); err != nil {
					t.Skip(err)
				}
				defer os.Chmod(p.Database, 0600)
				if f, err := os.OpenFile(p.Database, os.O_RDWR, 0); err == nil {
					f.Close()
					t.Skip("当前账户仍可写")
				}
			case "设置目录转向来源":
				if err := os.Rename(dir, dir+".previous"); err != nil {
					t.Skip(err)
				}
				if err := os.Symlink(source, dir); err != nil {
					t.Skip(err)
				}
			}
			if err := target.swapWorkspace(s, p, stage, target.dir, file, updated); err == nil {
				t.Fatal("恢复期间丢失备份或目录发生变化仍允许覆盖")
			}
			if entry, err := target.dir.Stat(filepath.Base(p.Database)); err != nil || !os.SameFile(entry, s.identity) {
				t.Fatal("原工作库被替换", err)
			}
			_, err = target.write(s, p, updated, before)
			if name == "设置目录转向来源" {
				if err == nil {
					t.Fatal("回退时没有拒绝新的配置目录")
				}
				if files, err := os.ReadDir(source); err != nil || len(files) != 0 {
					t.Fatal("未保护来源目录", err)
				}
			} else if err != nil {
				t.Fatal(err)
			} else if after, err := os.ReadFile(s.settingsFile); err != nil || !bytes.Equal(after, before) {
				t.Fatal("原设置回退不完整", err)
			}
		})
	}
}
