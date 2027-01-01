package library

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
)

// A metadata check can maintain an existing claim but cannot restore one.
// Checking whether an archive belongs to a book for rebuilding is separate:
// stale metadata may still identify the only surviving copy.
type archiveUse uint8

const (
	quickReconcile archiveUse = iota
	deepReconcile
	switchLibrary
	skipPacking
	failedPacking
)

type archiveReview struct {
	payload, destination string
	images               string // local page order, before any WebP conversion
	problem              error
	missing, unverified  bool
	needsRepack          bool // differs from the current edits or accepted source
	verified             bool // every page passed CRC
	stale, restored      bool
	savedPayload         bool
	newRoot              string
}

func reviewArchive(db cbz.Reader, lib *cbz.Library, book cbz.Book, registeredRoot string, use archiveUse) archiveReview {
	packed := book.Status == "packed"
	scanning := use == quickReconcile || use == deepReconcile
	if !packed && !scanning {
		return archiveReview{}
	}

	var review archiveReview
	switch {
	case lib == nil || book.PackedPath == "":
		review.problem = errors.New("CBZ 不存在")
	case scanning && registeredRoot != lib.Root() && !packed && book.Status != "organized":
		// A manual status cannot transfer ownership, so a file in another
		// library cannot supply a fingerprint for this registration either.
		review.problem = errors.New("登记书库与当前书库不同")
		review.unverified = true
	case scanning:
		full := use == deepReconcile || !packed || registeredRoot != lib.Root()
		review.inspect(lib, book, registeredRoot, full)
	case skipPacking == use || failedPacking == use:
		review.problem = verifyForPacking(db, lib, book)
		review.verified = review.problem == nil
	default:
		review.payload, review.problem = lib.VerifiedFingerprint(book)
		review.verified = review.problem == nil
	}
	// The batch may repair an invalid archive. Only recheck after a failed
	// repair, never demote it merely because it could not be skipped.
	if use == skipPacking || review.unverified {
		return review
	}
	if review.problem != nil {
		review.stale = packed
		return review
	}
	if review.verified && (scanning || use == switchLibrary) {
		if review.destination == "" {
			review.destination, review.problem = lib.Resolve(book.GID, book.PackedPath)
		}
		if review.problem != nil {
			review.verified = false
			review.stale = packed
			return review
		}
		if registeredRoot != lib.Root() {
			review.newRoot = lib.Root()
		}
		review.restored = scanning && book.Status == "organized"
	}
	return review
}

// An empty result without an error proves absence in the registered root.
// The same rule applies to status changes and EhViewer's missing-source cleanup.
func locateScanArchive(lib *cbz.Library, gid, rel, root string) (archivePath, error) {
	dest, err := lib.Resolve(gid, rel)
	if err != nil {
		return archivePath{}, err
	}
	if !strings.EqualFold(filepath.Ext(dest), ".cbz") || dest != filepath.Join(lib.Root(), strings.ReplaceAll(rel, "\\", "/")) {
		return archivePath{}, errors.New("登记路径不安全或存在链接重定向")
	}
	info, err := os.Lstat(dest)
	if os.IsNotExist(err) && root == lib.Root() {
		return archivePath{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || !singleLink(dest, info) {
		return archivePath{}, errors.New("无法确认原登记书库中的 CBZ")
	}
	return archivePath{rel: rel, dest: dest, info: info}, nil
}

// Both source types use one path check, ZIP handle and metadata comparison.
// Only the rules for pages and attachments depend on how the book was packed.
func (r *archiveReview) inspect(lib *cbz.Library, book cbz.Book, registeredRoot string, full bool) {
	path, err := locateScanArchive(lib, book.GID, book.PackedPath, registeredRoot)
	if err != nil {
		r.problem, r.unverified = err, true
		return
	}
	if path.info == nil {
		r.problem, r.missing = errors.New("CBZ 不存在，保留原登记路径"), true
		return
	}
	if !book.MatchesPath(book.PackedPath) {
		r.problem = errors.New("CBZ 路径与当前整理结果不一致")
		r.needsRepack = true
		return
	}
	r.destination = path.dest
	f, z, err := path.openArchive()
	if err != nil {
		r.problem = err
		r.unverified = errors.As(err, new(*os.PathError)) || !path.unchanged()
		return
	}
	defer f.Close()
	isLocal := strings.HasPrefix(book.GID, "local:")
	r.problem = book.CheckMetadata(z)
	r.needsRepack = errors.Is(r.problem, cbz.ErrMetadataChanged)
	if r.problem == nil && isLocal {
		r.problem = local.CheckArchive(z)
	}
	if r.problem == nil && full {
		if isLocal {
			r.images, r.payload, r.problem = local.Fingerprints(z)
		} else {
			r.payload, r.problem = cbz.EhViewerFingerprint(z)
		}
		r.verified = r.problem == nil
	}
	if !path.unchanged() {
		r.problem, r.unverified, r.verified = errors.New("核验期间 CBZ 已变化"), true, false
	}
}

func verifyForPacking(db cbz.Reader, lib *cbz.Library, book cbz.Book) error {
	previous, err := archivePayload(db, book.GID)
	if err != nil {
		return err
	}
	current, err := lib.VerifiedFingerprint(book)
	if err != nil {
		return err
	}
	if current != previous && (previous != "" || strings.HasPrefix(book.GID, "local:")) {
		return errPayloadChanged
	}
	return nil
}

// Apply changes in the caller's transaction. A failed check never drops the
// previous path or its original library.
func (r *archiveReview) apply(tx *sql.Tx, gid string) error {
	if r.verified && r.payload != "" {
		previous, err := archivePayload(tx, gid)
		if err != nil {
			return err
		}
		r.problem = checkReview(tx, r.destination)
		if previous != "" && previous != r.payload {
			if err := protectCandidate(tx, r.destination); err != nil {
				return err
			}
			r.problem = errPayloadChanged
		}
		// An accepted replacement leaves the old CBZ and its payload intact.
		// It must remain available for repacking, not be marked as foreign.
		if r.problem == nil && r.images != "" {
			record, err := loadLocalRecord(tx, gid)
			if err != nil {
				return err
			}
			if localImagesChanged(record, r.images) {
				r.problem = errors.New("旧包与已确认的新版图片不同，等待重打")
				r.needsRepack = true
			} else if record.Hash == "" && previous == "" {
				r.problem = errors.New("缺少本地原件和登记包的内容指纹，请先扫描目标书库")
			}
		}
		if r.problem != nil {
			r.stale = !r.restored
			r.restored, r.verified = false, false
			r.newRoot = ""
		} else if previous == "" {
			if err := savePayload(tx, gid, r.payload); err != nil {
				return err
			}
			r.savedPayload = true
		}
	}
	if r.stale {
		return MarkStale(tx, gid)
	}
	if r.newRoot != "" {
		if err := registerArchive(tx, gid, r.newRoot); err != nil {
			return err
		}
	}
	if r.restored {
		_, err := tx.Exec("UPDATE manga SET status='packed',updated_at=? WHERE gid=? AND status='organized'", timestamp(), gid)
		return err
	}
	return nil
}
