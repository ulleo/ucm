package library

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/safepath"
)

// Only the writer updates the history. A source remains read-only after
// switching catalogs, removing its last record, or redirecting an alias.
type sourceHistory struct {
	managedExports map[string]ehManagedExport
	downloads      []string
	localRoots     []string
	pendingRoots   []string
	sources        map[string]struct{}
	savedSources   int
	savedDownloads int
	savedLocals    int
}

func (h *sourceHistory) remember(paths ...string) {
	for _, name := range paths {
		h.rememberPath(name)
	}
}

func (h *sourceHistory) rememberPath(name string) string {
	if h.sources == nil {
		h.sources = make(map[string]struct{})
	}
	if name == "" {
		return ""
	}
	h.sources[name] = struct{}{}
	if resolved, err := safepath.ResolveExisting(name); err == nil {
		h.sources[resolved] = struct{}{}
		return resolved
	}
	return name
}

func includeDownloads(history []string, roots ...string) []string {
	add := func(root string) {
		if root != "" && !slices.Contains(history, root) {
			history = append(history, root)
		}
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		add(root)
		if resolved, err := safepath.ResolveExisting(root); err == nil {
			add(resolved)
		}
	}
	return history
}

func (h *sourceHistory) rememberConfig(p Paths) {
	h.noteExportUse(p)
	h.remember(p.Export)
	h.downloads = includeDownloads(h.downloads, p.Download)
	for _, root := range h.downloads {
		h.sources[root] = struct{}{}
	}
}

func (h *sourceHistory) restore(saved profile) {
	if h.managedExports == nil {
		h.managedExports = saved.ManagedExports
	}
	h.pendingRoots = nil
	h.savedSources = len(saved.Sources)
	h.savedDownloads = len(saved.Downloads)
	h.savedLocals = len(saved.LocalRoots)
	h.downloads = includeDownloads(h.downloads, saved.Downloads...)
	if saved.ResolvedRoots {
		h.remember(saved.Sources...)
	} else {
		h.restoreMixedSources(saved)
	}
	h.rememberConfig(saved.Paths)
	h.rememberLocals(saved.LocalRoots...)
	if saved.LocalRoots == nil {
		h.restoreLegacyLocals(saved.Sources, includeDownloads(slices.Clone(saved.Downloads), saved.Paths.Download))
	}
}

// Keep the roles separate even if a later workspace selects exactly the
// same path (or the physical target of an alias) as its download root.
func (h *sourceHistory) rememberLocals(paths ...string) {
	h.localRoots = includeDownloads(h.localRoots, paths...)
	h.remember(paths...)
}

// Old profiles had only a mixed set of protected paths and a set of known
// download roots. Preserve independent roots before adding a new download.
// A root in both lists was normal for EhViewer, but loose pictures or ZIPs
// at its top level are evidence that it also served as a local collection.
func (h *sourceHistory) restoreLegacyLocals(sources, downloads []string) {
	known := safepath.NewDownloads(downloads...)
	for _, name := range sources {
		// Coverage protects every direct child against ordinary writes.
		// For phone appends, only an actual gallery name can explain a
		// separately recorded child without an independent source role.
		if name == "" || known.Covers(name) && (slices.Contains(downloads, name) || galleryPrefix.MatchString(filepath.Base(name))) {
			continue
		}
		if info, err := os.Stat(name); err == nil && !info.IsDir() {
			continue
		}
		h.rememberLocals(name)
	}
	for _, root := range downloads {
		if root == "" {
			continue
		}
		entries, err := safepath.ReadEntries(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if cbz.ImageName(entry.Name()) || strings.EqualFold(filepath.Ext(entry.Name()), ".zip") {
				h.rememberLocals(root)
				break
			}
		}
	}
}

// Older profiles may name a root by an alias that has since moved. Its
// original location is mixed with individual galleries in Sources. Keep all
// paths protected, but do not enumerate the pages of known galleries.
func (h *sourceHistory) restoreMixedSources(saved profile) {
	// The spelling saved for a gallery and the target of its download
	// link can differ even in an ancestor directory. Match by location
	// while retaining every original name for future protection checks.
	locations := make(map[string]string, len(saved.Sources))
	for _, path := range saved.Sources {
		locations[path] = h.rememberPath(path)
	}
	candidates := make(map[string]bool)
	for _, path := range saved.Sources {
		if _, child := h.sources[filepath.Dir(path)]; child || slices.Contains(h.downloads, path) {
			continue
		}
		candidates[locations[path]] = true
	}
	for alias, physical := range locations {
		if _, child := h.sources[filepath.Dir(alias)]; child {
			delete(candidates, physical)
		}
	}
	// A database imported without its settings can contain galleries from
	// unrelated directories. If it is offline, err on the side of protection.
	if len(candidates) > 0 {
		if db, err := openReadOnly(saved.Paths.Database); err == nil {
			defer db.Close()
			_ = visitSources(db, func(path string) {
				if len(candidates) == 0 {
					return
				}
				loc, known := locations[path]
				if !known {
					loc, _ = safepath.ResolveExisting(path)
				}
				delete(candidates, path)
				delete(candidates, loc)
			})
		}
	}
	for _, path := range saved.Sources {
		if !candidates[locations[path]] {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			// It may be an offline download root or an export file. Recheck
			// on each write and keep the old profile eligible for migration.
			h.pendingRoots = append(h.pendingRoots, path)
		} else if info.IsDir() {
			h.downloads = includeDownloads(h.downloads, path)
		}
	}
}

// A writer and the logger each own a snapshot of names. Never cache the
// current link targets or share the history's mutable map between them.
type sourceSnapshot struct {
	downloads  safepath.Downloads
	localRoots []string
	other      []string
}

func (h *sourceHistory) snapshot(p Paths) sourceSnapshot {
	roots := safepath.NewDownloads(includeDownloads(slices.Clone(h.downloads), p.Download)...).WithPendingRoots(h.pendingRoots)
	snapshot := sourceSnapshot{downloads: roots, localRoots: slices.Clone(h.localRoots), other: []string{p.Export}}
	for path := range h.sources {
		if path != p.Export && !roots.Covers(path) {
			snapshot.other = append(snapshot.other, path)
		}
	}
	return snapshot
}

func (p Paths) protectedSources() sourceSnapshot {
	if p.protected != nil {
		return *p.protected
	}
	return (&sourceHistory{}).snapshot(p)
}

func (snapshot sourceSnapshot) check(outputs ...string) ([]string, error) {
	roots, aliases, err := snapshot.downloads.Paths()
	if err != nil {
		return nil, err
	}
	paths := append(roots, aliases...)
	return aliases, isolate(outputs, append(paths, snapshot.other...)...)
}

func (s *Service) outputs(p Paths) []string {
	outputs := s.profileOutputs(p)
	if held := s.ehReserved.Load(); held != nil {
		outputs = append(outputs, held.paths...)
	}
	return outputs
}

func (s *Service) profileOutputs(p Paths) []string {
	outputs := []string{p.Database, p.Database + ".backup", s.settingsFile, p.Kavita}
	if v := s.viewer.Load(); v != nil {
		outputs = append(outputs, v.dir)
	}
	return outputs
}

func (s *Service) checkKnownSources(p Paths) error {
	return s.checkSources(p, s.snapshot(p))
}

func (s *Service) checkSources(p Paths, snapshot sourceSnapshot) error {
	aliases, err := snapshot.check(s.outputs(p)...)
	s.activity.protect(aliases...)
	if err != nil {
		return err
	}
	s.remember(aliases...)
	return nil
}

func (s *Service) retainScanSources(p Paths, aliases []string) error {
	if err := s.protectPaths(s.outputs(p), aliases); err != nil {
		return err
	}
	// Persist before a scan can move or remove the last database reference.
	s.rememberConfig(p)
	if s.savedSources != len(s.sources) || s.savedDownloads != len(s.downloads) || s.savedLocals != len(s.localRoots) {
		return s.saveSourceHistory(p)
	}
	return nil
}

func (s *Service) protectPaths(outputs, sources []string) error {
	if len(sources) == 0 {
		return nil
	}
	s.activity.protect(sources...)
	if len(outputs) > 0 {
		if err := isolate(outputs, sources...); err != nil {
			return err
		}
	}
	s.remember(sources...)
	return nil
}

func (s *Service) rememberLibrary(path string, browsing bool) error {
	if path == "" {
		return nil
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	db, err := openReadOnly(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var outputs []string
	if held := s.ehReserved.Load(); held != nil {
		outputs = held.paths
	}
	if _, err = s.protectSources(db, browsing, outputs...); err != nil || !browsing || len(s.managedExports) == 0 {
		return err
	}
	// A read-only visit has no later saveProfile call. Persist a discovered
	// cross-catalog reference without migrating any desktop preferences.
	w, found, err := readWorkspaceSettings(db)
	if err != nil || !found || !s.noteExportUse(Paths{Database: path, Export: w.Export}) {
		// Minimal read-only catalogs can lack config entirely.
		return nil
	}
	if _, err = s.snapshot(s.current).check(s.settingsFile); err != nil {
		return err
	}
	return s.patchProfile(map[string]any{"managed_ehviewer_exports": s.managedExports})
}

func (s *Service) protectSources(db *sql.DB, browsing bool, outputs ...string) (hasLocal bool, err error) {
	// A local root can be empty or disabled. A catalog opened without its
	// desktop profile still protects the whole root, including unscanned books.
	var hasConfig bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND lower(name)='config')").Scan(&hasConfig); err != nil {
		return false, err
	}
	var sources []string
	if hasConfig { // Minimal read-only catalogs can lack the config table.
		// An imported or newly selected workspace can name unscanned
		// downloads even when the user overrides its paths on opening.
		w, found, err := readWorkspaceSettings(db)
		if err != nil {
			return false, err
		}
		_, knownExport := s.sources[w.Export]
		if found && ((w.Download != "" && !slices.Contains(s.downloads, w.Download)) || (w.Export != "" && !knownExport)) {
			old := Paths{Download: w.Download, Export: w.Export}
			s.activity.protect(old.Download, old.Export)
			if len(outputs) > 0 {
				aliases, err := old.protectedSources().check(outputs...)
				s.activity.protect(aliases...)
				if err != nil {
					return false, err
				}
				s.remember(aliases...)
			}
			s.rememberConfig(old)
		}
		roots, err := readLocalSources(db)
		if err != nil {
			return false, err
		}
		hasLocal = len(roots) > 0
		for _, src := range roots {
			sources = append(sources, src.Root)
		}
	}
	localCount := len(sources)
	protect := func() (bool, error) {
		if err := s.protectPaths(outputs, sources); err != nil {
			return hasLocal, err
		}
		s.localRoots = includeDownloads(s.localRoots, sources[:localCount]...)
		return hasLocal, nil
	}
	// Some list-only copies omit the source column. Still protect config
	// roots and fail on any schema or query error, including on import.
	if browsing {
		var hasSource bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_xinfo('manga') WHERE lower(name)='source_path')").Scan(&hasSource); err != nil {
			return false, err
		}
		if !hasSource {
			return protect()
		}
	}
	if err := visitSources(db, func(source string) {
		if _, known := s.sources[source]; !known {
			sources = append(sources, source)
		}
	}); err != nil {
		return false, err
	}
	return protect()
}

func visitSources(db *sql.DB, visit func(string)) error {
	rows, err := db.Query("SELECT DISTINCT source_path FROM manga WHERE source_path<>''")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var source string
		if err := rows.Scan(&source); err != nil {
			return err
		}
		visit(source)
	}
	return rows.Err()
}
