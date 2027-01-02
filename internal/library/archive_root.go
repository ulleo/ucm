package library

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/safepath"
)

// packed_path is relative to the library in which it was registered.
// Preserve that root in the working copy, independently of desktop settings.
// A scan or pack can move a single work to another library. Its override
// must commit with packed_path, without transferring the other reservations.
const initialArchiveRoot = "desktop.archive_root"

const rootQuery = `coalesce((SELECT value FROM config WHERE key=?1||':'||manga.gid),
    (SELECT value FROM config WHERE key=?1),'')`

// Fetch registrations in the same snapshot as the books. Older read-only
// databases can lack both the archive root registry and packed_path.
func packedColumns(enabled bool) (string, []any) {
	if !enabled {
		return "'',''", nil
	}
	return `coalesce(m.packed_path,''), CASE WHEN m.packed_path<>'' THEN ` +
		strings.ReplaceAll(rootQuery, "manga.gid", "m.gid") + ` ELSE '' END`, []any{initialArchiveRoot}
}

type packedDirScope int

const (
	packedParent packedDirScope = iota
	packedGroup
)

func packedDir(root, packed string, scope packedDirScope) string {
	if root == "" || packed == "" {
		return ""
	}
	rel, err := filepath.Localize(strings.ReplaceAll(packed, "\\", "/"))
	if err != nil || rel == "." || strings.Contains(rel, ":") {
		return ""
	}
	if scope == packedGroup {
		return packedGroupDir(root, rel)
	}
	return filepath.Join(root, filepath.Dir(rel))
}

// rel is already a native path. A series can add a directory below the
// group. A root-level archive has no group, so keep its library root.
func packedGroupDir(root, rel string) string {
	if !filepath.IsAbs(root) {
		return ""
	}
	group, _, _ := strings.Cut(filepath.Dir(rel), string(filepath.Separator))
	return filepath.Join(root, group)
}

func archiveRoot(db sqliteReader, gid string) (string, error) {
	var path string
	err := db.QueryRow("SELECT "+rootQuery+" FROM manga WHERE gid=?2", initialArchiveRoot, gid).Scan(&path)
	return path, err
}

func registerArchive(tx *sql.Tx, gid, root string) error {
	key := initialArchiveRoot + ":" + gid
	if root == "" {
		_, err := tx.Exec("DELETE FROM config WHERE key IN (?,?)", key, payloadKey+gid)
		return err
	}
	result, err := tx.Exec(`INSERT INTO config(key,value,updated_at) VALUES(?,?,?)
	    ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, key, root, timestamp())
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("未能登记作品所属书库")
	}
	return nil
}

func rememberArchiveRoot(db interface {
	Exec(string, ...any) (sql.Result, error)
}, path string) error {
	// A bare legacy database has no proof of the library it came from.
	if path == "" {
		return nil
	}
	root, err := safepath.Physical(path)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO config(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO NOTHING", initialArchiveRoot, root, timestamp())
	return err
}

// On case-insensitive volumes, keep the spelling used by existing registrations.
// A matching folded name alone is not enough on a case-sensitive volume.
func sameDirectoryWithDifferentCase(old, next string) bool {
	if safepath.Key(old) != safepath.Key(next) {
		return false
	}
	before, err := os.Stat(old)
	if err != nil {
		return false
	}
	after, err := os.Stat(next)
	return err == nil && os.SameFile(before, after)
}

func packedOutside(tx *sql.Tx, root string) ([]string, error) {
	rows, err := tx.Query("SELECT gid FROM manga WHERE status='packed' AND "+rootQuery+"<>?2", initialArchiveRoot, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var gids []string
	for rows.Next() {
		var gid string
		if err := rows.Scan(&gid); err != nil {
			return nil, err
		}
		gids = append(gids, gid)
	}
	return gids, rows.Err()
}

// Saving a new destination never opens its CBZs. A later scan or pack can
// transfer each registration after verifying the archive.
func (s *Service) saveLibrarySwitch(p Paths, rollbackKey *string) (*Page, error) {
	if sameDirectoryWithDifferentCase(s.current.Kavita, p.Kavita) {
		p.Kavita = s.current.Kavita
	}
	root, err := safepath.Physical(p.Kavita)
	if err != nil {
		return nil, err
	}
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
	gids, err := packedOutside(tx, root)
	if err != nil {
		return nil, err
	}
	for _, gid := range gids {
		if err := MarkStale(tx, gid); err != nil {
			return nil, err
		}
	}
	// The old alias may now point somewhere else. Trust registrations first.
	changed := len(gids) != 0
	if !changed && s.current.Kavita == "" {
		// A first destination is ready for packing. Only offer migration if
		// the workspace already has archives, including stale registrations.
		err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM manga WHERE packed_path <> '')").Scan(&changed)
		if err != nil {
			return nil, err
		}
	} else if !changed {
		old, err := safepath.Physical(s.current.Kavita)
		changed = err != nil || old != root
	}
	page, err := queryPage(tx, p.Database, 1, listFilter{})
	if err != nil {
		return nil, err
	}
	if err := s.commitWorkspace(tx, p, rollbackKey); err != nil {
		return nil, err
	}
	s.current = p
	page.Writable, page.LibraryChanged = true, changed
	return page, nil
}

// Opening or importing another working copy still verifies packed books.
func verifyLibrarySwitch(tx *sql.Tx, p Paths) error {
	lib, err := cbz.NewLibrary(tx, p.Kavita, p.Download, p.Export)
	if err != nil {
		return err
	}
	gids, err := packedOutside(tx, lib.Root())
	if err != nil {
		return err
	}
	for _, gid := range gids {
		book, err := cbz.Load(tx, gid)
		if err != nil {
			return err
		}
		// The query above selects only books registered to a different root.
		review := reviewArchive(tx, lib, book, "", switchLibrary)
		if err := review.apply(tx, gid); err != nil {
			return err
		}
	}
	return nil
}
