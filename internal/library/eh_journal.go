package library

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Only the receiving transaction may create this record. Never infer
// ownership merely from a database name, an open batch or a journal suffix.
type ehJournalRecord struct {
	Database, DatabaseID, JournalID string
	ShmID                           string `json:",omitempty"`
	Digest                          []byte
}

type ehJournal struct {
	record   ehJournalRecord
	settings *ViewerSettings
	root     *os.Root
	name     string
}

var errEHJournal = errors.New("无法核实手机同步事务的工作库或日志，已保留文件。请检查工作库、来源和设置目录。")

func (s *Service) ehJournalSettings(p Paths) (*ViewerSettings, error) {
	if v := s.viewer.Load(); v != nil {
		return v.ViewerSettings, nil
	}
	if s.settingsFile == "" {
		return nil, errEHJournal
	}
	settings, err := NewViewerSettings(filepath.Join(filepath.Dir(s.settingsFile), "viewer"))
	if err != nil {
		return nil, err
	}
	snap := s.snapshot(p)
	settings.protected.Store(&snap)
	return settings, nil
}

func (s *Service) openEHJournal(p Paths) (*ehJournal, error) {
	settings, err := s.ehJournalSettings(p)
	if err != nil || checkSettingsFile(s.settingsFile) != nil || checkViewerDatabase(settings.dir, p.Database) != nil {
		return nil, errEHJournal
	}
	name, id := viewerLocation(p.Database, false, nil)
	if entry, err := os.Lstat(p.Database); id == "" || err != nil || !entry.Mode().IsRegular() || !singleLink(p.Database, entry) {
		return nil, errEHJournal
	}
	if _, err := s.snapshot(p).check(name, name+"-journal", name+"-wal", name+"-shm", settings.dir); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	j := &ehJournal{settings: settings, root: root, name: filepath.Base(name) + "-journal"}
	db, err := ehOpenOwned(root, filepath.Base(name), false)
	if err != nil {
		root.Close()
		return nil, err
	}
	db.Close()
	data, err := settings.readFile(ehTransactionFile, 16<<10, json.Valid)
	hasRecord := data != nil && !bytes.Equal(bytes.TrimSpace(data), []byte("null"))
	if err != nil || hasRecord && (json.Unmarshal(data, &j.record) != nil || j.record.DatabaseID == "" || j.record.JournalID == "" || j.record.Database == "") {
		root.Close()
		return nil, errEHJournal
	}
	return j, nil
}

// The write lock and BEGIN IMMEDIATE are already held. Publish the identity
// before the empty reservation acquires SQLite's journal name. A crash cannot
// leave SQLite data at that name without its matching record.
func (s *Service) reserveEHJournal(tx *sql.Tx, p Paths, scope EHScope) (*ehJournal, error) {
	j, err := s.openEHJournal(p)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			j.root.Close()
		}
	}()
	if _, id := viewerLocation(p.Database, false, s.identity); id != scope.DatabaseID || id == "" {
		return nil, errEHJournal
	}
	physical := filepath.Join(j.root.Name(), filepath.Base(p.Database))
	if old := j.record.Database; old != "" && old != physical {
		if checkWorkspaceJournals(old) != nil {
			return nil, errEHJournal
		}
	}
	var mode string
	if err := tx.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		return nil, err
	}
	if mode == "wal" {
		// checkWorking ruled out every pre-existing sidecar before the live
		// connection was opened. Record SQLite's pair under the writer lock.
		wal, shm, err := j.walIDs()
		if err != nil {
			return nil, err
		}
		j.record = ehJournalRecord{Database: physical, DatabaseID: scope.DatabaseID, JournalID: wal, ShmID: shm}
		if err := j.settings.saveJSON(ehTransactionFile, j.record); err != nil {
			return nil, err
		}
		ok = true
		return j, nil
	}
	if mode != "delete" || checkWorkspaceJournals(physical) != nil {
		return nil, errEHJournal
	}
	tmp := ".ucm-tx-" + rand.Text()
	if _, err := s.snapshot(p).check(filepath.Join(j.root.Name(), tmp)); err != nil {
		return nil, err
	}
	if err := j.reserveFile(tmp, physical, scope.DatabaseID); err != nil {
		return nil, err
	}
	if err := prepareEHHeader(tx); err != nil {
		return nil, err
	}
	ok = true
	return j, nil
}

func (j *ehJournal) reserveFile(tmp, database, databaseID string) error {
	f, err := j.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	owner, _ := viewerFileID(f)
	info, err := f.Stat()
	if err != nil || owner == "" {
		return errEHJournal
	}
	defer func() {
		if entry, err := j.root.Lstat(tmp); err == nil && os.SameFile(info, entry) && entry.Size() == 0 && sameDirectory(j.root, j.root.Name()) {
			_ = j.root.Remove(tmp)
		}
	}()
	j.record = ehJournalRecord{Database: database, DatabaseID: databaseID, JournalID: owner}
	if err := j.settings.saveJSON(ehTransactionFile, j.record); err != nil {
		return err
	}
	dir, err := j.root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	if entry, err := j.root.Lstat(tmp); err != nil || !os.SameFile(info, entry) || !sameDirectory(j.root, j.root.Name()) {
		return errEHJournal
	}
	if err := ehRename(dir, dir, tmp, j.name, false); err != nil {
		return err
	}
	// NTFS may restore the last journal's creation time on rename. Take
	// the final identity from the original handle and independently check
	// the destination before recording it or letting SQLite write.
	j.record.JournalID, _ = viewerFileID(f)
	if data, err := j.fingerprint(); err != nil || len(data) > 0 {
		return errEHJournal
	}
	if j.record.JournalID != owner {
		return j.settings.saveJSON(ehTransactionFile, j.record)
	}
	return nil
}

// SQLite must update the database header when committing. Include that page
// in the rollback journal before sealing it, without changing the user's
// version. openLiveWriter keeps cache spilling off until the commit.
func prepareEHHeader(tx *sql.Tx) error {
	var version int32
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	_, err := tx.Exec("PRAGMA user_version=" + strconv.FormatInt(int64(version), 10))
	return err
}

func (j *ehJournal) walIDs() (string, string, error) {
	if _, err := j.root.Lstat(j.name); !os.IsNotExist(err) || !sameDirectory(j.root, j.root.Name()) {
		return "", "", errEHJournal
	}
	var ids [2]string
	base := strings.TrimSuffix(j.name, "-journal")
	for i, suffix := range []string{"-wal", "-shm"} {
		ids[i] = ehSidecarID(j.root, base+suffix)
		if ids[i] == "" {
			return "", "", errEHJournal
		}
	}
	return ids[0], ids[1], nil
}

// Do not keep a stale pair of file IDs eligible for recovery after a normal
// checkpoint. A later connection may reuse the underlying inode numbers.
func (j *ehJournal) checkpointed() {
	if j != nil && j.record.ShmID != "" && checkWorkspaceJournals(j.record.Database) == nil {
		_ = j.settings.saveJSON(ehTransactionFile, nil)
	}
}

func (j *ehJournal) checkWAL() error {
	wal, shm, err := j.walIDs()
	if err != nil || wal != j.record.JournalID || shm != j.record.ShmID {
		return errEHJournal
	}
	return nil
}

func (j *ehJournal) fingerprint() ([]byte, error) {
	if !sameDirectory(j.root, j.root.Name()) {
		return nil, errEHJournal
	}
	f, err := ehOpenOwned(j.root, j.name, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if id, _ := viewerFileID(f); id != j.record.JournalID || id == "" {
		return nil, errEHJournal
	}
	var buf [28]byte
	n, err := io.ReadFull(f, buf[:])
	if n == 0 && err == io.EOF {
		return nil, nil
	}
	// The first 12 bytes change at sync. The checksum seed and the original
	// page count, sector size and page size remain stable across commit.
	magic := []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}
	validSize := func(b []byte) bool { n := binary.BigEndian.Uint32(b); return n >= 512 && n <= 65536 && n&(n-1) == 0 }
	if err != nil || !bytes.Equal(buf[:8], magic) && !bytes.Equal(buf[:8], make([]byte, 8)) ||
		!validSize(buf[20:24]) || !validSize(buf[24:]) {
		return nil, errEHJournal
	}
	// A replaced page in the same inode must not be mistaken for our own
	// transaction. SQLite can change the magic and page count at sync.
	h := sha256.New()
	h.Write(buf[12:])
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

func (j *ehJournal) seal() error {
	if j.record.ShmID != "" {
		return j.checkWAL()
	}
	digest, err := j.fingerprint()
	if err != nil || len(digest) == 0 {
		return errEHJournal
	}
	j.record.Digest = digest
	return j.settings.saveJSON(ehTransactionFile, j.record)
}

func (j *ehJournal) release() {
	defer j.root.Close()
	if j.record.ShmID != "" {
		return
	}
	// Only an unused *empty* reservation can remain after a refused first
	// statement. SQLite alone handles all journals containing transaction data.
	if data, err := j.fingerprint(); err == nil && len(data) == 0 {
		_ = j.root.Remove(j.name)
	}
}

// Called only for a writable resume/open or an interrupted receipt lookup,
// never for a read-only import. All other SQLite sidecars remain conflicts.
func (s *Service) recoverEHTransaction(p Paths) error {
	if checkWorkspaceJournals(p.Database) == nil {
		return nil
	}
	j, err := s.openEHJournal(p)
	if err != nil {
		return err
	}
	defer j.root.Close()
	rec := j.record
	if path, id := viewerLocation(p.Database, false, nil); path != rec.Database || id != rec.DatabaseID || id == "" {
		return errEHJournal
	}
	if rec.ShmID != "" {
		if err := j.checkWAL(); err != nil {
			return err
		}
		// Let SQLite validate the WAL and checkpoint only committed frames
		// on the last connection close. Never remove a sidecar ourselves.
		db, err := openWritable(p.Database)
		if err != nil {
			return err
		}
		var mode string
		var id int
		if db.QueryRow("PRAGMA journal_mode").Scan(&mode) != nil || mode != "wal" ||
			db.QueryRow("PRAGMA application_id").Scan(&id) != nil || id != 0x45485631 || checkSchema(db, false) != nil {
			db.Close()
			return errEHJournal
		}
		if err := db.Close(); err != nil {
			return err
		}
		j.checkpointed()
		return checkWorkspaceJournals(p.Database)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(rec.Database + suffix); !os.IsNotExist(err) {
			return errEHJournal
		}
	}
	digest, err := j.fingerprint()
	if err != nil || len(rec.Digest) > 0 && !bytes.Equal(digest, rec.Digest) {
		return errEHJournal
	}
	db, err := openWritable(p.Database)
	if err != nil {
		return err
	}
	defer db.Close()
	// SQLite rolls back hot journals when taking its first lock. Non-hot
	// journals (process died before the sync barrier) need a write transaction
	// and rollback so SQLite itself finalizes the journal without committing.
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int
	if tx.QueryRow("PRAGMA application_id").Scan(&id) != nil || id != 0x45485631 || checkSchema(tx, false) != nil {
		return errEHJournal
	}
	if _, err := j.root.Lstat(j.name); !os.IsNotExist(err) {
		if current, err := j.fingerprint(); err != nil || !bytes.Equal(digest, current) {
			return errEHJournal
		}
		if err := prepareEHHeader(tx); err != nil {
			return err
		}
	}
	if err := tx.Rollback(); err != nil {
		return err
	}
	return checkWorkspaceJournals(p.Database)
}
