package library

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/safepath"
	"github.com/ulleo/ucm/internal/tasks"
)

const webPBackupMarker = ".ucm-webp-backups"

// Recognize previous backup folders even after moving them or changing profiles.
// Ordinary .cbz.bak files copied into a library do not designate it as a backup.
func (s *Service) rejectWebPBackup(target string) error {
	if target == "" {
		return nil
	}
	root, err := safepath.Physical(target)
	if err != nil {
		return err
	}
	conflict := errors.New("WebP 转换备份目录不能作为目标书库，请选择独立的书库。")
	if s.webPBackup != "" && safepath.Overlaps(root, s.webPBackup) {
		return conflict
	}
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, webPBackupMarker)); err == nil {
			return conflict
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

type webPBackups struct {
	selection string
	dir       *os.Root
	batch     string
}

func (s *Service) openWebPBackups(p Paths, selection string) (*webPBackups, error) {
	if selection == "" {
		return nil, errors.New("有作品需要备份，请选择独立的备份目录。")
	}
	root, err := safepath.ResolveExisting(selection)
	if err != nil {
		return nil, fmt.Errorf("备份目录不可用：%w", err)
	}
	if err := isolate([]string{root}, s.outputs(p)...); err != nil {
		return nil, errors.New("备份目录须独立于书库、工作库和设置目录。")
	}
	if _, err := p.protectedSources().check(root); err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	if !sameDirectory(dir, root) {
		dir.Close()
		return nil, errors.New("备份目录已变化")
	}
	if err := s.rememberWebPBackup(p, root); err != nil {
		dir.Close()
		return nil, err
	}
	return &webPBackups{dir: dir, selection: selection}, nil
}

func (s *Service) rememberWebPBackup(p Paths, root string) error {
	previous := s.webPBackup
	if previous == root {
		return nil
	}
	// Directory aliases can move during inventory. Resolve only the parent
	// so the settings file itself must still be an independent regular file.
	dir, err := safepath.ResolveExisting(filepath.Dir(s.settingsFile))
	if err != nil {
		return err
	}
	path := filepath.Join(dir, filepath.Base(s.settingsFile))
	if err := checkSettingsFile(path); err != nil {
		return err
	}
	if _, err := p.protectedSources().check(path); err != nil {
		return err
	}
	s.webPBackup = root
	if err := s.saveProfile(path, s.current); err != nil {
		s.webPBackup = previous
		return err
	}
	return nil
}

func (b *webPBackups) check(p Paths) error {
	root := b.dir.Name()
	if current, err := safepath.ResolveExisting(b.selection); err != nil || current != root || !sameDirectory(b.dir, root) {
		return errors.New("备份目录已离线或变化。")
	}
	if _, err := p.protectedSources().check(root, p.Kavita); err != nil {
		return err
	}
	return isolate([]string{root}, p.Kavita)
}

func (b *webPBackups) start() error {
	if b.batch != "" {
		return nil
	}
	marker, err := b.dir.OpenFile(webPBackupMarker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		if err = marker.Close(); err != nil {
			return err
		}
	} else if !os.IsExist(err) {
		return err
	}
	name := time.Now().Format("20060102-150405") + "-" + rand.Text()[:10]
	if err := b.dir.Mkdir(name, 0700); err != nil {
		return err
	}
	b.batch = name
	return nil
}

func (b *webPBackups) name(old webPArchive) string {
	return filepath.Join(b.batch, filepath.FromSlash(strings.ReplaceAll(old.file.rel, "\\", "/"))+".bak")
}

func (b *webPBackups) save(old webPArchive, p Paths, disk packStorage, r *tasks.WebPResult) error {
	if err := b.check(p); err != nil {
		return err
	}
	if err := b.start(); err != nil {
		return err
	}
	r.BackupDir = filepath.Join(b.dir.Name(), b.batch)
	name := b.name(old)
	if err := b.dir.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	in, _, err := old.file.openArchive()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := b.dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if err == nil {
		err = disk.Sync(out)
	}
	info, statErr := out.Stat()
	err = errors.Join(err, statErr, out.Close())
	if err != nil {
		if info != nil && b.check(p) == nil {
			err = errors.Join(err, removeVerified(b.dir, name, info))
		}
		return err
	}
	r.BackupBytes += n
	return b.verify(old, p)
}

func (b *webPBackups) verify(old webPArchive, p Paths) error {
	if err := b.check(p); err != nil {
		return err
	}
	path := filepath.Join(b.dir.Name(), b.name(old))
	real, err := safepath.ResolveExisting(path)
	if err != nil || real != path {
		return errors.New("备份文件已变化或离线")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !singleLink(path, info) {
		return errors.New("备份不是独立的普通文件")
	}
	return checkWebPFile(path, old.checksum)
}

// Tag protection and series order can change without affecting ComicInfo or
// manga.updated_at. Include them with the output checksum, root and path.
const webPBackupValue = `json_array(?,?,?,
       (SELECT json_group_array(json_array(tag_def_id,origin) ORDER BY id)
        FROM tags WHERE manga_gid=m.gid),
       (SELECT json_group_array(json_array(series_id,sort_order) ORDER BY series_id)
        FROM manga_series WHERE manga_gid=m.gid))`

func webPBackupKey(gid, before string) string {
	return "desktop.webp_backup:" + gid + ":" + before
}

// Bind an independently usable copy to this exact published version.
type webPBackupReceipt struct {
	before, after string
}

func (j *packJob) recordWebP(tx *sql.Tx, root string) (int64, error) {
	gid := j.book.GID
	var writes int64
	// A legacy recovery may rely solely on the old CBZ's filename-aware
	// digest for reconnection. Preserve its verified page identity before
	// replacing that registration. Never overwrite an accepted edition.
	if j.source != "" && strings.HasPrefix(gid, "local:") {
		record, err := loadLocalRecord(tx, gid)
		if err != nil {
			return 0, err
		}
		if record.Hash == "" {
			record.Hash = j.source
			if err := saveLocalRecord(tx, gid, record); err != nil {
				return 0, err
			}
			writes++
		}
	}
	if j.receipt != nil {
		if err := j.receipt.record(tx, gid, root, j.target.rel); err != nil {
			return 0, err
		}
		writes++
	}
	return writes, nil
}

func (r webPBackupReceipt) record(tx *sql.Tx, gid, root, rel string) error {
	key := webPBackupKey(gid, r.before)
	result, err := tx.Exec(`INSERT INTO config(key,value,updated_at)
       SELECT ?,`+webPBackupValue+`,m.updated_at FROM manga m WHERE m.gid=?
       ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		key, r.after, root, rel, gid)
	if err == nil {
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.New("备份登记失败")
		}
	}
	return err
}
