package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// A failed operation does not change the book's organization or ownership
// of a CBZ. Keep one outstanding reason per check, independent of task logs.
const (
	issuePrefix  = "desktop.book_issue."
	issueScan    = "scan"
	issueLocal   = "local"
	issueArchive = "archive"
	issueTarget  = "target"
	issueWebP    = "webp"
	issuePack    = "pack"
)

var issueKinds = []string{issueScan, issueLocal, issueWebP, issueArchive, issueTarget, issuePack}

type BookIssue struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

type issueWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// One row per book even when several operations failed. Use only for the
// organizer's list and tree, never for packing eligibility or reading.
func organizerStatus(db sqliteReader) string {
	if !hasConfigColumns(db) {
		return "status"
	}
	return `CASE WHEN gid IN (
		SELECT substr(key, instr(key, ':') + 1) FROM config WHERE key GLOB '` + issuePrefix + `*'
	) THEN 'error' ELSE status END`
}

func setBookIssue(db issueWriter, gid, kind, reason string) error {
	if reason == "" {
		_, err := clearBookIssue(db, gid, kind)
		return err
	}
	// New imports can fail before a record exists. Never attach their
	// diagnostics to a different book imported with that ID later.
	_, err := db.ExecContext(context.Background(), `INSERT INTO config(key,value,updated_at)
		SELECT ?,?,? WHERE EXISTS(SELECT 1 FROM manga WHERE gid=?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at
		WHERE value IS NOT excluded.value`, issuePrefix+kind+":"+gid, reason, timestamp(), gid)
	return err
}

func issueKeys(gid string, kinds []string) (string, []any) {
	keys := make([]any, len(kinds))
	for i, kind := range kinds {
		keys[i] = issuePrefix + kind + ":" + gid
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",") + ")", keys
}

func clearBookIssue(db issueWriter, gid string, kinds ...string) (int64, error) {
	params, keys := issueKeys(gid, kinds)
	result, err := db.ExecContext(context.Background(), "DELETE FROM config WHERE key IN "+params, keys...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func clearBookIssues(db issueWriter, gid string) error {
	if _, err := clearBookIssue(db, gid, issueKinds...); err != nil {
		return err
	}
	return clearPackWarnings(db, gid)
}

func clearPackWarnings(db issueWriter, gid string) error {
	_, err := writePackWarningValue(db, gid, "")
	return err
}

func issueGIDs(db sqliteReader, kind string) (map[string]bool, error) {
	prefix := issuePrefix + kind + ":"
	rows, err := db.Query("SELECT key FROM config WHERE key GLOB ?", prefix+"*")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	gids := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		gids[strings.TrimPrefix(key, prefix)] = true
	}
	return gids, rows.Err()
}

func bookIssues(db sqliteReader, gid string) ([]BookIssue, error) {
	if !hasConfigColumns(db) {
		return nil, nil
	}
	params, keys := issueKeys(gid, issueKinds)
	rows, err := db.Query("SELECT key,value FROM config WHERE key IN "+params+" ORDER BY key", keys...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var issues []BookIssue
	for rows.Next() {
		var key, reason string
		if err := rows.Scan(&key, &reason); err != nil {
			return nil, err
		}
		kind, _, _ := strings.Cut(strings.TrimPrefix(key, issuePrefix), ":")
		issues = append(issues, BookIssue{Kind: kind, Reason: reason})
	}
	return issues, rows.Err()
}

// Scan transactions can roll back. Carry the failing book to the task
// boundary, after rollback, without parsing arbitrary task messages.
type scanFailure struct {
	gid, kind string
	error
}

func (e *scanFailure) Unwrap() error { return e.error }

func bookScanFailure(gid, kind string, err error) error {
	if err == nil || gid == "" {
		return err
	}
	return &scanFailure{gid, kind, err}
}

func recordScanFailure(db *sql.DB, err error) error {
	var failure *scanFailure
	if errors.As(err, &failure) {
		if saveErr := setBookIssue(db, failure.gid, failure.kind, failure.Error()); saveErr != nil {
			return errors.Join(err, fmt.Errorf("未能记录作品错误：%w", saveErr))
		}
	}
	return err
}
