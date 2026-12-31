package library

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ulleo/ucm/internal/safepath"
)

// Viewer serves the authenticated HTTPS service and local desktop, never bound to Wails.
// The desktop owns the books. Only identities and scan evidence live here.
type Viewer struct {
	layouts      []viewerLayout
	replacing    atomic.Pointer[string]
	replacements atomic.Uint64
	inFlight     chan struct{}
	images       chan struct{}
	iconSlots    chan struct{}
	prefetch     chan struct{}
	books        *Service
	*ViewerSettings
	mu        sync.Mutex
	bindings  []viewerRecord
	current   viewerScope
	snapshots []viewerSnapshot
	icons     []viewerImage
	sessions  map[string]*viewerSession
}

type ViewerLibrary struct {
	WorkspaceID string `json:"workspaceId"`
	TargetID    string `json:"targetId"`
	Epoch       string `json:"epoch"`
	ReadOnly    bool   `json:"readOnly"`
}

type viewerRecord struct {
	Scan                   int64
	Removed                map[string]int64
	Paths                  map[string]string
	Database, Target       string
	DatabaseKey, TargetKey string
	WorkspaceID, TargetID  string
	Secret                 string
}

type viewerScope struct {
	ViewerLibrary
	root       string
	secret     string
	generation uint64
}

func NewViewer(books *Service, stateDir string) (*Viewer, error) {
	settings, err := NewViewerSettings(stateDir)
	if err != nil {
		return nil, err
	}
	v := &Viewer{books: books, ViewerSettings: settings, inFlight: make(chan struct{}, 24), images: make(chan struct{}, 3), prefetch: make(chan struct{}, 1)}
	v.iconSlots = make(chan struct{}, 3)
	books.writer.Lock()
	defer books.writer.Unlock()
	if books.viewer.Load() == nil {
		books.viewerDir = settings.dir
	}
	if books.settingsFile != "" {
		if _, err := books.savedPaths(); err != nil {
			return nil, err
		}
	}
	if err := checkViewerDatabase(settings.dir, books.path); err != nil {
		return nil, err
	}
	if err := books.rememberLibrary(books.path, books.identity == nil); err != nil {
		return nil, err
	}
	v.protect(books.current)
	if err := v.CheckDirectory(); err != nil {
		return nil, err
	}
	data, err := v.load("libraries.json")
	if err != nil || data != nil && (json.Unmarshal(data, &v.bindings) != nil || len(v.bindings) == 0) {
		return nil, errors.New("远程阅读书库记录无法读取，请检查服务配置。")
	}
	for _, binding := range v.bindings {
		if binding.WorkspaceID == "" || binding.Database == "" || binding.DatabaseKey == "" {
			return nil, errViewerFile
		}
	}
	books.viewerDir = settings.dir
	books.viewer.Store(v)
	return v, nil
}

func (v *Viewer) protect(p Paths) {
	snap := v.books.snapshot(p)
	v.protected.Store(&snap)
}

func (v *Viewer) save(records []viewerRecord) error {
	err := v.saveJSON("libraries.json", records)
	if err == nil {
		v.bindings = records
	}
	return err
}

func (v *Viewer) Restart() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.current = viewerScope{}
	v.snapshots = nil
	v.sessions = nil
	v.layouts = nil
	v.icons = nil
}

// ResumeForLogin is called only for an authenticated, compatible session.
// A failed restore can be retried after an external drive has mounted.
func (v *Viewer) ResumeForLogin() {
	s := v.books
	s.resumeMu.Lock()
	defer s.resumeMu.Unlock()
	s.mu.RLock()
	opened := s.path != "" || s.stopping
	s.mu.RUnlock()
	if !opened {
		page, err := s.resume(false)
		if err == nil && page != nil {
			ReopeningWindow(s)
		}
	}
}

func (v *Viewer) Library() ViewerLibrary {
	return v.scope().ViewerLibrary
}

func viewerLocation(name string, directory bool, expected os.FileInfo) (string, string) {
	if name == "" {
		return "", ""
	}
	path, err := safepath.ResolveExisting(name)
	if err != nil {
		return "", ""
	}
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() != directory || !directory && !info.Mode().IsRegular() || expected != nil && !os.SameFile(expected, info) {
		return "", ""
	}
	identity, _ := viewerFileID(f)
	if identity == "" {
		return "", ""
	}
	return path, identity
}

// Lock order is the library, then Viewer. Never hold either lock while sending.
func (v *Viewer) scope() viewerScope {
	s := v.books
	s.mu.RLock()
	defer s.mu.RUnlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.scopeLocked()
}

func (v *Viewer) scopeLocked() viewerScope {
	s := v.books
	db, key := viewerLocation(s.path, false, s.identity)
	if db == "" || s.stopping {
		v.current = viewerScope{}
		return v.current
	}
	target, tk := viewerLocation(s.current.Kavita, true, nil)
	binding := viewerRecord{Database: db, DatabaseKey: key, Target: target, TargetKey: tk}
	for _, r := range v.bindings {
		if r.DatabaseKey == key && r.Database == db {
			binding.WorkspaceID = r.WorkspaceID
			if r.TargetKey == tk && r.Target == target {
				binding = r
				break
			}
		}
	}
	if binding.WorkspaceID == "" || target != "" && binding.TargetID == "" {
		if binding.WorkspaceID == "" {
			binding.WorkspaceID = rand.Text()
		}
		if target != "" {
			binding.TargetID = rand.Text()
			binding.Secret = rand.Text()
		}
		if v.save(append(v.bindings, binding)) != nil {
			return viewerScope{}
		}
	}
	candidate := viewerScope{ViewerLibrary: ViewerLibrary{WorkspaceID: binding.WorkspaceID, TargetID: binding.TargetID, ReadOnly: s.identity == nil, Epoch: v.current.Epoch}, root: target, secret: binding.Secret, generation: s.viewerGeneration}
	if v.current != candidate {
		candidate.Epoch = rand.Text()
		v.current = candidate
		v.snapshots = nil
		v.sessions = nil
		v.layouts = nil
		v.icons = nil
	}
	return v.current
}

// ExportAPK only creates a new file. The desktop supplies the verified bytes.
func (v *Viewer) ExportAPK(path string, data []byte) error {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".apk") || len(data) == 0 {
		return errors.New("请选择新的 APK 文件。")
	}
	dest, err := safepath.Physical(path)
	if err != nil {
		return err
	}
	if _, err := v.protected.Load().check(dest); err != nil {
		return err
	}
	dir, err := os.OpenRoot(filepath.Dir(dest))
	if err != nil {
		return err
	}
	defer dir.Close()
	if !sameDirectory(dir, filepath.Dir(dest)) {
		return errors.New("导出目录已更换。")
	}
	f, err := dir.OpenFile(filepath.Base(dest), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}
