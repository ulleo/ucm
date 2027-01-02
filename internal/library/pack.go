package library

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/tasks"
)

type PackResult struct {
	Path             string   `json:"path"`
	Pages            int      `json:"pages"`
	ForcedColorPages int      `json:"forced_color_pages"`
	Rebuild          bool     `json:"rebuild"`
	Skipped          []string `json:"skipped"`
}

func (s *Service) Pack(gid string) (*PackResult, error) {
	return s.pack(gid, packStorage{})
}

func (s *Service) PackForceColor(gid string) (*PackResult, error) {
	return s.pack(gid, packStorage{forceColor: true})
}

func (s *Service) pack(gid string, disk packStorage) (*PackResult, error) {
	if err := s.reserveWriter(); err != nil {
		return nil, err
	}
	defer s.writer.Unlock()
	if s.ehBatch.Load() != nil {
		return nil, errEHBusy
	}
	db, p, err := s.openLiveWriter()
	if err != nil {
		return nil, err
	}
	defer s.closeLiveWriter(db)
	return disk.PackOne(db, p, gid)
}

// PackOne runs within WithWritable, including any post-commit cleanup.
func PackOne(db *sql.DB, p Paths, gid string) (*PackResult, error) {
	return packStorage{}.PackOne(db, p, gid)
}

type packStorage struct {
	Progress    func(tasks.PackProgress)
	Sync        func(*os.File) error
	Link        func(*os.Root, string, string) error
	Commit      func(*sql.Tx) error
	forceColor  bool
	forceRepack bool
}

func (disk packStorage) PackOne(db *sql.DB, p Paths, gid string) (*PackResult, error) {
	conn, err := db.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return disk.packOne(&packSession{Conn: conn}, p, gid)
}

func (disk packStorage) checkSettings(p Paths) error {
	if p.Kavita == "" {
		return errors.New("请先在设置中选择目标书库。")
	}
	if disk.forceColor && p.DisableWebP {
		return errors.New("请先在设置中开启「转换图片为 WebP」，再强制转换。")
	}
	return nil
}

func (disk packStorage) packOne(db *packSession, p Paths, gid string) (*PackResult, error) {
	if err := disk.checkSettings(p); err != nil {
		return nil, err
	}
	book, err := db.loadBook(db, p, gid)
	var job *packJob
	if err == nil {
		job, err = disk.startPack(db, p, book)
	}
	var result *PackResult
	if err == nil {
		if book.SeriesCount > 1 {
			job.result.Skipped = append(job.result.Skipped, seriesPackWarning(book.SeriesCount))
		}
		job.writeTemp(nil)
		job.syncTemp()
		result, err = job.finish(db, p)
	}
	if err != nil {
		return nil, db.packFailed(p, gid, err)
	}
	return result, nil
}

func (disk packStorage) defaults() packStorage {
	if disk.Commit == nil {
		disk.Commit = (*sql.Tx).Commit
	}
	if disk.Sync == nil {
		disk.Sync = (*os.File).Sync
	}
	if disk.Link == nil {
		disk.Link = (*os.Root).Link
	}
	return disk
}

func (db *packSession) packFailed(p Paths, gid string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		err = errors.New("漫画不存在，请刷新整理库。")
	}
	db.catalog = nil
	if staleErr := recheckPack(db, p, gid); staleErr != nil {
		err = fmt.Errorf("%w；更新待重打状态失败：%v", err, staleErr)
	}
	// The publication and any recovery have finished. Record only the
	// final failure for this book, outside the transaction that rolled back.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, new(packSetupError)) {
		return err
	}
	if issueErr := setBookIssue(db, gid, issuePack, err.Error()); issueErr != nil {
		return fmt.Errorf("%w；记录打包错误失败：%v", err, issueErr)
	}
	return err
}

func recheckPack(db *packSession, p Paths, gid string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	book, err := cbz.Load(tx, gid)
	if err != nil || book.Status != "packed" {
		return nil
	}
	lib, err := db.checkPaths(tx, p)
	if err != nil {
		return err
	}
	review := reviewArchive(tx, lib, book, "", failedPacking)
	if !review.stale {
		return nil
	}
	if err := review.apply(tx, gid); err != nil {
		return err
	}
	return tx.Commit()
}

// Workers only write, sync and close temporary files. Planning, publication,
// recovery and cleanup belong to the owner of the SQLite connection.
type packJob struct {
	publication
	payload      cbz.Payload
	webp         bool
	keptOriginal bool
	local        *localInput
	digest       string
	source       string
	previous     string
	book         cbz.Book
	requirePages bool
	result       PackResult
	file         *os.File
	meter        *archiveMeter
	tempErr      error
	writeTime    time.Duration
	syncTime     time.Duration
	publishTime  time.Duration
	stage        string

	replacementCheck func(*sql.Tx) error
	receipt          *webPBackupReceipt
}

func (disk packStorage) startPack(db *packSession, p Paths, book cbz.Book) (*packJob, error) {
	job, err := disk.plan(db, p, book)
	if err != nil {
		return nil, err
	}
	return job, job.openTemp(false)
}

func (disk packStorage) plan(db *packSession, p Paths, book cbz.Book) (*packJob, error) {
	lib, err := db.checkPaths(db, p)
	if err != nil {
		return nil, err
	}
	if len(book.Candidates) == 0 {
		return nil, fmt.Errorf("未分组（_unknown），请先整理到位")
	}
	root, err := archiveRoot(db, book.GID)
	if err != nil {
		return nil, err
	}
	old, err := previousArchive(db, lib, book, root)
	if err != nil {
		return nil, fmt.Errorf("名称冲突，保留旧件 %s：%w", book.PackedPath, err)
	}
	target, err := chooseArchive(lib, book, old)
	if err != nil {
		return nil, err
	}
	if err := checkCandidate(db, old); err != nil {
		return nil, err
	}
	if old.dest != target.dest {
		if err := checkCandidate(db, target); err != nil {
			return nil, err
		}
	}
	if old.info != nil && target.info != nil && !sameVersion(old.info, target.info) {
		return nil, fmt.Errorf("同一作品存在两份 CBZ，保留两份文件，请核对路径冲突：%s、%s", old.rel, target.rel)
	}
	input, err := localOriginal(db, book.GID)
	if err != nil {
		return nil, err
	}
	var previous string
	if old.info != nil || target.info != nil {
		previous, err = archivePayload(db, book.GID)
		if err != nil {
			return nil, err
		}
	}
	return &packJob{
		previous:     previous,
		local:        input,
		webp:         !p.DisableWebP,
		publication:  publication{packStorage: disk.defaults(), old: old, target: target, originalRoot: root, targetRoot: lib.Root()},
		book:         book,
		requirePages: book.PackedPath != "" && root != lib.Root() && old.info == nil && target.info == nil,
		result:       PackResult{Path: target.rel, Skipped: []string{}},
	}, nil
}

func (j *packJob) openTemp(prefetch bool) error {
	dir, err := openOutputDir(filepath.Dir(j.target.dest), prefetch)
	if err != nil {
		return err
	}
	tmp := ".ehv-" + rand.Text() + ".tmp"
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		dir.Close()
		return err
	}
	j.dir, j.tmp, j.file = dir, tmp, f
	return nil
}

func (j *packJob) writeTemp(buffer *bufio.Writer) {
	prior := j.old
	if prior.info == nil {
		prior = j.target
	}
	j.stage = "write"
	started := time.Now()
	var out io.Writer = j.file
	if j.meter != nil {
		out = j.meter
	}
	if buffer != nil {
		buffer.Reset(out)
		out = buffer
	}
	err := j.writeArchive(out, prior)
	if err == nil && buffer != nil {
		err = buffer.Flush()
	}
	j.writeTime = time.Since(started)
	j.tempErr = err
	if j.meter != nil {
		j.meter.advance(0, 1-j.meter.share, true)
	}
}

func (j *packJob) stageTemp() {
	if j.tempErr == nil {
		start := time.Now()
		j.tempErr = stageFileData(j.file)
		j.syncTime = time.Since(start)
		if j.tempErr != nil {
			j.stage = "sync"
		}
	}
}

// Always close even a failed write, keeping the identity needed for safe cleanup.
func (j *packJob) syncTemp() {
	if j.meter != nil {
		defer j.meter.tracker.synced()
	}
	f := j.file
	if j.tempErr == nil {
		started := time.Now()
		j.tempErr = j.Sync(f)
		j.syncTime += time.Since(started)
		if j.tempErr != nil {
			j.stage = "sync"
		}
	}
	j.tempErr = errors.Join(j.tempErr, j.closeTemp())
}

// Capture the identity for safe removal even when abandoning a speculative
// write. A discarded file does not need to be synced.
func (j *packJob) closeTemp() error {
	f := j.file
	prepared, statErr := f.Stat()
	closeErr := f.Close()
	j.file = nil
	if statErr != nil {
		return errors.Join(closeErr, fmt.Errorf("无法核对临时文件 %s：%w", j.tmp, statErr))
	}
	// Windows may set the final modification time only when the write handle closes.
	if closed, err := j.dir.Lstat(j.tmp); err == nil && os.SameFile(prepared, closed) && closed.Size() == prepared.Size() {
		prepared = closed
	}
	j.prepared = prepared
	return closeErr
}

func (j *packJob) removeTemp() error {
	if err := removeVerified(j.dir, j.tmp, j.prepared); err != nil {
		return fmt.Errorf("临时文件清理失败：%s（%v）", j.tmp, err)
	}
	return nil
}

func (j *packJob) close(p Paths) error {
	defer j.dir.Close()
	if j.prepared == nil {
		return nil
	}
	if err := j.checkCleanup(p); err != nil {
		return fmt.Errorf("保留临时文件 %s：%w", j.tmp, err)
	}
	return j.removeTemp()
}

func (j *packJob) finish(db *packSession, p Paths) (result *PackResult, err error) {
	err = j.tempErr
	if err == nil {
		j.stage = "publish"
		started := time.Now()
		defer func() { j.publishTime = time.Since(started) }()
	}
	defer func() {
		if err == nil {
			j.dir.Close()
		} else if issue := j.close(p); issue != nil {
			err = fmt.Errorf("%w；%s", err, issue)
		}
	}()
	if err != nil {
		return nil, err
	}
	pub := &j.publication
	book, gid, root := j.book, j.book.GID, j.originalRoot
	dir, old, target := j.dir, j.old, j.target
	rel, dest := target.rel, target.dest
	result = &j.result
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := db.loadBook(tx, p, gid)
	if err != nil || !reflect.DeepEqual(book, current) {
		return nil, fmt.Errorf("打包期间整理信息已变化，请重新打包")
	}
	if j.local != nil {
		input, err := localOriginal(tx, gid)
		if err != nil || !reflect.DeepEqual(input, j.local) {
			return nil, errors.New("打包期间本地来源登记已变化，请重新打包")
		}
	}
	lib, err := db.checkPaths(tx, p)
	if err != nil {
		return nil, err
	}
	if path, err := lib.Resolve(gid, rel); err != nil || path != dest || !sameDirectory(dir, filepath.Dir(dest)) {
		return nil, fmt.Errorf("打包期间目标路径已变化或被占用：%s", rel)
	}
	if book.PackedPath != "" {
		if currentRoot, err := archiveRoot(tx, gid); err != nil || currentRoot != root {
			return nil, errors.New("打包期间旧 CBZ 的登记书库已变化")
		}
		prior, err := previousArchive(tx, lib, book, root)
		if err != nil || old.dest != prior.dest || old.info != nil && !sameVersion(old.info, prior.info) {
			return nil, fmt.Errorf("打包期间旧 CBZ 已变化，请核对后重试")
		}
	}
	if j.replacementCheck != nil {
		if err := j.replacementCheck(tx); err != nil {
			return nil, err
		}
	} else if j.local != nil || j.source != "" || j.previous != "" {
		if err := j.verifyOutput(tx); err != nil {
			return nil, err
		}
	}
	// Keep the old edition unavailable from the first rename through
	// commit, final checks and any rollback. Other books can still be read.
	if p.viewer != nil {
		replacing := &p.viewer.replacing
		replacing.Store(&gid)
		p.viewer.replacements.Add(1)
		defer replacing.Store(nil)
	}
	err = pub.publish()
	if err == nil {
		err = db.commitArchive(tx, j, lib.Root())
		if err != nil {
			j.stage = "commit"
		}
	}
	if err != nil {
		tx.Rollback()
		return nil, pub.recover(db, p, book, err, false)
	}
	lib, checkErr := db.checkPaths(db, p)
	if checkErr != nil {
		return nil, pub.recover(db, p, book, checkErr, true)
	}
	if currentPath, checkErr := lib.Resolve(gid, rel); checkErr != nil || currentPath != dest || !pub.intact() {
		return nil, pub.recover(db, p, book, fmt.Errorf("提交期间目标文件已变化"), true)
	}
	// Clean both links in the directory just checked, before doing any
	// other work. Failed or discarded jobs revalidate separately in close.
	beforeCleanup := len(result.Skipped)
	if err := j.removeTemp(); err != nil {
		result.Skipped = append(result.Skipped, err.Error())
	}
	if pub.backup != "" {
		if err := removeVerified(dir, pub.backup, target.info); err != nil {
			result.Skipped = append(result.Skipped, fmt.Sprintf("备份清理失败：%s（%v）", pub.backup, err))
		}
	}
	if old.info != nil && target.info == nil {
		if err := cleanupOld(db, p, gid, old); err != nil {
			result.Skipped = append(result.Skipped, fmt.Sprintf("旧件清理失败：%s（%v）", old.rel, err))
		}
	}
	// Cleanup runs after commit. Its warnings cannot turn a published book
	// back into a failed pack, even if persisting the extra messages fails.
	if j.replacementCheck == nil && len(result.Skipped) != beforeCleanup {
		writes, saveErr := j.saveWarnings(db)
		db.changes += writes
		if saveErr != nil {
			result.Skipped = append(result.Skipped, "无法保存清理警告："+saveErr.Error())
		}
	}
	return result, nil
}
