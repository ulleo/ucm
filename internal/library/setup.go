package library

import (
	"database/sql"
	"errors"
	"os"
	"strings"
)

type Paths struct {
	// Set only on the writer's copy. Profiles and Settings expose the selected paths.
	protected    *sourceSnapshot
	viewer       *Viewer
	Translations string  `json:"translations" yaml:"translations,omitempty"`
	CookieFile   string  `json:"-" yaml:"cookie"`
	Network      Network `json:"-" yaml:"exhentai"`
	Database     string  `json:"database" yaml:"database"`
	Download     string  `json:"ehviewer_download" yaml:"ehviewer_download,omitempty"`
	Export       string  `json:"ehviewer_database" yaml:"ehviewer_database,omitempty"`
	Kavita       string  `json:"kavita_library" yaml:"kavita_library,omitempty"`
	DisableWebP  bool    `json:"disable_webp" yaml:"disable_webp,omitempty"`
}

type Setup struct {
	ExpectedExport *string `json:"expected_ehviewer_database,omitempty"`
	RollbackKey    *string `json:"ehviewer_rollback_key,omitempty"`
	// Omitted fields preserve imported or saved values. An explicit
	// empty string clears the credential, including a legacy file fallback.
	Cookie         *string  `json:"cookie,omitempty"`
	Proxy          *string  `json:"proxy,omitempty"`
	Delay          *float64 `json:"delay,omitempty"`
	LegacyConfig   string   `json:"legacy_config"`
	LegacyDatabase string   `json:"legacy_database"`
	Mode           string   `json:"mode"`
	Paths          Paths    `json:"paths"`
}

func NewDesktop(chooseFile func() (string, error), settingsFile string) *Service {
	return &Service{chooseFile: chooseFile, settingsFile: settingsFile, autoCreate: settingsFile != ""}
}

func (s *Service) Configure(req Setup) (*Page, error) {
	if err := s.lockWrite(); err != nil {
		return nil, err
	}
	defer s.unlockWrite()
	if req.RollbackKey != nil && (req.Mode != "save" || *req.RollbackKey == "" ||
		req.ExpectedExport == nil || *req.ExpectedExport != s.current.Export) {
		return nil, errEHRollback
	}
	s.autoCreate = false
	p := req.Paths
	if err := p.resolve(); err != nil {
		return nil, err
	}
	if p.Database == "" {
		return nil, errors.New("请选择工作库。")
	}
	saved, err := s.savedPaths()
	if err != nil {
		s.activity.disable()
		return nil, err
	}
	if s.activity != nil {
		s.activity.protect(p.Download, p.Export, p.Database, p.Kavita)
	}
	if req.Mode == "open" && p.Database == saved.Database {
		if err := s.recoverEHTransaction(saved); err != nil {
			return nil, err
		}
	}
	if err := s.validatePaths(p); err != nil {
		return nil, err
	}
	if req.Delay != nil && *req.Delay < 0 {
		return nil, errors.New("请求延迟不能为负数。")
	}
	if req.Proxy != nil && strings.TrimSpace(*req.Proxy) != "" {
		if _, err := proxyURL(strings.TrimSpace(*req.Proxy)); err != nil {
			return nil, err
		}
	}
	// A new catalog starts with the active WebP preference. Never require
	// access to the last catalog just to recover another one.
	if req.Mode != "save" && saved.Database != "" {
		p.DisableWebP = saved.DisableWebP
		if s.current.Database == saved.Database {
			p.DisableWebP = s.current.DisableWebP
		}
	}
	write := &workspaceWrite{rollbackKey: req.RollbackKey}
	previous := saved
	switch req.Mode {
	case "create":
		if err := createDatabase(p); err != nil {
			return nil, err
		}
	case "import":
		if err := s.importCopy(req, &p); err != nil {
			return nil, err
		}
		if req.LegacyConfig != "" {
			break
		}
		// A bare copy may already have its own settings. Without them
		// there is no previous target to verify against.
		fallthrough
	case "open":
		stored := Paths{Database: p.Database, DisableWebP: p.DisableWebP}
		if p.Database == saved.Database {
			stored = saved
		}
		found, err := loadWorkspaceSettings(&stored)
		if err != nil {
			return nil, err
		}
		if found {
			s.noteExportUse(stored)
		}
		if req.Mode == "import" && !found {
			previous = p
			break
		}
		if p.Download == "" && p.Export == "" && p.Kavita == "" && p.Translations == "" {
			p = stored
		} else {
			p.DisableWebP, p.Network.Delay = stored.DisableWebP, stored.Network.Delay
		}
		if req.Mode == "open" && workspacePreferences(p) == workspacePreferences(stored) &&
			(req.Delay == nil || *req.Delay == p.Network.Delay) {
			write = nil
		}
		previous = stored
		if req.Mode == "import" && stored.Kavita == "" {
			previous = p // No known destination for the imported archives.
		}
	case "save":
		if req.ExpectedExport != nil && *req.ExpectedExport != s.current.Export {
			return nil, errors.New("EhViewer 导出库已更换，请重新打开设置后再保存。")
		}
		p.Network, p.CookieFile = s.current.Network, s.current.CookieFile
		write.expected = s.identity
		if write.expected == nil || p.Database != s.current.Database {
			return nil, errors.New("只可保存当前工作库的设置。")
		}
	default:
		return nil, errors.New("请选择工作库操作。")
	}
	if req.Mode != "save" && saved.Database != "" {
		// Legacy YAML can provide credentials on a newly initialized host.
		// Locally configured credentials take precedence when switching.
		if saved.Network.Cookie != "" || saved.CookieFile != "" {
			p.Network.Cookie, p.CookieFile = saved.Network.Cookie, saved.CookieFile
		}
		if saved.Network.Proxy != "" {
			p.Network.Proxy = saved.Network.Proxy
		}
	}
	if req.Cookie != nil {
		p.Network.Cookie, p.CookieFile = strings.TrimSpace(*req.Cookie), ""
	}
	if req.Proxy != nil {
		p.Network.Proxy = strings.TrimSpace(*req.Proxy)
	}
	if req.Delay != nil {
		p.Network.Delay = *req.Delay
	}
	return s.activate(p, &previous, write)
}

func createDatabase(p Paths) error {
	path := p.Database
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("无法创建工作库，请选择未占用的文件名。")
	}
	if err := f.Close(); err != nil {
		return err
	}
	db, err := openWritable(path)
	if err != nil {
		return err
	}
	_, err = db.Exec(schema)
	if err == nil {
		err = rememberArchiveRoot(db, p.Kavita)
	}
	db.Close()
	return err
}

// Only create, import and explicit settings changes write catalog preferences.
// Saving the active working copy also requires matching the open file identity.
type workspaceWrite struct {
	expected    os.FileInfo
	rollbackKey *string
}

func (s *Service) activate(p Paths, previous *Paths, write *workspaceWrite) (*Page, error) {
	file, err := s.checkWorking(p)
	if err != nil {
		return nil, err
	}
	saving := write != nil && write.expected != nil
	var rollbackKey *string
	if write != nil {
		rollbackKey = write.rollbackKey
	}
	if saving && !os.SameFile(write.expected, file) {
		return nil, errors.New("工作库文件已替换，请重新打开。")
	}
	if saving && p.Kavita != "" && p.Kavita != s.current.Kavita {
		oldTarget := s.current.Kavita
		page, err := s.saveLibrarySwitch(p, rollbackKey)
		if err == nil {
			s.viewerGeneration++
			if s.current.Kavita != oldTarget && s.onTargetSwitch != nil {
				s.onTargetSwitch()
			}
		}
		return page, err
	}
	page, err := readPage(p.Database, 1)
	if err != nil {
		return nil, err
	}
	openingAnother := !saving && previous != nil && (p.Database != previous.Database || p.Kavita != previous.Kavita)
	verify := openingAnother && page.Stats.Packed != 0 && archiveRootAvailable(p.Kavita)
	if verify || write != nil {
		page, err = s.saveWorkspace(p, page, verify, rollbackKey)
		if err != nil {
			return nil, err
		}
	} else {
		s.rememberConfig(p)
		if previous != nil {
			if err := s.saveProfile(s.settingsFile, p); err != nil {
				return nil, err
			}
		}
	}
	return s.installWorkspace(p, file, page, saving), nil
}

// Only publish a new session after both the catalog and profile are in place.
func (s *Service) installWorkspace(p Paths, file os.FileInfo, page *Page, saving bool) *Page {
	if s.identity == nil || !os.SameFile(s.identity, file) {
		s.restoreTask(p.Database)
		if s.onLibrarySwitch != nil {
			s.onLibrarySwitch()
		}
	} else if s.current.Kavita != p.Kavita && s.onTargetSwitch != nil {
		s.onTargetSwitch()
	}
	if !saving || s.current.Kavita != p.Kavita {
		s.viewerGeneration++
	}
	if v := s.viewer.Load(); v != nil {
		v.protect(p)
	}
	s.identity = file
	page.Writable = true
	s.path, s.current = p.Database, p
	return page
}

func openWritable(path string) (*sql.DB, error) {
	db, err := openSQLite(path, "mode=rw&_txlock=immediate&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
