package library_test

import (
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestLocalSourcesPersistWithoutEhViewer(t *testing.T) {
	root := t.TempDir()
	s := scanLibrary(t, library.Paths{Database: filepath.Join(root, "work.db")})
	src, err := s.SaveLocalSource(local.Source{Name: "甲", Root: t.TempDir(), Rules: []local.Rule{{Path: "特典", Artist: "测试"}}})
	if err != nil || src.ID == "" {
		t.Fatal(src, err)
	}
	other, err := s.SaveLocalSource(local.Source{Name: "乙", Root: t.TempDir()})
	if err != nil || other.ID == src.ID {
		t.Fatal(other, err)
	}
	src.Root, src.Name, src.Disabled = t.TempDir(), "丙", true
	if saved, err := s.SaveLocalSource(src); err != nil || saved.ID != src.ID {
		t.Fatal(saved, err)
	}
	s = desktop(t, root)
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	got, err := s.LocalSources()
	if err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	for _, v := range got {
		switch v.ID {
		case src.ID:
			if v.Root != src.Root || v.Name != "丙" || !v.Disabled || len(v.Rules) != 1 || v.Rules[0].Artist != "测试" {
				t.Fatal(v)
			}
		case other.ID:
			if v.Root != other.Root || v.Name != "乙" || v.Disabled {
				t.Fatal(v)
			}
		default:
			t.Fatal(v)
		}
	}
}

func TestLocalSourceRejectsUnsafePathsAndUnknownRules(t *testing.T) {
	p := library.Paths{Database: filepath.Join(t.TempDir(), "work.db"), Kavita: t.TempDir()}
	s := scanLibrary(t, p)
	for _, src := range []local.Source{
		{Name: "漫画", Root: p.Kavita},
		{Name: "漫画", Root: filepath.Dir(p.Database)},
		{Name: "漫画"},
		{Root: t.TempDir()},
		{Name: "漫画", Root: t.TempDir(), Rules: []local.Rule{{Path: "../漫画"}}},
		{Name: "漫画", Root: t.TempDir(), Rules: []local.Rule{{Path: ".", Mode: "错别字"}}},
		{Name: "漫画", Root: t.TempDir(), Rules: []local.Rule{{Path: "漫画", Children: "未知"}}},
		{Name: "漫画", Root: t.TempDir(), Rules: []local.Rule{{Path: "."}, {Path: "."}}},
	} {
		if _, err := s.SaveLocalSource(src); err == nil {
			t.Errorf("允许 %+v", src)
		}
	}
	if got, err := s.LocalSources(); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	root := t.TempDir()
	if _, err := s.SaveLocalSource(local.Source{Name: "漫画", Root: root}); err != nil {
		t.Fatal(err)
	}
	p.Kavita = filepath.Join(root, "书库")
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err == nil {
		t.Fatal("允许将书库保存到来源内")
	}
}

func TestLocalSourceRemovalRechecksPreviewAndKeepsRootsProtected(t *testing.T) {
	work := t.TempDir()
	p := library.Paths{Database: filepath.Join(work, "work.db")}
	s := scanLibrary(t, p)
	src, err := s.SaveLocalSource(local.Source{Name: "漫画", Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PreviewLocalRemoval(src.ID)
	if err != nil || plan.Token == "" || plan.Remove != 0 || plan.Keep != 0 {
		t.Fatal(plan, err)
	}
	old := src.Root
	src.Root = t.TempDir()
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err == nil {
		t.Fatal("允许使用来源变更前的确认")
	}
	plan, err = s.PreviewLocalRemoval(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
		t.Fatal(err)
	}
	s = desktop(t, work)
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LocalSources(); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if _, err := s.SaveLocalSource(src); err == nil {
		t.Fatal("保存时重新创建了已移除的来源")
	}
	for _, root := range []string{old, src.Root} {
		p.Kavita = filepath.Join(root, "书库")
		if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err == nil {
			t.Fatal("允许覆盖历史来源", root)
		}
	}
}

func TestLocalSourceRemovalRechecksCountsAfterPacking(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "书", "原页")
	gid := groupedLocalBook(t, s, src, "书")
	plan, err := s.PreviewLocalRemoval(src.ID)
	if err != nil || plan.Remove != 1 || plan.Keep != 0 {
		t.Fatal(plan, err)
	}
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err == nil {
		t.Fatal("允许用打包前的保留和移除数量确认操作")
	}
	if d, err := s.Detail(gid); err != nil || d.SourcePath != filepath.Join(src.Root, "书") || d.PackedPath != packed.Path {
		t.Fatal(d, err)
	}
	if next, err := s.PreviewLocalRemoval(src.ID); err != nil || next.Remove != 0 || next.Keep != 1 {
		t.Fatal(next, err)
	}
}
