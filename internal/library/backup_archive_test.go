package library

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkspaceBackupCopyName(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	first := suggestedCopy(dir, now)
	if err := os.WriteFile(first, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	second := suggestedCopy(dir, now)
	if second == first || filepath.Dir(second) != dir || filepath.Ext(second) != ".db" {
		t.Fatalf("重复恢复未获得独立文件名 %q", second)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("预览提前写入了文件", err)
	}
}

func archiveFixture(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input.db")
	if err := createDatabase(Paths{Database: path}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestBackupArchiveReadOnly(t *testing.T) {
	raw := archiveFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "工作库 #1.ucm-backup")
	save := func(delay float64) *backupArchive {
		t.Helper()
		var data bytes.Buffer
		if err := writeBackupArchive(&data, bytes.NewReader(raw), backupSettings{Delay: delay}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		a, err := openBackupArchive(path)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := save(1.5)
	if a.settings.Delay != 1.5 || a.fingerprint == "" {
		t.Fatal("备份缺少设置或指纹")
	}
	if _, err := checkLocations(a.db); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("DELETE FROM manga"); err == nil {
		t.Fatal("只读预览允许修改工作库")
	}
	var data bytes.Buffer
	if err := a.copyTo(&data); err != nil || !bytes.Equal(data.Bytes(), raw) {
		t.Fatal("未恢复原始数据库", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("预览写入了额外文件", err)
	}
	b := save(2)
	defer b.Close()
	if b.fingerprint == a.fingerprint {
		t.Fatal("设置变化未使预览失效")
	}
	if err := os.Truncate(path, int64(len(raw)/2)); err != nil {
		t.Fatal(err)
	}
	if err := b.copyTo(io.Discard); err == nil {
		t.Fatal("恢复未发现预览后被截断的文件")
	}
}

func TestBackupArchiveRejectsDamage(t *testing.T) {
	raw := archiveFixture(t)
	var data bytes.Buffer
	if err := writeBackupArchive(&data, bytes.NewReader(raw), backupSettings{}); err != nil {
		t.Fatal(err)
	}
	reject := func(data []byte) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "test.ucm-backup")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if a, err := openBackupArchive(path); err == nil {
			a.Close()
			t.Fatal("接受了损坏的备份")
		}
	}
	// Corrupt the settings without destroying the JSON structure.
	bad := bytes.Replace(data.Bytes(), []byte(`"delay":0`), []byte(`"delay":2`), 1)
	reject(bad)
	reject(bytes.ReplaceAll(data.Bytes(), []byte(backupDatabase), []byte("../source.db")))
	reject(data.Bytes()[:len(data.Bytes())-1])
	// Recompute both ZIP CRCs, retaining an incorrect database digest.
	manifest, err := json.Marshal(backupMetadata{Version: 1, DatabaseSHA256: "bad", Settings: &backupSettings{}})
	if err != nil {
		t.Fatal(err)
	}
	data.Reset()
	z := zip.NewWriter(&data)
	for _, part := range []struct {
		name string
		body []byte
	}{{backupDatabase, raw}, {backupManifest, manifest}} {
		w, err := z.CreateHeader(&zip.FileHeader{Name: part.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(part.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	reject(data.Bytes())
}

func TestBackupCookieIsBoundToCatalogAndSettings(t *testing.T) {
	const password = "test-only"
	const cookie = "synthetic"
	a := backupArchive{digest: "first", settings: backupSettings{Delay: 1.5}}
	if err := a.settings.encryptCookie(cookie, password, a.digest); err != nil {
		t.Fatal(err)
	}
	if value, err := a.decryptCookie(password); err != nil || value != cookie {
		t.Fatal("无法读取同一份备份的 Cookie", err)
	}
	other := a
	other.digest = "different"
	if _, err := other.decryptCookie(password); err == nil {
		t.Fatal("使用了其他工作库的 Cookie")
	}
	other = a
	other.settings.Delay++
	if _, err := other.decryptCookie(password); err == nil {
		t.Fatal("清单被修改后仍然接受了 Cookie")
	}
	var c encryptedCookie
	if err := json.Unmarshal(a.settings.Cookie, &c); err != nil {
		t.Fatal(err)
	}
	c.Data[len(c.Data)-1] ^= 1
	other = a
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	other.settings.Cookie = data
	if _, err := other.decryptCookie(password); err == nil {
		t.Fatal("未拒绝损坏的加密数据")
	}
}

func TestBackupArchiveSkipUnsupportedCookie(t *testing.T) {
	path := filepath.Join(t.TempDir(), "skip.ucm-backup")
	var data bytes.Buffer
	settings := backupSettings{Paths: Paths{Database: filepath.Join(t.TempDir(), "old.db")},
		Cookie: json.RawMessage(`{"version":99,"data":"invalid"}`)}
	if err := writeBackupArchive(&data, bytes.NewReader(archiveFixture(t)), settings); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewBackup(path)
	if err != nil || !preview.HasCookie {
		t.Fatal("无法预览含未知格式 Cookie 的备份", err)
	}
	if _, err := s.RestoreBackupWithCookie(path, preview.Fingerprint, "", preview.Paths, "test"); err == nil {
		t.Fatal("接受了未知版本的 Cookie")
	}
	if _, err := s.ImportBackup(path, preview.Fingerprint, preview.Paths); err != nil {
		t.Fatal("跳过 Cookie 后仍应能恢复数据库", err)
	}
}
