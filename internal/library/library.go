// Package library manages read-only and working organizer databases.
package library

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/ulleo/ucm/internal/tasks"
	_ "modernc.org/sqlite"
)

type Page struct {
	LibraryChanged bool `json:"library_changed,omitempty"`
	WarningCount   int  `json:"warning_count"`
	OriginalCount  int  `json:"original_count"`

	Stats    Stats   `json:"stats"`
	Writable bool    `json:"writable"`
	Name     string  `json:"name"`
	Total    int     `json:"total"`
	Page     int     `json:"page"`
	PageSize int     `json:"page_size"`
	Items    []Manga `json:"items"`
}

type Manga struct {
	GID          string `json:"gid"`
	SourceName   string `json:"source_name,omitempty"`
	SourceKind   string `json:"source_kind,omitempty"`
	HasToken     bool   `json:"has_token"`
	Title        string `json:"title"`
	FinalTitle   string `json:"final_title"`
	Category     string `json:"category"`
	Language     string `json:"language"`
	Status       string `json:"status"`
	HasWarning   bool   `json:"has_warning,omitempty"`
	KeptOriginal bool   `json:"kept_original,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at"`
}

type Service struct {
	ehExportCheck    atomic.Pointer[ehExportCheck] // last external DB format check, bound to its exact version
	ehReserved       atomic.Pointer[ehReservation] // remains an output until cleanup succeeds
	ehPending        atomic.Pointer[ehReceiptPin]  // workspace needed to reconcile an unacknowledged write
	ehBatch          atomic.Pointer[string]        // excludes background writers, not foreground edits
	ehEpoch          string                        // host profile generation for phone approvals
	viewer           atomic.Pointer[Viewer]
	viewerDir        string // reserved under writer even if Viewer fails to load
	viewerGeneration uint64
	removal          *removalPlan
	trash            func(string) (string, error)
	sourceHistory
	activity     *activityLog
	restoredTask string
	preview      atomic.Pointer[localPreviewTask]
	webp         atomic.Pointer[WebPInventory]
	tasks        tasks.Manager
	stopping     bool
	identity     os.FileInfo
	webPBackup   string
	stopWebP     atomic.Pointer[string]
	settingsFile string
	startupErr   error // failed profile migration blocks writes until retry
	current      Paths
	autoCreate   bool // first desktop startup only, before any explicit Configure
	// The first desktop window and a remote session can race at login.
	resumeMu       sync.Mutex
	reattachWindow atomic.Bool
	// writer pins the working copy, including rollback and post-commit
	// cleanup. When both locks are needed, always acquire writer first.
	writer          sync.Mutex
	mu              sync.RWMutex
	live            bool // validated writer is open, protected by mu
	path            string
	chooseFile      func() (string, error)
	onLibrarySwitch func()
	onTargetSwitch  func()
}

func New(chooseFile func() (string, error)) *Service {
	return &Service{chooseFile: chooseFile}
}

func (s *Service) Open() (*Page, error) {
	if s.tasks.Running() {
		return nil, errRunning
	}
	path, err := s.chooseFile()
	if err != nil {
		return nil, errors.New("无法打开文件选择窗口，请重试。")
	}
	if path == "" {
		return nil, nil
	}
	if err := s.lockWrite(); err != nil {
		return nil, err
	}
	defer s.unlockWrite()
	if err := checkViewerDatabase(s.viewerDir, path); err != nil {
		return nil, err
	}
	page, err := readPage(path, 1)
	if err == nil {
		if err := s.rememberLibrary(s.path, s.identity == nil); err != nil {
			return nil, err
		}
		v := s.viewer.Load()
		if v != nil || len(s.managedExports) > 0 {
			if err := s.rememberLibrary(path, true); err != nil {
				return nil, err
			}
		}
		if v != nil {
			v.protect(s.current)
			if err := v.CheckDirectory(); err != nil {
				return nil, err
			}
			// A temporary switch to a read-only file must also invalidate
			// phone approvals, including after reopening the working copy.
			if s.current.Download != "" {
				if err := s.revokeEHOnBrowse(v); err != nil {
					return nil, err
				}
			}
		}
		s.tasks.Restore(tasks.Progress{})
		s.preview.Store(nil)
		s.webp.Store(nil)
		s.restoredTask = ""
		s.path = path
		s.viewerGeneration++
		if s.activity.directory() != "" {
			if v == nil && s.rememberLibrary(path, true) != nil {
				s.activity.disable()
			} else {
				s.prepareLog(s.current)
			}
		}
		s.current = Paths{}
		s.identity = nil
		if s.onLibrarySwitch != nil {
			s.onLibrarySwitch()
		}
	}
	return page, err
}

func (s *Service) List(number int) (*Page, error) {
	return s.Search(number, "", "")
}

func openReadOnly(path string) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("请先选择整理库。")
	}

	db, err := openImmutable(path)
	if err != nil {
		return nil, err
	}
	var organizer, ehviewer bool
	err = db.QueryRow(`SELECT
        EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND lower(name)='manga'),
        EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND lower(name)='downloads')`).Scan(&organizer, &ehviewer)
	if err != nil {
		db.Close()
		return nil, errors.New("无法读取该文件，请检查文件权限及 SQLite 数据库格式。")
	}
	if ehviewer || !organizer {
		db.Close()
	}
	if ehviewer {
		return nil, errors.New("选中的是 EhViewer 导出库，请选择 ucm 的整理库。")
	}
	if !organizer {
		return nil, unsupported
	}

	return db, nil
}

func openImmutable(path string) (*sql.DB, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, unreadable
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return nil, unreadable
	}
	// A hard link may have committed WAL data under a different filename.
	if !singleLink(resolved, info) {
		return nil, errors.New("整理库存在硬链接，无法确认日志完整性。请关闭旧版并选择独立的数据库文件。")
	}
	// immutable=1 avoids creating SQLite sidecars, but ignores uncheckpointed changes.
	for _, suffix := range []string{"-wal", "-journal"} {
		sidecar, err := os.Stat(resolved + suffix)
		if err == nil && sidecar.Size() > 0 {
			return nil, errors.New("整理库有未合并的日志，请关闭其他使用此库的应用后再试。")
		}
		if err != nil && !os.IsNotExist(err) {
			return nil, unreadable
		}
	}
	db, err := openSQLite(resolved, "mode=ro&immutable=1")
	if err != nil {
		return nil, unreadable
	}

	return db, nil
}

func openSQLite(path, options string) (*sql.DB, error) {
	filename := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" {
		filename = "/" + filename
	}
	uri := url.URL{Scheme: "file", Path: filename, RawQuery: options}
	return sql.Open("sqlite", uri.String())
}

// readSnapshot keeps the active library and one committed version fixed for
// the whole query. Close the transaction and connection before releasing mu.
// Return the data needed for external I/O instead of holding a snapshot for it.
func readSnapshot[T any](s *Service, query func(sqliteReader) (T, error)) (T, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var zero T
	db, err := s.openReader()
	if err != nil {
		return zero, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	return query(tx)
}

func (s *Service) openReader() (*sql.DB, error) {
	if !s.live {
		return openReadOnly(s.path)
	}
	info, err := os.Lstat(s.path)
	if err != nil || !info.Mode().IsRegular() || !singleLink(s.path, info) || !os.SameFile(s.identity, info) {
		return nil, errors.New("工作库文件已替换，请重新打开。")
	}
	return openSQLite(s.path, "mode=ro&_pragma=busy_timeout(5000)")
}
