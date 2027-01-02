package library

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Keep the workspace preference separate from desktop.archive_root, which
// records ownership of existing archives even after a destination changes.
const workspaceSettingsKey = "desktop.workspace_settings"

// Explicit allowlist. Never serialize credentials or the database filename
// into a working copy, including copies that will be exported as backups.
type workspaceSettings struct {
	Version      int     `json:"version"`
	Download     string  `json:"ehviewer_download"`
	Export       string  `json:"ehviewer_database"`
	Kavita       string  `json:"kavita_library"`
	Translations string  `json:"translations"`
	DisableWebP  bool    `json:"disable_webp"`
	Delay        float64 `json:"delay"`
	// Which side of the last receipt was in use before a manual choice
	// left both paths. A new sync replaces this direction.
	FromRollback bool `json:"ehviewer_from_rollback,omitempty"`
}

func workspacePreferences(p Paths) workspaceSettings {
	return workspaceSettings{
		Version: 1, Download: p.Download, Export: p.Export, Kavita: p.Kavita,
		Translations: p.Translations, DisableWebP: p.DisableWebP, Delay: p.Network.Delay,
	}
}

func (w workspaceSettings) matches(p Paths) bool {
	w.FromRollback = false // Internal history is not a user-editable path.
	return w == workspacePreferences(p)
}

func (w workspaceSettings) valid() bool {
	for _, path := range []string{w.Download, w.Export, w.Kavita, w.Translations} {
		if path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0)) {
			return false
		}
	}
	return w.Version == 1 && w.Delay >= 0 && !math.IsInf(w.Delay, 0)
}

func readWorkspaceSettings(db sqliteReader) (workspaceSettings, bool, error) {
	var w workspaceSettings
	var raw string
	err := db.QueryRow("SELECT value FROM config WHERE key=?", workspaceSettingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return w, false, nil
	}
	if err != nil {
		return w, false, err
	}
	if json.Unmarshal([]byte(raw), &w) != nil || !w.valid() {
		return workspaceSettings{}, false, errors.New("工作库内的设置无效或版本不兼容，请检查工作库或从备份恢复。")
	}
	return w, true, nil
}

// Read only the selected database. A missing key leaves legacy YAML defaults
// in place, without upgrading the file merely because it was opened.
func loadWorkspaceSettings(p *Paths) (bool, error) {
	db, err := openReadOnly(p.Database)
	if err != nil {
		return false, err
	}
	defer db.Close()
	w, found, err := readWorkspaceSettings(db)
	if err != nil || !found {
		return false, err
	}
	p.Download, p.Export, p.Kavita, p.Translations = w.Download, w.Export, w.Kavita, w.Translations
	p.DisableWebP, p.Network.Delay = w.DisableWebP, w.Delay
	return true, nil
}

func writeWorkspaceSettings(tx *sql.Tx, p Paths) error {
	return writeWorkspacePreferences(tx, workspacePreferences(p))
}

func writeWorkspacePreferences(tx *sql.Tx, w workspaceSettings) error {
	if !w.valid() {
		return errors.New("请检查工作库路径和请求间隔。")
	}
	// A legacy trigger must not rewrite books (including their GID and
	// source/CBZ bindings) after the verified import or destination check.
	var before, after int64
	if err := tx.QueryRow("SELECT total_changes()").Scan(&before); err != nil {
		return err
	}
	if err := setLocalConfig(tx, workspaceSettingsKey, w); err != nil {
		return err
	}
	if err := tx.QueryRow("SELECT total_changes()").Scan(&after); err != nil {
		return err
	}
	if after != before+1 {
		return errors.New("工作库设置保存校验失败。")
	}
	return nil
}

func (s *Service) saveWorkspace(p Paths, page *Page, verify bool, rollbackKey *string) (*Page, error) {
	db, err := openWritable(p.Database)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if verify {
		if err := verifyLibrarySwitch(tx, p); err != nil {
			return nil, err
		}
		page, err = queryPage(tx, p.Database, 1, listFilter{})
		if err != nil {
			return nil, err
		}
	}
	return page, s.commitWorkspace(tx, p, rollbackKey)
}

// Destination changes and any packed status updates are indivisible. If
// publishing the host profile fails, the caller rolls back the transaction.
func (s *Service) commitWorkspace(tx *sql.Tx, p Paths, rollbackKey *string) error {
	next := workspacePreferences(p)
	previous, found, err := readWorkspaceSettings(tx)
	if err != nil {
		return err
	}
	next.FromRollback = previous.FromRollback
	if rollbackKey != nil || found && previous.Export != next.Export {
		r, err := readEHExport(tx)
		if err != nil {
			return err
		}
		if rollbackKey != nil && (!found || !s.validEHRollback(r, previous, p, *rollbackKey)) {
			return errEHRollback
		}
		if next.Export == r.Path || next.Export != "" && next.Export == r.Previous {
			next.FromRollback = false
		} else if previous.Export != "" && (previous.Export == r.Path || previous.Export == r.Previous) {
			next.FromRollback = previous.Export == r.Previous
		}
	}
	if err := writeWorkspacePreferences(tx, next); err != nil {
		return err
	}
	// The active catalog can be read-only or absent. Restore the actual
	// profile on disk, including any legacy fields, if SQLite cannot commit.
	before, err := os.ReadFile(s.settingsFile)
	missing := os.IsNotExist(err)
	if err != nil && !missing {
		return err
	}
	sources, downloads, locals := s.savedSources, s.savedDownloads, s.savedLocals
	s.rememberConfig(p)
	if err := s.saveProfile(s.settingsFile, p); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		s.savedSources, s.savedDownloads, s.savedLocals = sources, downloads, locals
		if missing {
			return errors.Join(err, os.Remove(s.settingsFile))
		}
		return errors.Join(err, writeProfile(s.settingsFile, before))
	}
	return nil
}
