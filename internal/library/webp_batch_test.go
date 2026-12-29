package library_test

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/tasks"
)

func webPBooks(t *testing.T, titles ...string) (*library.Service, library.Paths) {
	t.Helper()
	root := t.TempDir()
	p := library.Paths{Database: filepath.Join(root, "work.db"), Download: filepath.Join(root, "下载"), Kavita: filepath.Join(root, "书库"), DisableWebP: true}
	s := scanLibrary(t, p)
	for i, title := range titles {
		id := string(rune('1' + i))
		src := filepath.Join(p.Download, id+"-"+title)
		if err := os.MkdirAll(src, 0700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string]string{"page.png": coverPNG(t, 12+i, 9), "notes.txt": "笔记"} {
			if err := os.WriteFile(filepath.Join(src, name), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		editPack(t, s, "INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at) VALUES(?,?,?,'画师','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", "ehv:"+id, title, src)
		if _, err := s.Pack("ehv:" + id); err != nil {
			t.Fatal(err)
		}
	}
	return s, p
}

func webPInventory(t *testing.T, s *library.Service) (string, library.WebPInventory) {
	t.Helper()
	progress := runScan(t, s, "webp_inventory", s.StartWebPInventory)
	if progress.Status != "completed" {
		t.Fatal(progress)
	}
	result, err := s.WebPInventoryResult(progress.ID)
	if err != nil {
		t.Fatal(err)
	}
	return progress.ID, result
}

func TestWebPInventoryChecksOriginalsAndConflicts(t *testing.T) {
	s, p := webPBooks(t, "春", "夏", "秋", "冬")
	if err := os.Rename(p.Download+"/2-夏", p.Download+"/离线"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Download+"/3-秋/notes.txt", []byte("改版"), 0600); err != nil {
		t.Fatal(err)
	}
	priorCBZ(t, p.Kavita, "其他/同编号.cbz", "ehv:4")
	priorCBZ(t, p.Kavita, "其他/未登记.cbz", "ehv:5")
	_, inv := webPInventory(t, s)
	if len(inv.Items) != 4 {
		t.Fatal(inv)
	}
	for i, item := range inv.Items {
		if i == 3 {
			if item.Status != "error" || item.Problem == "" {
				t.Fatal(item)
			}
			continue
		}
		if item.Status != "ready" || item.Backup != (i > 0) || item.Bytes != int64(len(readBytes(t, filepath.Join(p.Kavita, item.Path)))) {
			t.Fatal(item)
		}
	}
}

func TestWebPBatchRechecksOtherArchivesAfterInventory(t *testing.T) {
	s, p := webPBooks(t, "春")
	const other = "其他/未登记.cbz"
	path := filepath.Join(p.Kavita, other)
	priorCBZ(t, p.Kavita, other, "ehv:2")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Allow the unregistered archive to qualify for reuse on supported volumes.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second + 10*time.Millisecond)))
	id, inv := webPInventory(t, s)
	item := inv.Items[0]
	dest := filepath.Join(p.Kavita, item.Path)
	before := readBytes(t, dest)
	trial := func() tasks.Progress {
		return runScan(t, s, "webp_trial", func() (string, error) { return s.StartWebPTrial(id, []string{item.GID}) })
	}
	convert := func() tasks.Progress {
		return runScan(t, s, "webp_convert", func() (string, error) { return s.StartWebPConversion(id, []string{item.GID}, "") })
	}
	checkConflict := func(path string, duplicate []byte) {
		t.Helper()
		for _, run := range []func() tasks.Progress{trial, convert} {
			out := run()
			r := out.Result
			if r == nil || r.Failed != 1 || r.Success != 0 || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "多份 CBZ") {
				t.Fatal(path, out, r)
			}
			if !bytes.Equal(readBytes(t, dest), before) || !bytes.Equal(readBytes(t, path), duplicate) {
				t.Fatal("冲突时改写了 CBZ", out.Phase, path)
			}
		}
		if err := os.Rename(path, path+".bak"); err != nil {
			t.Fatal(err)
		}
		if out := trial(); out.Result == nil || out.Result.Success != 1 {
			t.Fatal("移走冲突文件后仍不能试转", out, out.Result)
		}
	}

	// Keep the file identity, size and modification time while changing its Gid.
	duplicate := priorCBZ(t, p.Kavita, other, item.GID)
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if now, err := os.Stat(path); err != nil || !os.SameFile(info, now) || info.Size() != now.Size() || !info.ModTime().Equal(now.ModTime()) {
		t.Fatal("未能构造原位等长改写", info, now, err)
	}
	checkConflict(path, duplicate)

	const added = "其他/新增.cbz"
	checkConflict(filepath.Join(p.Kavita, added), priorCBZ(t, p.Kavita, added, item.GID))
	// A rejected archive can still claim the Gid in its second description.
	const invalid = "新目录/重复描述.cbz"
	checkConflict(filepath.Join(p.Kavita, invalid), priorCBZ(t, p.Kavita, invalid, "ehv:3", item.GID))
	if out := convert(); out.Result == nil || out.Result.Success != 1 || bytes.Equal(readBytes(t, dest), before) {
		t.Fatal("移走冲突文件后仍不能转换", out, out.Result)
	}
}

func TestWebPTrialUsesSelectedArchiveWithoutPublishing(t *testing.T) {
	s, p := webPBooks(t, "春", "夏")
	if err := os.Rename(p.Download, p.Download+"离线"); err != nil {
		t.Fatal(err)
	}
	id, inv := webPInventory(t, s)
	path := filepath.Join(p.Kavita, inv.Items[1].Path)
	before := readBytes(t, path)
	prior, err := s.Detail("ehv:2")
	if err != nil {
		t.Fatal(err)
	}
	out := runScan(t, s, "webp_trial", func() (string, error) { return s.StartWebPTrial(id, []string{"ehv:2"}) })
	r := out.Result
	if out.Status != "completed" || r == nil || r.Total != 1 || r.Success != 1 || r.WebP == nil || r.WebP.BeforeBytes != int64(len(before)) || r.WebP.AfterBytes <= 0 || r.WebP.BackupBytes != 0 || r.WebP.BackupDir != "" {
		t.Fatal(out, r)
	}
	after, err := s.Detail("ehv:2")
	if err != nil || prior.UpdatedAt != after.UpdatedAt || prior.PackedPath != after.PackedPath || after.Status != "packed" || !bytes.Equal(readBytes(t, path), before) {
		t.Fatal(prior, after, err)
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
}

func TestWebPConversionRechecksArchiveAndOriginalBeforePublishing(t *testing.T) {
	s, p := webPBooks(t, "春", "夏", "秋")
	id, inv := webPInventory(t, s)
	spring := filepath.Join(p.Kavita, inv.Items[0].Path)
	summer := filepath.Join(p.Kavita, inv.Items[1].Path)
	autumn := filepath.Join(p.Kavita, inv.Items[2].Path)
	// A ZIP comment changes only the container. Even a fully verified payload
	// must no longer be eligible under the old confirmation.
	archive := readBytes(t, spring)
	archive[len(archive)-2] = 1
	archive = append(archive, '!')
	if err := os.WriteFile(spring, archive, 0600); err != nil {
		t.Fatal(err)
	}
	prev := readBytes(t, summer)
	if err := os.Rename(p.Download+"/2-夏", p.Download+"/离线"); err != nil {
		t.Fatal(err)
	}
	conversion := runScan(t, s, "webp_convert", func() (string, error) { return s.StartWebPConversion(id, []string{"ehv:1", "ehv:2", "ehv:3"}, "") })
	r := conversion.Result
	if r == nil || r.Failed != 2 || r.Success != 1 || r.WebP.AfterBytes != int64(len(readBytes(t, autumn))) || r.WebP.BackupBytes != 0 || len(r.Errors) != 2 {
		t.Fatal(conversion, r)
	}
	if !bytes.Equal(readBytes(t, spring), archive) || !bytes.Equal(readBytes(t, summer), prev) {
		t.Fatal("替换了确认范围外的文件")
	}
	_, recheck := webPInventory(t, s)
	if recheck.Items[2].Status != "skip" {
		t.Fatal(recheck)
	}
}

func TestWebPConversionBacksUpOfflineBookAndRemembersDirectory(t *testing.T) {
	s, p := webPBooks(t, "春")
	if err := os.Rename(p.Download, p.Download+"离线"); err != nil {
		t.Fatal(err)
	}
	id, inv := webPInventory(t, s)
	backups := t.TempDir() + string(os.PathSeparator)
	selected, err := os.Stat(backups)
	if err != nil {
		t.Fatal(err)
	}
	checkBackupRoot := func(path string) {
		t.Helper()
		if info, err := os.Stat(path); err != nil || !os.SameFile(selected, info) {
			t.Fatalf("备份目录与选择不符：%q，预期 %q，%v", path, backups, err)
		}
	}
	item := inv.Items[0]
	path := filepath.Join(p.Kavita, item.Path)
	before := readBytes(t, path)
	convert := func(dir string) tasks.Progress {
		return runScan(t, s, "webp_convert", func() (string, error) { return s.StartWebPConversion(id, []string{item.GID}, dir) })
	}
	for _, dir := range []string{"", p.Kavita, filepath.Dir(p.Kavita), filepath.Dir(path)} {
		if p := convert(dir); p.Status != "failed" || !bytes.Equal(readBytes(t, path), before) {
			t.Fatal(p)
		}
	}
	progress := convert(backups)
	r := progress.Result
	if r == nil || r.Success != 1 || r.WebP.BeforeBytes != item.Bytes || r.WebP.BackupBytes != item.Bytes || r.WebP.AfterBytes != int64(len(readBytes(t, path))) {
		t.Fatal(progress, r)
	}
	batch := r.WebP.BackupDir
	bak := filepath.Join(batch, item.Path+".bak")
	checkBackupRoot(filepath.Dir(batch))
	if !bytes.Equal(readBytes(t, bak), before) {
		t.Fatal("备份内容与旧包不符", bak)
	}
	for _, dir := range []string{backups, batch, filepath.Dir(bak)} {
		changed := p
		changed.Kavita = dir
		if _, err := s.Configure(library.Setup{Mode: "save", Paths: changed}); err == nil || s.Settings() != p {
			t.Fatal(dir, err)
		}
	}
	s = desktop(t, filepath.Dir(p.Database))
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	_, next := webPInventory(t, s)
	checkBackupRoot(next.BackupDir)
	if next.Items[0].Status != "skip" {
		t.Fatal(next)
	}
}

func TestWebPRestoreRejectsConflictsAndRecoversExactBytes(t *testing.T) {
	for _, change := range []string{"none", "backup", "converted", "edited"} {
		t.Run(change, func(t *testing.T) {
			s, p := webPBooks(t, "春")
			if err := os.Rename(p.Download, p.Download+"离线"); err != nil {
				t.Fatal(err)
			}
			id, inv := webPInventory(t, s)
			item := inv.Items[0]
			path := filepath.Join(p.Kavita, item.Path)
			before := readBytes(t, path)
			backups := t.TempDir()
			converted := runScan(t, s, "webp_convert", func() (string, error) { return s.StartWebPConversion(id, []string{item.GID}, backups) })
			if converted.Result == nil || converted.Result.Success != 1 {
				t.Fatal(converted, converted.Result)
			}
			bak := filepath.Join(converted.Result.WebP.BackupDir, item.Path+".bak")
			switch change {
			case "backup", "converted":
				dest := bak
				if change == "converted" {
					dest = path
				}
				data := readBytes(t, dest)
				data[len(data)-2] = 1
				if err := os.WriteFile(dest, append(data, '!'), 0600); err != nil {
					t.Fatal(err)
				}
			case "edited":
				folder := "其他"
				if err := s.MoveManga(item.GID, library.MangaMove{TargetFolder: &folder}); err != nil {
					t.Fatal(err)
				}
			}
			forRestore := readBytes(t, path)
			oldBackup := readBytes(t, bak)
			s = desktop(t, filepath.Dir(p.Database))
			if _, err := s.Resume(); err != nil {
				t.Fatal(err)
			}
			restored := runScan(t, s, "webp_restore", func() (string, error) { return s.StartWebPRestore(bak) })
			if !bytes.Equal(readBytes(t, bak), oldBackup) {
				t.Fatal("还原操作修改了备份")
			}
			if change != "none" {
				if restored.Status != "failed" || !bytes.Equal(readBytes(t, path), forRestore) {
					t.Fatal(restored)
				}
				return
			}
			if restored.Result == nil || restored.Result.Success != 1 || !bytes.Equal(readBytes(t, path), before) {
				t.Fatal(restored)
			}
			s = desktop(t, filepath.Dir(p.Database))
			if _, err := s.Resume(); err != nil {
				t.Fatal(err)
			}
			_, next := webPInventory(t, s)
			if len(next.Items) != 1 || next.Items[0].Status != "ready" {
				t.Fatal(next)
			}
		})
	}
}

func TestWebPBatchFailuresPreserveCopiesAndStopOnSystemErrors(t *testing.T) {
	failures := []string{"backup", "full", "commit", "receipt", "offline", "lostReceipt", "path", "payload", "comicInfo", "sourcePath"}
	for name := range webPVolumeFailures {
		failures = append(failures, name)
	}
	for _, failure := range failures {
		t.Run(failure, func(t *testing.T) {
			s, p := webPBooks(t, "春", "夏", "秋")
			if err := os.Rename(p.Download, p.Download+"离线"); err != nil {
				t.Fatal(err)
			}
			id, inv := webPInventory(t, s)
			backups := t.TempDir()
			var paths []string
			var originals [][]byte
			for _, item := range inv.Items {
				path := filepath.Join(p.Kavita, item.Path)
				paths = append(paths, path)
				originals = append(originals, readBytes(t, path))
			}
			if failure == "receipt" {
				editPack(t, s, `CREATE TRIGGER refuse BEFORE INSERT ON config WHEN NEW.key LIKE 'desktop.webp_backup:ehv:2:%'
 BEGIN SELECT RAISE(IGNORE); END;`)
			}
			if change := map[string]string{
				"lostReceipt": "DELETE FROM config WHERE key=NEW.key",
				"path":        "UPDATE manga SET packed_path='wrong.cbz' WHERE gid='ehv:2'",
				"payload":     "UPDATE config SET value='wrong' WHERE key='desktop.archive_payload:ehv:2'",
				"sourcePath":  "UPDATE manga SET source_path='' WHERE gid='ehv:2'",
				"comicInfo":   "UPDATE manga SET notes='提交时改变了备注' WHERE gid='ehv:2'",
			}[failure]; change != "" {
				editPack(t, s, `CREATE TRIGGER redirect AFTER INSERT ON config WHEN NEW.key LIKE 'desktop.webp_backup:ehv:2:%'
 BEGIN `+change+`; END;`)
			}
			commits := 0
			disk := library.PackStorage{
				Commit: func(tx *sql.Tx) error {
					commits++
					if failure == "commit" && commits == 2 {
						return errors.New("提交失败")
					}
					return tx.Commit()
				},
				Sync: func(file *os.File) error {
					if commits == 1 {
						if err := webPVolumeFailures[failure]; err != nil {
							return err
						}
						switch failure {
						case "full":
							return syscall.ENOSPC
						case "offline":
							if err := os.Rename(backups, backups+"离线"); err != nil {
								return syscall.ENODEV
							}
							return file.Sync()
						case "backup":
							if strings.HasSuffix(file.Name(), "夏.cbz.bak") {
								return errors.New("单本备份失败")
							}
						}
					}
					return file.Sync()
				},
			}
			result := runScan(t, s, "webp_convert", func() (string, error) { return disk.StartWebP(s, id, []string{"ehv:1", "ehv:2", "ehv:3"}, backups) })
			r := result.Result
			stop := failure != "backup"
			wantSuccess := 1
			if !stop {
				wantSuccess = 2
			}
			if r == nil || r.WebP.Stopped != stop || r.Failed != 1 || len(r.Errors) != 1 || r.Success != wantSuccess {
				t.Fatal(result, r)
			}
			for i, path := range paths {
				unchanged := bytes.Equal(readBytes(t, path), originals[i])
				if unchanged != (i == 1 || i == 2 && stop) {
					t.Fatal("替换范围不符", path)
				}
			}
			_, again := webPInventory(t, s)
			if again.Items[0].Status != "skip" || again.Items[1].Status != "ready" {
				t.Fatal(again)
			}
		})
	}
}

func TestWebPCommitFailureCountsOnlySavedBackup(t *testing.T) {
	s, p := webPBooks(t, "春")
	if err := os.WriteFile(filepath.Join(p.Download, "1-春", "long.png"), []byte(coverPNG(t, 1, 18000)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pack("ehv:1"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p.Download, p.Download+"离线"); err != nil {
		t.Fatal(err)
	}
	id, inv := webPInventory(t, s)
	item := inv.Items[0]
	dest := filepath.Join(p.Kavita, item.Path)
	before := readBytes(t, dest)
	backups := t.TempDir()
	disk := library.PackStorage{Commit: func(*sql.Tx) error { return errors.New("模拟提交失败") }}
	out := runScan(t, s, "webp_convert", func() (string, error) {
		return disk.StartWebP(s, id, []string{item.GID}, backups)
	})
	r := out.Result
	if r == nil || r.Failed != 1 || !r.WebP.Stopped || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "模拟提交失败") {
		t.Fatal(out, r)
	}
	if r.WebP.RetainedPages != 0 || len(r.Warnings) != 0 || r.WebP.BeforeBytes != 0 || r.WebP.AfterBytes != 0 {
		t.Errorf("失败作品计入了转换结果：%+v，%v", r.WebP, r.Warnings)
	}
	bak := filepath.Join(r.WebP.BackupDir, item.Path+".bak")
	if r.WebP.BackupBytes != item.Bytes || !bytes.Equal(readBytes(t, bak), before) || !bytes.Equal(readBytes(t, dest), before) {
		t.Fatal("旧包和已落盘的备份应保留", r.WebP)
	}
}

func TestWebPBatchDetectsPathClaimedByBackupTrigger(t *testing.T) {
	s, p := webPBooks(t, "春", "夏")
	if err := os.Rename(p.Download, p.Download+"离线"); err != nil {
		t.Fatal(err)
	}
	id, inv := webPInventory(t, s)
	second := filepath.Join(p.Kavita, inv.Items[1].Path)
	before := readBytes(t, second)
	editPack(t, s, `CREATE TRIGGER claim AFTER INSERT ON config WHEN NEW.key LIKE 'desktop.webp_backup:ehv:1:%'
 BEGIN INSERT INTO manga(gid,title,source_path,packed_path,status,created_at,updated_at)
 SELECT 'ehv:3','占用','',packed_path,'organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM manga WHERE gid='ehv:2'; END;`)
	backups := t.TempDir()
	out := runScan(t, s, "webp_convert", func() (string, error) {
		return s.StartWebPConversion(id, []string{"ehv:1", "ehv:2"}, backups)
	})
	r := out.Result
	if r == nil || r.Success != 1 || r.Failed != 1 || !bytes.Equal(readBytes(t, second), before) {
		t.Fatal(out, r)
	}
}

func TestWebPBatchStopsBeforeFinishingRescan(t *testing.T) {
	s, p := webPBooks(t, "春", "夏", "秋", "冬")
	if err := os.Rename(p.Download, p.Download+"离线"); err != nil {
		t.Fatal(err)
	}
	id, inv := webPInventory(t, s)
	gids := []string{"ehv:1", "ehv:2"}
	backups := t.TempDir()
	for _, phase := range []string{"webp_trial", "webp_convert"} {
		out := runScan(t, s, phase, func() (string, error) {
			var task string
			var err error
			if phase == "webp_trial" {
				task, err = s.StartWebPTrial(id, gids)
			} else {
				task, err = s.StartWebPConversion(id, gids, backups)
			}
			if err == nil && !s.StopWebPTask(task) {
				t.Error("未接受停止请求")
			}
			return task, err
		})
		r := out.Result
		if r == nil || r.WebP == nil || !r.WebP.Stopped || r.Total != 2 || r.Success+r.Failed+r.Skipped != 0 || len(r.Errors) != 0 || out.Current >= len(inv.Items) {
			t.Error(out, r)
		}
	}
	_, after := webPInventory(t, s)
	if after.BackupDir != inv.BackupDir || after.Items[0].Status != "ready" || after.Items[1].Status != "ready" {
		t.Fatal("停止时改写了备份设置或作品", after)
	}
}

func TestWebPBatchStopsAfterCurrentBook(t *testing.T) {
	s, p := webPBooks(t, "春", "夏")
	id, inv := webPInventory(t, s)
	second := filepath.Join(p.Kavita, inv.Items[1].Path)
	before := readBytes(t, second)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	disk := library.PackStorage{Sync: func(file *os.File) error {
		entered <- struct{}{}
		<-release
		return file.Sync()
	}}
	task, err := disk.StartWebP(s, id, []string{"ehv:1", "ehv:2"}, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("未开始处理")
	}
	if _, err := s.List(1); err != nil {
		t.Error(err)
	}
	if _, err := s.Pack("ehv:2"); err == nil {
		t.Error("转换期间未拦截并发写入")
	}
	if s.StopWebPTask(id) || !s.StopWebPTask(task) {
		t.Error("停止请求未绑定当前任务")
	}
	if snapshot, err := s.TaskProgress(""); err != nil || !snapshot.Stopping || snapshot.EstimatedEndMS != 0 {
		t.Error("重载窗口后不应继续显示整批剩余时间", snapshot, err)
	}
	close(release)
	result := runScan(t, s, "webp_convert", func() (string, error) { return task, nil })
	if result.Result == nil || result.Result.Success != 1 || !result.Result.WebP.Stopped || !bytes.Equal(readBytes(t, second), before) || s.StopWebPTask(task) {
		t.Fatal(result, result.Result)
	}
	_, after := webPInventory(t, s)
	if after.Items[0].Status != "skip" || after.Items[1].Status != "ready" {
		t.Fatal(after)
	}
}

func TestWebPRetryLocalMixedArchiveDoesNotRewriteOrBackUpUnchangedPages(t *testing.T) {
	s, src := newLocalSource(t)
	p := s.Settings()
	p.DisableWebP = true
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(src.Root, "四季.zip")
	writeLegacy(t, path, oldEntry{"1.png", coverPNG(t, 8, 11), 0}, oldEntry{"2.png", coverPNG(t, 1, 18000), 0})
	gid := groupedLocalBook(t, s, src, "四季.zip")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(p.Kavita, packed.Path)
	id, inv := webPInventory(t, s)
	if inv.Items[0].Backup {
		t.Fatal("本地原件已核验却要求备份", inv)
	}
	convert := func(id, dir string) tasks.Result {
		t.Helper()
		out := runScan(t, s, "webp_convert", func() (string, error) { return s.StartWebPConversion(id, []string{gid}, dir) })
		if out.Result == nil || out.Result.WebP.RetainedPages != 1 || len(out.Result.Warnings) != 1 || !strings.Contains(out.Result.Warnings[0], "2.png") {
			t.Fatal(out, out.Result)
		}
		return *out.Result
	}
	if result := convert(id, ""); result.Success != 1 {
		t.Fatal(result)
	}
	before := readBytes(t, dest)
	if err := os.Rename(path, path+".offline"); err != nil {
		t.Fatal(err)
	}
	backups := t.TempDir()
	next, inv := webPInventory(t, s)
	if inv.Items[0].Status != "ready" || !inv.Items[0].Backup {
		t.Fatal(inv)
	}
	if r := convert(next, backups); r.Skipped != 1 || r.WebP.BeforeBytes != r.WebP.AfterBytes || r.WebP.BackupBytes != 0 || !bytes.Equal(readBytes(t, dest), before) {
		t.Fatal(r)
	}
	if files, err := os.ReadDir(backups); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestWebPBatchRechecksBackupAliasBeforeWriting(t *testing.T) {
	s, p := webPBooks(t, "春")
	if err := os.WriteFile(filepath.Join(p.Download, "1-春", "notes.txt"), []byte("换版"), 0600); err != nil {
		t.Fatal(err)
	}
	id, inv := webPInventory(t, s)
	dest := filepath.Join(p.Kavita, inv.Items[0].Path)
	before := readBytes(t, dest)
	backups := t.TempDir()
	alias := filepath.Join(t.TempDir(), "备份")
	if err := os.Symlink(backups, alias); err != nil {
		t.Skip(err)
	}
	disk := library.PackStorage{Sync: func(file *os.File) error {
		if strings.HasSuffix(file.Name(), ".tmp") {
			if err := os.Rename(alias, alias+".old"); err != nil {
				return err
			}
			if err := os.Symlink(p.Download, alias); err != nil {
				return err
			}
		}
		return file.Sync()
	}}
	out := runScan(t, s, "webp_convert", func() (string, error) { return disk.StartWebP(s, id, []string{"ehv:1"}, alias) })
	if out.Result == nil || out.Result.Failed != 1 || !out.Result.WebP.Stopped || !bytes.Equal(readBytes(t, dest), before) {
		t.Fatal(out, out.Result)
	}
	if files, err := os.ReadDir(p.Download); err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
}

func TestWebPBatchStopsWhenWorkingCopyReplacedDuringEncoding(t *testing.T) {
	s, p := webPBooks(t, "春", "夏")
	id, inv := webPInventory(t, s)
	dest := filepath.Join(p.Kavita, inv.Items[0].Path)
	before := readBytes(t, dest)
	var renameErr error
	disk := library.PackStorage{Sync: func(file *os.File) error {
		renameErr = os.Rename(p.Database, p.Database+".offline")
		if renameErr != nil {
			return renameErr
		}
		return file.Sync()
	}}
	out := runScan(t, s, "webp_convert", func() (string, error) { return disk.StartWebP(s, id, []string{"ehv:1", "ehv:2"}, "") })
	if renameErr != nil {
		t.Skipf("系统已锁定工作库：%v", renameErr)
	}
	if out.Result == nil || !out.Result.WebP.Stopped || out.Result.Success != 0 || !bytes.Equal(readBytes(t, dest), before) {
		t.Fatal(out, out.Result)
	}
}

func webPPicture(t *testing.T) []byte {
	t.Helper()
	picture, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	return picture
}

func TestWebPConversionOnlyRenumbersExistingWebPAndKeepsAttachments(t *testing.T) {
	s, p := webPBooks(t, "春")
	picture := webPPicture(t)
	if err := os.WriteFile(filepath.Join(p.Download, "1-春", "page.png"), picture, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pack("ehv:1"); err != nil {
		t.Fatal(err)
	}
	id, inv := webPInventory(t, s)
	out := runScan(t, s, "webp_convert", func() (string, error) { return s.StartWebPConversion(id, []string{"ehv:1"}, "") })
	if out.Result == nil || out.Result.Success != 1 || out.Result.WebP.RetainedPages != 0 {
		t.Fatal(out, out.Result)
	}
	checkLocalCBZ(t, filepath.Join(p.Kavita, inv.Items[0].Path), "ehv:1", oldEntry{"notes.txt", "笔记", 0}, oldEntry{"0001.webp", string(picture), 0})
	_, finished := webPInventory(t, s)
	if finished.Items[0].Status != "skip" {
		t.Fatal(finished)
	}
}

func TestWebPRejectsTruncatedOriginalBeforeCopyOrSkip(t *testing.T) {
	s, p := webPBooks(t, "春")
	dir := filepath.Join(p.Download, "1-春")
	src := filepath.Join(dir, "page.png")
	picture := webPPicture(t)
	if err := os.WriteFile(src, picture[:len(picture)-1], 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"page.png", "0001.webp"} {
		if name != "page.png" {
			if err := os.Rename(src, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Pack("ehv:1"); err != nil {
			t.Fatal(err)
		}
		_, inv := webPInventory(t, s)
		if item := inv.Items[0]; item.Status != "error" || !strings.Contains(item.Problem, name) {
			t.Errorf("截断的 WebP 未标记为异常：%+v", item)
		}
	}
	p.DisableWebP = false
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pack("ehv:1"); err == nil || !strings.Contains(err.Error(), "0001.webp") {
		t.Fatal("日常打包未拦截截断的 WebP", err)
	}
}

func TestWebPBadJPEGHeaderIsABatchError(t *testing.T) {
	s, p := webPBooks(t, "春", "夏")
	_, inv := webPInventory(t, s)
	dest := filepath.Join(p.Kavita, inv.Items[0].Path)
	before := readBytes(t, dest)
	dir := filepath.Join(p.Download, "1-春")
	if err := os.WriteFile(filepath.Join(dir, "z.jpg"), append(make([]byte, 128), 0xff, 0xd9), 0600); err != nil {
		t.Fatal(err)
	}
	p.DisableWebP = false
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "UPDATE manga SET status='organized'")
	id, err := s.StartPackAll()
	if err != nil {
		t.Fatal(err)
	}
	r := awaitPack(t, s, id)
	if r.Failed != 1 || r.Success != 1 || len(r.Warnings) != 0 || len(r.Errors) != 1 ||
		!strings.Contains(r.Errors[0], "ehv:1：第 2 页 z.jpg") || !strings.Contains(r.Errors[0], "JPEG 文件头") {
		t.Fatalf("损坏页应进入错误列表，其他书继续入库：%+v", r)
	}
	if !bytes.Equal(readBytes(t, dest), before) {
		t.Fatal("打包失败替换了原包")
	}
}

func TestWebPConversionRejectsDamagedPages(t *testing.T) {
	// Four-frame APNG from the codec composition test. Damage the last frame
	// inside a ZIP whose own CRC and registered payload will still be valid.
	apng, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAMAAAABCAYAAAAb4BS0AAAACGFjVEwAAAAEAAAAAQvKVkYAAAAaZmNUTAAAAAAAAAADAAAAAQAAAAAAAAAAAAIAAAAAZPzJJwAAABdJREFUeJxi+M/A8B+EGRgYGAABAAD//yHrA/3J+7jSAAAAGmZjVEwAAAABAAAAAgAAAAEAAAAAAAAAAAADAAACAVA82A8AAAAWZmRBVAAAAAJ4nGIAg/8M/wEBAAD//wQFAf8SUyTeAAAAGmZjVEwAAAADAAAAAQAAAAEAAAAAAAAAAAAEAAABAPD2MgoAAAATZmRBVAAAAAR4nGIAAUAAAAD//wAFAAHK+n7QAAAAGmZjVEwAAAAFAAAAAQAAAAEAAAACAAAAAAAFAAAAARYs0dYAAAAVZmRBVAAAAAZ4nGJg+M/wHxAAAP//BAEB/2vtH2QAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	apng[bytes.LastIndex(apng, []byte("fdAT"))+9] ^= 1
	png := []byte(coverPNG(t, 4, 3))
	png[bytes.Index(png, []byte("IDAT"))+4] ^= 1
	long := []byte(coverPNG(t, 1, 16384))
	long[len(long)-13] ^= 1
	for name, data := range map[string][]byte{
		"PNG": png, "APNG": apng, "oversizedPNG": long, "empty": nil,
		"missingJPEGHeader": {0xed, 0xfc, 0x5f, 0xd5, 0xff, 0xd9},
	} {
		t.Run(name, func(t *testing.T) {
			s, p := webPBooks(t, "春", "夏")
			_, inv := webPInventory(t, s)
			dest := filepath.Join(p.Kavita, inv.Items[0].Path)
			before := readBytes(t, dest)
			page := filepath.Join(p.Download, "1-春", "page.png")
			if err := os.WriteFile(page, data, 0600); err != nil {
				t.Fatal(err)
			}
			p.DisableWebP = false
			if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Pack("ehv:1"); err == nil || !strings.Contains(err.Error(), "page.png") || !bytes.Equal(readBytes(t, dest), before) {
				t.Error("日常打包未拦截损坏的正文", err)
			}

			// Reproduce a legacy package, then take the originals offline.
			p.DisableWebP = true
			if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Pack("ehv:1"); err != nil {
				t.Fatal(err)
			}
			before = readBytes(t, dest)
			if err := os.Rename(p.Download, p.Download+".offline"); err != nil {
				t.Fatal(err)
			}
			id, _ := webPInventory(t, s)
			trial := runScan(t, s, "webp_trial", func() (string, error) {
				return s.StartWebPTrial(id, []string{"ehv:1"})
			})
			if r := trial.Result; r == nil || r.Failed != 1 || len(r.Warnings) != 0 || len(r.Errors) != 1 ||
				!strings.Contains(r.Errors[0], "第 1 页 page.png") || !bytes.Equal(readBytes(t, dest), before) {
				t.Fatal("试转应报告损坏页并保留旧包", trial, r)
			}
			out := runScan(t, s, "webp_convert", func() (string, error) {
				return s.StartWebPConversion(id, []string{"ehv:1", "ehv:2"}, t.TempDir())
			})
			r := out.Result
			if r == nil || r.Failed != 1 || r.Success != 1 || r.WebP.RetainedPages != 0 || len(r.Warnings) != 0 || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "page.png") || !bytes.Equal(readBytes(t, dest), before) {
				t.Fatal("损坏页应只中止当本，保留唯一旧包", out, r)
			}
		})
	}
}

func TestWebPConversionRequiresRegisteredLocalPayload(t *testing.T) {
	s, src := newLocalSource(t)
	legacyPacking(t, s)
	localPage(t, src.Root, "春", coverPNG(t, 8, 9))
	gid := groupedLocalBook(t, s, src, "春")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Settings().Kavita, packed.Path)
	before := readBytes(t, path)
	id, _ := webPInventory(t, s)
	editPack(t, s, "DELETE FROM config WHERE key=?", "desktop.archive_payload:"+gid)
	out := runScan(t, s, "webp_convert", func() (string, error) {
		return s.StartWebPConversion(id, []string{gid}, t.TempDir())
	})
	_, inv := webPInventory(t, s)
	if out.Result == nil || out.Result.Failed != 1 || !bytes.Equal(readBytes(t, path), before) ||
		len(inv.Items) != 1 || inv.Items[0].Status != "error" || inv.Items[0].Problem == "" {
		t.Fatal("本地包缺少登记指纹，不能重新授权转换", out, inv)
	}
}

func TestWebPConversionKeepsArchiveOnlyLocalBookReconnectable(t *testing.T) {
	s, src := newLocalSource(t)
	legacyPacking(t, s)
	localPage(t, src.Root, "春", coverPNG(t, 8, 9))
	gid := groupedLocalBook(t, s, src, "春")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	// Older target scans registered the package without a local.Record.
	editPack(t, s, "UPDATE manga SET source_path='' WHERE gid=?", gid)
	editPack(t, s, "DELETE FROM config WHERE key=?", "desktop.local_book:"+gid)
	check := func() library.LocalPreview {
		t.Helper()
		scan := localPreview(t, s, src)
		if len(scan.Items) != 1 || scan.Items[0].State != "reconnect" || scan.Items[0].GID != gid {
			t.Fatalf("旧包未能接回同一本书：%+v", scan.Items)
		}
		return scan
	}
	check()
	// A legacy trigger can replace the missing fingerprint write with an
	// unrelated one, leaving SQLite's total number of changes unchanged.
	path := filepath.Join(s.Settings().Kavita, packed.Path)
	before := readBytes(t, path)
	editPack(t, s, `CREATE TRIGGER ignore_origin BEFORE INSERT ON config WHEN NEW.key LIKE 'desktop.local_book:%'
 BEGIN INSERT INTO config(key,value,updated_at) VALUES('sample','v',CURRENT_TIMESTAMP);
 SELECT RAISE(IGNORE); END;`)
	convert := func() tasks.Progress {
		t.Helper()
		id, _ := webPInventory(t, s)
		return runScan(t, s, "webp_convert", func() (string, error) {
			return s.StartWebPConversion(id, []string{gid}, t.TempDir())
		})
	}
	out := convert()
	if r := out.Result; r == nil || r.Failed != 1 || !r.WebP.Stopped || !bytes.Equal(readBytes(t, path), before) {
		t.Fatal(out, r)
	}
	check()
	editPack(t, s, "DROP TRIGGER ignore_origin")
	out = convert()
	if out.Result == nil || out.Result.Success != 1 {
		t.Fatal(out, out.Result)
	}
	check()
	bak := filepath.Join(out.Result.WebP.BackupDir, packed.Path+".bak")
	out = runScan(t, s, "webp_restore", func() (string, error) { return s.StartWebPRestore(bak) })
	if out.Result == nil || out.Result.Success != 1 {
		t.Fatal(out, out.Result)
	}
	applyLocal(t, s, src, check(), library.LocalChoice{Path: "春", Action: "reconnect", GID: gid})
	if book, err := s.Detail(gid); err != nil || book.Status != "packed" || book.SourcePath != filepath.Join(src.Root, "春") {
		t.Fatal(book, err)
	}
}

func TestWebPReplacementRollsBackChangedLocalFingerprint(t *testing.T) {
	s, src := newLocalSource(t)
	legacyPacking(t, s)
	localPage(t, src.Root, "春", coverPNG(t, 8, 9))
	gid := groupedLocalBook(t, s, src, "春")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Settings().Kavita, packed.Path)
	original := readBytes(t, path)
	const change = `CREATE TRIGGER change_hash AFTER UPDATE OF packed_path ON manga
 BEGIN UPDATE config SET value=json_set(value,'$.hash','wrong') WHERE key='desktop.local_book:'||NEW.gid; END;`
	check := func(want []byte) {
		t.Helper()
		if !bytes.Equal(readBytes(t, path), want) {
			t.Fatal("提交失败后正式包已变化")
		}
		if got := targetScan(t, s); got.Verified != 1 || got.Review != 0 || got.RestoredPacked != 0 {
			t.Fatal(got)
		}
		if scan := localPreview(t, s, src); len(scan.Items) != 1 || scan.Items[0].GID != gid || scan.Items[0].State != "same" {
			t.Fatal("原件被误判为换版", scan.Items)
		}
	}
	id, _ := webPInventory(t, s)
	editPack(t, s, change)
	out := runScan(t, s, "webp_convert", func() (string, error) {
		return s.StartWebPConversion(id, []string{gid}, "")
	})
	if r := out.Result; r == nil || r.Failed != 1 || !r.WebP.Stopped || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "原件指纹") {
		t.Fatal(out, r)
	}
	check(original)

	editPack(t, s, "DROP TRIGGER change_hash")
	dir := filepath.Join(src.Root, "春")
	if err := os.Rename(dir, dir+"离线"); err != nil {
		t.Fatal(err)
	}
	id, _ = webPInventory(t, s)
	out = runScan(t, s, "webp_convert", func() (string, error) {
		return s.StartWebPConversion(id, []string{gid}, t.TempDir())
	})
	if out.Result == nil || out.Result.Success != 1 {
		t.Fatal(out, out.Result)
	}
	backup := filepath.Join(out.Result.WebP.BackupDir, packed.Path+".bak")
	converted := readBytes(t, path)
	if err := os.Rename(dir+"离线", dir); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, change)
	out = runScan(t, s, "webp_restore", func() (string, error) { return s.StartWebPRestore(backup) })
	if out.Status != "failed" || !strings.Contains(out.Message, "原件指纹") || !bytes.Equal(readBytes(t, backup), original) {
		t.Fatal(out)
	}
	check(converted)
}
