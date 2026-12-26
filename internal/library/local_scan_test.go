package library_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func localPage(t *testing.T, root, rel, content string) {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01.jpg"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
func newLocalSource(t *testing.T, rules ...local.Rule) (*library.Service, local.Source) {
	t.Helper()
	s := scanLibrary(t, library.Paths{Database: filepath.Join(t.TempDir(), "work.db"), Download: t.TempDir(), Kavita: t.TempDir()})
	src, err := s.SaveLocalSource(local.Source{Name: "本地", Root: t.TempDir(), Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	return s, src
}
func localPreview(t *testing.T, s *library.Service, src local.Source) library.LocalPreview {
	t.Helper()
	preview, err := s.PreviewLocal(src.ID)
	if err != nil || preview.Token == "" {
		t.Fatal(preview, err)
	}
	return preview
}
func applyLocal(t *testing.T, s *library.Service, src local.Source, preview library.LocalPreview, choices ...library.LocalChoice) {
	t.Helper()
	if err := s.ApplyLocal(src.ID, preview.Token, choices); err != nil {
		t.Fatal(err)
	}
}
func TestLocalImportOnlySelectedBooksAfterRecheckingOriginal(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "画师", Series: "四季", Folder: "建议"})
	localPage(t, src.Root, "春", "春")
	localPage(t, src.Root, "秋", "秋")
	p := localPreview(t, s, src)
	if len(p.Items) != 2 || p.Items[0].State != "new" || p.Items[0].GID != "" {
		t.Fatal(p)
	}
	if page, err := s.List(1); err != nil || page.Total != 0 {
		t.Fatal(page, err)
	}
	choice := library.LocalChoice{Path: "春", Action: "import", Metadata: &local.Metadata{Title: "修订", Notes: "春天", Series: "四季", Folder: "建议", Tags: []local.Tag{{Namespace: "artist", Name: "画师"}}}}
	localPage(t, src.Root, "春", "春2")
	if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{choice}); err == nil {
		t.Fatal("允许使用换图前的预览")
	}
	applyLocal(t, s, src, localPreview(t, s, src), choice)
	page, err := s.List(1)
	if err != nil || page.Total != 1 || !strings.HasPrefix(page.Items[0].GID, "local:") || len(page.Items[0].GID) != 42 {
		t.Fatal(page, err)
	}
	d, err := s.Detail(page.Items[0].GID)
	if err != nil || d.Title != "修订" || d.Notes != "春天" || d.SourcePath != filepath.Join(src.Root, "春") || d.Status != "pending" || d.TargetFolder != "" || d.PackedPath != "" || len(d.Series) != 0 || len(d.Tags) != 1 || d.Tags[0].Origin != "local" {
		t.Fatal(d, err)
	}
	p = localPreview(t, s, src)
	if len(p.Items) != 2 || p.Items[0].State != "same" || p.Items[0].GID != d.GID || p.Items[1].State != "new" {
		t.Fatal(p)
	}
	if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{choice}); err == nil {
		t.Fatal("允许重复导入相同原件")
	}
}

func TestLocalIgnoreMatchesContentsAndCanBeCancelled(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "样本", "A")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "样本", Action: "ignore"})
	s = desktop(t, filepath.Dir(s.Settings().Database))
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	if p := localPreview(t, s, src); len(p.Items) != 0 {
		t.Fatal(p)
	}
	localPage(t, src.Root, "样本", "B")
	if p := localPreview(t, s, src); len(p.Items) != 1 {
		t.Fatal(p)
	}
	sources, err := s.LocalSources()
	if err != nil || len(sources) != 1 || len(sources[0].Ignored) != 1 || sources[0].Ignored[0].Path != "样本" {
		t.Fatal(sources, err)
	}
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	localPage(t, src.Root, "样本", "A")
	if p := localPreview(t, s, src); len(p.Items) != 1 {
		t.Fatal(p)
	}
}

func TestLocalIgnoredChapterSurvivesCaseRenameUntilPicturesChange(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: "原件", Merge: true})
	localPage(t, src.Root, "原件/1", "春")
	localPage(t, src.Root, "原件/2", "夏")
	gid := groupedLocalBook(t, s, src, "原件")
	localPage(t, src.Root, "Book/1", "春")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "Book/1", Action: "ignore"})
	next := filepath.Join(src.Root, "BOOK")
	if _, err := os.Lstat(next); os.IsNotExist(err) {
		localPage(t, src.Root, "BOOK/1", "春")
		if p := localPreview(t, s, src); len(p.Items) != 2 || p.Items[0].Item.Path != "BOOK/1" {
			t.Fatal("不同目录的副本仍应可见", p)
		}
		return
	}
	if err := os.Rename(filepath.Join(src.Root, "Book"), next); err != nil {
		t.Fatal(err)
	}
	localPage(t, src.Root, "BOOK/2", "夏")
	if err := os.Rename(filepath.Join(src.Root, "原件"), filepath.Join(t.TempDir(), "原件")); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 2 || p.Items[0].Item.Path != "BOOK/2" || p.Items[1].State != "missing" || p.Items[1].GID != gid {
		t.Fatal("不应合并已忽略的章节", p)
	}
	localPage(t, src.Root, "BOOK/1", "新版")
	if p := localPreview(t, s, src); len(p.Items) != 3 || p.Items[0].Item.Path != "BOOK/1" || p.Items[0].State != "new" {
		t.Fatal("忽略的章节换图后应重新出现", p)
	}
}

func TestLocalImportedBookCanSwitchBackToPreviouslyIgnoredPictures(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "原件", "旧版")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "原件", Action: "ignore"})
	localPage(t, src.Root, "原件", "新版")
	gid := groupedLocalBook(t, s, src, "原件")
	localPage(t, src.Root, "原件", "旧版")
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "changed" || p.Items[0].GID != gid {
		t.Fatal("已有记录换回曾忽略的图片也需要确认", p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "原件", Action: "replace", GID: gid})
	if p := localPreview(t, s, src); len(p.Items) != 1 || p.Items[0].State != "same" || p.Items[0].GID != gid {
		t.Fatal(p)
	}
}

func TestLocalMoveRootAndProtectImportedBookBoundaries(t *testing.T) {
	for _, merge := range []bool{false, true} {
		s, src := newLocalSource(t, local.Rule{Path: "四季", Merge: merge})
		localPage(t, src.Root, "四季/春", "1")
		localPage(t, src.Root, "四季/冬", "2")
		p := localPreview(t, s, src)
		var choices []library.LocalChoice
		for _, c := range p.Items {
			choices = append(choices, library.LocalChoice{Path: c.Item.Path, Action: "import"})
		}
		applyLocal(t, s, src, p, choices...)
		p = localPreview(t, s, src)
		src.Rules[0].Merge = !merge
		_, err := s.SaveLocalSource(src)
		if err == nil {
			t.Fatal("允许合并或拆分", merge)
		}
		for _, c := range p.Items {
			if !strings.Contains(err.Error(), c.GID) || !strings.Contains(err.Error(), c.Item.Path) {
				t.Fatal(c, err)
			}
		}
		src.Rules[0].Merge = merge
		src.Rules[0].Artist = "画师"
		moved := filepath.Join(t.TempDir(), "新盘")
		if err := os.Rename(src.Root, moved); err != nil {
			t.Fatal(err)
		}
		src.Root = moved
		if _, err := s.SaveLocalSource(src); err != nil {
			t.Fatal(err)
		}
		for _, c := range p.Items {
			d, err := s.Detail(c.GID)
			if err != nil || d.SourcePath != filepath.Join(moved, c.Item.Path) || len(d.Tags) != 0 {
				t.Fatal(d, err)
			}
		}
		src.Disabled = true
		if _, err := s.SaveLocalSource(src); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PreviewLocal(src.ID); err == nil {
			t.Fatal("扫描了已停用来源")
		}
		if plan, err := s.PreviewLocalRemoval(src.ID); err != nil || plan.Keep != 0 || plan.Remove != len(p.Items) {
			t.Fatal(plan, err)
		}
	}
}

func TestLocalMissingOnlyAfterCompleteScanAndExplicitCleanup(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "书", "A")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "书", Action: "import"})
	gid := localPreview(t, s, src).Items[0].GID
	old := filepath.Join(src.Root, "书")
	away := filepath.Join(t.TempDir(), "离线")
	if err := os.Rename(old, away); err != nil {
		t.Fatal(err)
	}
	for _, run := range []func() string{func() string { return scan(t, s).Status }, func() string { return runScan(t, s, "deep_scanning", s.StartDeepScan).Status }} {
		if run() != "completed" {
			t.Fatal("EhViewer 扫描失败")
		}
		if _, err := s.Detail(gid); err != nil {
			t.Fatal("EhViewer 扫描删除了本地漫画", err)
		}
	}
	for _, mode := range []string{"ignore", "zip"} {
		src.Rules = []local.Rule{{Path: ".", Mode: mode}}
		if _, err := s.SaveLocalSource(src); err != nil {
			t.Fatal(err)
		}
		if p := localPreview(t, s, src); len(p.Items) != 0 {
			t.Fatal(p)
		}
	}
	src.Rules = nil
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "missing" || p.Items[0].GID != gid {
		t.Fatal(p)
	}
	cleanup := library.LocalChoice{Path: "书", GID: gid, Action: "cleanup"}
	if err := os.Rename(away, old); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{cleanup}); err == nil {
		t.Fatal("清理了已重新出现的漫画")
	}
	if _, err := s.Detail(gid); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, away); err != nil {
		t.Fatal(err)
	}
	applyLocal(t, s, src, localPreview(t, s, src), cleanup)
	if page, err := s.List(1); err != nil || page.Total != 0 {
		t.Fatal(page, err)
	}
}

func TestLocalReplaceOrDetachWithoutDiscardingOldWork(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Group: "同人社"})
	localPage(t, src.Root, "春", "1")
	localPage(t, src.Root, "夏", "2")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "import"}, library.LocalChoice{Path: "夏", Action: "import"})
	before := localPreview(t, s, src)
	notes := "手工备注"
	actions := []library.LocalChoice{}
	for _, c := range before.Items {
		if _, err := s.SaveManga(c.GID, library.MangaEdit{Notes: &notes}); err != nil {
			t.Fatal(err)
		}
		localPage(t, src.Root, c.Item.Path, c.Item.Path+"新版")
		actions = append(actions, library.LocalChoice{Path: c.Item.Path, GID: c.GID, Action: "replace"})
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 2 || p.Items[0].State != "changed" || p.Items[1].State != "changed" {
		t.Fatal(p)
	}
	applyLocal(t, s, src, p)
	applyLocal(t, s, src, p, actions...)
	after := localPreview(t, s, src)
	for i, c := range after.Items {
		d, err := s.Detail(c.GID)
		if err != nil || d.Notes != notes || len(d.Tags) != 1 || c.State != "same" || c.GID != before.Items[i].GID {
			t.Fatal(d, c, err)
		}
	}
	old := after.Items[0]
	localPage(t, src.Root, old.Item.Path, "另一部")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: old.Item.Path, Action: "import", GID: old.GID})
	prior, err := s.Detail(old.GID)
	if err != nil || prior.SourcePath != "" || prior.Notes != notes {
		t.Fatal(prior, err)
	}
	now := localPreview(t, s, src)
	if len(now.Items) != 2 || now.Items[0].GID == old.GID {
		t.Fatal(now)
	}
	plan, err := s.PreviewLocalRemoval(src.ID)
	if err != nil || plan.Remove != 2 || plan.Keep != 0 {
		t.Fatal(plan, err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
		t.Fatal(err)
	}
	if page, err := s.List(1); err != nil || page.Total != 1 || page.Items[0].GID != old.GID {
		t.Fatal(page, err)
	}
	if tags, err := s.TagDefinitions("group"); err != nil || len(tags) != 1 {
		t.Fatal(tags, err)
	}
}

func TestLocalCaseOnlyRenameKeepsIdentity(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "Book", "初版")
	gid := groupedLocalBook(t, s, src, "Book")
	old, next := filepath.Join(src.Root, "Book"), filepath.Join(src.Root, "BOOK")
	if err := os.Rename(old, next); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "moved" || p.Items[0].GID != gid || p.Items[0].Item.Path != "BOOK" {
		t.Fatal(p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "BOOK", Action: "move", GID: gid})
	if d, err := s.Detail(gid); err != nil || d.SourcePath != next {
		t.Fatal(d, err)
	}
	if _, err := os.Lstat(old); os.IsNotExist(err) {
		// Case-sensitive volumes allow both spellings to coexist.
		localPage(t, src.Root, "Book", "新版")
		p := localPreview(t, s, src)
		if len(p.Items) != 2 || p.Items[0].GID != gid || p.Items[0].State != "same" || p.Items[1].State != "new" {
			t.Fatal(p)
		}
		return
	}
	src.Rules = []local.Rule{{Path: "Book", Merge: true}}
	if _, err := s.SaveLocalSource(src); err == nil {
		t.Fatal("通过旧大小写规则合并了已导入作品")
	}
	if err := os.Rename(next, old); err != nil {
		t.Fatal(err)
	}
	localPage(t, src.Root, "Book", "新版")
	p = localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].State != "changed" {
		t.Fatal(p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "Book", Action: "replace", GID: gid})
	if d, err := s.Detail(gid); err != nil || d.SourcePath != old || d.Title != "Book" {
		t.Fatal(d, err)
	}
}

func TestLocalCaseOnlyRenamePreservesMergedChapters(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: "Book", Merge: true, Artist: "作者"})
	localPage(t, src.Root, "Book/春", "春")
	localPage(t, src.Root, "Book/夏", "夏")
	gid := groupedLocalBook(t, s, src, "Book")
	old := filepath.Join(src.Root, "Book")
	if err := os.Rename(old, filepath.Join(src.Root, "BOOK")); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "moved" || p.Items[0].GID != gid || p.Items[0].Item.Kind != "merge" {
		t.Fatal(p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "BOOK", Action: "move", GID: gid})
	p = localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "same" || p.Items[0].Item.Pages != 2 {
		t.Fatal(p)
	}
	if _, err := os.Lstat(old); err == nil && len(p.Items[0].Item.Metadata.Tags) != 1 {
		t.Fatal("大小写不同的同一目录丢失了原规则", p)
	}
}

func TestLocalRulesDistinguishSeparateDirectoriesFromCaseAliases(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: "Book", Merge: true})
	localPage(t, src.Root, "Book/1", "春")
	localPage(t, src.Root, "Book/2", "夏")
	gid := groupedLocalBook(t, s, src, "Book")
	src.Rules = append(src.Rules, local.Rule{Path: "BOOK", Artist: "画师"})
	next := filepath.Join(src.Root, "BOOK")
	if _, err := os.Lstat(next); os.IsNotExist(err) {
		localPage(t, src.Root, "BOOK/1", "秋")
		if _, err := s.SaveLocalSource(src); err != nil {
			t.Fatal(err)
		}
		if p := localPreview(t, s, src); len(p.Items) != 2 || p.Items[0].Item.Path != "BOOK/1" || p.Items[1].GID != gid {
			t.Fatal(p)
		}
		return
	}
	if err := os.Rename(filepath.Join(src.Root, "Book"), next); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveLocalSource(src); err == nil || !strings.Contains(err.Error(), gid) || !strings.Contains(err.Error(), "Book") {
		t.Fatal("同一目录的重复规则会拆分作品，应提示受影响的书", err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].Item.Kind != "merge" {
		t.Fatal(p)
	}
}

func TestLocalRemountRechecksOfflineMergeRules(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "Book/1", "春")
	localPage(t, src.Root, "Book/2", "夏")
	if _, err := os.Lstat(filepath.Join(src.Root, "BOOK")); os.IsNotExist(err) {
		t.Skip("卷区分大小写")
	}
	gid := groupedLocalBook(t, s, src, "Book/1")
	away := filepath.Join(t.TempDir(), "离线")
	if err := os.Rename(src.Root, away); err != nil {
		t.Fatal(err)
	}
	src.Rules = []local.Rule{{Path: "BOOK", Merge: true}}
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, src.Root); err != nil {
		t.Fatal(err)
	}
	if p, err := s.PreviewLocal(src.ID); err == nil || !strings.Contains(err.Error(), gid) || !strings.Contains(err.Error(), "Book/1") || len(p.Items) != 0 {
		t.Fatal("重新挂载时应识别会吞并旧书的规则", p, err)
	}
	src.Rules[0] = local.Rule{Path: "BOOK", Artist: "画师"}
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	if p := localPreview(t, s, src); len(p.Items) != 2 || p.Items[0].GID != gid || p.Items[0].State != "same" {
		t.Fatal(p)
	}
}

func TestLocalMergeRuleAliasDoesNotPreventFindingMovedBook(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: "BOOK", Merge: true})
	localPage(t, src.Root, "Book/1", "春")
	localPage(t, src.Root, "Book/2", "夏")
	if _, err := os.Lstat(filepath.Join(src.Root, "BOOK")); os.IsNotExist(err) {
		t.Skip("卷区分大小写")
	}
	gid := groupedLocalBook(t, s, src, "Book")
	if err := os.Rename(filepath.Join(src.Root, "Book"), filepath.Join(src.Root, "新名")); err != nil {
		t.Fatal(err)
	}
	if p := localPreview(t, s, src); len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].State != "moved" {
		t.Fatal(p)
	}
}

func TestLocalMoveRequiresMissingOriginalAndUniqueContents(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "原件", "1")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "原件", Action: "import"})
	old := localPreview(t, s, src).Items[0]
	localPage(t, src.Root, "副本", "1")
	p := localPreview(t, s, src)
	if len(p.Items) != 2 || p.Items[0].State != "duplicate" || p.Items[0].Item.Path != "副本" || p.Items[1].GID != old.GID {
		t.Fatal(p)
	}
	if err := os.Rename(filepath.Join(src.Root, "原件", "01.jpg"), filepath.Join(t.TempDir(), "01.jpg")); err != nil {
		t.Fatal(err)
	}
	p = localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "duplicate" || p.Items[0].GID != "" || len(p.Warnings) == 0 {
		t.Fatalf("原目录仍在，不能自动改绑副本：%+v", p)
	}
	if err := os.Rename(filepath.Join(src.Root, "原件"), filepath.Join(t.TempDir(), "原件")); err != nil {
		t.Fatal(err)
	}
	p = localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "moved" || p.Items[0].GID != old.GID {
		t.Fatal(p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "副本", GID: old.GID, Action: "move"})
	d, err := s.Detail(old.GID)
	if err != nil || d.SourcePath != filepath.Join(src.Root, "副本") || d.Title != "原件" {
		t.Fatal(d, err)
	}
}

func TestLocalReconnectDetachedBookOnlyWhenBothSidesUnique(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "原件", "1")
	gid := groupedLocalBook(t, s, src, "原件")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	before := readBytes(t, filepath.Join(s.Settings().Kavita, packed.Path))
	localPage(t, src.Root, "原件", "2")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "原件", Action: "replace"})
	localPage(t, src.Root, "未入库", "3")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "未入库", Action: "import"})
	src.Disabled = true
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	away := filepath.Join(t.TempDir(), "离线")
	if err := os.Rename(s.Settings().Kavita, away); err != nil {
		t.Fatal(err)
	}
	plan, err := s.PreviewLocalRemoval(src.ID)
	if err != nil || plan.Keep != 1 || plan.Remove != 1 {
		t.Fatal(plan, err)
	}
	if page, err := s.List(1); err != nil || page.Total != 2 {
		t.Fatal("停用或预览移除改变了记录", page, err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
		t.Fatal(err)
	}
	if page, err := s.List(1); err != nil || page.Total != 1 || page.Items[0].GID != gid {
		t.Fatal("应仅删除未登记作品", page, err)
	}
	d, err := s.Detail(gid)
	if err != nil || d.SourcePath != "" || d.Status != "organized" || d.PackedPath != packed.Path {
		t.Fatal(d, err)
	}
	if !bytes.Equal(before, readBytes(t, filepath.Join(away, packed.Path))) {
		t.Fatal("移除来源改变了离线旧包")
	}
	src.ID, src.Disabled = "", false
	src, err = s.SaveLocalSource(src)
	if err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 2 || p.Items[0].State != "reconnect" || p.Items[0].GID != gid {
		t.Fatal(p)
	}
	localPage(t, src.Root, "副本", "2")
	p = localPreview(t, s, src)
	for _, c := range p.Items[:2] {
		if c.State != "reconnect" || c.GID != "" || len(c.Matches) != 1 || c.Matches[0] != gid {
			t.Fatal(p)
		}
	}
	first := library.LocalChoice{Path: "副本", Action: "reconnect", GID: gid}
	second := library.LocalChoice{Path: "原件", Action: "reconnect", GID: gid}
	if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{first, second}); err == nil {
		t.Fatal("将同一作品接回两份原件")
	}
	applyLocal(t, s, src, p, second)
	d, err = s.Detail(gid)
	if err != nil || d.SourcePath != filepath.Join(src.Root, "原件") || d.PackedPath != packed.Path || d.TargetFolder != "精选" {
		t.Fatal(d, err)
	}
}

func TestLocalReapplyPreviewsDiffAndPreservesManualCorrections(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "原作者", Language: "zh", Group: "原社团", Folder: "原分组"})
	localPage(t, src.Root, "书", "1")
	p := localPreview(t, s, src)
	corrected := p.Items[0].Item.Metadata
	corrected.Title = "手工标题"
	corrected.Folder = "手工分组"
	corrected.Tags = []local.Tag{{Namespace: "artist", Name: "原作者"}, {Namespace: "artist", Name: "手工作者"}}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "书", Action: "import", Metadata: &corrected})
	gid := localPreview(t, s, src).Items[0].GID
	notes := "我的备注"
	if _, err := s.SaveManga(gid, library.MangaEdit{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	src.Rules[0].Artist = "新作者"
	src.Rules[0].Language = "ja"
	src.Rules[0].Folder = "新建议"
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	p = localPreview(t, s, src)
	c := p.Items[0]
	if c.Current == nil || c.Current.Title != "手工标题" || c.Current.Folder != "手工分组" || c.Current.Language != "zh" || c.Current.Notes != notes || c.Item.Metadata.Language != "ja" {
		t.Fatal(c)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "书", Action: "reapply", GID: gid})
	d, err := s.Detail(gid)
	if err != nil || d.Title != "手工标题" || d.Language != "ja" || d.Notes != notes || len(d.Tags) != 2 || d.TargetFolder != "" {
		t.Fatal(d, err)
	}
	if d.Tags[0].Name != "手工作者" || d.Tags[0].Origin != "manual" || d.Tags[1].Name != "新作者" || d.Tags[1].Origin != "local" {
		t.Fatal(d.Tags)
	}
	c = localPreview(t, s, src).Items[0]
	if c.Current.Folder != "手工分组" {
		t.Fatal(c)
	}
}

func TestLocalCleanupRequiresAbsentOriginalNotJustNoPictures(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "书", "A")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "书", Action: "import"})
	gid := localPreview(t, s, src).Items[0].GID
	book := filepath.Join(src.Root, "书")
	if err := os.Rename(book, filepath.Join(t.TempDir(), "书")); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "missing" {
		t.Fatal(p)
	}
	if err := os.Mkdir(book, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{{Path: "书", Action: "cleanup", GID: gid}}); err == nil {
		t.Fatal("原件位置已重新出现，仍按旧预览清理")
	}
	if _, err := s.Detail(gid); err != nil {
		t.Fatal(err)
	}
}

func TestLocalCleanupAndRemovalRecheckSeriesEdits(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "书", "图")
	gid := groupedLocalBook(t, s, src, "书")
	if err := os.Rename(filepath.Join(src.Root, "书"), filepath.Join(t.TempDir(), "书")); err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateSeries(library.NewSeries{Name: "四季", TargetFolder: "精选"})
	if err != nil {
		t.Fatal(err)
	}
	for i, edit := range []library.SeriesEdit{{GID: gid, Chapter: new("1")}, {GID: gid, Chapter: new("2-3")}, {GID: gid, SortOrder: new(4)}} {
		p := localPreview(t, s, src)
		plan, err := s.PreviewLocalRemoval(src.ID)
		if err != nil || plan.Remove != 1 || len(p.Items) != 1 || p.Items[0].State != "missing" {
			t.Fatal(plan, p, err)
		}
		update := s.ReorderSeries
		if i == 0 {
			update = s.AddSeriesMembers
		}
		if err := update(id, []library.SeriesEdit{edit}); err != nil {
			t.Fatal(err)
		}
		if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{{Path: "书", Action: "cleanup", GID: gid}}); err == nil {
			t.Fatalf("系列关联变化后仍允许按旧预览清理：%+v", edit)
		}
		if err := s.RemoveLocalSource(src.ID, plan.Token); err == nil {
			t.Fatalf("系列关联变化后仍允许按旧预览移除来源：%+v", edit)
		}
	}
	if d, err := s.Detail(gid); err != nil || len(d.Series) != 1 || d.Series[0].Chapter != "2-3" {
		t.Fatal(d, err)
	}
}

func TestLocalPartialScanKeepsUnreadableArchiveAndHandlesOtherBooks(t *testing.T) {
	s, src := newLocalSource(t)
	file := filepath.Join(src.Root, "书.zip")
	writeLegacy(t, file, oldEntry{"1.jpg", "书", 0})
	localPage(t, src.Root, "缺失", "旧页")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "书.zip", Action: "import"}, library.LocalChoice{Path: "缺失", Action: "import"})
	ids := make(map[string]string)
	for _, c := range localPreview(t, s, src).Items {
		ids[c.Item.Path] = c.GID
	}
	if err := os.WriteFile(file, []byte("损坏"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(src.Root, "缺失"), filepath.Join(t.TempDir(), "原件")); err != nil {
		t.Fatal(err)
	}
	localPage(t, src.Root, "新增", "新页")
	p := localPreview(t, s, src)
	if len(p.Warnings) == 0 || len(p.Items) != 2 || p.Items[0].State != "new" || p.Items[0].Item.Path != "新增" ||
		p.Items[1].State != "missing" || p.Items[1].GID != ids["缺失"] {
		t.Fatal(p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "缺失", Action: "cleanup", GID: ids["缺失"]}, library.LocalChoice{Path: "新增", Action: "import"})
	if d, err := s.Detail(ids["书.zip"]); err != nil || d.SourcePath != file || string(readBytes(t, file)) != "损坏" {
		t.Fatal(d, err)
	}
	if _, err := s.Detail(ids["缺失"]); err == nil {
		t.Fatal("确认清理后仍可查到缺失作品")
	}
	if got := localPreview(t, s, src); len(got.Items) != 1 || got.Items[0].State != "same" || got.Items[0].Item.Path != "新增" {
		t.Fatal(got)
	}
	writeLegacy(t, file, oldEntry{"说明.txt", "无图片", 0})
	if got := localPreview(t, s, src); len(got.Items) != 1 || got.Items[0].Item.Path != "新增" || len(got.Warnings) == 0 {
		t.Fatal("可读但无图的 ZIP 仍在原位置，不应提示清理", got)
	}
}

func TestLocalDirectoryReplacedByZipWithSamePagesNeedsConfirmation(t *testing.T) {
	s, src := newLocalSource(t)
	const rel = "书.zip"
	localPage(t, src.Root, rel, "图")
	gid := groupedLocalBook(t, s, src, rel)
	file := filepath.Join(src.Root, rel)
	if err := os.Rename(file, filepath.Join(t.TempDir(), rel)); err != nil {
		t.Fatal(err)
	}
	writeLegacy(t, file, oldEntry{"01.jpg", "图", 0})
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].State != "changed" || p.Items[0].Item.Kind != "zip" {
		t.Fatal(p)
	}
	if _, err := s.Pack(gid); err == nil {
		t.Fatal("未确认原件类型变化就打包")
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: rel, GID: gid, Action: "replace"})
	if d, err := s.Detail(gid); err != nil || d.SourceKind != "zip" || d.Status != "pending" {
		t.Fatal(d, err)
	}
	if r, err := s.Pack(gid); err != nil || r.Rebuild || r.Pages != 1 {
		t.Fatal(r, err)
	}
}

func TestLocalMovePreservesMergedBookAndSeparateZIP(t *testing.T) {
	for _, chapters := range [][]string{{"春"}, {"春", "夏"}} {
		t.Run(strings.Join(chapters, ""), func(t *testing.T) {
			s, src := newLocalSource(t, local.Rule{Path: "旧名", Merge: true}, local.Rule{Path: "新名", Artist: "甲"})
			for _, name := range chapters {
				localPage(t, src.Root, "旧名/"+name, name)
			}
			writeLegacy(t, filepath.Join(src.Root, "旧名/特典.zip"), oldEntry{"1.jpg", "特典", 0})
			writeLegacy(t, filepath.Join(src.Root, "旧名/附件.zip"), oldEntry{"说明.txt", "说明", 0})
			gid := groupedLocalBook(t, s, src, "旧名")
			if err := os.Rename(filepath.Join(src.Root, "旧名"), filepath.Join(src.Root, "新名")); err != nil {
				t.Fatal(err)
			}
			p := localPreview(t, s, src)
			if len(p.Items) != 2 || p.Items[0].State != "moved" || p.Items[0].GID != gid || p.Items[0].Item.Path != "新名" ||
				p.Items[0].Item.Kind != "merge" || p.Items[0].Item.Pages != len(chapters) || p.Items[1].Item.Path != "新名/特典.zip" {
				t.Fatalf("合并作品移位后不得提示清理或拆分：%+v", p)
			}
			applyLocal(t, s, src, p)
			if d, err := s.Detail(gid); err != nil || d.SourcePath != filepath.Join(src.Root, "旧名") {
				t.Fatal(d, err)
			}
			applyLocal(t, s, src, p, library.LocalChoice{Path: "新名", Action: "move", GID: gid})
			if d, err := s.Detail(gid); err != nil || d.SourceKind != "merge" || d.SourcePath != filepath.Join(src.Root, "新名") || d.TargetFolder != "精选" {
				t.Fatal(d, err)
			}
			again := localPreview(t, s, src)
			if len(again.Items) != 2 || again.Items[0].State != "same" || again.Items[0].GID != gid || again.Items[1].State != "new" ||
				again.Items[1].Item.Kind != "zip" || len(again.Items[0].Item.Metadata.Tags) != 1 || again.Items[0].Item.Metadata.Tags[0].Name != "甲" {
				t.Fatal(again)
			}
			if r, err := s.Pack(gid); err != nil || r.Pages != len(chapters) {
				t.Fatal(r, err)
			}
		})
	}
}

func TestLocalMoveRecognizesMergedBookAfterRenamingFirstChapter(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: "原件", Merge: true})
	localPage(t, src.Root, "原件/ch1", "春")
	localPage(t, src.Root, "原件/ch2", "夏")
	localPage(t, src.Root, "独立作品", "秋")
	gid := groupedLocalBook(t, s, src, "原件")
	next := filepath.Join(src.Root, "新名")
	if err := os.Rename(filepath.Join(src.Root, "原件"), next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(next, "ch1"), filepath.Join(next, "ch01")); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 2 || p.Items[0].Item.Path != "新名" || p.Items[0].Item.Kind != "merge" ||
		p.Items[0].State != "moved" || p.Items[0].GID != gid || p.Items[1].State != "new" {
		t.Fatal("首章改名没有改变页序和内容，应保留合并本及独立作品", p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "新名", Action: "move", GID: gid})
	if again := localPreview(t, s, src); len(again.Items) != 2 || again.Items[0].State != "same" || again.Items[0].GID != gid {
		t.Fatal(again)
	}
}

func detachMergedRoot(t *testing.T, s *library.Service, src local.Source) string {
	t.Helper()
	gid := groupedLocalBook(t, s, src, ".")
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	plan, err := s.PreviewLocalRemoval(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
		t.Fatal(err)
	}
	return gid
}

func TestLocalReconnectMergedRootWithOnlyChapterDirectories(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Merge: true})
	localPage(t, src.Root, "春", "春")
	localPage(t, src.Root, "夏", "夏")
	gid := detachMergedRoot(t, s, src)
	next, err := s.SaveLocalSource(local.Source{Name: "新盘", Root: src.Root})
	if err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, next)
	if len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].State != "reconnect" || p.Items[0].Item.Path != "." ||
		p.Items[0].Item.Kind != "merge" || p.Items[0].Item.Pages != 2 {
		t.Fatal(p)
	}
	// A second copy in a ZIP must stay independent and remove the preselection.
	writeLegacy(t, filepath.Join(src.Root, "合集.zip"), oldEntry{"春/1.jpg", "春", 0}, oldEntry{"夏/1.jpg", "夏", 0})
	p = localPreview(t, s, next)
	if len(p.Items) != 2 || p.Items[0].Item.Kind != "merge" || p.Items[1].Item.Kind != "zip" {
		t.Fatal(p)
	}
	for _, c := range p.Items {
		if c.State != "reconnect" || c.GID != "" || len(c.Matches) != 1 || c.Matches[0] != gid {
			t.Fatal(p)
		}
	}
	applyLocal(t, s, next, p, library.LocalChoice{Path: ".", Action: "reconnect", GID: gid})
	if again := localPreview(t, s, next); len(again.Items) != 2 || again.Items[0].State != "same" ||
		again.Items[0].GID != gid || again.Items[1].State != "duplicate" {
		t.Fatal(again)
	}
}

func TestLocalRootReconnectPreservesImportedAndIgnoredChapters(t *testing.T) {
	for _, action := range []string{"import", "ignore"} {
		t.Run(action, func(t *testing.T) {
			s, src := newLocalSource(t, local.Rule{Path: ".", Merge: true})
			localPage(t, src.Root, ".", "封面")
			localPage(t, src.Root, "春", "正文")
			gid := detachMergedRoot(t, s, src)
			next, err := s.SaveLocalSource(local.Source{Name: "新盘", Root: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			localPage(t, next.Root, "春", "正文")
			applyLocal(t, s, next, localPreview(t, s, next), library.LocalChoice{Path: "春", Action: action})
			localPage(t, next.Root, ".", "封面")
			p := localPreview(t, s, next)
			if len(p.Items) == 0 || p.Items[0].Item.Path != "." || p.Items[0].Item.Kind != "dir" || p.Items[0].State != "new" {
				t.Fatalf("根层封面吞并了已确认的章节：%+v", p)
			}
			if action == "import" && (len(p.Items) != 2 || p.Items[1].State != "same") || action == "ignore" && len(p.Items) != 1 {
				t.Fatal(p)
			}
			if err := s.ApplyLocal(next.ID, p.Token, []library.LocalChoice{{Path: ".", Action: "reconnect", GID: gid}}); err == nil {
				t.Fatal("允许接回并合并已确认的章节")
			}
		})
	}
}

func TestLocalMergedMoveNeverClaimsImportedOrIgnoredChapters(t *testing.T) {
	for _, action := range []string{"import", "ignore"} {
		t.Run(action, func(t *testing.T) {
			s, src := newLocalSource(t, local.Rule{Path: "原件", Merge: true})
			localPage(t, src.Root, "原件/春", "1")
			localPage(t, src.Root, "原件/夏", "2")
			gid := groupedLocalBook(t, s, src, "原件")
			localPage(t, src.Root, "副本/春", "1")
			applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "副本/春", Action: action})
			localPage(t, src.Root, "副本/夏", "2")
			if err := os.Rename(filepath.Join(src.Root, "原件"), filepath.Join(t.TempDir(), "原件")); err != nil {
				t.Fatal(err)
			}
			p := localPreview(t, s, src)
			for _, c := range p.Items {
				if c.Item.Path == "副本" || c.State == "moved" || c.State == "reconnect" {
					t.Fatalf("自动合并了已确认的子目录：%+v", p)
				}
			}
			if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{{Path: "副本", GID: gid, Action: "move"}}); err == nil {
				t.Fatal("允许改绑已确认的子目录")
			}
		})
	}
}

func TestLocalMergedMoveRespectsMissingBookUnderCaseAlias(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: "旧书", Merge: true})
	localPage(t, src.Root, "旧书/01", "春")
	localPage(t, src.Root, "旧书/02", "夏")
	gid := groupedLocalBook(t, s, src, "旧书")
	localPage(t, src.Root, "Book/已登记", "秋")
	next := filepath.Join(src.Root, "BOOK")
	_, aliasErr := os.Lstat(next)
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "Book/已登记", Action: "import"})
	if err := os.Rename(filepath.Join(src.Root, "Book"), filepath.Join(t.TempDir(), "Book")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(src.Root, "旧书"), next); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	move := library.LocalChoice{Path: "BOOK", Action: "move", GID: gid}
	if os.IsNotExist(aliasErr) {
		applyLocal(t, s, src, p, move)
		if again := localPreview(t, s, src); len(again.Items) != 2 || again.Items[0].State != "same" || again.Items[0].GID != gid {
			t.Fatal("区分大小写的不同目录可独立移动", again)
		}
		return
	}
	for _, c := range p.Items {
		if c.Item.Path == "BOOK" || c.State == "moved" {
			t.Errorf("不能把仍有已登记章节的目录预选为合并本：%+v", c)
		}
	}
	if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{move}); err == nil {
		t.Error("允许写入会吞并已登记章节的规则")
	}
	if again := localPreview(t, s, src); again.Token != p.Token {
		t.Fatal("拒绝移动后应保留规则和登记", again)
	}
}

func TestLocalMergedMoveIsIndependentOfBrokenZIP(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: "旧名", Merge: true}, local.Rule{Path: "新名/附件.zip", Mode: "ignore"})
	localPage(t, src.Root, "旧名/春", "春")
	localPage(t, src.Root, "旧名/夏", "夏")
	if err := os.WriteFile(filepath.Join(src.Root, "旧名", "特典.zip"), []byte("损坏"), 0600); err != nil {
		t.Fatal(err)
	}
	gid := groupedLocalBook(t, s, src, "旧名")
	if err := os.Rename(filepath.Join(src.Root, "旧名"), filepath.Join(src.Root, "新名")); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "moved" || p.Items[0].GID != gid || p.Items[0].Item.Pages != 2 ||
		len(p.Warnings) == 0 || !strings.Contains(p.Warnings[0], "特典.zip") {
		t.Fatal("损坏的 ZIP 应独立提示，图片合并本仍可移动", p)
	}
	move := library.LocalChoice{Path: "新名", Action: "move", GID: gid}
	localPage(t, src.Root, "新名/附件.zip", "未扫描")
	for _, c := range localPreview(t, s, src).Items {
		if c.Item.Kind == "merge" && c.State == "moved" {
			t.Fatal("被忽略的 .zip 目录仍应阻止自动合并", c)
		}
	}
	if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{move}); err == nil {
		t.Fatal("被忽略的 .zip 目录未扫描，不能按原预览确认合并")
	}
	if err := os.Rename(filepath.Join(src.Root, "新名", "附件.zip"), filepath.Join(t.TempDir(), "附件.zip")); err != nil {
		t.Fatal(err)
	}
	applyLocal(t, s, src, localPreview(t, s, src), move)
	if again := localPreview(t, s, src); len(again.Items) != 1 || again.Items[0].State != "same" || again.Items[0].GID != gid || len(again.Warnings) == 0 {
		t.Fatal(again)
	}
}
