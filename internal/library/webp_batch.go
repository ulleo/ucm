package library

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/ulleo/ucm/internal/safepath"
	"github.com/ulleo/ucm/internal/tasks"
	"modernc.org/sqlite"
)

const (
	webPTrialPhase   = "webp_trial"
	webPConvertPhase = "webp_convert"
)

func (s *Service) StartWebPTrial(id string, gids []string) (string, error) {
	return s.startWebP(webPTrialPhase, id, gids, "", packStorage{})
}

func (s *Service) StartWebPConversion(id string, gids []string, backupDir string) (string, error) {
	return s.startWebP(webPConvertPhase, id, gids, backupDir, packStorage{})
}

func (s *Service) startWebP(phase, id string, gids []string, backupDir string, disk packStorage) (string, error) {
	gids = slices.Clone(gids)
	return s.startTask(phase, func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		started := time.Now()
		inv := s.webp.Load()
		if inv == nil || inv.id != id {
			return tasks.Result{}, errors.New("书库盘点已失效，请重新盘点。")
		}
		items, err := inv.selectItems(gids)
		if err != nil {
			return tasks.Result{}, err
		}
		current, _ := s.tasks.Progress("")
		stopRequested := func() bool {
			stop := s.stopWebP.Load()
			return stop != nil && *stop == current.ID
		}
		r := tasks.Result{Total: len(items), WebP: &tasks.WebPResult{}}
		finish := func(stopped bool) (tasks.Result, error) {
			r.WebP.Stopped = stopped
			r.WebP.ElapsedMS = time.Since(started).Milliseconds()
			return r, nil
		}
		if stopRequested() {
			return finish(true)
		}
		l, err := openWebPLibrary(db, p, report, stopRequested)
		if errors.Is(err, errInventoryStopped) {
			return finish(true)
		}
		if err != nil {
			return tasks.Result{}, err
		}
		defer l.Close()
		if l.lib.Root() != inv.root || !os.SameFile(l.rootInfo, inv.rootInfo) {
			return tasks.Result{}, errors.New("目标书库已变化，请重新盘点。")
		}
		l.disk = disk.defaults()
		l.trial = phase == webPTrialPhase
		if !l.trial && slices.ContainsFunc(items, func(item WebPItem) bool { return item.Backup }) {
			if stopRequested() {
				return finish(true)
			}
			l.backups, err = s.openWebPBackups(p, backupDir)
			if err != nil {
				return tasks.Result{}, err
			}
			defer l.backups.dir.Close()
		}
		for i, item := range items {
			if stopRequested() {
				return finish(true)
			}
			if err := l.available(); err != nil {
				r.Errors = append(r.Errors, err.Error())
				return finish(true)
			}
			report(i+1, r.Total, "正在处理 "+item.Title)
			if err := l.convert(item, &r); err != nil {
				r.Failed++
				r.Errors = append(r.Errors, fmt.Sprintf("%s（%s）：%v", item.Title, item.GID, err))
				if stopWebPBatch(err) || l.available() != nil {
					return finish(true)
				}
			}
		}
		return finish(false)
	})
}

func (inv *WebPInventory) selectItems(gids []string) ([]WebPItem, error) {
	available := make(map[string]WebPItem)
	for _, item := range inv.Items {
		if item.Status == "ready" {
			available[item.GID] = item
		}
	}
	if len(gids) == 0 {
		return nil, errors.New("请选择待转换的作品。")
	}
	selected := make([]WebPItem, 0, len(gids))
	for _, gid := range gids {
		item, ok := available[gid]
		if !ok {
			return nil, errors.New("所选作品重复或不在待转换范围，请重新选择。")
		}
		selected = append(selected, item)
		delete(available, gid)
	}
	return selected, nil
}

// A trial uses the same encoder, ZIP writer, sync and verification as publication.
// Choose an exclusive temporary file outside the library and protected originals.
func (l *webPLibrary) openWebPTemp(j *packJob) error {
	// An existing book always has an existing parent. Never recreate a
	// vanished volume or a missing book directory during conversion.
	if err := l.available(); err != nil {
		return err
	}
	name := ".ucm-" + rand.Text() + ".tmp"
	parent := filepath.Dir(j.target.dest)
	mode := j.target.info.Mode().Perm()
	if l.trial {
		var err error
		parent, err = safepath.ResolveExisting(os.TempDir())
		if err != nil {
			return err
		}
		path := filepath.Join(parent, name)
		if _, err := l.paths.protectedSources().check(path); err != nil {
			return err
		}
		if err := isolate([]string{path}, l.paths.Kavita); err != nil {
			return err
		}
		j.targetRoot, j.target.dest = path, path
		mode = 0600
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	if !sameDirectory(dir, parent) {
		dir.Close()
		return errors.New("临时目录已变化")
	}
	f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		dir.Close()
		return err
	}
	j.dir, j.tmp, j.file = dir, name, f
	return nil
}

func (l *webPLibrary) convert(item WebPItem, r *tasks.Result) (err error) {
	old, err := l.registered(item.GID)
	if err != nil {
		return err
	}
	if old.file.rel != item.Path || old.checksum != item.checksum {
		return errors.New("盘点后 CBZ 已变化，请重新盘点。")
	}
	j := l.replacement(old)
	if err := l.openWebPTemp(j); err != nil {
		return err
	}
	defer func() {
		if j.dir != nil {
			err = errors.Join(err, j.close(l.paths))
		}
	}()
	changed, err := j.encode(old)
	if err != nil {
		return err
	}
	// Publication can append cleanup warnings, which do not represent pages.
	retained := j.result.Skipped
	after := item.Bytes
	if changed {
		staged := j.stagedWebP()
		_, sum, err := verifyWebPArchive(staged, old.book, j.digest)
		if err != nil {
			return err
		}
		after = j.prepared.Size()
		if !l.trial {
			if err := l.commitConversion(j, old, sum, item.Backup, r); err != nil {
				return err
			}
		}
	}
	if j.dir != nil {
		err := j.close(l.paths)
		j.dir = nil
		if err != nil {
			return err
		}
	}
	if changed {
		r.Success++
	} else {
		r.Skipped++
	}
	for _, warning := range retained {
		r.Warnings = append(r.Warnings, item.Title+"（"+item.GID+"）："+warning)
	}
	r.WebP.RetainedPages += len(retained)
	r.WebP.BeforeBytes += item.Bytes
	r.WebP.AfterBytes += after
	return nil
}

func (l *webPLibrary) commitConversion(j *packJob, old webPArchive, sum string, backup bool, r *tasks.Result) error {
	if !backup {
		return l.publishWebP(j, old, sum, nil, r)
	}
	if err := l.backups.save(old, l.paths, l.disk, r.WebP); err != nil {
		return fmt.Errorf("备份失败：%w", err)
	}
	j.receipt = &webPBackupReceipt{before: old.checksum, after: sum}
	verify := func(sqliteReader) error { return l.backups.verify(old, l.paths) }
	return l.publishWebP(j, old, sum, verify, r)
}

func (l *webPLibrary) replacement(old webPArchive) *packJob {
	root := l.lib.Root()
	return &packJob{
		book: old.book,
		publication: publication{
			packStorage: l.disk, old: old.file, target: old.file,
			originalRoot: root, targetRoot: root,
		},
	}
}

func (l *webPLibrary) publishWebP(j *packJob, old webPArchive, checksum string, check func(sqliteReader) error, r *tasks.Result) error {
	n := len(j.result.Skipped)
	j.replacementCheck = func(tx *sql.Tx) error {
		if err := checkCandidate(tx, old.file); err != nil {
			return err
		}
		current, err := archivePayload(tx, old.book.GID)
		if err != nil {
			return err
		}
		if current != old.registered {
			return errors.New("原 CBZ 的登记已变化，请重新盘点。")
		}
		if err := checkWebPFile(old.file.dest, old.checksum); err != nil {
			return err
		}
		if err := checkWebPFile(filepath.Join(j.dir.Name(), j.tmp), checksum); err != nil {
			return err
		}
		if err := l.available(); err != nil {
			return err
		}
		if check != nil {
			return check(tx)
		}
		matched, err := webPOriginalMatches(tx, old.book, old.info)
		if err != nil {
			return err
		}
		if !matched {
			return errors.New("原件已变化或离线，需要备份，请重新盘点。")
		}
		return nil
	}
	_, err := j.finish(l.packSession, l.paths)
	if err != nil && j.stage == "commit" {
		err = fmt.Errorf("%w：%w", errWebPCommit, err)
	}
	j.dir = nil // finish owns cleanup and rollback, including failed publication.
	r.Warnings = append(r.Warnings, j.result.Skipped[n:]...)
	return err
}

func checkWebPFile(path, expected string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	sum, err := archiveChecksum(file)
	if err != nil {
		return err
	}
	if sum != expected {
		return fmt.Errorf("文件内容已变化：%s", path)
	}
	return nil
}

func (j *packJob) encode(old webPArchive) (bool, error) {
	changed := false
	f, z, err := old.file.openArchive()
	if err == nil {
		changed, err = j.convertWebP(z, old.info.Payload)
		f.Close()
	}
	j.tempErr = err
	j.syncTemp()
	return changed, j.tempErr
}

func (j *packJob) stagedWebP() archivePath {
	return archivePath{dest: filepath.Join(j.dir.Name(), j.tmp), info: j.prepared}
}

func (s *Service) StopWebPTask(id string) bool {
	current, _ := s.tasks.Progress("")
	if id != current.ID || current.Status != "running" || (current.Phase != webPTrialPhase && current.Phase != webPConvertPhase) {
		return false
	}
	s.stopWebP.Store(&id)
	return true
}

var errWebPCommit = errors.New("工作库提交失败，已停止本批处理")

func stopWebPBatch(err error) bool {
	var dbErr *sqlite.Error
	return errors.As(err, &dbErr) || errors.Is(err, errWebPCommit) || webPVolumeError(err)
}

func (l *webPLibrary) available() error {
	root, err := safepath.ResolveExisting(l.paths.Kavita)
	if err != nil || root != l.lib.Root() {
		return errors.New("目标书库已离线或变化，请检查磁盘。")
	}
	if info, err := os.Lstat(root); err != nil || !os.SameFile(l.rootInfo, info) {
		return errors.New("目标书库已被替换。")
	}
	if _, err := l.paths.protectedSources().check(root); err != nil {
		return err
	}
	if l.backups != nil {
		return l.backups.check(l.paths)
	}
	return nil
}
