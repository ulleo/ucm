package library_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestDetachedSourceDropsOnlyItsOwnChecks(t *testing.T) {
	s, src, gid, rel := packedLocalArchive(t)
	localPage(t, src.Root, "四季", string(webPPicture(t)[:25]))
	if got := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP); got.Status != "completed" {
		t.Fatal(got)
	}
	checkScanIssue(t, s, gid, "webp", "原件")
	plan, err := s.PreviewLocalRemoval(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
		t.Fatal(err)
	}
	checkArchiveStatus(t, s, gid, rel, "packed")
	checkScanIssue(t, s, gid, "")
}

func TestMovedTargetWithInvalidLocalPagesHasAnIssue(t *testing.T) {
	s, _, gid, rel := packedLocalArchive(t)
	path := filepath.Join(s.Settings().Kavita, rel)
	good := readBytes(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(s.Settings().Kavita, "其他", "四季.cbz")
	writeLegacy(t, moved, oldEntry{"ComicInfo.xml", "<ComicInfo><Gid>" + gid + "</Gid></ComicInfo>", 0},
		oldEntry{"wrong/1.jpg", "sample", 0})
	if result := targetScan(t, s); result.Review != 1 || result.Moved != 0 {
		t.Fatal(result)
	}
	checkArchiveStatus(t, s, gid, rel, "organized")
	checkScanIssue(t, s, gid, "target", "页序")
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, good, 0600); err != nil {
		t.Fatal(err)
	}
	targetScan(t, s)
	checkScanIssue(t, s, gid, "")
}

func TestUnregisteredTargetIssueClearsOnlyAfterCompleteInventory(t *testing.T) {
	s, p := packSetup(t)
	for _, name := range []string{"a.cbz", "b.cbz"} {
		writeLegacy(t, filepath.Join(p.Kavita, name), oldEntry{"ComicInfo.xml", "<ComicInfo><Gid>ehv:42</Gid></ComicInfo>", 0})
	}
	if result := targetScan(t, s); result.Review != 2 {
		t.Fatal(result)
	}
	checkScanIssue(t, s, "ehv:42", "target", "多份 CBZ")
	for _, name := range []string{"a.cbz", "b.cbz"} {
		if err := os.Remove(filepath.Join(p.Kavita, name)); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(p.Kavita, "未核验")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if result := targetScan(t, s); result.Unverified == 0 {
		t.Fatal(result)
	}
	checkScanIssue(t, s, "ehv:42", "target", "多份 CBZ")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	targetScan(t, s)
	checkScanIssue(t, s, "ehv:42", "")
}

func TestOrganizerIssuesPersistAndRetryIndependently(t *testing.T) {
	s, p := packSetup(t)
	const gid = "ehv:42"
	key := library.TagKey{Namespace: "artist", Name: "Author"}
	if _, err := s.SaveManga(gid, library.MangaEdit{Tags: []library.TagKey{key}}); err != nil {
		t.Fatal(err)
	}
	conflict := filepath.Join(p.Download, "42-duplicate")
	if err := os.Mkdir(conflict, 0700); err != nil {
		t.Fatal(err)
	}
	if done := scan(t, s); done.Status != "completed" || done.Result.SourceConflicts != 1 {
		t.Fatal(done)
	}
	if _, err := packWith(t, s, library.PackStorage{Sync: func(*os.File) error { return errors.New("测试磁盘写入失败") }}); err == nil {
		t.Fatal("预期单本打包失败")
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	s = desktop(t, filepath.Dir(p.Database))
	page, err := s.Resume()
	if err != nil || page.Stats != (library.Stats{Total: 1, Error: 1}) || page.Items[0].Status != "error" {
		t.Fatal(page, err)
	}
	d, err := s.Detail(gid)
	if err != nil || d.Status != "organized" || len(d.Issues) != 2 || d.Issues[0].Kind != "pack" || d.Issues[1].Kind != "scan" {
		t.Fatal(d, err)
	}
	page, err = s.SearchSorted(1, "", "error", "ehv", &key, library.ListOrder{Key: "status"})
	if err != nil || page.Total != 1 || page.Items[0].GID != gid {
		t.Fatal(page, err)
	}
	page, err = s.Search(1, "Book", "organized")
	if err != nil || page.Total != 0 {
		t.Fatal(page, err)
	}
	tree, err := s.Tree()
	if err != nil || len(tree) != 2 || tree[1].Status != "error" || tree[1].Children[0].Status != "error" {
		t.Fatal(tree, err)
	}
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	checkScanIssue(t, s, gid, "scan", "多个下载目录")
	if err := os.Remove(conflict); err != nil {
		t.Fatal(err)
	}
	if done := scan(t, s); done.Status != "completed" {
		t.Fatal(done)
	}
	checkScanIssue(t, s, gid, "")
	page, err = s.Search(1, "", "error")
	if err != nil || page.Total != 0 || page.Stats != (library.Stats{Total: 1, Packed: 1}) {
		t.Fatal(page, err)
	}
}

func TestOrganizerScanIssueDoesNotMovePendingOrClearManualFlag(t *testing.T) {
	s, p := packSetup(t)
	editPack(t, s, "UPDATE manga SET status='pending'")
	conflict := filepath.Join(p.Download, "42-extra")
	if err := os.Mkdir(conflict, 0700); err != nil {
		t.Fatal(err)
	}
	if done := scan(t, s); done.Status != "completed" {
		t.Fatal(done)
	}
	tree, err := s.Tree()
	if err != nil || len(tree) != 1 || tree[0].Name != "待整理" || tree[0].Children[0].Status != "error" {
		t.Fatal(tree, err)
	}
	if _, err := s.SaveManga("ehv:42", library.MangaEdit{Status: new("error")}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(conflict); err != nil {
		t.Fatal(err)
	}
	if done := scan(t, s); done.Status != "completed" {
		t.Fatal(done)
	}
	d, err := s.Detail("ehv:42")
	if err != nil || d.Status != "error" || len(d.Issues) != 0 {
		t.Fatal(d, err)
	}
	page, err := s.Search(1, "", "error")
	if err != nil || page.Total != 1 || page.Stats.Error != 1 {
		t.Fatal(page, err)
	}
}

func TestTargetIssuesMatchRegisteredPathAndClearOnVerification(t *testing.T) {
	s, p := packSetup(t)
	const gid = "ehv:42"
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.Kavita, ordinary)
	good := readBytes(t, path)
	if err := os.WriteFile(path, []byte("bad zip"), 0600); err != nil {
		t.Fatal(err)
	}
	if result := targetScan(t, s); result.Review != 1 {
		t.Fatal(result)
	}
	checkScanIssue(t, s, gid, "target", ordinary)
	if err := os.WriteFile(path, good, 0600); err != nil {
		t.Fatal(err)
	}
	if result := targetScan(t, s); result.Verified != 1 {
		t.Fatal(result)
	}
	checkScanIssue(t, s, gid, "")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if result := targetScan(t, s); result.Missing != 1 {
		t.Fatal(result)
	}
	checkScanIssue(t, s, gid, "archive", ordinary)
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	checkScanIssue(t, s, gid, "")
}
