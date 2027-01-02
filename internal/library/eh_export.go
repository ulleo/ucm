package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type EHExport struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type EHExportReceipt struct {
	Scope                   EHScope
	Path, Previous, Warning string
	Count                   int
}

const ehExportKey = "desktop.eh_export_receipt"

var ErrEHExportInvalid = errors.New("导出库与本批确认的文件或书目不符，或文件不完整。请重新导出并检查。")
var ErrEHExportUnavailable = errors.New("暂时无法核实电脑的当前或上一份导出库，已保留原设置和历史。请恢复文件或解除占用后重试。")
var errExportDisk = errors.New("无法读写电脑的导出库副本，请检查磁盘、权限、来源及暂存文件。")
var errExportHistory = errors.New("暂时无法核实上一份导出库，或更早的副本未能安全清理。已保留相关文件，请检查磁盘和文件占用后重试。")

func ValidEHExport(m EHExport) bool {
	return strings.TrimSpace(m.Name) != "" && len(m.Name) <= 1024 && utf8.ValidString(m.Name) &&
		strings.IndexFunc(m.Name, unicode.IsControl) == -1 && !strings.ContainsAny(m.Name, "/\\") &&
		m.Bytes > 0 && m.Bytes <= 8<<30 && ehManifestDigest.MatchString(m.SHA256)
}

func (g *gallery) confirms(item EHItem) bool {
	// The phone may fall back to the SAF folder name for a blank title.
	// A restoration deliberately sends no other metadata.
	if g == nil || g.copies != 1 || strings.TrimSpace(g.title) != "" && g.title != item.Title {
		return false
	}
	return item.Kind == "restore" || item.TitleJpn == g.japanese.String && item.Language == g.language.String &&
		item.Token == g.token.String && item.Category == g.categoryID && slices.Equal(item.Tags, g.tags)
}

// One receipt per workspace is enough: the next batch cannot start until
// the receiver has reconciled this one. Both IDs belong to the same grant.
type ehExportRecord struct {
	EHExportReceipt
	Key, Batch string
	Published  ehManagedExport
	Rollback   ehManagedExport
}

func exportKey(scope EHScope, batch string, meta EHExport) string {
	return ehDigest("export", scope.StageKey, scope.ID, batch, meta.Name, meta.SHA256, strconv.FormatInt(meta.Bytes, 10))
}

func readEHExport(db sqliteReader) (ehExportRecord, error) {
	var r ehExportRecord
	var data string
	err := db.QueryRow("SELECT value FROM config WHERE key=?", ehExportKey).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil || json.Unmarshal([]byte(data), &r) != nil || r.Key == "" || r.Scope.ID == "" || !filepath.IsAbs(r.Path) ||
		r.Previous != "" && !filepath.IsAbs(r.Previous) {
		return ehExportRecord{}, errExportDisk
	}
	return r, nil
}

func (s *Service) recoverExport(scope EHScope, key string) (ehExportRecord, error) {
	if _, id := viewerLocation(scope.Database, false, nil); id == "" || id != scope.DatabaseID {
		return ehExportRecord{}, ErrEHScope
	}
	if err := s.recoverEHTransaction(Paths{Database: scope.Database, Download: scope.Download}); err != nil {
		return ehExportRecord{}, errExportDisk
	}
	var db *sql.DB
	var err error
	if s.path == scope.Database {
		db, err = s.openReader()
	} else {
		db, err = openReadOnly(scope.Database)
	}
	if err != nil {
		return ehExportRecord{}, errExportDisk
	}
	defer db.Close()
	r, err := readEHExport(db)
	if err != nil || r.Key != key {
		return ehExportRecord{}, err
	}
	if r.Scope.DatabaseID != scope.DatabaseID || r.Scope.StageKey != scope.StageKey || r.Scope.Database != scope.Database {
		return ehExportRecord{}, ErrEHScope
	}
	return r, nil
}

func RecoverEHExport(s *Service, scope EHScope, batch string, meta EHExport) (EHExportReceipt, error) {
	if scope.StageKey == "" || scope.ID == "" || batch == "" || !ValidEHExport(meta) {
		return EHExportReceipt{}, ErrEHScope
	}
	if err := s.lockWrite(); err != nil {
		return EHExportReceipt{}, err
	}
	defer s.unlockWrite()
	r, err := s.recoverExport(scope, exportKey(scope, batch, meta))
	return r.EHExportReceipt, err
}

// Reconciliation reports whether SQLite committed, even while the store is
// offline. A separate live check is required to resume the approved books.
func VerifyEHExport(s *Service, scope EHScope, batch string, meta EHExport) error {
	if !ValidEHExport(meta) || batch == "" || scope.StageKey == "" {
		return ErrEHScope
	}
	_, err := readSnapshot(s, func(db sqliteReader) (bool, error) {
		r, err := readEHExport(db)
		if err != nil {
			return false, err
		}
		if r.Key != exportKey(scope, batch, meta) || r.Published.SHA256 != meta.SHA256 || r.Published.Bytes != meta.Bytes {
			return false, ErrEHScope
		}
		now, err := s.ehScope()
		if err != nil {
			return false, ErrEHUnavailable
		}
		now.StageKey, now.Empty = scope.StageKey, scope.Empty
		return true, r.verify(s.current, now, batch)
	})
	if err != nil && !errors.Is(err, ErrEHScope) {
		return ErrEHUnavailable
	}
	return err
}

func verifyEHBookExport(tx *sql.Tx, p Paths, scope EHScope, batch string) error {
	r, err := readEHExport(tx)
	if err != nil {
		return ErrEHUnavailable
	}
	if r.Batch != batch && r.Scope.StageKey != scope.StageKey {
		return nil
	}
	return r.verify(p, scope, batch)
}

func (r ehExportRecord) verify(p Paths, scope EHScope, batch string) error {
	if r.Batch != batch || r.Scope != scope || r.Path != p.Export {
		return ErrEHScope
	}
	v, err := exportInputStamp(r.Path)
	if err != nil {
		return ErrEHUnavailable
	}
	if !r.Published.sameVersion(v) || !r.Published.matchesDirectory(r.Path) {
		return ErrEHScope
	}
	return nil
}

func ReceiveEHExport(ctx context.Context, s *Service, scope EHScope, batch string, meta EHExport, items []EHItem, body io.Reader, check func() error) (EHExportReceipt, error) {
	if !ValidEHExport(meta) || scope.StageKey == "" || scope.ID == "" || batch == "" || body == nil || check == nil {
		return EHExportReceipt{}, ErrEHExportInvalid
	}
	r, err := receiveExport(ctx, s, scope, batch, meta, items, body, check)
	if err != nil {
		switch {
		case webPVolumeError(err):
			err = ErrEHSpace
		case errors.Is(err, ErrEHScope), errors.Is(err, ErrEHExportInvalid), errors.Is(err, ErrEHExportUnavailable), errors.Is(err, ErrEHSpace),
			errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, errRunning), errors.Is(err, errBusy):
		default:
			err = errExportDisk
		}
		return EHExportReceipt{}, err
	}
	if retryExportCleanup(ctx, s, scope) != nil {
		r.Warning = errExportHistory.Error()
	}
	return r, nil
}

func receiveExport(ctx context.Context, s *Service, scope EHScope, batch string, meta EHExport, items []EHItem, body io.Reader, check func() error) (EHExportReceipt, error) {
	var zero EHExportReceipt
	if err := check(); err != nil {
		return zero, err
	}
	stage, err := startExport(ctx, s, scope, batch, meta)
	if err != nil {
		return zero, err
	}
	defer stage.root.Close()
	if err = stage.upload(ctx, body, meta); err != nil {
		return zero, err
	}
	if err := check(); err != nil {
		return zero, err
	}
	// Only local reads after all request bytes have arrived report progress.
	path := stage.path(stage.temp())
	version, err := exportVersion(ctx, path, meta)
	if err != nil || version.FileID != stage.pending.FileID {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, errExportDisk
	}
	data, err := readExport(ctx, path)
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	if err != nil {
		return zero, ErrEHExportInvalid
	}
	for _, item := range items {
		g := data["ehv:"+item.GID]
		if !g.confirms(item) {
			return zero, ErrEHExportInvalid
		}
	}
	// Same-content retries do not displace a genuine rollback target, even
	// if the current file was originally selected outside the managed store.
	current, same, err := compareExportInput(ctx, stage.current, meta)
	if err != nil {
		return zero, err
	}
	plan, err := planRollback(ctx, s, scope, stage.current, current, same, meta)
	if err != nil {
		return zero, err
	}
	if err := reserveEHWriter(ctx, s); err != nil {
		return zero, err
	}
	s.mu.Lock()
	defer s.unlockWrite()
	if !s.ehActive(scope, batch) || !stage.active() {
		return zero, ErrEHScope
	}
	db, p, err := s.openWorking()
	if err != nil {
		return zero, err
	}
	var journal *ehJournal
	defer func() { db.Close(); journal.checkpointed() }()
	tx, err := db.Begin()
	if err != nil {
		return zero, err
	}
	defer func() {
		tx.Rollback()
		if journal != nil {
			journal.release()
		}
	}()
	old, err := readEHExport(tx)
	if err != nil {
		return zero, err
	}
	w, exists, err := readWorkspaceSettings(tx)
	if err != nil || exists && !w.matches(p) || old != plan.old || w.FromRollback != plan.fromRollback || p.Export != stage.current {
		return zero, ErrEHScope
	}
	next := p
	next.Export = stage.path(stage.final())
	prior := old.versionFor(p.Export)
	owned := s.managedExports[p.Export]
	if !prior.matchesDirectory(p.Export) || !owned.matchesDirectory(p.Export) {
		return zero, ErrEHExportUnavailable
	}
	if same {
		next.Export = p.Export
		// Only the host's existing proof can carry ownership across a
		// same-content receipt. An imported record grants no such rights.
		if owned.DatabaseID == scope.DatabaseID && owned.sameVersion(current) && owned.SHA256 == current.SHA256 {
			current = owned
		}
	}
	after, err := s.ehScopeFor(next)
	if err != nil {
		return zero, ErrEHScope
	}
	after.StageKey, after.Empty = scope.StageKey, scope.Empty
	record := ehExportRecord{Key: stage.pending.Key, Batch: batch, Published: current, Rollback: plan.version,
		EHExportReceipt: EHExportReceipt{Scope: after, Path: next.Export, Previous: plan.previous, Count: len(data)}}
	checkCurrent := func() bool {
		if p.Export == "" {
			return true
		}
		if current.FileID != "" {
			return current.matchesInput(p.Export)
		}
		_, err := os.Lstat(p.Export)
		_, dirID := viewerLocation(filepath.Dir(p.Export), true, nil)
		return os.IsNotExist(err) && dirID != "" && checkWorkspaceJournals(p.Export) == nil
	}
	if err = check(); err != nil {
		return zero, err
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	if !s.ehActive(scope, batch) || !stage.active() {
		return zero, ErrEHScope
	}
	if err = ehSeparate(tx, next, scope); err != nil {
		return zero, err
	}
	if err = ehCheckHistory(s.snapshot(next), scope); err != nil {
		return zero, err
	}
	if err = stage.check(s, scope); err != nil {
		return zero, err
	}
	if !version.matches(path) {
		return zero, errExportDisk
	}
	if !checkCurrent() {
		return zero, ErrEHExportUnavailable
	}
	if !same {
		record.Published, err = stage.publish(scope, version)
		if err != nil {
			return zero, err
		}
	}
	journal, err = s.reserveEHJournal(tx, p, scope)
	if err != nil {
		return zero, err
	}
	var before, afterChanges int64
	if err = tx.QueryRow("SELECT total_changes()").Scan(&before); err != nil {
		return zero, err
	}
	if err = writeWorkspaceSettings(tx, next); err != nil {
		return zero, err
	}
	if err = setLocalConfig(tx, ehExportKey, record); err != nil {
		return zero, err
	}
	if err = tx.QueryRow("SELECT total_changes()").Scan(&afterChanges); err != nil || afterChanges != before+2 {
		return zero, errExportDisk
	}
	if saved, err := readEHExport(tx); err != nil || saved != record {
		return zero, errExportDisk
	}
	if w, exists, err := readWorkspaceSettings(tx); err != nil || !exists || w != workspacePreferences(next) {
		return zero, errExportDisk
	}
	if err = journal.seal(); err != nil {
		return zero, err
	}
	if err = check(); err != nil {
		return zero, err
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	if !s.ehActive(scope, batch) || !stage.active() {
		return zero, ErrEHScope
	}
	if err = stage.check(s, scope); err != nil {
		return zero, err
	}
	if err = ehCheckHistory(s.snapshot(next), scope); err != nil {
		return zero, err
	}
	if !checkCurrent() {
		return zero, ErrEHExportUnavailable
	}
	if !record.Published.matchesInput(next.Export) {
		return zero, errExportDisk
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	s.current.Export = next.Export
	// The promoted file is now a protected input. Only the private temporary
	// name remains reserved until the receiver acknowledges cleanup.
	s.ehReserved.Store(&ehReservation{key: record.Key, paths: []string{path}})
	s.rememberConfig(s.current)
	s.prepareLog(s.current)
	if v := s.viewer.Load(); v != nil {
		v.protect(s.current)
	}
	// A failed host update is retried from the durable workspace receipt by
	// CleanupEHExport. Never report the SQLite switch as uncommitted.
	_ = s.rememberPublished(record)
	return record.EHExportReceipt, nil
}

// Until a new receipt commits, a manual choice leaves the last two
// confirmed versions intact. Prefer the one in use before leaving the
// pair. A verified input at a different path can still be the same DB.
func (r ehExportRecord) previousFor(databaseID string, w workspaceSettings, digest string) string {
	if databaseID == "" || databaseID != r.Scope.DatabaseID {
		return ""
	}
	first, second := r.Path, r.Previous
	if w.FromRollback && second != "" {
		first, second = second, first
	}
	eligible := func(path string) bool {
		return path != "" && path != w.Export && (digest == "" || r.versionFor(path).SHA256 != digest)
	}
	if !eligible(first) {
		first = ""
	}
	// Only a new verified receipt may displace a missing managed version.
	// A transient failure preserves both files until it can be checked.
	if eligible(second) && (first == "" || digest != "" && r.versionFor(first).displaced(first)) {
		return second
	}
	return first
}

func (r ehExportRecord) versionFor(path string) ehManagedExport {
	switch path {
	case r.Path:
		return r.Published
	case r.Previous:
		return r.Rollback
	default:
		return ehManagedExport{}
	}
}

func (s *Service) PreviousEHExport() string {
	history, _ := s.EHHistory()
	return history.Previous
}

func exportHash(ctx context.Context, r io.Reader) (string, error) {
	h := sha256.New()
	_, err := io.Copy(h, ehProgressReader{ehInspection: ehInspection{ctx: ctx}, src: r})
	return hex.EncodeToString(h.Sum(nil)), err
}
