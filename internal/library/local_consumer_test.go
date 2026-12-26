package library_test

import (
	"path/filepath"
	"slices"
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

func TestLocalManualTagExclusionsArePerBookAndReversible(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "画师"})
	localPage(t, src.Root, "春", "春")
	localPage(t, src.Root, "秋", "秋")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "import"}, library.LocalChoice{Path: "秋", Action: "import"})
	books := localPreview(t, s, src).Items
	gid := books[0].GID
	key := library.TagKey{Namespace: "artist", Name: "画师"}
	if _, err := s.SaveManga(gid, library.MangaEdit{OriginalTags: []library.TagKey{key}, Tags: []library.TagKey{}}); err != nil {
		t.Fatal(err)
	}
	reapply := func(artist string) {
		t.Helper()
		src.Rules[0].Artist = artist
		if _, err := s.SaveLocalSource(src); err != nil {
			t.Fatal(err)
		}
		applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "reapply"}, library.LocalChoice{Path: "秋", Action: "reapply"})
	}
	reapply("画师")
	if p, err := s.SearchByTag(1, key, ""); err != nil || p.Total != 1 || p.Items[0].GID != books[1].GID {
		t.Fatal("删除后自动补回或影响了其他作品", p, err)
	}
	if d, err := s.SaveManga(gid, library.MangaEdit{Tags: []library.TagKey{key}}); err != nil || len(d.Tags) != 1 || d.Tags[0].Origin != "manual" {
		t.Fatal(d, err)
	}
	if _, err := s.SetTagManual(gid, key, false); err != nil {
		t.Fatal(err)
	}
	reapply("另一画师")
	if p, err := s.SearchByTag(1, key, ""); err != nil || p.Total != 0 {
		t.Fatal("取消手动后未按规则更新", p, err)
	}
	reapply("画师")
	if p, err := s.SearchByTag(1, key, ""); err != nil || p.Total != 2 {
		t.Fatal("主动加回未解除排除", p, err)
	}
}

func TestLocalReapplyCorrectionKeepsExistingArtistAsManual(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "甲", Group: "社团"})
	localPage(t, src.Root, "春", "春")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "import"})
	src.Rules[0].Artist = "乙"
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	gid := p.Items[0].GID
	before, err := s.Detail(gid)
	if err != nil || len(before.Tags) != 2 || before.Tags[0].Name != "甲" || before.Tags[0].Origin != "local" {
		t.Fatal(before, err)
	}
	want := before.Tags
	want[0].Origin = "manual"
	corrected := p.Items[0].Item.Metadata
	corrected.Tags = []local.Tag{{Namespace: "artist", Name: "甲"}, {Namespace: "group", Name: "社团"}}
	for _, edit := range []*local.Metadata{&corrected, nil} {
		applyLocal(t, s, src, p, library.LocalChoice{Path: "春", Action: "reapply", GID: gid, Metadata: edit})
		if d, err := s.Detail(gid); err != nil || !slices.Equal(d.Tags, want) {
			t.Errorf("修正或重用规则后应保留手动作者和标签顺序：%+v %v", d, err)
		}
		p = localPreview(t, s, src)
	}
}

func TestLocalExplicitEditsSurviveRuleChangesEvenWhenCleared(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Language: "ja"})
	file := filepath.Join(src.Root, "春.zip")
	writeLegacy(t, file, oldEntry{"01.jpg", "春", 0})
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春.zip", Action: "import"})
	gid := localPreview(t, s, src).Items[0].GID
	edits := []library.MangaEdit{
		{Title: new("暂定"), Notes: new("备注"), URL: new("https://example.org/"), Category: new("Manga")},
		{Title: new("春"), Notes: new(""), URL: new(""), Category: new(""), Language: new("ja")},
	}
	for _, edit := range edits {
		if _, err := s.SaveManga(gid, edit); err != nil {
			t.Fatal(err)
		}
	}
	s = desktop(t, filepath.Dir(s.Settings().Database))
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	writeLegacy(t, file, oldEntry{"01.jpg", "春", 0}, oldEntry{"ComicInfo.xml", "<ComicInfo><Title>夏</Title><Web>https://example.org/</Web><Notes>备注</Notes><Genre>Manga</Genre><LanguageISO>en</LanguageISO></ComicInfo>", 0})
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春.zip", Action: "reapply"})
	d, err := s.Detail(gid)
	if err != nil || d.Title != "春" || d.Notes != "" || d.URL != "" || d.Category != "" || d.Language != "en" {
		t.Fatal(d, err)
	}
}

func TestLocalAuthorReplacementSurvivesReapply(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "旧作者", Group: "社团"})
	localPage(t, src.Root, "春", "春")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "import"})
	gid := localPreview(t, s, src).Items[0].GID
	if err := s.MoveManga(gid, library.MangaMove{Artist: new("新作者"), Group: new("")}); err != nil {
		t.Fatal(err)
	}
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "reapply"})
	if d, err := s.Detail(gid); err != nil || len(d.Tags) != 1 || d.Tags[0].Name != "新作者" || d.Tags[0].Origin != "manual" {
		t.Fatal(d, err)
	}
}
