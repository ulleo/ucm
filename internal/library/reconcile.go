package library

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/tasks"
)

// A missing or unmounted library is not evidence that an archive was deleted.
func archiveRootAvailable(path string) bool {
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return false
	}
	dir, err := os.Open(path)
	if err != nil {
		return false
	}
	defer dir.Close()
	_, err = dir.Readdirnames(1)
	return err == nil || errors.Is(err, io.EOF)
}

type scanRecord struct{ gid, source, archive, status, root string }

func (r scanRecord) missing(lib *cbz.Library) bool {
	if _, err := os.Lstat(r.source); r.source == "" || !os.IsNotExist(err) {
		return false
	}
	if r.archive == "" {
		return true
	}
	if lib == nil || r.root != lib.Root() {
		return false
	}
	dest, err := lib.Resolve(r.gid, r.archive)
	if err != nil {
		return false
	}
	_, err = os.Lstat(dest)
	return os.IsNotExist(err)
}

func reconcile(tx *sql.Tx, p Paths, available bool, conflicts map[string]bool, mode scanMode, report tasks.Report, result *tasks.Result) error {
	rows, err := tx.Query(`SELECT gid,source_path,coalesce(packed_path,''),status,
		`+rootQuery+` FROM manga WHERE gid NOT GLOB 'local:*' ORDER BY gid`, initialArchiveRoot)
	if err != nil {
		return err
	}
	defer rows.Close()
	var records []scanRecord
	for rows.Next() {
		var r scanRecord
		if err := rows.Scan(&r.gid, &r.source, &r.archive, &r.status, &r.root); err != nil {
			return err
		}
		// A skipped source must not be pruned or have its archive status changed.
		if !conflicts[r.gid] {
			records = append(records, r)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	var lib *cbz.Library
	var hasTriggers bool
	if available {
		lib, err = cbz.NewLibrary(tx, p.Kavita, p.Download, p.Export)
		if err != nil {
			return err
		}
		// A legacy trigger may register a later book while we process an earlier one.
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='trigger')").Scan(&hasTriggers); err != nil {
			return err
		}
	}
	use := quickReconcile
	if mode != quickScan {
		use = deepReconcile
	}
	warned := false
	for i, r := range records {
		report(i+1, len(records), "核对源目录和 CBZ · "+r.gid)
		if lib == nil && r.archive != "" {
			if !warned {
				result.Warnings = append(result.Warnings, "书库未设置或无法访问，本次未核验 CBZ，已保留原入库路径。")
				warned = true
			}
			continue
		}
		if r.missing(lib) {
			if err := registerArchive(tx, r.gid, ""); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM config WHERE key=?", cbz.RecoveredSubtitleKey(r.gid)); err != nil {
				return err
			}
			for _, statement := range []string{"DELETE FROM tags WHERE manga_gid=?", "DELETE FROM manga_series WHERE manga_gid=?", "DELETE FROM manga WHERE gid=?"} {
				if _, err := tx.Exec(statement, r.gid); err != nil {
					return err
				}
			}
			result.Removed++
			continue
		}
		if r.status != "packed" && r.status != "organized" {
			continue
		}
		book := cbz.Book{GID: r.gid, Status: r.status}
		// An empty path fails verification before any metadata is needed.
		// Keep the review so a packed row without a path still becomes stale.
		if lib != nil && (r.archive != "" || hasTriggers) {
			book, err = cbz.Load(tx, r.gid)
			if err != nil {
				return err
			}
		}
		review := reviewArchive(tx, lib, book, r.root, use)
		if err := review.apply(tx, r.gid); err != nil {
			return err
		}
		if review.verified {
			result.Verified++
		}
		if review.stale {
			result.StalePacked++
		}
		if review.restored {
			result.RestoredPacked++
		}
		if review.problem != nil && r.archive != "" {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s：%v，保持待重打。", r.gid, review.problem))
		}
	}
	return nil
}
