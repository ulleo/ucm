package library

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
)

// PrepareDesktop runs after the single-instance lock and before NewViewer.
// Keep it off the Wails service. A failed migration must not look like a
// fresh installation to either a background login or the main window.
func PrepareDesktop(s *Service) error {
	s.startupErr = migrateDesktop(filepath.Dir(s.settingsFile))
	if s.startupErr != nil {
		s.startupErr = fmt.Errorf("未能迁移旧版数据，已保留原文件。请检查原库和设置目录后重试。%w", s.startupErr)
	}
	return s.startupErr
}

func migrateDesktop(dest string) error {
	if info, err := os.Lstat(dest); err == nil {
		if !info.IsDir() {
			return errors.New("ucm 设置目录被占用或指向了其他位置。")
		}
		// A valid destination always wins. Never replay stale credentials
		// or resurrect an earlier database over a locally changed profile.
		if _, err := os.Lstat(filepath.Join(dest, "desktop.yaml")); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(dest)
	old := filepath.Join(parent, "EHV Organizer")
	if info, err := os.Lstat(old); os.IsNotExist(err) {
		return nil
	} else if err != nil || !info.IsDir() {
		return errors.New("旧版设置目录不可用。")
	}
	legacy := NewDesktop(nil, filepath.Join(old, "desktop.yaml"))
	if err := checkSettingsFile(legacy.settingsFile); err != nil {
		return err
	}
	p, err := legacy.savedPaths()
	if err != nil {
		return err
	}
	if p.Database == "" {
		if _, err := os.Lstat(filepath.Join(old, "workspace.db")); !os.IsNotExist(err) {
			return errors.New("发现旧工作库，请先找回配套的 desktop.yaml。")
		}
		if _, err := os.Lstat(filepath.Join(old, "viewer")); os.IsNotExist(err) {
			return nil
		}
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		if p.Database == "" {
			return nil
		}
		return errors.New("ucm 目录已存在但缺少 desktop.yaml，请核对已有数据。")
	}

	stage := filepath.Join(parent, ".ucm-"+rand.Text())
	outputs := []string{stage, dest}
	var original map[string]location
	var identity os.FileInfo
	var profileHash string
	if p.Database != "" {
		profileHash, err = digest(legacy.settingsFile)
		if err != nil {
			return err
		}
		if _, err := loadWorkspaceSettings(&p); err != nil {
			return err
		}
		identity, err = legacy.checkWorking(p)
		if err != nil {
			return err
		}
		original, err = legacy.inspect(p.Database, outputs...)
		if err != nil {
			return err
		}
	}
	safe := func() error {
		if _, err := legacy.snapshot(p).check(outputs...); err != nil {
			return err
		}
		if err := isolate(outputs, old, p.Database, p.Kavita, p.Translations, p.CookieFile, legacy.webPBackup); err != nil {
			return err
		}
		return legacy.rejectWebPBackup(dest)
	}
	if err := safe(); err != nil {
		return err
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		return err
	}
	directory, err := os.Lstat(stage)
	if err != nil || !directory.IsDir() {
		return errors.New("无法确认迁移临时目录。")
	}
	unchanged := func() bool {
		current, err := os.Lstat(stage)
		return err == nil && current.IsDir() && os.SameFile(current, directory)
	}
	published := false
	defer func() {
		if !published && unchanged() && safe() == nil {
			_ = os.RemoveAll(stage)
		}
	}()
	var stagedDB string
	if p.Database != "" {
		stagedDB = filepath.Join(stage, "workspace.db")
		// A retained byte-for-byte backup and a verified restore precede
		// the first SQL write. The original profile stays usable by old UCM.
		if err := copyVerified(p.Database, stagedDB+".backup"); err != nil {
			return err
		}
		if err := copyVerified(stagedDB+".backup", stagedDB); err != nil {
			return err
		}
		next := p
		next.Database = filepath.Join(dest, "workspace.db")
		if err := configureWorkspaceCopy(stagedDB, next, original, next.Kavita); err != nil {
			return err
		}
		legacy.rememberConfig(p)
		if err := legacy.saveProfile(filepath.Join(stage, "desktop.yaml"), next); err != nil {
			return err
		}
	}
	if err := migrateViewer(old, stage, dest, p.Database, stagedDB); err != nil {
		return err
	}
	if err := migrateLogs(old, stage); err != nil {
		return err
	}
	if p.Database != "" {
		last, err := os.Lstat(p.Database)
		if err != nil || !os.SameFile(identity, last) || !sameContents(p.Database, stagedDB+".backup") {
			return errors.New("迁移期间旧工作库已变化。")
		}
		if current, err := digest(legacy.settingsFile); err != nil || current != profileHash {
			return errors.New("迁移期间旧设置已变化。")
		}
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) || !unchanged() {
		return errors.New("迁移期间目标目录已变化。")
	}
	if err := safe(); err != nil {
		return err
	}
	if err := os.Rename(stage, dest); err != nil {
		return err
	}
	published = true
	return nil
}

// Only write to a newly restored, verified copy. Check the source and packed
// paths inside the same transaction, including changes made by triggers.
func configureWorkspaceCopy(path string, p Paths, original map[string]location, previousTarget string) error {
	db, err := openWritable(path)
	if err != nil {
		return err
	}
	defer db.Close()
	return inTransaction(db, func(tx *sql.Tx) error {
		verify := func() error {
			locations, err := checkLocations(tx)
			if err != nil || !maps.Equal(original, locations) {
				return errors.New("工作库副本校验失败，请保留原工作库。")
			}
			return nil
		}
		if err := verify(); err != nil {
			return err
		}
		if err := writeWorkspaceSettings(tx, p); err != nil {
			return err
		}
		// A restore may redirect packed books. Keep all resulting status
		// changes inside the transaction covered by the final GID check.
		if p.Kavita != previousTarget && archiveRootAvailable(p.Kavita) {
			var packed bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM manga WHERE status='packed')").Scan(&packed); err != nil {
				return err
			}
			if packed {
				if err := verifyLibrarySwitch(tx, p); err != nil {
					return err
				}
			}
		}
		return verify()
	})
}

func migrateLogs(old, stage string) error {
	dir := filepath.Join(old, "logs")
	if info, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	} else if err != nil || !info.IsDir() {
		return errors.New("旧日志目录不可用。")
	}
	for _, name := range []string{activeLog, oldLog} {
		src := filepath.Join(dir, name)
		if info, err := os.Lstat(src); os.IsNotExist(err) {
			continue
		} else if err != nil || !info.Mode().IsRegular() || !singleLink(src, info) {
			return errors.New("旧日志文件无法安全读取。")
		}
		dst := filepath.Join(stage, "logs")
		if err := os.MkdirAll(dst, 0700); err != nil {
			return err
		}
		if err := copyVerified(src, filepath.Join(dst, name)); err != nil {
			return err
		}
	}
	return nil
}
