package library_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestLocalUnicodePathsKeepBookBoundariesAndIgnores(t *testing.T) {
	t.Run("规范等价", func(t *testing.T) { checkLocalUnicodeBook(t, "が", "か\u3099") })
	t.Run("大小写折叠等价", func(t *testing.T) { checkLocalUnicodeBook(t, "ß", "ss") })
}

func checkLocalUnicodeBook(t *testing.T, first, second string) {
	t.Helper()
	s, src := newLocalSource(t,
		local.Rule{Path: first + "/正篇", Merge: true, Artist: "作者"},
		local.Rule{Path: first + "/样本", Mode: "ignore"})
	localPage(t, src.Root, first+"/正篇/1", "春")
	localPage(t, src.Root, first+"/正篇/2", "夏")
	localPage(t, src.Root, first+"/样本/预览", "封面")
	localPage(t, src.Root, first+"/特典", "特典")
	gid := groupedLocalBook(t, s, src, first+"/正篇")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: first + "/特典", Action: "ignore"})

	old, next := filepath.Join(src.Root, first), filepath.Join(src.Root, second)
	if _, err := os.Lstat(next); os.IsNotExist(err) {
		// On volumes where these spellings coexist, rules and ignores stay local to the original.
		localPage(t, src.Root, second+"/正篇/1", "新书")
		localPage(t, src.Root, second+"/特典", "特典")
		localPage(t, src.Root, second+"/样本/预览", "封面")
		p := localPreview(t, s, src)
		if len(p.Items) != 4 || p.Items[1].Item.Path != second+"/正篇/1" || p.Items[3].GID != gid || p.Items[3].State != "same" {
			t.Fatal("独立目录的作品不应受另一个目录的规则或忽略影响", p)
		}
		return
	}
	if err := os.Rename(old, next); err != nil {
		t.Fatal(err)
	}
	localPage(t, src.Root, second+"/正篇/1", "新版")
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].State != "changed" || p.Items[0].GID != gid ||
		p.Items[0].Item.Kind != "merge" || p.Items[0].Item.Pages != 2 || len(p.Items[0].Item.Metadata.Tags) != 1 {
		t.Fatal("同一目录换图后应保留合并规则、原编号和忽略项", p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: second + "/正篇", Action: "replace", GID: gid})
	if d, err := s.Detail(gid); err != nil || d.SourcePath != filepath.Join(next, "正篇") {
		t.Fatal(d, err)
	}
}

func TestLocalUnicodeMergeRuleSurvivesMove(t *testing.T) {
	const first, second = "が", "か\u3099"
	s, src := newLocalSource(t, local.Rule{Path: second, Merge: true})
	localPage(t, src.Root, first+"/1", "春")
	localPage(t, src.Root, first+"/2", "夏")
	if _, err := os.Lstat(filepath.Join(src.Root, second)); os.IsNotExist(err) {
		t.Skip("此卷区分两种写法")
	}
	gid := groupedLocalBook(t, s, src, first)
	if err := os.Rename(filepath.Join(src.Root, first), filepath.Join(src.Root, "新名")); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].State != "moved" || p.Items[0].Item.Path != "新名" {
		t.Fatal("旧目录撤走后，别名规则仍能定位合并本", p)
	}
}

func TestLocalMergedAliasKeepsIdentityWithIgnoredSubtree(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: "Book", Merge: true}, local.Rule{Path: "Book/样本", Mode: "ignore"})
	localPage(t, src.Root, "Book/1", "春")
	localPage(t, src.Root, "Book/2", "夏")
	localPage(t, src.Root, "Book/样本", "封面")
	old, next := filepath.Join(src.Root, "Book"), filepath.Join(src.Root, "BOOK")
	if _, err := os.Lstat(next); os.IsNotExist(err) {
		t.Skip("卷区分大小写")
	}
	gid := groupedLocalBook(t, s, src, "Book")
	if err := os.Rename(old, next); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].State != "moved" || p.Items[0].Item.Pages != 2 {
		t.Error("忽略样本不应影响合并本改名", p)
	}
	localPage(t, src.Root, "BOOK/2", "新版")
	p = localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].State != "changed" || p.Items[0].Item.Pages != 2 {
		t.Fatal("同一位置换图应等待确认", p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "BOOK", Action: "replace", GID: gid})
	if d, err := s.Detail(gid); err != nil || d.SourcePath != next {
		t.Fatal(d, err)
	}
}

func TestLocalUnscannedParentAliasProtectsMissingChapter(t *testing.T) {
	for _, pair := range [][2]string{{"Book", "BOOK"}, {"が", "か\u3099"}, {"ß", "ss"}} {
		t.Run(pair[0], func(t *testing.T) {
			s, src := newLocalSource(t)
			chapter := "书架/" + pair[0] + "/1"
			localPage(t, src.Root, chapter, "春")
			gid := groupedLocalBook(t, s, src, chapter)
			old := filepath.Join(src.Root, "书架", pair[0])
			if err := os.Rename(old, filepath.Join(t.TempDir(), "原件")); err != nil {
				t.Fatal(err)
			}
			galleryLink(t, t.TempDir(), filepath.Join(src.Root, "书架", pair[1]))
			p := localPreview(t, s, src)
			if _, err := os.Lstat(old); os.IsNotExist(err) {
				if len(p.Items) != 1 || p.Items[0].State != "missing" || p.Items[0].GID != gid {
					t.Fatal("其他目录的扫描缺口不影响已确认的原件缺失", p)
				}
				return
			}
			if len(p.Items) != 0 {
				t.Error("未扫描的父目录下不能判定原件缺失", p)
			}
			if err := s.ApplyLocal(src.ID, p.Token, []library.LocalChoice{{Path: chapter, GID: gid, Action: "cleanup"}}); err == nil {
				t.Fatal("允许清理未扫描的章节")
			}
		})
	}
}

func TestLocalMovedMergeChecksChapterAliasAtDestination(t *testing.T) {
	const first, second = "が", "か\u3099"
	s, src := newLocalSource(t, local.Rule{Path: "原件", Merge: true})
	localPage(t, src.Root, "原件/"+first+"/1", "春")
	localPage(t, src.Root, "原件/"+first+"/2", "夏")
	gid := groupedLocalBook(t, s, src, "原件")
	next := filepath.Join(src.Root, "新名")
	if err := os.Rename(filepath.Join(src.Root, "原件"), next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(next, first), filepath.Join(next, second)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(next, first)); os.IsNotExist(err) {
		if err := os.Mkdir(filepath.Join(next, first), 0700); err != nil {
			t.Fatal(err)
		}
		p := localPreview(t, s, src)
		if len(p.Items) != 3 || p.Items[0].Item.Kind != "dir" || p.Items[1].Item.Kind != "dir" || p.Items[2].State != "missing" {
			t.Fatal("不能仅凭折叠后的路径合并不同子目录的章节", p)
		}
		return
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].GID != gid || p.Items[0].State != "moved" || p.Items[0].Item.Path != "新名" {
		t.Fatal("父目录移动且同一子目录写法变化时应保留合并本", p)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "新名", Action: "move", GID: gid})
	if p := localPreview(t, s, src); len(p.Items) != 1 || p.Items[0].State != "same" || p.Items[0].GID != gid {
		t.Fatal(p)
	}
}
