package library

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// Exercise SQLite through the ordinary application API. After the book and
// receipt have been written, even a header write must leave the sealed
// rollback data unchanged. No interruption inside SQLite is needed.
func TestEHHeaderAlreadyAccountedForAtSeal(t *testing.T) {
	s := benchmarkLibrary(t, t.TempDir(), 0)
	if err := WithWritable(s, func(db *sql.DB, _ Paths) error {
		_, err := db.Exec("PRAGMA user_version=91")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	scope, err := EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	db, p, err := s.openLiveWriter()
	if err != nil {
		t.Fatal(err)
	}
	defer s.closeLiveWriter(db)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.reserveEHJournal(tx, p, scope)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	defer j.release()
	defer tx.Rollback()
	// Recovery before seal must already recognize the final journal, even
	// when Windows reuses the creation time of the preceding transaction.
	saved, err := s.openEHJournal(p)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := saved.fingerprint()
	saved.root.Close()
	if err != nil || len(digest) == 0 {
		t.Fatal("saved reservation does not identify the live journal", err)
	}
	if _, err := tx.Exec("INSERT INTO config(key,value,updated_at) VALUES('desktop.eh_received:71','test','now')"); err != nil {
		t.Fatal(err)
	}
	item := EHItem{EHMatch: EHMatch{GID: "71", Kind: "new"}, Title: "合成书目"}
	if err := item.save(tx, filepath.Join(p.Download, "71")); err != nil {
		t.Fatal(err)
	}
	if err := j.seal(); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("PRAGMA user_version=91"); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 91 {
		t.Fatal(version, err)
	}
	if got, err := j.fingerprint(); err != nil || !bytes.Equal(j.record.Digest, got) {
		t.Fatal("header was not included in the sealed transaction", err)
	}
}

func TestEHUnknownFilesAfterWALCheckpoint(t *testing.T) {
	s := benchmarkLibrary(t, t.TempDir(), 0)
	if err := WithWritable(s, func(db *sql.DB, _ Paths) error {
		_, err := db.Exec("PRAGMA journal_mode=WAL")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	scope, err := EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(scope.Download, "31")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.jpg"), []byte("page"), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := PreviewEH(s, scope.ID, []string{"31"})
	if err != nil || rows[0].Kind != "register" {
		t.Fatal(rows, err)
	}
	if err := BeginEH(s, scope.ID, "synthetic-batch"); err != nil {
		t.Fatal(err)
	}
	if err := ReceiveEH(t.Context(), s, scope, "synthetic-batch", EHItem{EHMatch: rows[0], Title: "仅建档"}, nil, t.Context().Err); err != nil {
		t.Fatal(err)
	}
	EndEH(s, "synthetic-batch")
	checkNoSidecars(t, scope.Database)
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(scope.Database+suffix, []byte("unrelated file"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RecoverEH(s, scope, "synthetic-batch", "31"); err == nil {
		t.Fatal("unrecognized files were accepted")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		data, err := os.ReadFile(scope.Database + suffix)
		if err != nil || string(data) != "unrelated file" {
			t.Fatal("unrecognized files must be preserved", err)
		}
	}
}
