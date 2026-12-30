package library

import (
	"archive/zip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"

	"modernc.org/sqlite/vfs"
)

const (
	backupDatabase    = "workspace.db"
	backupManifest    = "settings.json"
	maxBackupSettings = 32 << 20
)

type backupMetadata struct {
	Version        int             `json:"version"`
	DatabaseSHA256 string          `json:"database_sha256"`
	Settings       *backupSettings `json:"settings"`
}

// Keep both entries uncompressed so SQLite can examine a large workspace
// before any destination (which might itself be a source) is written.
func writeBackupArchive(dest io.Writer, source io.Reader, settings backupSettings) error {
	z := zip.NewWriter(dest)
	entry, err := z.CreateHeader(&zip.FileHeader{Name: backupDatabase, Method: zip.Store})
	if err != nil {
		return err
	}
	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(entry, sum), source); err != nil {
		return err
	}
	data, err := json.Marshal(backupMetadata{Version: 1, DatabaseSHA256: hex.EncodeToString(sum.Sum(nil)), Settings: &settings})
	if err != nil || len(data) > maxBackupSettings {
		return errors.New("无法写入备份设置，请检查配置内容和大小。")
	}
	entry, err = z.CreateHeader(&zip.FileHeader{Name: backupManifest, Method: zip.Store})
	if err != nil {
		return err
	}
	if _, err := entry.Write(data); err != nil {
		return err
	}
	return z.Close()
}

type backupArchive struct {
	settings    backupSettings
	fingerprint string
	db          *sql.DB
	vfs         *vfs.FS
	file        *os.File
	entry       *zip.File
	digest      string
}

func (a *backupArchive) Close() error {
	// Unregister only after SQLite has released every file in this VFS.
	var err error
	if a.db != nil {
		err = a.db.Close()
	}
	if a.vfs != nil {
		err = errors.Join(err, a.vfs.Close())
	}
	return errors.Join(err, a.file.Close())
}

var invalidBackup = errors.New("备份格式无效或文件已损坏，请选择完整的 UCM 备份。")

func openBackupArchive(path string) (*backupArchive, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("请选择可读取的 UCM 备份文件。")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("无法打开备份，请检查文件权限。")
	}
	held, err := file.Stat()
	if err != nil || !os.SameFile(info, held) {
		file.Close()
		return nil, errors.New("备份文件已变化，请重新选择。")
	}
	a := &backupArchive{file: file}
	if err := a.open(held.Size()); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

func (a *backupArchive) open(size int64) error {
	z, err := zip.NewReader(a.file, size)
	if err != nil || len(z.File) != 2 || z.File[0].Name != backupDatabase || z.File[1].Name != backupManifest {
		return invalidBackup
	}
	for _, entry := range z.File {
		if entry.Method != zip.Store || !entry.Mode().IsRegular() || entry.Flags&1 != 0 ||
			entry.UncompressedSize64 != entry.CompressedSize64 || entry.UncompressedSize64 > uint64(size) {
			return invalidBackup
		}
	}
	a.entry = z.File[0]
	if z.File[1].UncompressedSize64 > maxBackupSettings {
		return invalidBackup
	}
	data, err := fs.ReadFile(z, backupManifest)
	var meta backupMetadata
	if err != nil || json.Unmarshal(data, &meta) != nil || meta.Settings == nil {
		return invalidBackup
	}
	if meta.Version != 1 {
		return errors.New("不支持此备份版本，请检查 UCM 版本。")
	}
	a.settings, a.digest = *meta.Settings, meta.DatabaseSHA256
	if err := a.copyTo(io.Discard); err != nil {
		return invalidBackup
	}
	// The manifest includes the verified database digest. Changes to either
	// between preview and restore invalidate the user's selection.
	sum := sha256.Sum256(data)
	a.fingerprint = hex.EncodeToString(sum[:])

	offset, err := a.entry.DataOffset()
	if err != nil || offset < 0 || offset > size-a.entry.FileInfo().Size() {
		return invalidBackup
	}
	name, mount, err := vfs.New(backupFS{a.file, offset, a.entry.FileInfo()})
	if err != nil {
		return errors.New("无法只读打开备份中的工作库。")
	}
	a.vfs = mount
	a.db, err = sql.Open("sqlite", "file:"+backupDatabase+"?mode=ro&immutable=1&vfs="+name)
	if err != nil {
		return invalidBackup
	}
	var id int
	if err := a.db.QueryRow("PRAGMA application_id").Scan(&id); err != nil || id != 0x45485631 {
		return invalidBackup
	}
	return nil
}

func (a *backupArchive) copyTo(dest io.Writer) error {
	r, err := a.entry.Open()
	if err != nil {
		return invalidBackup
	}
	defer r.Close()
	sum := sha256.New()
	// Read to EOF for ZIP's CRC check, rechecking the hash on the exact
	// bytes delivered to the restore destination.
	if _, err := io.Copy(io.MultiWriter(dest, sum), r); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != a.digest {
		return invalidBackup
	}
	return nil
}

// zip.File.Open is sequential. Give each SQLite handle its own seekable
// view of the stored entry, without exposing neighbouring files or paths.
type backupFS struct {
	reader io.ReaderAt
	offset int64
	info   fs.FileInfo
}

func (b backupFS) Open(name string) (fs.File, error) {
	if name != backupDatabase {
		return nil, fs.ErrNotExist
	}
	return backupFile{io.NewSectionReader(b.reader, b.offset, b.info.Size()), b.info}, nil
}

type backupFile struct {
	*io.SectionReader
	info fs.FileInfo
}

func (f backupFile) Close() error               { return nil }
func (f backupFile) Stat() (fs.FileInfo, error) { return f.info, nil }
