package library

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/safepath"
)

var ErrEHSpace = errors.New("电脑暂存空间不足或磁盘已离线，请检查后继续。")

type ehReceiptPin struct{ batch, databaseID string }

// The receiver owns a single outstanding receipt. Reserve the workspace
// before recording an intent, while excluding overwrite and profile changes.
// After restart there is no live lease, but the same receipt still needs
// the original file until reconciliation and cleanup are durably saved.
func PinEHReceipt(s *Service, scope EHScope, batch string, recovering bool) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	active := s.ehBatch.Load()
	if scope.DatabaseID == "" || batch == "" || !recovering && (active == nil || *active != batch) {
		return ErrEHScope
	}
	pin := ehReceiptPin{batch, scope.DatabaseID}
	if held := s.ehPending.Load(); held != nil && *held != pin {
		return ErrEHScope
	}
	s.ehPending.Store(&pin)
	return nil
}

func ReleaseEHReceipt(s *Service, batch string) {
	if held := s.ehPending.Load(); held != nil && held.batch == batch {
		s.ehPending.CompareAndSwap(held, nil)
	}
}

// Foreground edits own the writer for a short transaction. Do not discard a
// complete upload because one happened to finish concurrently. A background
// task remains a hard conflict. The scope and batch are checked after waiting.
func reserveEHWriter(ctx context.Context, s *Service) error {
	deadline := time.Now().Add(1500 * time.Millisecond)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.reserveWriter()
		if !errors.Is(err, errBusy) || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Receipts are committed in the very same SQLite transaction as the book.
// The receiver saves the full results. This marker bridges a crash between
// the library commit and that save without retaining phone data or secrets.
const ehReceipt = "desktop.eh_received:"

func RecoverEH(s *Service, scope EHScope, batch, gid string) (bool, error) {
	if !ehGID.MatchString(gid) || scope.DatabaseID == "" || batch == "" {
		return false, ErrEHScope
	}
	if err := s.lockWrite(); err != nil {
		return false, err
	}
	defer s.unlockWrite()
	if _, id := viewerLocation(scope.Database, false, nil); id != scope.DatabaseID {
		return false, ErrEHScope
	}
	if err := s.recoverEHTransaction(Paths{Database: scope.Database, Download: scope.Download}); err != nil {
		return false, err
	}
	var db *sql.DB
	var err error
	if s.path == scope.Database {
		db, err = s.openReader()
	} else {
		db, err = openReadOnly(scope.Database)
	}
	if err != nil {
		return false, err
	}
	defer db.Close()
	var exists bool
	err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM config WHERE key=? AND value=?)", ehReceipt+gid, ehDigest(scope.ID, batch, gid)).Scan(&exists)
	return exists, err
}

// Caller holds the writer. Rechecking the saved physical directory prevents
// a stale plan, redirected alias or swapped directory from authorizing a write.
func (s *Service) ehActive(scope EHScope, batch string) bool {
	active := s.ehBatch.Load()
	if active == nil || *active != batch {
		return false
	}
	now, err := s.ehScope()
	return err == nil && now.ID == scope.ID && now.Physical == scope.Physical &&
		now.Database == scope.Database && now.DatabaseID == scope.DatabaseID &&
		now.Download == scope.Download && now.DownloadID == scope.DownloadID && now.ParentID == scope.ParentID
}

func ReceiveEH(ctx context.Context, s *Service, scope EHScope, batch string, item EHItem, body io.Reader, check func() error) error {
	err := receiveEH(ctx, s, scope, batch, item, body, check)
	var path *os.PathError
	var link *os.LinkError
	switch {
	case webPVolumeError(err):
		return ErrEHSpace
	case errors.As(err, &path) || errors.As(err, &link):
		return errors.New("电脑无法读写暂存区或追加目录，请检查权限、磁盘和同名文件。")
	}
	return err
}

func receiveEH(ctx context.Context, s *Service, scope EHScope, batch string, item EHItem, body io.Reader, check func() error) error {
	if !ehGID.MatchString(item.GID) || batch == "" || check == nil ||
		(item.Kind != "new" && item.Kind != "restore" && item.Kind != "register") ||
		(item.Kind == "register") != (body == nil) || item.Bytes < -1 || item.Bytes > ehMaxBytes ||
		body != nil && (item.Files <= 0 || item.Files > ehMaxFiles) {
		return errors.New("本次漫画接收清单无效。")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var stage *ehStage
	var owners map[string]string
	if body != nil {
		var err error
		stage, err = ehOpenStage(ctx, s, scope, batch, item.GID, true)
		if err != nil {
			return err
		}
		defer stage.close()
		if err := stage.receive(ctx, item, body); err != nil {
			return err
		}
		owners, err = stage.owners()
		if err != nil {
			return err
		}
	} else {
		if err := check(); err != nil {
			return err
		}
		if err := verifyEHRegistration(ctx, s, scope, batch, item); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := reserveEHWriter(ctx, s); err != nil {
		return err
	}
	defer s.writer.Unlock()
	if !s.ehActive(scope, batch) {
		return ErrEHScope
	}
	db, p, err := s.openLiveWriter()
	if err != nil {
		return err
	}
	var journal *ehJournal
	defer func() {
		s.closeLiveWriter(db)
		journal.checkpointed()
	}()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		tx.Rollback()
		if journal != nil {
			journal.release()
		}
	}()
	checkSources := func() error {
		if err := verifyEHBookExport(tx, p, scope, batch); err != nil {
			return err
		}
		if err := ehSeparate(tx, p, scope); err != nil {
			return err
		}
		return ehCheckHistory(p.protectedSources(), scope)
	}
	if err := checkSources(); err != nil {
		return err
	}
	records, err := ehRecords(tx, []string{item.GID})
	if err != nil {
		return err
	}
	dirs, err := ehDirectories(scope.Physical)
	if err != nil {
		return err
	}
	d := dirs[item.GID]
	// Recheck the gallery and current record here, the file versions at commit.
	now := (ehInspection{ctx: ctx}).classify(item.GID, records[item.GID], d)
	if item.Kind != now.Kind || item.Kind != "register" && item.Identity != now.Identity {
		return errors.New("电脑同 GID 目录或登记已变化，已跳过，请重新检查。")
	}
	source := filepath.Join(p.Download, item.GID)
	if item.Kind == "register" {
		source = filepath.Join(p.Download, filepath.Base(d.path))
	}
	journal, err = s.reserveEHJournal(tx, p, scope)
	if err != nil {
		return err
	}
	var before int64
	if err := tx.QueryRow("SELECT total_changes()").Scan(&before); err != nil {
		return err
	}
	receipt := ehDigest(scope.ID, batch, item.GID)
	result, err := tx.Exec(`INSERT INTO config(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		ehReceipt+item.GID, receipt, timestamp())
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("工作库未能保存本书的接收回执。")
	}
	writes := ehBookWrites{tx: tx}
	if err := item.save(&writes, source); err != nil {
		return err
	}
	// The receipt is one direct write. Count only actual gallery writes so
	// deduplicated tags remain valid. SQLite includes legacy trigger side
	// effects in total_changes(), but not in individual RowsAffected counts.
	var after int64
	if err := tx.QueryRow("SELECT total_changes()").Scan(&after); err != nil || after != before+1+writes.changed {
		return errors.New("接收时整理资料发生了额外变化，已取消本书的接收。")
	}
	if err := journal.seal(); err != nil {
		return err
	}
	var saved string
	if tx.QueryRow("SELECT value FROM config WHERE key=?", ehReceipt+item.GID).Scan(&saved) != nil || saved != receipt {
		return errors.New("无法核实本书的接收回执，工作库未提交。")
	}
	var written bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM manga WHERE gid=? AND source_path=? AND coalesce(packed_path,'')=''
		AND (status='pending' OR (? AND status='organized')))`, "ehv:"+item.GID, source, item.Kind == "restore").Scan(&written); err != nil || !written {
		return errors.New("工作库未能保存本书的原件关联。")
	}
	if err := check(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.ehActive(scope, batch) {
		return ErrEHScope
	}
	if stage == nil {
		current, err := ehDirectories(scope.Physical)
		if err != nil || d != current[item.GID] || !ehOriginalMatches(ctx, d.path, item.Identity) {
			if err := ctx.Err(); err != nil {
				return err
			}
			return ErrEHOriginalChanged
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
	} else {
		if _, err := p.protectedSources().check(stage.path()); err != nil {
			return errEHOwner
		}
		if err := stage.publish(ctx, scope, item, owners, checkSources); err != nil {
			return err
		}
		// A revocation during the final file checks must not authorize a
		// later database write. The complete directory is now read-only.
		if err := check(); err != nil {
			return errors.New("接收授权已撤销。完整原件已保留，工作库未提交。")
		}
	}
	if err := tx.Commit(); err != nil {
		if stage != nil {
			// No rollback rename: once published, the complete original is
			// permanently read-only, even on a failed database commit.
			return errors.New("完整原件已保留，工作库提交失败，请重新检查或扫描接回原件。")
		}
		return err
	}
	return nil
}

type ehBookWrites struct {
	tx      *sql.Tx
	changed int64
}

func (w *ehBookWrites) Exec(query string, args ...any) (sql.Result, error) {
	result, err := w.tx.Exec(query, args...)
	if err != nil {
		return nil, err
	}
	n, err := result.RowsAffected()
	w.changed += n
	return result, err
}

func (item EHItem) save(tx galleryWriter, source string) error {
	gid := "ehv:" + item.GID
	if item.Kind == "restore" {
		result, err := tx.Exec("UPDATE manga SET source_path=? WHERE gid=?", source, gid)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.New("工作库未能保存本书的原件关联。")
		}
		return nil
	}
	nullable := func(v string) sql.NullString { return sql.NullString{String: v, Valid: v != ""} }
	g := gallery{title: strings.TrimSpace(item.Title), japanese: nullable(item.TitleJpn), token: nullable(item.Token),
		language: nullable(item.Language), category: exportCategories[int64(item.Category)], tags: item.Tags}
	added, err := importGallery(tx, gid, source, cmp.Or(item.TitleJpn, item.GID), &g)
	if err != nil {
		return err
	}
	if !added {
		return errors.New("电脑已有同 GID 的建档记录。")
	}
	return nil
}

func ehCheckHistory(snapshot sourceSnapshot, scope EHScope) error {
	if err := isolate([]string{scope.Physical}, snapshot.localRoots...); err != nil {
		return ErrEHScope
	}
	roots, links, err := snapshot.downloads.Paths()
	if err != nil {
		return err
	}
	for _, name := range roots {
		physical, err := safepath.Physical(name)
		if err != nil {
			return err
		}
		if physical != scope.Physical && safepath.Overlaps(physical, scope.Physical) {
			return ErrEHScope
		}
	}
	// A gallery link inside another protected source must not point to
	// this download root or any of its parents.
	for i, name := range append(links, snapshot.other...) {
		if name == "" {
			continue
		}
		physical, err := safepath.Physical(name)
		if err != nil {
			return err
		}
		if i < len(links) && filepath.Dir(physical) == scope.Physical {
			// A second name for an existing direct child blocks its GID,
			// but it cannot occupy a different absent sibling.
			continue
		}
		if safepath.Overlaps(physical, scope.Physical) {
			return ErrEHScope
		}
	}
	return nil
}

func (stage *ehStage) publish(ctx context.Context, scope EHScope, item EHItem, owners map[string]string, checkSources func() error) error {
	gid := item.GID
	if !stage.intact() {
		return errEHOwner
	}
	if err := stage.checkBook(ctx, owners, item.Files, false); err != nil {
		return err
	}
	from, err := stage.dir.Open(".")
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := os.Open(scope.Physical)
	if err != nil {
		return err
	}
	defer to.Close()
	if id, _ := viewerFileID(to); id != scope.DownloadID {
		return ErrEHScope
	}
	// The directory listing also catches a new titled sibling. The actual
	// numeric destination is additionally protected atomically by the OS.
	dirs, err := ehDirectories(scope.Physical)
	if err != nil {
		return err
	}
	if _, exists := dirs[gid]; exists {
		return errors.New("电脑已出现同 GID 目录，已跳过。")
	}
	// The download ID may be unchanged while a current or historical
	// source alias has been redirected to it during the file checks.
	if err := checkSources(); err != nil {
		return err
	}
	if path, id := viewerLocation(scope.Download, true, nil); path != scope.Physical || id != scope.DownloadID {
		return ErrEHScope
	}
	if !stage.intact() {
		return errEHOwner
	}
	if err := stage.verify(owners, stage.dir, "book"); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ehRename(from, to, "book", gid, true); err != nil {
		if webPVolumeError(err) {
			return ErrEHSpace
		}
		return errors.New("无法独占追加整本原件，请检查同名目录、权限和磁盘。")
	}
	return nil
}
