package library

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/safepath"
)

// ViewerBinding is visible only to desktop settings. Device responses contain
// opaque IDs, never either local path.
type ViewerBinding struct {
	ID       string `json:"id"`
	Database string `json:"database"`
	Target   string `json:"target"`
}

func (v *Viewer) Bindings() []ViewerBinding {
	scope := v.scope()
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.bindingsLocked(scope)
}

// DesktopState lets the settings panel stay responsive even while a
// foreground write owns the library lock. A false result means try later.
func (v *Viewer) DesktopState() (ViewerLibrary, []ViewerBinding, bool) {
	if !v.books.mu.TryRLock() {
		return ViewerLibrary{}, nil, false
	}
	defer v.books.mu.RUnlock()
	if !v.mu.TryLock() {
		return ViewerLibrary{}, nil, false
	}
	defer v.mu.Unlock()
	scope := v.scopeLocked()
	return scope.ViewerLibrary, v.bindingsLocked(scope), true
}

func (v *Viewer) bindingsLocked(scope viewerScope) []ViewerBinding {
	out := []ViewerBinding{}
	if scope.TargetID == "" {
		return out
	}
	for _, r := range v.bindings {
		if r.TargetID != scope.TargetID && len(r.Paths) > 0 {
			out = append(out, ViewerBinding{r.TargetID, r.Database, r.Target})
		}
	}
	return out
}

// Track registrations, never what a device has opened or its position. This
// survives path edits before the next complete target scan.
func (v *Viewer) rememberPaths(scope viewerScope, shelf shelfData) error {
	if scope.TargetID == "" {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if scope != v.current {
		return errBusy
	}
	for i, r := range v.bindings {
		if r.TargetID != scope.TargetID {
			continue
		}
		var paths map[string]string
		for _, b := range shelf.books {
			if !shelf.exclusive(b.rel) || b.Status != "packed" && r.Removed[scope.pathID(b.rel)] != 0 || r.Paths[b.rel] == b.BookID || scope.pathID(b.rel) == "" {
				continue
			}
			if paths == nil {
				paths = maps.Clone(r.Paths)
				if paths == nil {
					paths = make(map[string]string)
				}
			}
			paths[b.rel] = b.BookID
		}
		if paths == nil {
			return nil
		}
		records := slices.Clone(v.bindings)
		records[i].Paths = paths
		return v.save(records)
	}
	return errBusy
}

var unverifiedMove = errors.New("未找到已核验且相对路径未变的登记包，请先扫描当前目标书库。")

// Reuse moves the binding instead of creating a second live alias. This
// operation never grants packed status and does not modify the working copy.
func (v *Viewer) Reuse(id string) error {
	if err := v.books.reserveWriter(); err != nil {
		return err
	}
	defer v.books.writer.Unlock()
	scope := v.scope()
	if id == "" || scope.TargetID == "" || scope.TargetID == id {
		return unverifiedMove
	}
	v.mu.Lock()
	var old viewerRecord
	for _, record := range v.bindings {
		if record.TargetID == id {
			old = record
			break
		}
	}
	v.mu.Unlock()
	if len(old.Paths) == 0 {
		return unverifiedMove
	}
	shelf, err := readSnapshot(v.books, scope.readShelf)
	if err != nil {
		return unverifiedMove
	}
	matched := false
	for _, b := range shelf.books {
		if b.Status != "packed" || !shelf.exclusive(b.rel) || old.Paths[b.rel] != b.BookID {
			continue
		}
		edition, err := readSnapshot(v.books, func(db sqliteReader) (viewerEdition, error) {
			return loadEdition(db, scope, b.BookID, scope.pathID(b.rel))
		})
		if err != nil {
			continue
		}
		if f, _, problem := edition.open(scope); problem == nil {
			f.Close()
			matched = true
			break
		}
	}
	if !matched || scope != v.scope() {
		return unverifiedMove
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if scope != v.current {
		return errBusy
	}
	records := make([]viewerRecord, 0, len(v.bindings)-1)
	for _, r := range v.bindings {
		if r.TargetID == id {
			continue
		}
		if r.TargetID == scope.TargetID {
			r.TargetID, r.WorkspaceID, r.Secret = id, old.WorkspaceID, old.Secret
			r.Paths = maps.Clone(old.Paths)
			r.Scan, r.Removed = old.Scan, old.Removed
		}
		records = append(records, r)
	}
	if err := v.save(records); err != nil {
		return err
	}
	v.current = viewerScope{}
	return nil
}

type viewerRemoval struct {
	PathID string `json:"pathId"`
	Scan   int64  `json:"scan"`
}

// Called with v.mu held. A reconnect may need the latest tombstone for
// each vanished path, even when the shelf itself has not changed.
func (v *Viewer) cleanups(scope viewerScope, since int64) (int64, []viewerRemoval) {
	events := []viewerRemoval{}
	for _, r := range v.bindings {
		if scope.TargetID == "" || r.TargetID != scope.TargetID {
			continue
		}
		if since >= 0 && since < r.Scan {
			for path, seq := range r.Removed {
				if seq > since {
					events = append(events, viewerRemoval{path, seq})
				}
			}
		}
		return r.Scan, events
	}
	return 0, events
}

// Only a gap-free inventory can reach this point, and only after commit.
// Require fresh evidence of absence in the same root for each known path.
func (v *Viewer) committedScan(root string, before os.FileInfo, inventory targetInventory) error {
	scope := v.scope()
	if scope.root != root || scope.TargetID == "" {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for i, r := range v.bindings {
		if r.TargetID != scope.TargetID {
			continue
		}
		var removed []string
		for rel := range r.Paths {
			if inventory.paths[targetKey(rel)] != 0 || scope.pathID(rel) == "" {
				continue
			}
			dest := filepath.Join(root, strings.ReplaceAll(rel, "\\", "/"))
			if physical, err := safepath.Physical(dest); err != nil || physical != dest {
				continue
			}
			if _, err := os.Lstat(dest); os.IsNotExist(err) {
				removed = append(removed, rel)
			}
		}
		if len(removed) == 0 {
			return nil
		}
		if current, err := os.Stat(root); err != nil || !os.SameFile(current, before) {
			return errBusy
		}
		records := slices.Clone(v.bindings)
		next := &records[i]
		next.Scan++
		next.Paths = maps.Clone(r.Paths)
		next.Removed = maps.Clone(r.Removed)
		if next.Removed == nil {
			next.Removed = make(map[string]int64)
		}
		for _, rel := range removed {
			delete(next.Paths, rel)
			next.Removed[scope.pathID(rel)] = next.Scan
		}
		return v.save(records)
	}
	return nil
}
