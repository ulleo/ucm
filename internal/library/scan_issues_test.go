package library_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func checkScanIssue(t *testing.T, s *library.Service, gid, kind string, fragments ...string) {
	t.Helper()
	d, err := s.Detail(gid)
	if err != nil {
		t.Fatal(err)
	}
	if kind == "" {
		if len(d.Issues) != 0 {
			t.Fatalf("%s 不应有错误，得到 %+v", gid, d.Issues)
		}
		return
	}
	if len(d.Issues) != 1 || d.Issues[0].Kind != kind {
		t.Fatalf("%s 应只有 %s 错误，得到 %+v", gid, kind, d.Issues)
	}
	for _, fragment := range fragments {
		if !strings.Contains(d.Issues[0].Reason, fragment) {
			t.Fatalf("%s 错误缺少 %q，得到 %+v", gid, fragment, d.Issues)
		}
	}
}

func TestScanIssuesSurviveRollbackUntilSuccessfulRetry(t *testing.T) {
	s, _ := newLocalSource(t)
	root := s.Settings().Download
	for _, name := range []string{"1-春", "2-夏", "3-秋"} {
		localPage(t, root, name, "正文")
	}
	if p := scan(t, s); p.Status != "completed" || p.Result.New != 3 {
		t.Fatal(p)
	}
	localPage(t, root, "1-重复", "正文")
	if p := scan(t, s); p.Status != "completed" || p.Result.SourceConflicts != 1 {
		t.Fatal(p)
	}
	checkScanIssue(t, s, "ehv:1", "scan", "多个下载目录", "1-春", "1-重复")
	for from, to := range map[string]string{"1-重复": "非作品", "2-夏": "2-改名"} {
		if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
			t.Fatal(err)
		}
	}
	seedScanRows(t, s, `CREATE TRIGGER reject_source BEFORE UPDATE OF source_path ON manga WHEN OLD.gid='ehv:2'
		BEGIN SELECT RAISE(ABORT,'无法更新夏'); END`)
	if p := scan(t, s); p.Status != "failed" || p.Result != nil {
		t.Fatal(p)
	}
	// Book 1's successful update was rolled back. Book 3 was never reached.
	checkScanIssue(t, s, "ehv:1", "scan", "多个下载目录")
	checkScanIssue(t, s, "ehv:2", "scan", "无法更新夏")
	checkScanIssue(t, s, "ehv:3", "")
	seedScanRows(t, s, "DROP TRIGGER reject_source")
	if p := scan(t, s); p.Status != "completed" || p.Result.Updated != 3 {
		t.Fatal(p)
	}
	checkScanIssue(t, s, "ehv:1", "")
	checkScanIssue(t, s, "ehv:2", "")
}

func TestScanIssuesOnlyClearChecksThatPassed(t *testing.T) {
	s, src, gid, rel := packedLocalArchive(t)
	path := filepath.Join(s.Settings().Kavita, rel)
	good := readBytes(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	localPage(t, src.Root, "四季", string(webPPicture(t)[:25]))
	if p := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP); p.Status != "completed" || p.Result.Missing != 1 {
		t.Fatal(p)
	}
	d, err := s.Detail(gid)
	if err != nil || len(d.Issues) != 2 || d.Status != "organized" {
		t.Fatal(d, err)
	}
	if err := os.WriteFile(path, good, 0600); err != nil {
		t.Fatal(err)
	}
	if p := previewTask(t, s, src); p.Status != "completed" || p.Result.RestoredPacked != 1 {
		t.Fatal(p)
	}
	checkScanIssue(t, s, gid, "webp", "原件第 1 页")
	localPage(t, src.Root, "四季", "原版")
	if p := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP); p.Status != "completed" {
		t.Fatal(p)
	}
	checkScanIssue(t, s, gid, "")
	checkArchiveStatus(t, s, gid, rel, "packed")

	// An intentional metadata edit already made the old package stale.
	if _, err := s.SaveManga(gid, library.MangaEdit{Notes: new("修改备注")}); err != nil {
		t.Fatal(err)
	}
	if p := previewTask(t, s, src); p.Status != "completed" || p.Result.Verified != 0 {
		t.Fatal(p)
	}
	checkArchiveStatus(t, s, gid, rel, "organized")
	checkScanIssue(t, s, gid, "")
}

func TestRemovedDownloadDoesNotLeaveIssuesForReimport(t *testing.T) {
	s, _ := newLocalSource(t)
	root := s.Settings().Download
	localPage(t, root, "1-春", string(webPPicture(t)[:25]))
	if p := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP); p.Status != "completed" {
		t.Fatal(p)
	}
	checkScanIssue(t, s, "ehv:1", "webp", "原件第 1 页")
	if err := os.Rename(filepath.Join(root, "1-春"), filepath.Join(root, "移出")); err != nil {
		t.Fatal(err)
	}
	if p := scan(t, s); p.Status != "completed" || p.Result.Removed != 1 {
		t.Fatal(p)
	}
	localPage(t, root, "1-重下", "正文")
	if p := scan(t, s); p.Status != "completed" || p.Result.New != 1 {
		t.Fatal(p)
	}
	checkScanIssue(t, s, "ehv:1", "")
}

func TestSourceReadFailureClearsWhenOnlyConfirmationRemains(t *testing.T) {
	s, p := packSetup(t)
	const gid = "ehv:42"
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "UPDATE manga SET source_path=''")
	if err := os.Rename(filepath.Join(p.Download, "42-Book"), filepath.Join(p.Download, "移出")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p.Download, "42-新"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := scan(t, s); got.Status != "completed" {
		t.Fatal(got)
	}
	checkScanIssue(t, s, gid, "scan", "42-新", "未接回来源")
	localPage(t, p.Download, "42-新", "另一版")
	if got := scan(t, s); got.Status != "completed" || len(got.Result.SourceCandidates) != 1 {
		t.Fatal(got)
	}
	checkScanIssue(t, s, gid, "")
}
