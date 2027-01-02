package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/ulleo/ucm/internal/safepath"
)

const ehExportFile = "eh-export-pending.json"

type ehExportPending struct {
	Key, DirectoryID, FileID string
}

type ehExportStage struct {
	pending      ehExportPending
	dir, current string
	root         *os.Root
	settings     *ViewerSettings
	active       func() bool
}

func (st *ehExportStage) temp() string            { return ".ucm-" + st.pending.Key + ".part" }
func (st *ehExportStage) final() string           { return st.pending.Key + ".db" }
func (st *ehExportStage) path(name string) string { return filepath.Join(st.dir, name) }

func exportDirectory(s *Service) (string, error) {
	dir, err := safepath.Physical(filepath.Dir(s.settingsFile))
	if err != nil || checkSettingsFile(s.settingsFile) != nil {
		return "", errExportDisk
	}
	return filepath.Join(dir, "ehviewer-exports"), nil
}

// Unlike the approved download root, the store never accepts directory
// aliases. Other DB files in it remain read-only inputs.
func (st *ehExportStage) open() error {
	info, err := os.Lstat(st.dir)
	if err != nil || !info.IsDir() {
		return errExportDisk
	}
	st.root, err = os.OpenRoot(st.dir)
	if err != nil {
		return errExportDisk
	}
	path, id := viewerLocation(st.dir, true, info)
	if id == "" || path != st.dir || !sameDirectory(st.root, path) || st.pending.DirectoryID != "" && st.pending.DirectoryID != id {
		st.root.Close()
		return errExportDisk
	}
	st.pending.DirectoryID = id
	return nil
}

func (st *ehExportStage) check(s *Service, scope EHScope) error {
	dir, err := exportDirectory(s)
	if err != nil || dir != st.dir {
		return errExportDisk
	}
	if st.root != nil {
		if path, id := viewerLocation(dir, true, nil); path != dir || id != st.pending.DirectoryID || !sameDirectory(st.root, dir) {
			return errExportDisk
		}
	}
	paths := []string{st.path(st.temp()), st.path(st.final())}
	return s.checkExportPaths(scope, s.snapshot(s.current), paths...)
}

func (s *Service) checkExportPaths(scope EHScope, snap sourceSnapshot, paths ...string) error {
	if physical, id := viewerLocation(scope.Download, true, nil); id == "" || physical != scope.Physical || id != scope.DownloadID {
		return ErrEHUnavailable
	}
	if _, err := snap.check(paths...); err != nil {
		return errExportDisk
	}
	dir, err := exportDirectory(s)
	if err != nil {
		return err
	}
	// Protect whole directory roots in both directions. The individual
	// DB files beside a candidate are themselves read-only sources.
	roots := sourceSnapshot{downloads: snap.downloads, other: snap.localRoots}
	if _, err := roots.check(dir); err != nil {
		return errExportDisk
	}
	outputs := []string{s.settingsFile, s.viewerDir, s.webPBackup, scope.Physical, scope.Database, s.current.Translations, s.current.CookieFile}
	if s.current.Database != "" {
		outputs = append(outputs, s.profileOutputs(s.current)...)
	}
	if err := isolate(paths, outputs...); err != nil {
		return errExportDisk
	}
	return nil
}

func (s *Service) exportStage(scope EHScope, batch string, meta EHExport) (*ehExportStage, error) {
	if scope.StageKey == "" || scope.ID == "" || batch == "" || !ValidEHExport(meta) {
		return nil, ErrEHScope
	}
	dir, err := exportDirectory(s)
	if err != nil {
		return nil, err
	}
	key := exportKey(scope, batch, meta)
	if held := s.ehReserved.Load(); held != nil && held.key != key {
		return nil, errExportDisk
	}
	st := &ehExportStage{dir: dir, current: s.current.Export, pending: ehExportPending{Key: key}}
	settings, err := s.ehJournalSettings(s.current)
	if err != nil {
		return nil, errExportDisk
	}
	st.settings = settings
	var pending *ehExportPending
	data, err := settings.readFile(ehExportFile, 8192, json.Valid)
	if err != nil || data != nil && json.Unmarshal(data, &pending) != nil {
		return nil, errExportDisk
	}
	if pending != nil {
		if pending.Key != key || pending.FileID == "" || pending.DirectoryID == "" {
			return nil, errExportDisk
		}
		st.pending = *pending
	}
	return st, nil
}

// Re-establish the reservation before admitting a workspace after restart.
// A committed DB may already be a protected source; reserve only the partial
// name here. Unpublished files undergo the complete check before removal.
func ReserveEHExport(s *Service, scope EHScope, batch string, meta EHExport) error {
	if scope.ID == "" || scope.StageKey == "" || batch == "" || !ValidEHExport(meta) {
		return ErrEHScope
	}
	dir, err := exportDirectory(s)
	if err != nil {
		return err
	}
	st := ehExportStage{dir: dir, pending: ehExportPending{Key: exportKey(scope, batch, meta)}}
	s.writer.Lock()
	defer s.writer.Unlock()
	if held := s.ehReserved.Load(); held != nil && held.key != st.pending.Key {
		return errExportDisk
	}
	s.ehReserved.Store(&ehReservation{key: st.pending.Key, paths: []string{st.path(st.temp())}})
	return nil
}

func startExport(ctx context.Context, s *Service, scope EHScope, batch string, meta EHExport) (*ehExportStage, error) {
	if err := reserveEHWriter(ctx, s); err != nil {
		return nil, err
	}
	defer s.writer.Unlock()
	if !s.ehActive(scope, batch) {
		return nil, ErrEHScope
	}
	st, err := s.exportStage(scope, batch, meta)
	if err != nil {
		return nil, err
	}
	if st.pending.FileID != "" {
		return nil, errExportDisk
	}
	if err = st.check(s, scope); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(st.dir); os.IsNotExist(err) {
		if err = os.Mkdir(st.dir, 0700); err != nil {
			return nil, err
		}
	}
	if err = st.open(); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			st.root.Close()
		}
	}()
	if err = st.check(s, scope); err != nil {
		return nil, err
	}
	for _, name := range []string{st.temp(), st.final()} {
		if _, err = st.root.Lstat(name); !os.IsNotExist(err) {
			return nil, errExportDisk
		}
	}
	if !ehRoom(st.dir, uint64(meta.Bytes)+4096) {
		return nil, ErrEHSpace
	}
	lease := s.ehBatch.Load()
	st.active = func() bool { return lease != nil && *lease == batch && s.ehBatch.Load() == lease }
	s.ehReserved.Store(&ehReservation{key: st.pending.Key, paths: []string{st.path(st.temp()), st.path(st.final())}})
	ok = true
	return st, nil
}

func (st *ehExportStage) upload(ctx context.Context, body io.Reader, meta EHExport) error {
	if !st.active() || !sameDirectory(st.root, st.dir) {
		return ErrEHScope
	}
	f, err := st.root.OpenFile(st.temp(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	st.pending.FileID, _ = viewerFileID(f)
	if st.pending.FileID == "" || st.settings.saveJSON(ehExportFile, st.pending) != nil {
		// The file is still empty, exclusively created and pinned.
		a, e := f.Stat()
		f.Close()
		if b, e2 := st.root.Lstat(st.temp()); e == nil && e2 == nil && os.SameFile(a, b) && b.Size() == 0 && sameDirectory(st.root, st.dir) {
			_ = st.root.Remove(st.temp())
		}
		return errExportDisk
	}
	h := sha256.New()
	reader := ehReader{ctx: ctx, r: body, active: st.active}
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(reader, meta.Bytes+1))
	if err != nil {
		return err
	}
	if n != meta.Bytes || hex.EncodeToString(h.Sum(nil)) != meta.SHA256 {
		return ErrEHExportInvalid
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

func (st *ehExportStage) publish(scope EHScope, v ehManagedExport) (ehManagedExport, error) {
	var zero ehManagedExport
	dir, err := st.root.Open(".")
	if err != nil {
		return zero, err
	}
	defer dir.Close()
	if !sameDirectory(st.root, st.dir) || !v.matches(st.path(st.temp())) {
		return zero, errExportDisk
	}
	if err = ehRename(dir, dir, st.temp(), st.final(), false); err != nil {
		return zero, err
	}
	// Rename can itself change ctime. Bind the new version only after
	// verifying that the exact same file was published without replacement.
	final, err := exportStamp(st.path(st.final()))
	if err != nil || final.FileID != v.FileID || final.Bytes != v.Bytes || !sameDirectory(st.root, st.dir) {
		return zero, errExportDisk
	}
	final.SHA256, final.DirectoryID, final.DatabaseID = v.SHA256, st.pending.DirectoryID, scope.DatabaseID
	return final, nil
}

func CleanupEHExport(s *Service, scope EHScope, batch string, meta EHExport) error {
	if err := s.lockWrite(); err != nil {
		return err
	}
	defer s.unlockWrite()
	// The receiver may be restored before the desktop opens its workspace.
	// Do not interpret an unavailable profile as an empty history.
	if p, err := s.savedPaths(); err != nil || p.Database == "" {
		return errExportDisk
	}
	st, err := s.exportStage(scope, batch, meta)
	if err != nil {
		return err
	}
	if err = st.cleanup(s, scope, meta); err != nil {
		return errExportDisk
	}
	if held := s.ehReserved.Load(); held != nil && held.key == st.pending.Key {
		s.ehReserved.CompareAndSwap(held, nil)
	}
	return nil
}

func (st *ehExportStage) cleanup(s *Service, scope EHScope, meta EHExport) error {
	if st.pending.FileID == "" {
		if _, err := os.Lstat(st.path(st.temp())); !os.IsNotExist(err) {
			return errExportDisk
		}
		return nil
	}
	if err := st.open(); err != nil {
		return err
	}
	defer st.root.Close()
	name := st.temp()
	if _, err := st.root.Lstat(name); os.IsNotExist(err) {
		name = st.final()
		if _, err := st.root.Lstat(name); os.IsNotExist(err) {
			return st.settings.saveJSON(ehExportFile, nil)
		}
		// A rename before commit is possible. Never infer rollback from a
		// missing receiver log or from another active workspace.
		r, err := s.recoverExport(scope, st.pending.Key)
		if err != nil {
			return err
		}
		if r.Scope.ID != "" {
			if r.Path != st.path(name) || r.Published.FileID != st.pending.FileID || r.Published.DirectoryID != st.pending.DirectoryID {
				return errExportDisk
			}
			if err = s.rememberPublished(r); err != nil {
				return err
			}
			return st.settings.saveJSON(ehExportFile, nil)
		}
		if err = s.rememberLibrary(scope.Database, false); err != nil {
			return errExportDisk
		}
		v, err := exportVersion(context.Background(), st.path(name), meta)
		if err != nil || v.FileID != st.pending.FileID {
			return errExportDisk
		}
	}
	f, err := ehOpenOwned(st.root, name, false)
	if err != nil {
		return err
	}
	id, _ := viewerFileID(f)
	f.Close()
	if id != st.pending.FileID {
		return errExportDisk
	}
	if err = s.checkExportPaths(scope, s.snapshot(s.current), st.path(name)); err != nil {
		return err
	}
	if !sameDirectory(st.root, st.dir) {
		return errExportDisk
	}
	if err = st.root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return st.settings.saveJSON(ehExportFile, nil)
}
