package library

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ulleo/ucm/internal/safepath"
)

// A preview is specific to both the selected backup and the active catalog.
// No path supplied by the UI is ever used as a replacement destination.
type CurrentBackup struct {
	file        os.FileInfo
	Total       int    `json:"total"`
	Fingerprint string `json:"fingerprint"`
	BackupDir   string `json:"backup_dir"`
}

var errChangedWorkspace = errors.New("当前工作库已变化或不可用，请重新选择备份并核对。")

func (s *Service) workspaceFingerprint(archive, dir, hash string) string {
	id := fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%s", archive, s.current.Database, s.viewerGeneration, dir, hash)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
}

func (s *Service) currentBackup(archive string) *CurrentBackup {
	path := s.current.Database
	if s.identity == nil || path == "" || path != s.path || s.ehBatch.Load() != nil {
		return nil
	}
	if pending := s.ehPending.Load(); pending != nil {
		if _, id := viewerLocation(path, false, s.identity); id == "" || id == pending.databaseID {
			return nil
		}
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !singleLink(path, info) || !os.SameFile(s.identity, info) {
		return nil
	}
	// A writable parent directory can permit rename over a read-only
	// file. Check access to the catalog itself without changing its bytes.
	handle, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	opened, err := handle.Stat()
	handle.Close()
	if err != nil || !os.SameFile(opened, info) {
		return nil
	}
	if checkWorkspaceJournals(path) != nil {
		return nil
	}
	dir, err := safepath.ResolveExisting(filepath.Dir(s.settingsFile))
	if err != nil {
		return nil
	}
	db, err := openReadOnly(path)
	if err != nil {
		return nil
	}
	defer db.Close()
	c := &CurrentBackup{BackupDir: dir, file: opened}
	if err := db.QueryRow("SELECT COUNT(*) FROM manga").Scan(&c.Total); err != nil {
		return nil
	}
	sum, err := digest(path)
	if err != nil {
		return nil
	}
	last, err := os.Lstat(path)
	if err != nil || !sameVersion(opened, last) {
		return nil
	}
	c.Fingerprint = s.workspaceFingerprint(archive, dir, fmt.Sprintf("%x", sum))
	return c
}

func (s *Service) checkOverwritePaths(path, rollback string, p, archived Paths) error {
	targets := []string{s.current.Database, rollback}
	if err := isolate(targets, path, s.settingsFile, s.current.Kavita, p.Kavita, archived.Kavita,
		s.current.Translations, p.Translations, archived.Translations, s.current.CookieFile, p.CookieFile); err != nil {
		return err
	}
	for _, target := range targets {
		if err := s.rejectWebPBackup(target); err != nil {
			return err
		}
	}
	_, err := s.snapshot(p).check(targets...)
	return err
}

// Keep both publication and rollback on the original directory handle.
// A reconnected external volume or a changed symlink must not redirect
// a profile (which can contain credentials) into a source directory.
type overwriteTarget struct {
	dir                          *os.Root
	name, backup, expected       string
	original, database, verified os.FileInfo
}

func (s *Service) pinOverwrite(current *CurrentBackup) (*overwriteTarget, error) {
	root, err := os.OpenRoot(current.BackupDir)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(s.settingsFile)
	entry, err := root.Lstat(name)
	if err != nil || !entry.Mode().IsRegular() || !singleLink(s.settingsFile, entry) || !sameDirectory(root, current.BackupDir) {
		root.Close()
		return nil, errChangedWorkspace
	}
	f, err := root.Open(name)
	if err != nil {
		root.Close()
		return nil, err
	}
	info, err := f.Stat()
	f.Close()
	if err != nil || !sameVersion(info, entry) {
		root.Close()
		return nil, errChangedWorkspace
	}
	return &overwriteTarget{
		dir: root, name: name, original: info, database: current.file, expected: current.Fingerprint,
		backup: filepath.Join(current.BackupDir, "ucm-before-overwrite-"+time.Now().Format("20060102-150405.000")+".ucm-backup"),
	}, nil
}

func (t *overwriteTarget) unchanged(s *Service, p Paths, expected os.FileInfo) bool {
	dir, err := safepath.ResolveExisting(filepath.Dir(s.settingsFile))
	if err != nil || dir != t.dir.Name() || !sameDirectory(t.dir, dir) {
		return false
	}
	entry, err := t.dir.Lstat(t.name)
	if err != nil || !sameVersion(entry, expected) || !singleLink(s.settingsFile, entry) {
		return false
	}
	_, err = s.snapshot(p).check(s.settingsFile)
	return err == nil
}

func (t *overwriteTarget) write(s *Service, p Paths, expected os.FileInfo, data []byte) (os.FileInfo, error) {
	if !t.unchanged(s, p, expected) {
		return nil, errChangedWorkspace
	}
	tmp := ".desktop-" + rand.Text()
	created, err := writeExclusive(t.dir, tmp, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
	if created == nil {
		return nil, err
	}
	f, statErr := t.dir.Lstat(tmp)
	if statErr != nil || !os.SameFile(f, created) {
		return nil, errChangedWorkspace
	}
	if !t.unchanged(s, p, expected) {
		// The profile may have changed independently. Only remove our
		// own temporary file if it is still outside every source.
		if _, safe := s.snapshot(p).check(filepath.Join(t.dir.Name(), tmp)); safe == nil && sameDirectory(t.dir, t.dir.Name()) {
			_ = t.dir.Remove(tmp)
		}
		return nil, errChangedWorkspace
	}
	if err == nil {
		err = t.dir.Rename(tmp, t.name)
	}
	if err != nil {
		_ = t.dir.Remove(tmp)
		return nil, err
	}
	return f, nil
}

// Keep the original source history in the recovery point. During the
// write, however, both the imported and local roots are already read-only.
func (t *overwriteTarget) saveBackup(s, incoming *Service, p Paths) error {
	_, err := s.exportBackup(t.backup, "", func(root *os.Root) bool {
		held, err := root.Stat(".")
		if err != nil || !t.unchanged(s, p, t.original) {
			return false
		}
		pinned, err := t.dir.Stat(".")
		if err != nil || !os.SameFile(held, pinned) {
			return false
		}
		if _, err := incoming.snapshot(p).check(t.backup, s.settingsFile); err != nil {
			return false
		}
		_, err = s.snapshot(p).check(t.backup)
		return err == nil
	})
	return err
}

func (t *overwriteTarget) checkBackup() error {
	entry, err := t.dir.Lstat(filepath.Base(t.backup))
	if err != nil || !sameVersion(entry, t.verified) || !entry.Mode().IsRegular() || !singleLink(t.backup, entry) {
		return errors.New("覆盖前的自动备份已变化，已取消覆盖。")
	}
	return nil
}

// All SQLite writes, including any archive-root reconciliation, finish in
// the staging file. Never persist the temporary name as the active database.
func (s *Service) replaceWorkspace(p Paths, archive string, root *os.Root, created os.FileInfo, target *overwriteTarget) (*Page, error) {
	file, err := s.checkWorking(p)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(file, created) {
		return nil, errChangedWorkspace
	}
	page, err := readPage(p.Database, 1)
	if err != nil {
		return nil, err
	}
	stage := p.Database
	p.Database = s.current.Database
	s.rememberConfig(p)
	if err := s.validatePaths(p); err != nil {
		return nil, err
	}
	// Verify that the recovery point contains the exact bytes confirmed
	// in the preview, even if another application edited the original.
	snapshot, err := openBackupArchive(target.backup)
	if err != nil {
		return nil, err
	}
	defer snapshot.Close()
	target.verified, err = snapshot.file.Stat()
	if err != nil || s.workspaceFingerprint(archive, target.dir.Name(), snapshot.digest) != target.expected {
		return nil, errChangedWorkspace
	}
	before, err := target.dir.ReadFile(target.name)
	if err != nil {
		return nil, err
	}
	err = s.publishProfile(p, func(data []byte) error {
		current := s.currentBackup(archive)
		if current == nil || current.Fingerprint != target.expected || !target.unchanged(s, p, target.original) {
			return errChangedWorkspace
		}
		if err := target.checkBackup(); err != nil {
			return err
		}
		changed := !bytes.Equal(data, before)
		profile := target.original
		if changed {
			profile, err = target.write(s, p, profile, data)
			if err != nil {
				return err
			}
		}
		err := target.swapWorkspace(s, p, stage, root, file, profile)
		if err != nil && changed {
			_, undo := target.write(s, p, profile, before)
			return errors.Join(err, undo)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	page.Name = filepath.Base(p.Database)
	s.prepareLog(p)
	return s.installWorkspace(p, file, page, false), nil
}

func (target *overwriteTarget) swapWorkspace(s *Service, p Paths, stage string, root *os.Root, file, profile os.FileInfo) error {
	dir, err := safepath.ResolveExisting(filepath.Dir(p.Database))
	if err != nil || dir != root.Name() || !sameDirectory(root, dir) || !target.unchanged(s, p, profile) {
		return errChangedWorkspace
	}
	if _, err := s.snapshot(p).check(p.Database, stage); err != nil {
		return err
	}
	src, dst := filepath.Base(stage), filepath.Base(p.Database)
	if f, err := root.Lstat(src); err != nil || !sameVersion(f, file) || !singleLink(stage, f) {
		return errChangedWorkspace
	}
	if f, err := root.Lstat(dst); err != nil || !sameVersion(f, target.database) || !singleLink(p.Database, f) {
		return errChangedWorkspace
	}
	if err := target.checkBackup(); err != nil {
		return err
	}
	if err := checkWorkspaceJournals(p.Database); err != nil {
		return err
	}
	handle, err := root.OpenFile(dst, os.O_RDWR, 0)
	if err != nil {
		return errChangedWorkspace
	}
	opened, err := handle.Stat()
	handle.Close()
	if err != nil || !sameVersion(opened, target.database) {
		return errChangedWorkspace
	}
	return root.Rename(src, dst)
}
