package library_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func packedLocalArchive(t *testing.T) (*library.Service, local.Source, string, string) {
	t.Helper()
	s, src := newLocalSource(t)
	legacyPacking(t, s)
	localPage(t, src.Root, "四季", "原版")
	gid := groupedLocalBook(t, s, src, "四季")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	return s, src, gid, packed.Path
}

func checkArchiveStatus(t *testing.T, s *library.Service, gid, rel, status string) {
	t.Helper()
	if d, err := s.Detail(gid); err != nil || d.Status != status || d.PackedPath != rel {
		t.Fatal(gid, status, rel, d, err)
	}
}

func TestLocalPreviewChecksArchiveMetadata(t *testing.T) {
	for _, damage := range []string{"ZIP 不可读", "同编号描述不符"} {
		t.Run(damage, func(t *testing.T) {
			s, src, gid, rel := packedLocalArchive(t)
			path := filepath.Join(s.Settings().Kavita, rel)
			if damage == "ZIP 不可读" {
				if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				writeLegacy(t, path, oldEntry{"ComicInfo.xml", "<ComicInfo><Gid>" + gid + "</Gid></ComicInfo>", 0},
					oldEntry{"01.jpg", "原版", 0})
			}
			p := previewTask(t, s, src)
			if p.Status != "completed" || p.Result == nil || p.Result.StalePacked != 1 ||
				p.Result.Missing != 0 || p.Result.Unverified != 0 {
				t.Fatal(p, p.Result)
			}
			checkArchiveStatus(t, s, gid, rel, "organized")
		})
	}
}

func TestDeepScanChecksLocalPagesAlongsideEhViewer(t *testing.T) {
	s, src, gid, rel := packedLocalArchive(t)
	localPage(t, s.Settings().Download, "42-下载", "正文")
	if p := scan(t, s); p.Result == nil || p.Result.New != 1 {
		t.Fatal(p, p.Result)
	}
	if err := s.MoveManga("ehv:42", library.MangaMove{TargetFolder: new("精选")}); err != nil {
		t.Fatal(err)
	}
	ehv, err := s.Pack("ehv:42")
	if err != nil {
		t.Fatal(err)
	}
	// 仅改动未压缩的图片正文，保留原 ZIP 目录、CRC 和描述。
	path := filepath.Join(s.Settings().Kavita, rel)
	broken := bytes.Replace(readBytes(t, path), []byte("原版"), []byte("损坏"), 1)
	if err := os.WriteFile(path, broken, 0600); err != nil {
		t.Fatal(err)
	}
	quick := previewTask(t, s, src)
	if quick.Status != "completed" || quick.Result == nil || quick.Result.StalePacked != 0 ||
		quick.Result.Unverified != 0 || quick.Result.Verified != 0 {
		t.Fatal(quick, quick.Result)
	}
	checkArchiveStatus(t, s, gid, rel, "packed")
	p := runScan(t, s, "deep_scanning", s.StartDeepScan)
	if p.Status != "completed" || p.Result == nil || p.Result.StalePacked != 1 || p.Result.Verified != 1 {
		t.Fatal(p, p.Result)
	}
	checkArchiveStatus(t, s, gid, rel, "organized")
	checkArchiveStatus(t, s, "ehv:42", ehv.Path, "packed")
	checkScanIssue(t, s, gid, "archive", "CRC")
	checkScanIssue(t, s, "ehv:42", "")
}

func TestDeepScanChecksLocalArchiveWithoutDownloadOrSource(t *testing.T) {
	original, _, gid, rel := packedLocalArchive(t)
	s := emptyTargetLibrary(t, original.Settings().Kavita)
	if got := targetScan(t, s); got.New != 1 {
		t.Fatal(got)
	}
	p := runScan(t, s, "deep_scanning", s.StartDeepScan)
	if p.Status != "completed" || p.Result == nil || p.Result.Verified != 1 {
		t.Fatal(p, p.Result)
	}
	checkArchiveStatus(t, s, gid, rel, "packed")
}

func TestDeepScanCannotRestoreLocalArchiveAfterReplacement(t *testing.T) {
	s, src, gid, rel := packedLocalArchive(t)
	localPage(t, src.Root, "四季", "新版")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "四季", Action: "replace", GID: gid})
	p := runScan(t, s, "deep_scanning", s.StartDeepScan)
	if p.Status != "completed" || p.Result == nil || p.Result.Verified != 0 || p.Result.RestoredPacked != 0 {
		t.Fatal(p, p.Result)
	}
	checkArchiveStatus(t, s, gid, rel, "organized")
	checkScanIssue(t, s, gid, "")
	if next, err := s.Pack(gid); err != nil || next.Path != rel {
		t.Fatal("已确认换图应可正常重打", next, err)
	}
}

func TestLocalQuickScanOnlyRestoresAfterReadingPages(t *testing.T) {
	s, src, gid, rel := packedLocalArchive(t)
	path := filepath.Join(s.Settings().Kavita, rel)
	good := readBytes(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if p := previewTask(t, s, src); p.Result == nil || p.Result.StalePacked != 1 {
		t.Fatal(p, p.Result)
	}
	checkScanIssue(t, s, gid, "archive", "CBZ 不存在")
	if err := os.WriteFile(path, bytes.Replace(good, []byte("原版"), []byte("损坏"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if p := previewTask(t, s, src); p.Result == nil || p.Result.RestoredPacked != 0 || p.Result.Verified != 0 {
		t.Fatal(p, p.Result)
	}
	checkScanIssue(t, s, gid, "archive", "CRC")
	checkArchiveStatus(t, s, gid, rel, "organized")
	if err := os.WriteFile(path, good, 0600); err != nil {
		t.Fatal(err)
	}
	if p := previewTask(t, s, src); p.Result == nil || p.Result.RestoredPacked != 1 || p.Result.Verified != 1 {
		t.Fatal(p, p.Result)
	}
	checkScanIssue(t, s, gid, "")
	checkArchiveStatus(t, s, gid, rel, "packed")
}

func TestDeepScanSkipsOfflineDownloadCleanupAndKeepsManualStatus(t *testing.T) {
	s, _, gid, rel := packedLocalArchive(t)
	p := s.Settings()
	seedScanRows(t, s, `INSERT INTO manga(gid,title,source_path,status,created_at,updated_at)
		VALUES('ehv:3','缺源',?,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, filepath.Join(p.Download, "3-缺源"))
	if err := os.Rename(p.Download, filepath.Join(t.TempDir(), "离线")); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"pending", "error"} {
		editPack(t, s, "UPDATE manga SET status=? WHERE gid=?", status, gid)
		got := runScan(t, s, "deep_scanning", s.StartDeepScan)
		if r := got.Result; r == nil || r.Total != 0 || r.Verified != 1 || r.LocalArchives != 1 ||
			r.Removed != 0 || r.RestoredPacked != 0 || len(r.Warnings) == 0 {
			t.Fatal(got, r)
		}
		checkArchiveStatus(t, s, gid, rel, status)
		checkArchiveStatus(t, s, "ehv:3", "", "pending")
	}
}

func TestDeepScanDoesNotAdoptForeignArchiveForManualStatus(t *testing.T) {
	s, _, gid, rel := packedLocalArchive(t)
	editPack(t, s, "INSERT OR REPLACE INTO config(key,value,updated_at) VALUES(?,?,CURRENT_TIMESTAMP)", "desktop.archive_root:"+gid, t.TempDir())
	editPack(t, s, "DELETE FROM config WHERE key=?", "desktop.archive_payload:"+gid)
	editPack(t, s, `CREATE TRIGGER no_foreign_payload BEFORE INSERT ON config
		WHEN NEW.key LIKE 'desktop.archive_payload:%' BEGIN SELECT RAISE(ABORT,'异库指纹'); END`)
	for _, status := range []string{"pending", "error"} {
		editPack(t, s, "UPDATE manga SET status=? WHERE gid=?", status, gid)
		got := runScan(t, s, "deep_scanning", s.StartDeepScan)
		if r := got.Result; r == nil || r.Verified != 0 || r.Unverified != 1 || r.LocalArchives != 1 {
			t.Fatal(got, r)
		}
		checkArchiveStatus(t, s, gid, rel, status)
	}
}

func TestDeepScanRechecksReservationsAfterTrigger(t *testing.T) {
	s, _, gid, rel := packedLocalArchive(t)
	editPack(t, s, "UPDATE manga SET status='organized' WHERE gid=?", gid)
	seedScanRows(t, s, `INSERT INTO manga(gid,title,source_path,status,packed_path,created_at,updated_at) VALUES
		('ehv:1','缺包','','packed','分组/缺包.cbz',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
		('ehv:42','冲突','','pending',NULL,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
		CREATE TRIGGER register_conflict AFTER UPDATE OF status ON manga WHEN NEW.gid='ehv:1'
		BEGIN UPDATE manga SET packed_path=(SELECT packed_path FROM manga WHERE gid GLOB 'local:*') WHERE gid='ehv:42'; END`)
	got := runScan(t, s, "deep_scanning", s.StartDeepScan)
	if r := got.Result; r == nil || r.EHVArchives != 2 || r.LocalArchives != 1 || r.Missing != 1 ||
		r.RestoredPacked != 0 || r.Verified != 0 || r.Unverified != 2 {
		t.Fatal(got, r)
	}
	checkArchiveStatus(t, s, gid, rel, "organized")
	checkArchiveStatus(t, s, "ehv:42", rel, "pending")
}

func TestScanRollsBackIgnoredStatusUpdate(t *testing.T) {
	s, src, gid, rel := packedLocalArchive(t)
	path := filepath.Join(s.Settings().Kavita, rel)
	good := readBytes(t, path)
	editPack(t, s, `CREATE TRIGGER ignore_change BEFORE UPDATE OF status ON manga
		WHEN OLD.status<>NEW.status BEGIN SELECT RAISE(IGNORE); END`)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := previewTask(t, s, src); got.Status != "failed" || got.Result != nil {
		t.Fatal("快扫未成功回退，不能报告成功", got, got.Result)
	}
	checkScanIssue(t, s, gid, "archive", "未按预期更新")
	checkArchiveStatus(t, s, gid, rel, "packed")
	if err := os.WriteFile(path, good, 0600); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "DROP TRIGGER ignore_change")
	if got := previewTask(t, s, src); got.Status != "completed" || got.Result.Verified != 1 {
		t.Fatal("重试时应完整核验失败的登记包", got, got.Result)
	}
	checkScanIssue(t, s, gid, "")
	editPack(t, s, "UPDATE manga SET status='organized' WHERE gid=?", gid)
	editPack(t, s, `CREATE TRIGGER ignore_restore BEFORE UPDATE OF status ON manga
		WHEN NEW.status='packed' BEGIN SELECT RAISE(IGNORE); END`)
	if got := runScan(t, s, "deep_scanning", s.StartDeepScan); got.Status != "failed" || got.Result != nil {
		t.Fatal("深扫未成功恢复，不能报告成功", got, got.Result)
	}
	checkArchiveStatus(t, s, gid, rel, "organized")
}

func TestScanRollsBackChangedOutputDuringRestore(t *testing.T) {
	s, src, gid, rel := packedLocalArchive(t)
	editPack(t, s, "UPDATE manga SET status='organized' WHERE gid=?", gid)
	editPack(t, s, `CREATE TRIGGER rewrite AFTER UPDATE OF status ON manga WHEN NEW.status='packed'
		BEGIN UPDATE manga SET final_title='已改写' WHERE gid=NEW.gid; END`)
	if got := previewTask(t, s, src); got.Status != "failed" || got.Result != nil {
		t.Fatal("恢复期间输出变化，不能报告成功", got, got.Result)
	}
	checkArchiveStatus(t, s, gid, rel, "organized")
}
