package library_test

import (
	"slices"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestBatchSetTagsAppendsOnlyMissingTagsToSelectedBooks(t *testing.T) {
	s, _ := editSample(t, groupingSamples)
	artist := library.TagKey{Namespace: "artist", Name: "artist1"}
	edit := library.BatchTagEdit{Tags: []library.TagKey{artist, artist}}
	gids := []string{"ehv:1", "ehv:6", "ehv:6"}
	before, err := s.Detail("ehv:1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{1, 0} {
		if n, err := s.BatchSetTags(gids, edit); err != nil || n != want {
			t.Fatalf("追加影响 %d 本，预期 %d 本：%v", n, want, err)
		}
	}
	edit.Replace = true
	if n, err := s.BatchSetTags([]string{"ehv:1"}, edit); err != nil || n != 0 {
		t.Fatalf("同键替换应跳过：%d %v", n, err)
	}
	if d, err := s.Detail("ehv:1"); err != nil || !slices.Equal(d.Tags, before.Tags) || d.Status != "packed" {
		t.Fatalf("已有自动标签应保留来源和已入库状态：%+v %v", d, err)
	}
	if d, err := s.Detail("ehv:6"); err != nil || len(d.Tags) != 2 || d.Tags[0].Name != "artist2" ||
		d.Tags[1].Name != artist.Name || d.Tags[1].DisplayName != "画师" || d.Tags[1].Origin != "manual" || d.TargetFolder != "旧分组" {
		t.Fatalf("未保留原作者或复用译名：%+v %v", d, err)
	}
	if d, err := s.Detail("ehv:3"); err != nil || len(d.Tags) != 1 || d.Tags[0].Namespace != "cosplayer" {
		t.Fatalf("影响了未选漫画：%+v %v", d, err)
	}
}

func TestBatchSetTagsReplacesOnlyRequestedNamespaces(t *testing.T) {
	s, _ := editSample(t, groupingSamples)
	tags := []library.TagKey{
		{Namespace: "artist", Name: "circle"},
		{Namespace: "artist", Name: "artist2"},
		{Namespace: "tag", Name: "新标签"},
	}
	edit := library.BatchTagEdit{Tags: tags, Replace: true}
	for _, want := range []int{2, 0} {
		if n, err := s.BatchSetTags([]string{"ehv:1", "ehv:2"}, edit); err != nil || n != want {
			t.Fatalf("替换影响 %d 本，预期 %d 本：%v", n, want, err)
		}
	}
	d, err := s.Detail("ehv:1")
	if err != nil || d.Status != "organized" || d.PackedPath != "作者/原件.cbz" || d.TargetFolder != "作者" ||
		len(d.Tags) != 4 || d.Tags[0].ID != 9 || d.Tags[0].Namespace != "group" {
		t.Fatalf("应保留同名社团、目标分组和旧路径，退回待重打：%+v %v", d, err)
	}
	for i, key := range tags {
		if tag := d.Tags[i+1]; tag.Namespace != key.Namespace || tag.Name != key.Name || tag.Origin != "manual" {
			t.Errorf("新标签的顺序或来源错误：%+v", d.Tags)
		}
	}
	if d, err := s.Detail("ehv:2"); err != nil || d.Status != "pending" || len(d.Tags) != 4 ||
		d.Tags[1].Name != "artist2" || d.Tags[2].Name != "circle" || d.Tags[3].Namespace != "tag" {
		t.Fatalf("替换应移除未指定的手动作者并保留原有关联顺序：%+v %v", d, err)
	}
}

func TestBatchSetTagsFillsOrReplacesLanguageAndCategoryIndependently(t *testing.T) {
	s, _ := editSample(t, groupingSamples+`
UPDATE manga SET category='Manga' WHERE gid='ehv:2';`)
	gids := []string{"ehv:1", "ehv:2"}
	before, err := s.Detail("ehv:1")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		edit          library.BatchTagEdit
		changed       int
		first, second [2]string
		status        string
	}{
		{library.BatchTagEdit{Language: " en "}, 1, [2]string{"JA", ""}, [2]string{"en", "Manga"}, "packed"},
		{library.BatchTagEdit{Language: " japanese ", Category: " ", Replace: true}, 2, [2]string{"japanese", ""}, [2]string{"japanese", "Manga"}, "packed"},
		{library.BatchTagEdit{Category: " Misc "}, 1, [2]string{"japanese", "Misc"}, [2]string{"japanese", "Manga"}, "organized"},
		{library.BatchTagEdit{Language: "  ", Category: "Misc", Replace: true}, 1, [2]string{"japanese", "Misc"}, [2]string{"japanese", "Misc"}, "organized"},
		{library.BatchTagEdit{Language: "en", Category: "Manga"}, 0, [2]string{"japanese", "Misc"}, [2]string{"japanese", "Misc"}, "organized"},
	} {
		if n, err := s.BatchSetTags(gids, tc.edit); err != nil || n != tc.changed {
			t.Fatalf("%+v 影响 %d 本，预期 %d 本：%v", tc.edit, n, tc.changed, err)
		}
		d, err := s.Detail("ehv:1")
		if err != nil || d.Language != tc.first[0] || d.Category != tc.first[1] ||
			d.Status != tc.status || d.PackedPath != before.PackedPath || !slices.Equal(d.Tags, before.Tags) {
			t.Fatalf("%+v 写入后首本状态或资料错误：%+v %v", tc.edit, d, err)
		}
		if d, err := s.Detail("ehv:2"); err != nil || d.Language != tc.second[0] || d.Category != tc.second[1] || d.Status != "pending" {
			t.Fatalf("%+v 写入后第二本状态或资料错误：%+v %v", tc.edit, d, err)
		}
	}
}

func TestBatchSetTagsAcrossSourcesPreservesLocalCorrections(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "原作者", Group: "社团", Language: "ja"})
	localPage(t, src.Root, "春", "春")
	gid := groupedLocalBook(t, s, src, "春")
	localPage(t, s.Settings().Download, "42-夏", "夏")
	scan(t, s)
	edit := library.BatchTagEdit{Replace: true, Tags: []library.TagKey{{Namespace: "artist", Name: "新作者"}}, Language: "zh", Category: "Manga"}
	if n, err := s.BatchSetTags([]string{gid, "ehv:42"}, edit); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if d, err := s.Detail("ehv:42"); err != nil || d.Language != "zh" || d.Category != "Manga" ||
		len(d.Tags) != 1 || d.Tags[0].Name != "新作者" || d.Tags[0].Origin != "manual" {
		t.Fatalf("混合选择遗漏了 EhViewer 漫画：%+v %v", d, err)
	}
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "春", Action: "reapply"})
	if d, err := s.Detail(gid); err != nil || d.TargetFolder != "精选" || d.Language != "zh" || d.Category != "Manga" || len(d.Tags) != 2 ||
		d.Tags[0].Name != "社团" || d.Tags[0].Origin != "local" || d.Tags[1].Name != "新作者" || d.Tags[1].Origin != "manual" {
		t.Fatalf("重用规则覆盖了批量修正：%+v %v", d, err)
	}
}

func TestBatchSetTagsRejectsInvalidInputAndRollsBack(t *testing.T) {
	s, _ := editSample(t, groupingSamples)
	gids := []string{"ehv:1"}
	tags := []library.TagKey{{Namespace: "artist", Name: "新作者"}}
	before, err := s.Detail("ehv:1")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		gids []string
		edit library.BatchTagEdit
	}{
		{nil, library.BatchTagEdit{Tags: tags}},
		{gids, library.BatchTagEdit{Replace: true, Language: " ", Category: " "}},
		{gids, library.BatchTagEdit{Tags: []library.TagKey{{Namespace: " ", Name: "甲"}}}},
		{gids, library.BatchTagEdit{Tags: []library.TagKey{{Namespace: "artist", Name: " "}}, Category: "Manga"}},
		{[]string{"ehv:1", "ehv:404"}, library.BatchTagEdit{Tags: tags, Replace: true, Language: "en", Category: "Manga"}},
	} {
		if n, err := s.BatchSetTags(tc.gids, tc.edit); err == nil || n != 0 {
			t.Errorf("接受了无效输入或返回未提交的计数：%+v %d %v", tc, n, err)
		}
	}
	if d, err := s.Detail("ehv:1"); err != nil || !slices.Equal(d.Tags, before.Tags) || d.Status != "packed" || d.Language != before.Language || d.Category != before.Category {
		t.Fatalf("未回滚已修改的漫画：%+v %v", d, err)
	}
	if defs, err := s.SearchTags("新作者", "artist", 1); err != nil || len(defs) != 0 {
		t.Fatalf("未回滚已创建的词条：%+v %v", defs, err)
	}
}
