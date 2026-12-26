package library_test

import (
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
