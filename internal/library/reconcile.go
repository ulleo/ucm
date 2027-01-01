package library

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/tasks"
)

// A missing or unmounted library is not evidence that an archive was deleted.
func archiveRootAvailable(path string) bool {
	return readableScanRoot(path) != nil
}

// Capture the directory identity from the handle. On Windows, os.Stat
// may defer looking up the file ID by name until a later SameFile call.
func readableScanRoot(path string) os.FileInfo {
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil || !info.IsDir() {
		return nil
	}
	if _, err := dir.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	return info
}

type scanRecord struct {
	gid, source, archive, status, root string
	changes                            int64
	restoredOutput                     *cbz.Book
}

// Quick scans belong to one source. A deep scan covers every registration,
// even if the original was detached or its download drive is offline.
type scanScope struct {
	mode          scanMode
	localSource   string
	syncDownloads bool
	conflicts     map[string]string
	beforeSync    *sql.DB
}

func (r *scanRecord) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&r.gid, &r.source, &r.archive, &r.status, &r.root, &r.changes)
}

func (s scanScope) query(includeUnregistered bool) (string, []any) {
	const query = `SELECT gid,source_path,coalesce(packed_path,''),status,` + rootQuery + `,total_changes() FROM manga WHERE `
	registered := `(coalesce(packed_path,'')<>'' OR status='packed')`
	if includeUnregistered {
		registered = "1"
	}
	switch {
	case s.localSource != "":
		return query + `gid GLOB 'local:*' AND ` + registered + `
			AND (SELECT json_extract(value,'$.source_id') FROM config WHERE key=?2||manga.gid)=?3`,
			[]any{initialArchiveRoot, localBookKey, s.localSource}
	case s.mode == deepScan:
		return query + `((?2 AND gid NOT GLOB 'local:*') OR ` + registered + `)`, []any{initialArchiveRoot, s.syncDownloads}
	default:
		return query + `gid NOT GLOB 'local:*'`, []any{initialArchiveRoot}
	}
}

// Only EhViewer sync may prune records, and only after both losses are proven.
// Reuse the archive review unless a manual status skipped the quick check.
func (r scanRecord) lostBoth(lib *cbz.Library, review archiveReview, checked bool) bool {
	if r.source == "" || (checked && r.archive != "" && !review.missing) {
		return false
	}
	if _, err := os.Lstat(r.source); !os.IsNotExist(err) {
		return false
	}
	if r.archive == "" || review.missing {
		return true
	}
	if lib == nil || r.root != lib.Root() {
		return false
	}
	file, err := locateScanArchive(lib, r.gid, r.archive, r.root)
	return err == nil && file.info == nil
}

func (r scanRecord) remove(tx *sql.Tx) error {
	if err := clearBookIssues(tx, r.gid); err != nil {
		return err
	}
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
	return nil
}

func (r *scanRecord) review(tx *sql.Tx, lib *cbz.Library, use archiveUse) (archiveReview, error) {
	if r.archive != "" && lib == nil {
		return archiveReview{unverified: true}, nil
	}
	// An empty path fails before we need to load the book's metadata.
	book := cbz.Book{GID: r.gid, Status: r.status}
	if r.archive != "" {
		var err error
		book, err = cbz.Load(tx, r.gid)
		if err != nil {
			return archiveReview{}, err
		}
	}
	review := reviewArchive(tx, lib, book, r.root, use)
	if review.restored {
		r.restoredOutput = &book
	}
	return review, nil
}

// Lack of access alone never invalidates a claim. A change to the
// exported metadata still can, even when just one CBZ is inaccessible.
func (s scanScope) syncChangedOutput(tx *sql.Tx, r scanRecord) (bool, error) {
	if s.beforeSync == nil || r.status != "packed" || strings.HasPrefix(r.gid, "local:") {
		return false, nil
	}
	before, err := cbz.Load(s.beforeSync, r.gid)
	if err != nil {
		return false, err
	}
	return packedOutputChanged(tx, before)
}

// RAISE(IGNORE) can silently suppress an update. Check the final state
// in trigger-bearing databases before publishing transition counts.
func checkScanChanges(tx *sql.Tx, expected []scanRecord) error {
	for _, r := range expected {
		if r.status == "" {
			var remaining bool
			err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM manga WHERE gid=?)
				OR EXISTS(SELECT 1 FROM config WHERE key IN (?,?,?))`,
				r.gid, initialArchiveRoot+":"+r.gid, payloadKey+r.gid, cbz.RecoveredSubtitleKey(r.gid)).Scan(&remaining)
			if err != nil {
				return bookScanFailure(r.gid, issueScan, err)
			}
			issues, err := bookIssues(tx, r.gid)
			if err != nil {
				return bookScanFailure(r.gid, issueScan, err)
			}
			if remaining || len(issues) > 0 {
				return bookScanFailure(r.gid, issueScan, fmt.Errorf("%s 的入库登记未清理完整，已撤销本次扫描", r.gid))
			}
			continue
		}
		var matches bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM manga WHERE gid=?2 AND status=?3
			AND coalesce(packed_path,'')=?4 AND `+rootQuery+`=?5)`,
			initialArchiveRoot, r.gid, r.status, r.archive, r.root).Scan(&matches)
		if err != nil {
			return bookScanFailure(r.gid, issueArchive, err)
		}
		if matches && r.restoredOutput != nil {
			changed, err := packedOutputChanged(tx, *r.restoredOutput)
			if err != nil {
				return bookScanFailure(r.gid, issueArchive, err)
			}
			matches = !changed
		}
		if !matches {
			return bookScanFailure(r.gid, issueArchive, fmt.Errorf("%s 的入库状态、路径或资料未按预期更新，已撤销本次扫描", r.gid))
		}
	}
	return nil
}

func reconcile(tx *sql.Tx, p Paths, root os.FileInfo, scope scanScope, report tasks.Report, result *tasks.Result) error {
	// A legacy trigger may add or remove a later registration. Enumerate
	// the whole source in that case and filter each row just before use.
	var hasTriggers bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='trigger')").Scan(&hasTriggers); err != nil {
		return err
	}
	query, args := scope.query(hasTriggers)
	rows, err := tx.Query(query+" ORDER BY gid", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var records []scanRecord
	for rows.Next() {
		var r scanRecord
		if err := r.scan(rows); err != nil {
			return err
		}
		// A skipped source must not be pruned or have its archive status changed.
		if scope.conflicts[r.gid] == "" {
			records = append(records, r)
		}
	}
	if err := rows.Err(); err != nil || len(records) == 0 {
		return err
	}
	archiveIssues, err := issueGIDs(tx, issueArchive)
	if err != nil {
		return err
	}

	var lib *cbz.Library
	var catalogChanges int64
	if hasTriggers {
		query, args = scope.query(false)
	}
	var expected []scanRecord
	warned := false
	for i, r := range records {
		report(i+1, len(records), "核对入库登记 · "+r.gid)
		if hasTriggers {
			err := r.scan(tx.QueryRow(query+" AND gid=?", append(args, r.gid)...))
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return bookScanFailure(r.gid, issueArchive, err)
			}
		}
		// The initial rows share one snapshot. For legacy triggers, refresh
		// reservations only after writes we cannot account for below.
		if root != nil && r.archive != "" && (lib == nil || catalogChanges != r.changes) {
			protected := p.protectedSources()
			catalog, err := cbz.ReadCatalogWithDownloads(tx, protected.downloads)
			if err != nil {
				return err
			}
			lib, err = catalog.Check(p.Kavita, protected.other...)
			if err != nil {
				return err
			}
			catalogChanges = r.changes
		}
		isLocal := strings.HasPrefix(r.gid, "local:")
		if scope.mode == deepScan && r.archive != "" {
			if isLocal {
				result.LocalArchives++
			} else {
				result.EHVArchives++
			}
		}
		check := r.status == "packed" || r.status == "organized" || (scope.mode == deepScan && r.archive != "")
		var review archiveReview
		if check {
			// A rolled-back scan may have left a failed check on a packed
			// book. Retry that book in full before resolving the issue.
			use := quickReconcile
			if scope.mode == deepScan || archiveIssues[r.gid] {
				use = deepReconcile
			}
			review, err = r.review(tx, lib, use)
			if err != nil {
				return bookScanFailure(r.gid, issueArchive, err)
			}
		}
		if scope.syncDownloads && !isLocal && r.lostBoth(lib, review, check) {
			if err := r.remove(tx); err != nil {
				return bookScanFailure(r.gid, issueScan, err)
			}
			if hasTriggers {
				expected = append(expected, scanRecord{gid: r.gid})
			}
			result.Removed++
			continue
		}
		if !check {
			continue
		}
		if review.unverified {
			result.Unverified++
			review.stale, err = scope.syncChangedOutput(tx, r)
			if err != nil {
				return bookScanFailure(r.gid, issueArchive, err)
			}
			if review.problem != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("%s 未核验：%v", r.gid, review.problem))
			} else if !warned {
				result.Warnings = append(result.Warnings, "书库未设置或无法访问，本次未核验 CBZ，已保留原入库路径。")
				warned = true
			}
		}
		if err := review.apply(tx, r.gid); err != nil {
			return bookScanFailure(r.gid, issueArchive, err)
		}
		// An edited book can legitimately differ from its old package.
		// A metadata-only pass cannot resolve a previous content failure.
		if !review.unverified && r.archive != "" && review.problem != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s：%v", r.gid, review.problem))
			if r.status != "organized" || !review.needsRepack {
				if err := setBookIssue(tx, r.gid, issueArchive, review.problem.Error()); err != nil {
					return err
				}
			}
		} else if review.verified && archiveIssues[r.gid] {
			if err := setBookIssue(tx, r.gid, issueArchive, ""); err != nil {
				return err
			}
		}
		if review.missing {
			result.Missing++
		}
		if review.verified {
			result.Verified++
		}
		stale := review.stale && r.status == "packed"
		switch {
		case stale:
			result.StalePacked++
			r.status = "organized"
		case review.restored:
			result.RestoredPacked++
			r.status = "packed"
		}
		if hasTriggers {
			// Status, fingerprint and root writes never change the reserved
			// relative paths. An extra trigger write invalidates the catalog.
			if review.savedPayload {
				catalogChanges++
			}
			if review.newRoot != "" {
				r.root = review.newRoot
				catalogChanges++
			}
			if stale || review.restored {
				catalogChanges++
				expected = append(expected, r)
			}
		}
	}
	if err := checkScanChanges(tx, expected); err != nil {
		return err
	}
	if root != nil && !os.SameFile(root, readableScanRoot(p.Kavita)) {
		return errors.New("扫描期间书库已变化或离线，已撤销本次状态更新")
	}
	return nil
}
