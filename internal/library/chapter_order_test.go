package library

import (
	"slices"
	"testing"
)

func TestKavitaChapterRanks(t *testing.T) {
	for _, tc := range []struct {
		labels []string
		ranks  []int
	}{
		{[]string{"15.UH", "16", "15", "15.BEY", "15.05"}, []int{3, 4, 0, 2, 1}},
		{[]string{"4-6", "4", "5", "4.05"}, []int{2, 0, 3, 1}},
		{[]string{"１０", "２-３", "EX-10", "EX-2", "1.2", "1.3a", "1.11"}, []int{4, 3, 5, 6, 1, 2, 0}},
		{[]string{"1.5", "４．２－１．１", "1", "0", ""}, []int{4, 3, 2, 1, 0}},
		{[]string{"15", "15", "15.HU", "15.15"}, []int{0, 0, 3, 2}},
		{[]string{"15", "15.HU", "15.HU", "15.UH", "15.25"}, []int{0, 1, 1, 4, 3}},
		{[]string{"15.5 (B Story)", "15.5 (A Story)", "15.5"}, []int{2, 1, 0}},
		{[]string{"15", "15.05", "15", "15.0"}, []int{0, 3, 0, 0}},
		{[]string{"1,000", "2", "1_2", "(4)", "1,5"}, []int{1, 4, 2, 0, 3}},
		{[]string{"SP10", "SP2", "SP02", "17", "EX-10", "sp3"}, []int{5, 2, 2, 0, 1, 4}},
		{[]string{"NaN", "Infinity", "-1", "0", ""}, []int{4, 3, 1, 2, 0}},
	} {
		var keys []chapterKey
		for _, label := range tc.labels {
			keys = append(keys, newChapterKey(label, false, ""))
		}
		if got := chapterRanks(keys); !slices.Equal(got, tc.ranks) {
			t.Errorf("%q = %v, want %v", tc.labels, got, tc.ranks)
		}
	}
}

func TestKavitaSpecialVolume(t *testing.T) {
	plain := newChapterKey("20", false, "")
	two := newChapterKey("", true, "插曲2")
	ten := newChapterKey("", true, "插曲10")
	if got := chapterRanks([]chapterKey{ten, plain, two}); !slices.Equal(got, []int{2, 0, 1}) {
		t.Fatalf("未编号特典应按自然文件名排序，得到 %v", got)
	}
	keys := []chapterKey{newChapterKey("12", true, "尾声"), two, plain, newChapterKey("３", true, "附录"), ten, newChapterKey("", true, "SP02 花絮")}
	if got := chapterRanks(keys); !slices.Equal(got, []int{5, 1, 0, 4, 1, 3}) {
		t.Fatalf("有编号时仅按 SP 数值排序，未编号并列，得到 %v", got)
	}
	keys = []chapterKey{newChapterKey("16777217", true, "A"), newChapterKey("16777216", true, "Z")}
	if got := chapterRanks(keys); !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("特典编号精度丢失 %v", got)
	}
}

func TestKavitaUnnumberedMarkerUsesPackedTitle(t *testing.T) {
	keys := []chapterKey{
		memberChapterKey("X", "", false, "SP０２ B", "普通", ""),
		memberChapterKey("X", "", false, "卷一", "SP03 C", ""),
		memberChapterKey("X", "1", true, "尾声", "", ""),
	}
	if got := chapterRanks(keys); !slices.Equal(got, []int{2, 0, 1}) {
		t.Fatalf("未编号正篇打包以标题作文件名，得到 %v", got)
	}
}

func TestKavitaMarkerFromSanitizedTitle(t *testing.T) {
	keys := []chapterKey{newChapterKey("", false, "SP00:Z"), newChapterKey("", false, "SP00?A")}
	if got := chapterRanks(keys); !slices.Equal(got, []int{1, 0}) {
		t.Fatal(got)
	}
	keys = []chapterKey{newChapterKey("SP00:Z", false, ""), newChapterKey("SP00?A", false, "")}
	if got := chapterRanks(keys); !slices.Equal(got, []int{1, 0}) {
		t.Fatal(got)
	}
	keys = []chapterKey{newChapterKey("2", true, "A"), newChapterKey("", true, "SP１０ B"), newChapterKey("", false, "SP２ C")}
	if got := chapterRanks(keys); !slices.Equal(got, []int{0, 2, 0}) {
		t.Fatal(got)
	}
}
