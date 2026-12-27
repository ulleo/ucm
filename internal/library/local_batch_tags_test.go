package library_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func checkLocalBatchTags(t *testing.T, s *library.Service, gid string, want map[string]string) *library.Detail {
	t.Helper()
	d, err := s.Detail(gid)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]string)
	for _, tag := range d.Tags {
		got[tag.Namespace+":"+tag.Name] = tag.Origin
	}
	if len(d.Tags) != len(want) || !maps.Equal(got, want) {
		t.Fatalf("%s 的标签及来源为 %+v，预期 %+v", d.Title, d.Tags, want)
	}
	return d
}

func TestLocalBatchTagsApplyAfterIndividualCorrections(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "画师", Group: "原社团"})
	for _, path := range []string{"A", "B", "C"} {
		localPage(t, src.Root, path, path)
	}
	p := localPreview(t, s, src)
	first := p.Items[0].Item.Metadata
	first.Language = "ja"
	first.Tags = append(first.Tags, local.Tag{Namespace: "artist", Name: "手动作者"})
	applyLocal(t, s, src, p, library.LocalChoice{Path: "A", Action: "import", Metadata: &first},
		library.LocalChoice{Path: "C", Action: "import"})

	p = localPreview(t, s, src)
	second := p.Items[1].Item.Metadata
	second.Title, second.Category = "修正标题", "Doujinshi"
	second.Tags = append(second.Tags, local.Tag{Namespace: "tag", Name: "单本标签"})
	batch := []library.BatchTagEdit{
		{Language: "zh", Category: "Manga", Tags: []library.TagKey{
			{Namespace: "artist", Name: "画师"}, {Namespace: "artist", Name: "合著者"},
		}},
		{Replace: true, Tags: []library.TagKey{{Namespace: "group", Name: "新社团"}}},
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "A", Action: "reapply", Batch: batch},
		library.LocalChoice{Path: "B", Action: "import", Metadata: &second, Batch: batch})
	p = localPreview(t, s, src)
	a := checkLocalBatchTags(t, s, p.Items[0].GID, map[string]string{
		"artist:画师": "local", "artist:手动作者": "manual", "artist:合著者": "manual", "group:新社团": "manual",
	})
	b := checkLocalBatchTags(t, s, p.Items[1].GID, map[string]string{
		"artist:画师": "local", "tag:单本标签": "manual", "artist:合著者": "manual", "group:新社团": "manual",
	})
	c := checkLocalBatchTags(t, s, p.Items[2].GID, map[string]string{"artist:画师": "local", "group:原社团": "local"})
	if a.Language != "ja" || a.Category != "Manga" || b.Title != second.Title || b.Language != "zh" ||
		b.Category != "Doujinshi" || c.Language != "" || c.Category != "" {
		t.Fatalf("追加只应补齐所选作品的空字段：%+v %+v %+v", a, b, c)
	}
	applyLocal(t, s, src, p, library.LocalChoice{Path: "B", Action: "reapply"})
	if d, err := s.Detail(b.GID); err != nil || d.Language != b.Language || d.Category != b.Category || !slices.Equal(d.Tags, b.Tags) {
		t.Fatalf("重用规则覆盖了导入时的批量修正：%+v %v", d, err)
	}
}

func TestLocalBatchTagsReplaceAndRestoreExcludedArtist(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "原作者", Group: "原作者", Language: "ja"})
	localPage(t, src.Root, "春", "春")
	gid := groupedLocalBook(t, s, src, "春")
	if _, err := s.SaveManga(gid, library.MangaEdit{Category: new("Manga"), OriginalTags: []library.TagKey{},
		Tags: []library.TagKey{{Namespace: "artist", Name: "手动作者"}, {Namespace: "tag", Name: "保留"}}}); err != nil {
		t.Fatal(err)
	}
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	reapply := func(batch ...library.BatchTagEdit) {
		t.Helper()
		applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "reapply", Batch: batch})
	}
	reapply(library.BatchTagEdit{Replace: true, Language: "zh", Category: "Doujinshi",
		Tags: []library.TagKey{{Namespace: "artist", Name: "甲"}, {Namespace: "artist", Name: "乙"}}})
	want := map[string]string{"group:原作者": "local", "tag:保留": "manual", "artist:甲": "manual", "artist:乙": "manual"}
	d := checkLocalBatchTags(t, s, gid, want)
	if d.Language != "zh" || d.Category != "Doujinshi" || d.Status != "organized" || d.PackedPath != packed.Path || d.TargetFolder != "精选" {
		t.Fatalf("替换应更新资料并保留分组和旧包路径：%+v", d)
	}
	reapply()
	if d := checkLocalBatchTags(t, s, gid, want); d.Language != "zh" || d.Category != "Doujinshi" {
		t.Fatalf("重用规则覆盖了批量替换的字段：%+v", d)
	}

	old := library.TagKey{Namespace: "artist", Name: "原作者"}
	reapply(library.BatchTagEdit{Tags: []library.TagKey{old}})
	want["artist:原作者"] = "manual"
	checkLocalBatchTags(t, s, gid, want)
	if _, err := s.SetTagManual(gid, old, false); err != nil {
		t.Fatal(err)
	}
	reapply()
	want["artist:原作者"] = "local"
	checkLocalBatchTags(t, s, gid, want)
}

func TestLocalBatchTagsRejectBlankNameAndRollBack(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "画师"})
	localPage(t, src.Root, "春", "春")
	localPage(t, src.Root, "秋", "秋")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "import"})
	p := localPreview(t, s, src)
	add := library.BatchTagEdit{Tags: []library.TagKey{{Namespace: "artist", Name: "合著者"}}}
	invalid := library.BatchTagEdit{Replace: true, Tags: []library.TagKey{{Namespace: "artist", Name: " "}}}
	choices := []library.LocalChoice{
		{Path: "秋", Action: "import", Batch: []library.BatchTagEdit{add}},
		{Path: "春", Action: "reapply", Batch: []library.BatchTagEdit{invalid}},
	}
	if err := s.ApplyLocal(src.ID, p.Token, choices); err == nil {
		t.Fatal("允许用空白作者名清空标签")
	}
	if page, err := s.List(1); err != nil || page.Total != 1 {
		t.Fatalf("未回滚前一本的导入：%+v %v", page, err)
	}
	checkLocalBatchTags(t, s, p.Items[0].GID, map[string]string{"artist:画师": "local"})
	if defs, err := s.SearchTags("合著者", "artist", 1); err != nil || len(defs) != 0 {
		t.Fatalf("未回滚新增词条：%+v %v", defs, err)
	}
}
