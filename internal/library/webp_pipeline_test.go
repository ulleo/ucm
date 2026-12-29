package library_test

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

// Hold the first transaction open until the next ZIP is readable. Merely
// opening an empty temporary file does not demonstrate concurrent encoding.
func waitWebPPrewrite(dir, current, gid string) error {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		var next string
		for _, f := range files {
			if filepath.Ext(f.Name()) != ".tmp" || f.Name() == current {
				continue
			}
			if next != "" {
				return errors.New("提前写入了多本临时包")
			}
			next = filepath.Join(dir, f.Name())
		}
		if next != "" {
			if z, err := zip.OpenReader(next); err == nil {
				defer z.Close()
				doc, err := fs.ReadFile(z, "ComicInfo.xml")
				if err != nil || !bytes.Contains(doc, []byte("<Gid>"+gid+"</Gid>")) {
					return fmt.Errorf("临时包与下一本 %s 不符：%s，%v", gid, doc, err)
				}
				page, err := fs.ReadFile(z, "0001.webp")
				if err != nil || !bytes.HasPrefix(page, []byte("RIFF")) {
					return fmt.Errorf("下一本 %s 的临时包缺少 WebP 正文：%v", gid, err)
				}
				return nil
			}
		}
		time.Sleep(time.Millisecond)
	}
	return fmt.Errorf("首本提交前未写完下一本 %s 的临时包", gid)
}

func TestWebPPipelineOverlapsOnlyNextBook(t *testing.T) {
	for _, tc := range []struct {
		name      string
		published []string
		failed    string
		stopped   bool
	}{
		{"ordered", []string{"夏", "春", "秋"}, "", false},
		{"stop", []string{"夏"}, "", true},
		{"rollback", nil, "夏", true},
		{"changed", []string{"夏", "秋"}, "春", false},
		{"rewritten", []string{"夏", "秋"}, "春", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := webPBooks(t, "春", "夏", "秋")
			editPack(t, s, "UPDATE manga SET source_path=''")
			id, inv := webPInventory(t, s)
			items := []library.WebPItem{inv.Items[1], inv.Items[0], inv.Items[2]}
			var gids []string
			before := make(map[string][]byte)
			for _, item := range items {
				gids = append(gids, item.GID)
				before[item.Title] = readBytes(t, filepath.Join(p.Kavita, item.Path))
			}
			if tc.name == "changed" {
				editPack(t, s, `CREATE TRIGGER revise AFTER INSERT ON config WHEN NEW.key LIKE 'desktop.webp_backup:ehv:2:%'
 BEGIN UPDATE manga SET notes='已修改' WHERE gid='ehv:1'; END;`)
			}
			dir := filepath.Dir(filepath.Join(p.Kavita, items[0].Path))
			var current string
			var backups []string
			commits := 0
			disk := library.PackStorage{
				Sync: func(f *os.File) error {
					name := filepath.Base(f.Name())
					if strings.HasSuffix(name, ".cbz.bak") {
						backups = append(backups, strings.TrimSuffix(name, ".cbz.bak"))
					} else {
						current = name
					}
					return f.Sync()
				},
				Commit: func(tx *sql.Tx) error {
					commits++
					if len(backups) != commits {
						return fmt.Errorf("第 %d 次提交前的备份顺序异常：%v", commits, backups)
					}
					if commits == 1 {
						if err := waitWebPPrewrite(dir, current, items[1].GID); err != nil {
							return err
						}
						for _, item := range items[1:] {
							data, err := os.ReadFile(filepath.Join(p.Kavita, item.Path))
							if err != nil || !bytes.Equal(data, before[item.Title]) {
								return fmt.Errorf("提前替换了 %s：%v", item.GID, err)
							}
						}
						switch tc.name {
						case "rewritten":
							// Keep name, inode, size and mtime. The next book must
							// reject this version before copying it to a backup.
							next := items[1]
							path := filepath.Join(p.Kavita, next.Path)
							st, err := os.Stat(path)
							if err != nil {
								return err
							}
							data := before[next.Title]
							data[0] ^= 1
							if err := os.WriteFile(path, data, 0600); err != nil {
								return err
							}
							if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
								return err
							}
						case "stop":
							progress, err := s.TaskProgress("")
							if err != nil || !s.StopWebPTask(progress.ID) {
								return errors.New("未接受停止请求")
							}
						case "rollback":
							return errors.New("模拟提交失败")
						}
					}
					return tx.Commit()
				},
			}
			out := runScan(t, s, "webp_convert", func() (string, error) {
				return disk.StartWebP(s, id, gids, t.TempDir())
			})
			r := out.Result
			if r == nil || r.WebP == nil || r.Total != 3 || r.WebP.Stopped != tc.stopped || r.Success != len(tc.published) ||
				r.Skipped != 0 || r.Failed != len(r.Errors) || (tc.failed == "" && r.Failed != 0) ||
				(tc.failed != "" && (r.Failed != 1 || !strings.HasPrefix(r.Errors[0], tc.failed+"（"))) {
				t.Fatal(out, r)
			}
			wantBackup := tc.published
			if tc.name == "rollback" {
				wantBackup = []string{"夏"}
				if !strings.Contains(r.Errors[0], "模拟提交失败") {
					t.Fatal(r.Errors)
				}
			}
			if !slices.Equal(backups, wantBackup) || commits != len(wantBackup) {
				t.Fatalf("备份 %v，提交 %d 次，预期 %v", backups, commits, wantBackup)
			}
			var oldBytes, newBytes, backupBytes int64
			for _, item := range items {
				old := before[item.Title]
				now := readBytes(t, filepath.Join(p.Kavita, item.Path))
				if slices.Contains(tc.published, item.Title) {
					oldBytes += item.Bytes
					newBytes += int64(len(now))
				} else if !bytes.Equal(now, old) {
					t.Errorf("未提交的 %s 正式包已变化", item.GID)
				}
				if slices.Contains(wantBackup, item.Title) {
					backupBytes += item.Bytes
					if !bytes.Equal(readBytes(t, filepath.Join(r.WebP.BackupDir, item.Path+".bak")), old) {
						t.Errorf("%s 备份与原包不符", item.GID)
					}
				}
			}
			if r.WebP.BeforeBytes != oldBytes || r.WebP.AfterBytes != newBytes || r.WebP.BackupBytes != backupBytes {
				t.Errorf("转换与备份统计异常：%+v", r.WebP)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != len(items) {
				t.Errorf("临时文件残留：%v，%v", files, err)
			}
		})
	}
}

func TestWebPTrialPipelineCleansBothFilesOnStop(t *testing.T) {
	s, p := webPBooks(t, "春", "夏", "秋")
	editPack(t, s, "UPDATE manga SET source_path=''")
	id, inv := webPInventory(t, s)
	var gids []string
	var before [][]byte
	for _, item := range inv.Items {
		gids = append(gids, item.GID)
		before = append(before, readBytes(t, filepath.Join(p.Kavita, item.Path)))
	}
	tmp := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, tmp)
	}
	disk := library.PackStorage{Sync: func(f *os.File) error {
		if err := waitWebPPrewrite(tmp, filepath.Base(f.Name()), gids[1]); err != nil {
			return err
		}
		progress, err := s.TaskProgress("")
		if err != nil || !s.StopWebPTask(progress.ID) {
			return errors.New("未接受试转停止请求")
		}
		return f.Sync()
	}}
	out := runScan(t, s, "webp_trial", func() (string, error) {
		return disk.StartWebPTrial(s, id, gids)
	})
	r := out.Result
	if r == nil || r.WebP == nil || !r.WebP.Stopped || r.Success != 1 || r.Total != 3 || r.Failed+r.Skipped != 0 ||
		r.WebP.BeforeBytes != inv.Items[0].Bytes || r.WebP.BackupBytes != 0 || r.WebP.BackupDir != "" || len(r.Warnings) > 0 {
		t.Fatal(out, r)
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Errorf("试转临时文件残留：%v，%v", files, err)
	}
	for i, item := range inv.Items {
		if !bytes.Equal(readBytes(t, filepath.Join(p.Kavita, item.Path)), before[i]) {
			t.Errorf("试转改写了 %s", item.GID)
		}
	}
}

// A speculative failure can be obsolete too. The first commit restores the
// description expected by the second ZIP before its actual turn.
func TestWebPPipelineRechecksFailedPrewrite(t *testing.T) {
	s, _ := webPBooks(t, "春", "夏")
	editPack(t, s, "UPDATE manga SET source_path=''")
	id, inv := webPInventory(t, s)
	editPack(t, s, "UPDATE manga SET notes='临时修改' WHERE gid='ehv:2'")
	editPack(t, s, `CREATE TRIGGER revise AFTER INSERT ON config WHEN NEW.key LIKE 'desktop.webp_backup:ehv:1:%'
 BEGIN UPDATE manga SET notes='' WHERE gid='ehv:2'; END;`)
	out := runScan(t, s, "webp_convert", func() (string, error) {
		return s.StartWebPConversion(id, []string{"ehv:1", "ehv:2"}, t.TempDir())
	})
	r := out.Result
	if r == nil || r.WebP == nil || r.Success != 2 || r.Failed != 0 || r.WebP.BackupBytes != inv.Items[0].Bytes+inv.Items[1].Bytes {
		t.Fatal(out, r)
	}
}
