package library

import (
	"database/sql"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/safepath"
	"github.com/ulleo/ucm/internal/tasks"
)

func (s *Service) StartWebPRestore(path string) (string, error) {
	return s.startTask("webp_restore", func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		started := time.Now()
		l, err := openWebPLibrary(db, p, report, targetCheck{})
		if err != nil {
			return tasks.Result{}, err
		}
		defer l.Close()
		l.disk = packStorage{}.defaults()
		report(1, 1, "正在核对并还原 WebP 转换备份")
		r := tasks.Result{Total: 1, WebP: &tasks.WebPResult{}}
		if err := l.restore(path, &r); err != nil {
			return tasks.Result{}, err
		}
		r.Success = 1
		r.WebP.ElapsedMS = time.Since(started).Milliseconds()
		return r, nil
	})
}

func (l *webPLibrary) restore(path string, r *tasks.Result) (err error) {
	path, err = safepath.ResolveExisting(path)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".cbz.bak") {
		return errors.New("请选择完整的 .cbz.bak 备份文件。")
	}
	file, err := os.Lstat(path)
	if err != nil {
		return err
	}
	backup := archivePath{dest: path, info: file}
	f, z, err := backup.openArchive()
	if err != nil {
		return err
	}
	defer f.Close()
	doc, _, err := readTargetDescription(z)
	if err != nil {
		return err
	}
	old, err := l.registered(doc.IDs[0])
	if err != nil {
		return err
	}
	sum, err := archiveChecksum(f)
	if err != nil {
		return err
	}

	// The backup supplies no authorization to replace a file. Only the exact
	// before/after pair committed in this working copy can be restored.
	if old.registered == "" {
		return errors.New("缺少转换后的 CBZ 登记，已停止还原。")
	}
	receipt := webPBackupReceipt{before: sum, after: old.checksum}
	check := func(db sqliteReader) error {
		return receipt.check(db, old.book.GID, l.lib.Root(), old.file.rel)
	}
	if err := check(l); err != nil {
		return err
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
	_, j.tempErr = io.Copy(j.file, io.NewSectionReader(f, 0, file.Size()))
	j.syncTemp()
	if j.tempErr != nil {
		return j.tempErr
	}
	contents, staged, err := verifyWebPArchive(j.stagedWebP(), old.book, "")
	if err != nil {
		return err
	}
	if staged != sum {
		return errors.New("还原期间备份已变化。")
	}
	j.digest, j.source = contents.Payload, contents.Source
	r.WebP.BeforeBytes, r.WebP.AfterBytes = old.file.info.Size(), file.Size()
	return l.publishWebP(j, old, staged, check, r)
}
