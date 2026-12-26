package library_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestLocalSearchBySourceAndCopiedGID(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "画师"})
	localPage(t, s.Settings().Download, "42-四季", "春")
	scan(t, s)
	localPage(t, src.Root, "四季", "夏")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "四季", Action: "import"})
	other, err := s.SaveLocalSource(local.Source{Name: "备用盘", Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	writeLegacy(t, filepath.Join(other.Root, "四季.zip"), oldEntry{"01.jpg", "秋", 0})
	applyLocal(t, s, other, localPreview(t, s, other), library.LocalChoice{Path: "四季.zip", Action: "import"})
	gid := localPreview(t, s, other).Items[0].GID
	p, err := s.Search(1, " "+strings.ToUpper(gid)+" ", "")
	if err != nil || p.Total != 1 || p.Items[0].GID != gid || p.Items[0].SourceName != other.Name || p.Items[0].SourceKind != "zip" {
		t.Fatal(p, err)
	}
	for _, tc := range []struct {
		source, keyword, status string
		tag                     *library.TagKey
		total                   int
	}{
		{"local", "四季", "pending", nil, 2},
		{"ehv", "42", "", nil, 1},
		{src.ID, "", "pending", &library.TagKey{Namespace: "artist", Name: "画师"}, 1},
		{other.ID, "", "", &library.TagKey{Namespace: "artist", Name: "画师"}, 0},
		{other.ID, gid, "", nil, 1},
		{src.ID, gid, "", nil, 0},
		{src.ID, "", "packed", nil, 0},
	} {
		p, err := s.SearchSource(1, tc.keyword, tc.status, tc.source, tc.tag)
		if err != nil || p.Total != tc.total || len(p.Items) != tc.total || p.Stats.Total != 3 {
			t.Errorf("%+v: %+v %v", tc, p, err)
		}
	}
}

func TestLocalZIPShowsOriginAndUsesSuggestionOnlyWhenOrganizing(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Folder: "建议", Artist: "甲"})
	file := filepath.Join(src.Root, "四季.zip")
	writeLegacy(t, file, oldEntry{"01.png", "冬", 0}, oldEntry{"ComicInfo.xml", "<ComicInfo><Web>https://example.org/book</Web></ComicInfo>", 0})
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "四季.zip", Action: "import"})
	gid := localPreview(t, s, src).Items[0].GID
	src.Name = "新盘"
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	d, err := s.Detail(gid)
	if err != nil || d.SourceName != "新盘" || d.SourceKind != "zip" || d.SourcePath != file || !d.SourceExists || d.TargetFolder != "" || d.SuggestedFolder != "建议" || d.URL != "https://example.org/book" {
		t.Fatal(d, err)
	}
	if err := s.Organize(gid); err != nil {
		t.Fatal(err)
	}
	if d, err = s.Detail(gid); err != nil || d.TargetFolder != "建议" || d.Status != "organized" {
		t.Fatal(d, err)
	}
}

func TestLocalBooksNeverRequestEhViewerMetadata(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "春", "一")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "import"})
	gid := localPreview(t, s, src).Items[0].GID
	for _, gids := range [][]string{nil, {gid}} {
		result := fetchTags(t, s, gids).Result
		if result.Total != 0 || len(result.Warnings) > 0 {
			t.Errorf("本地漫画不应提示配置导出库: %+v", result)
		}
	}
	s, _ = fetchLibrary(t, library.Network{})
	src.ID = ""
	src, err := s.SaveLocalSource(src)
	if err != nil {
		t.Fatal(err)
	}
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "import"})
	gid = localPreview(t, s, src).Items[0].GID
	for _, tc := range []struct {
		gids []string
		want int
	}{{nil, 2}, {[]string{gid, "ehv:2"}, 1}} {
		result := fetchTags(t, s, tc.gids).Result
		if result.Total != tc.want || strings.Contains(strings.Join(result.Warnings, " "), gid) {
			t.Errorf("混合来源只补全 EhViewer: %+v", result)
		}
	}
}
