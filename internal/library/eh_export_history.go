package library

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ulleo/ucm/internal/safepath"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// The host, not an imported workspace, vouches for creation of a file.
// Sharing a copy with another catalog permanently revokes automatic removal.
type ehManagedExport struct {
	DatabaseID, DirectoryID string
	FileID, Change, SHA256  string
	Bytes                   int64
	Shared                  bool
	ExternalTarget          string `json:",omitempty" yaml:",omitempty"`
}

func (h *sourceHistory) noteExportUse(p Paths) bool {
	if p.Export == "" || p.Database == "" || len(h.managedExports) == 0 {
		return false
	}
	path, err := safepath.Physical(p.Export)
	if err != nil {
		return false
	}
	key := safepath.Key(path)
	for name, v := range h.managedExports {
		if !v.Shared && safepath.Key(name) == key {
			if _, id := viewerLocation(p.Database, false, nil); id != v.DatabaseID {
				v.Shared = true
				h.managedExports[name] = v
				return true
			}
		}
	}
	return false
}

func (s *Service) rememberPublished(r ehExportRecord) error {
	if r.Published.DirectoryID == "" {
		return nil
	}
	if s.managedExports == nil {
		s.managedExports = make(map[string]ehManagedExport)
	}
	if known, ok := s.managedExports[r.Path]; ok {
		if saved, err := s.readProfile(); err == nil && saved.ManagedExports[r.Path] == known {
			return nil
		}
	} else {
		s.managedExports[r.Path] = r.Published
	}
	s.remember(r.Path)
	return s.saveSourceHistory(s.current)
}

func exportStamp(path string) (ehManagedExport, error) {
	var zero ehManagedExport
	if path == "" || !filepath.IsAbs(path) || checkWorkspaceJournals(path) != nil {
		return zero, errExportDisk
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return zero, err
	}
	defer root.Close()
	f, err := ehOpenOwned(root, filepath.Base(path), false)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return zero, err
	}
	id, change := viewerFileID(f)
	if id == "" || change == "" {
		return zero, errExportDisk
	}
	return ehManagedExport{FileID: id, Change: change, Bytes: info.Size()}, nil
}

func (v ehManagedExport) matches(path string) bool {
	now, err := exportStamp(path)
	return err == nil && v.sameVersion(now) && v.matchesDirectory(path)
}

// Only a known store can distinguish a removed file from a detached
// volume. An unreadable file or an outstanding journal is inconclusive.
func (v ehManagedExport) displaced(path string) bool {
	if v.DirectoryID == "" || !v.matchesDirectory(path) {
		return false
	}
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return checkWorkspaceJournals(path) == nil
	}
	now, err := exportStamp(path)
	return err == nil && !v.sameVersion(now)
}

func (v ehManagedExport) matchesDirectory(path string) bool {
	if v.DirectoryID == "" {
		return true
	}
	dir := filepath.Dir(path)
	actual, id := viewerLocation(dir, true, nil)
	return actual == dir && id == v.DirectoryID
}

func (v ehManagedExport) sameVersion(now ehManagedExport) bool {
	return v.FileID != "" && v.FileID == now.FileID && v.Change == now.Change && v.Bytes == now.Bytes &&
		v.ExternalTarget == now.ExternalTarget
}

// A manually selected input can be a symlink. Bind the resolved pathname
// as well as the identity and version. Owned files and deletion checks use
// exportStamp directly and can never acquire ownership through an alias.
func exportInputStamp(path string) (ehManagedExport, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return ehManagedExport{}, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return exportStamp(path)
	}
	if checkWorkspaceJournals(path) != nil {
		return ehManagedExport{}, errExportDisk
	}
	target, err := safepath.ResolveExisting(path)
	if err != nil {
		return ehManagedExport{}, errExportDisk
	}
	v, err := exportStamp(target)
	if err != nil {
		return ehManagedExport{}, err
	}
	v.ExternalTarget = target
	return v, nil
}

func (v ehManagedExport) matchesInput(path string) bool {
	if v.ExternalTarget == "" {
		return v.matches(path)
	}
	now, err := exportInputStamp(path)
	return err == nil && v.sameVersion(now)
}

// Return a zero stamp only for a confirmed missing input. A read failure
// must never look like a different file and evict a valid rollback copy.
func compareExportInput(ctx context.Context, path string, meta EHExport) (ehManagedExport, bool, error) {
	if path == "" {
		return ehManagedExport{}, false, nil
	}
	if _, err := os.Lstat(path); os.IsNotExist(err) && checkWorkspaceJournals(path) == nil {
		if _, id := viewerLocation(filepath.Dir(path), true, nil); id == "" {
			return ehManagedExport{}, false, ErrEHExportUnavailable
		}
		return ehManagedExport{}, false, nil
	}
	v, err := exportInputStamp(path)
	if err != nil {
		return ehManagedExport{}, false, ErrEHExportUnavailable
	}
	if v.Bytes != meta.Bytes {
		return v, false, nil
	}
	target := path
	if v.ExternalTarget != "" {
		target = v.ExternalTarget
	}
	digest, err := hashExportFile(ctx, target, v)
	if err != nil || !v.matchesInput(path) {
		if ctx.Err() != nil {
			return ehManagedExport{}, false, ctx.Err()
		}
		return ehManagedExport{}, false, ErrEHExportUnavailable
	}
	v.SHA256 = digest
	return v, digest == meta.SHA256, nil
}

// Only definite format errors disqualify a manual input. In particular a
// failed quick_check query can mean cancellation, a busy file or an I/O error.
func invalidExportFormat(err error) bool {
	if errors.Is(err, ErrEHExportInvalid) {
		return true
	}
	var dbErr *sqlite.Error
	if errors.As(err, &dbErr) {
		switch dbErr.Code() & 0xff {
		case sqlite3.SQLITE_CORRUPT, sqlite3.SQLITE_NOTADB:
			return true
		}
	}
	return false
}

type ehExportCheck struct {
	path    string
	version ehManagedExport
	valid   bool
}

func (c *ehExportCheck) matches(path string, v ehManagedExport) bool {
	return c != nil && c.path == path && c.version.sameVersion(v)
}

// A published upload was already read in full. An external rollback may
// have been selected by size alone, even if its old receipt has a digest.
// Cache only the verdict, never the rows or a temporary failure.
func (s *Service) checkExternalExport(ctx context.Context, path string, v ehManagedExport) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !v.matchesInput(path) {
		return false, ErrEHExportUnavailable
	}
	if c := s.ehExportCheck.Load(); c.matches(path, v) {
		return c.valid, nil
	}
	_, err := readExport(ctx, path)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil && !invalidExportFormat(err) || !v.matchesInput(path) {
		return false, ErrEHExportUnavailable
	}
	s.ehExportCheck.Store(&ehExportCheck{path, v, err == nil})
	return err == nil, nil
}

// Take the decision outside the workspace writer. The transaction below
// checks the same receipt, direction and current input before publishing.
type ehRollbackPlan struct {
	old          ehExportRecord
	fromRollback bool
	previous     string
	version      ehManagedExport
}

func planRollback(ctx context.Context, s *Service, scope EHScope, path string, current ehManagedExport, same bool, meta EHExport) (ehRollbackPlan, error) {
	plan, err := readSnapshot(s, func(db sqliteReader) (ehRollbackPlan, error) {
		w, _, err := readWorkspaceSettings(db)
		if err != nil {
			return ehRollbackPlan{}, err
		}
		r, err := readEHExport(db)
		return ehRollbackPlan{old: r, fromRollback: w.FromRollback}, err
	})
	if err != nil {
		return plan, err
	}
	r := plan.old
	prior := r.versionFor(path)
	if path != "" && current.FileID == "" && r.Path != "" && prior.DirectoryID == "" {
		// Without a managed directory identity, a missing manual input
		// may simply be offline. Do not rotate away a known history pair.
		return plan, ErrEHExportUnavailable
	}
	if !same && current.FileID != "" && (prior.FileID == "" || prior.sameVersion(current)) {
		valid := prior.FileID != "" && (path == r.Path || prior.DirectoryID != "")
		if !valid {
			valid, err = s.checkExternalExport(ctx, path, current)
			if err != nil {
				return plan, err
			}
		}
		if valid {
			plan.previous, plan.version = path, current
			if prior.FileID != "" {
				plan.version = prior
			}
			return plan, nil
		}
	}

	// The current selection is missing, invalid, replaced or identical to
	// the upload. Keep the most recently used different, usable version.
	w := workspaceSettings{Export: path, FromRollback: plan.fromRollback}
	previous := r.previousFor(scope.DatabaseID, w, meta.SHA256)
	if previous != "" && previous == r.Previous && r.Rollback.DirectoryID == "" {
		valid, err := s.checkExternalExport(ctx, previous, r.Rollback)
		if err != nil {
			return plan, err
		}
		if !valid {
			// A legacy receipt can name an unusable external DB. A repeat
			// must not release older pending files on the strength of it.
			r.Previous, r.Rollback = "", ehManagedExport{}
			previous = r.previousFor(scope.DatabaseID, w, meta.SHA256)
			if previous == "" {
				h, err := exportHistory(s)
				if err != nil || h.record != plan.old || len(h.pending) > 0 {
					return plan, ErrEHExportUnavailable
				}
			}
		} else if r.Rollback.SHA256 == "" && r.Rollback.Bytes == meta.Bytes {
			// A previous upload of a different size didn't need this hash.
			checked, _, err := compareExportInput(ctx, previous, meta)
			if err != nil || !checked.sameVersion(r.Rollback) {
				if ctx.Err() != nil {
					return plan, ctx.Err()
				}
				return plan, ErrEHExportUnavailable
			}
			r.Rollback.SHA256 = checked.SHA256
			previous = r.previousFor(scope.DatabaseID, w, meta.SHA256)
		}
	}
	plan.previous, plan.version = previous, r.versionFor(previous)
	return plan, nil
}

func hashExportFile(ctx context.Context, path string, v ehManagedExport) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if id, change := viewerFileID(f); id != v.FileID || change != v.Change {
		return "", errExportDisk
	}
	return exportHash(ctx, io.LimitReader(f, v.Bytes+1))
}

func exportVersion(ctx context.Context, path string, meta EHExport) (ehManagedExport, error) {
	var zero ehManagedExport
	v, err := exportStamp(path)
	if err != nil || v.Bytes != meta.Bytes {
		return zero, errExportDisk
	}
	v.SHA256, err = hashExportFile(ctx, path, v)
	if err != nil || v.SHA256 != meta.SHA256 || !v.matches(path) {
		return zero, errExportDisk
	}
	return v, nil
}

type EHHistoryState struct {
	Key      string `json:"key"`
	Pending  bool   `json:"pending"`
	Previous string `json:"previous"`
}

type ehHistory struct {
	current, previous, key string
	database, epoch        string
	identity               os.FileInfo
	unavailable            bool
	blockCleanup           bool
	record                 ehExportRecord
	manual                 ehManagedExport
	pending                map[string]ehManagedExport
}

// Bind a settings window to this workspace, the last committed DB receipt
// and the current choice of rollback direction. A manual switch (even away
// and back) revokes the key without affecting the other workspace's files.
func (s *Service) historyKey(r ehExportRecord, previous string) string {
	return historyKey(s.current.Database, s.current.Export, s.ehEpoch, r, previous)
}

func historyKey(database, current, epoch string, r ehExportRecord, previous string) string {
	v := r.versionFor(previous)
	return ehDigest("eh-history", database, r.Scope.DatabaseID, epoch,
		current, r.Key, r.Path, r.Previous, previous, v.DirectoryID, v.FileID, v.Change, v.ExternalTarget)
}

var errEHRollback = errors.New("上一份导出库已变化或不可用。请重新选择有效的上一份，或手动选择导出库。")

// Only an explicit rollback carries a receipt. Resolve it in the same
// workspace transaction that saves the path, before publishing the profile.
func (s *Service) validEHRollback(record ehExportRecord, current workspaceSettings, p Paths, key string) bool {
	if key == "" || key != s.historyKey(record, p.Export) || p.Export == "" ||
		p.Export == s.current.Export || current.Export != s.current.Export {
		return false
	}
	_, id := viewerLocation(p.Database, false, s.identity)
	// Only offer an external file that was checked for this exact version
	// outside the writer. A stale or evicted verdict cannot grant a rollback.
	if record.Previous != "" && record.Rollback.DirectoryID == "" {
		checked := s.ehExportCheck.Load()
		if !checked.matches(record.Previous, record.Rollback) && p.Export == record.Previous {
			return false
		}
		if checked.matches(record.Previous, record.Rollback) && !checked.valid {
			record.Previous = ""
		}
	}
	return record.previousFor(id, current, "") == p.Export && record.versionFor(p.Export).matchesInput(p.Export)
}

func (r ehExportRecord) protects(path string) bool {
	return path == r.Path || path == r.Previous || path == r.Published.ExternalTarget || path == r.Rollback.ExternalTarget
}

func exportHistory(s *Service) (ehHistory, error) {
	h, err := readSnapshot(s, func(db sqliteReader) (ehHistory, error) {
		var h ehHistory
		if s.identity == nil {
			return h, nil
		}
		// The workspace receipt may still identify a readable rollback
		// input even on a host with no authority to retire old copies.
		record, err := readEHExport(db)
		if err != nil || record.Scope.DatabaseID == "" {
			return h, err
		}
		w, found, err := readWorkspaceSettings(db)
		if err != nil || !found || w.Export != s.current.Export {
			return h, ErrEHScope
		}
		h.database, h.identity, h.epoch = s.current.Database, s.identity, s.ehEpoch
		h.record = record
		h.current = s.current.Export
		h.previous = record.previousFor(record.Scope.DatabaseID, w, "")
		h.key = s.historyKey(record, h.previous)
		return h, nil
	})
	if err != nil || h.identity == nil {
		return h, err
	}
	// A disconnected history volume must not hold a workspace transaction
	// or block foreground edits. Retire and rollback recheck under the writer.
	_, id := viewerLocation(h.database, false, h.identity)
	if id == "" || h.record.Scope.DatabaseID != id {
		return ehHistory{}, nil
	}
	saved, err := s.readProfile()
	if err != nil {
		return ehHistory{}, err
	}
	h.pending = make(map[string]ehManagedExport)
	for path, owned := range saved.ManagedExports {
		// A settings edit alone must never widen the set of retired files.
		// Keep both receipt paths even if the current choice is empty.
		if owned.DatabaseID != id || path == h.current || h.record.protects(path) {
			continue
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			h.pending[path] = owned
		} else if _, dirID := viewerLocation(filepath.Dir(path), true, nil); dirID != owned.DirectoryID {
			// An offline or replaced store cannot prove successful cleanup.
			h.pending[path] = owned
		}
	}
	// Old receipts did not prove that external history was readable by
	// the scanner. Never use an invalid one to retire another candidate.
	r := h.record
	if r.Previous != "" && r.Rollback.DirectoryID == "" && (h.previous == r.Previous || len(h.pending) > 0) {
		valid, err := s.checkExternalExport(context.Background(), r.Previous, r.Rollback)
		h.blockCleanup = !valid
		if h.previous == r.Previous {
			if valid || err != nil {
				h.unavailable = !valid
				return h, nil
			}
			r.Previous = ""
			h.previous = r.previousFor(id, workspaceSettings{Export: h.current}, "")
			h.key = historyKey(h.database, h.current, h.epoch, h.record, h.previous)
		}
	}
	h.unavailable = h.previous != "" && !h.record.versionFor(h.previous).matchesInput(h.previous)
	return h, nil
}

func (s *Service) EHHistory() (EHHistoryState, error) {
	s.mu.RLock()
	writable := s.identity != nil
	s.mu.RUnlock()
	if !writable {
		return EHHistoryState{}, nil
	}
	h, err := exportHistory(s)
	if err != nil {
		return EHHistoryState{}, err
	}
	state := EHHistoryState{Key: h.key, Pending: h.unavailable || len(h.pending) > 0}
	if !h.unavailable {
		state.Previous = h.previous
	}
	// Discard a delayed result if the user changed workspaces or switched
	// the selected export while the external file check was in progress.
	s.mu.RLock()
	defer s.mu.RUnlock()
	if h.identity != nil && (s.identity == nil || s.ehEpoch != h.epoch ||
		s.current.Database != h.database || s.current.Export != h.current || !os.SameFile(s.identity, h.identity)) {
		return EHHistoryState{}, ErrEHScope
	}
	return state, nil
}

func (s *Service) RetryEHHistory(key string) error {
	h, err := exportHistory(s)
	if err != nil || key == "" || key != h.key {
		return ErrEHScope
	}
	return h.retry(context.Background(), s)
}

func EHExportHistoryPending(s *Service) bool {
	h, _ := exportHistory(s)
	return h.unavailable || len(h.pending) > 0
}

func (h ehHistory) matchesBatch(expected EHScope) bool {
	scope := h.record.Scope
	return scope.DatabaseID == expected.DatabaseID && scope.Database == expected.Database && scope.StageKey == expected.StageKey
}

// A delayed detail-window action must still refer to this batch and this
// workspace selection. The settings action is independent of the batch.
func RetryEHBatchHistory(s *Service, expected EHScope, key string) error {
	h, err := exportHistory(s)
	if err != nil || key == "" || key != h.key || !h.matchesBatch(expected) {
		return ErrEHScope
	}
	return h.retry(context.Background(), s)
}

func RetryEHExportCleanup(s *Service, expected EHScope) error {
	return retryExportCleanup(context.Background(), s, expected)
}

func retryExportCleanup(ctx context.Context, s *Service, expected EHScope) error {
	h, err := exportHistory(s)
	if err != nil {
		return errExportHistory
	}
	if (h.unavailable || len(h.pending) > 0) && !h.matchesBatch(expected) {
		return ErrEHScope
	}
	return h.retry(ctx, s)
}

func (h ehHistory) retry(ctx context.Context, s *Service) error {
	if h.unavailable || h.blockCleanup && len(h.pending) > 0 {
		return errExportHistory
	}
	// A manually selected third path is not attested by the receipt.
	// Bind it for this retry and check it again before removal.
	if len(h.pending) > 0 && h.current != "" && !h.record.protects(h.current) {
		var err error
		h.manual, err = exportInputStamp(h.current)
		if err != nil {
			return errExportHistory
		}
	}
	var result error
	for path, v := range h.pending {
		if ctx.Err() != nil {
			return errExportHistory
		}
		if err := h.retire(ctx, s, path, v); err != nil {
			result = errExportHistory
		}
	}
	return result
}

// Contents are hashed outside the writer. Re-read the source snapshot,
// receipt, directory and file versions under the writer before unlinking.
func (h ehHistory) retire(ctx context.Context, s *Service, path string, v ehManagedExport) error {
	scope := h.record.Scope
	dir, err := exportDirectory(s)
	if err != nil || filepath.Dir(path) != dir || !strings.HasSuffix(path, ".db") ||
		!ehManifestDigest.MatchString(strings.TrimSuffix(filepath.Base(path), ".db")) ||
		v.Shared || v.DirectoryID == "" || v.ExternalTarget != "" || v.DatabaseID != scope.DatabaseID ||
		!ehManifestDigest.MatchString(v.SHA256) || v.Bytes <= 0 || v.Bytes > 8<<30 {
		return errExportHistory
	}
	st := ehExportStage{dir: dir, pending: ehExportPending{DirectoryID: v.DirectoryID}}
	if err = st.open(); err != nil {
		return err
	}
	defer st.root.Close()
	if !v.matches(path) {
		return errExportHistory
	}
	hash, err := exportVersion(ctx, path, EHExport{Bytes: v.Bytes, SHA256: v.SHA256})
	if err != nil || hash.FileID != v.FileID || hash.Change != v.Change {
		return errExportHistory
	}
	if err = reserveEHWriter(ctx, s); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.unlockWrite()
	if s.current.Database != scope.Database || s.current.Export != h.current || s.managedExports[path] != v {
		return errExportHistory
	}
	if _, id := viewerLocation(s.current.Database, false, s.identity); id != scope.DatabaseID {
		return errExportHistory
	}
	if _, err := s.checkWorking(s.current); err != nil {
		return errExportHistory
	}
	db, err := s.openReader()
	if err != nil {
		return err
	}
	defer db.Close()
	w, found, err := readWorkspaceSettings(db)
	if err != nil || !found || w.Export != h.current {
		return errExportHistory
	}
	record, err := readEHExport(db)
	if err != nil || record != h.record || s.historyKey(record, h.previous) != h.key ||
		record.previousFor(scope.DatabaseID, w, "") != h.previous ||
		path == h.current || record.protects(path) ||
		h.manual.FileID != "" && !h.manual.matchesInput(h.current) ||
		!record.Published.matchesInput(record.Path) || record.Previous != "" && !record.Rollback.matchesInput(record.Previous) {
		return errExportHistory
	}
	saved, err := s.readProfile()
	if err != nil || saved.ManagedExports[path] != v {
		return errExportHistory
	}
	if record.Published.DirectoryID != "" && saved.ManagedExports[record.Path].FileID != record.Published.FileID {
		return errExportHistory
	}
	// Omit this exact owned input only. Other spellings, local roots and
	// aliases of current or historical sources continue to block removal.
	snap := s.snapshot(s.current)
	other := snap.other[:0]
	for _, source := range snap.other {
		if source != path {
			other = append(other, source)
		}
	}
	snap.other = append(other, snap.localRoots...)
	snap.other = append(snap.other, record.Path, record.Previous)
	if err = s.checkExportPaths(scope, snap, path); err != nil {
		return err
	}
	if !sameDirectory(st.root, dir) || !v.matches(path) {
		return errExportHistory
	}
	if err = st.root.Remove(filepath.Base(path)); err != nil {
		return err
	}
	delete(s.managedExports, path)
	return s.saveSourceHistory(s.current)
}
