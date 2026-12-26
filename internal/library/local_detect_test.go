package library_test

import (
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestLocalSeriesUsesOriginalHintsOnlyOnConfirmation(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Folder: "作者"})
	series, err := s.CreateSeries(library.NewSeries{Name: "四季", TargetFolder: "作者"})
	if err != nil {
		t.Fatal(err)
	}
	var gids []string
	for _, book := range []struct{ file, number string }{
		{"错名 Ch.09.zip", "02-03"},
		{"春.zip", "04"},
		{"番外.zip", "SP02"},
	} {
		description := "<ComicInfo><Series>四季</Series><Number>" + book.number + "</Number></ComicInfo>"
		writeLegacy(t, filepath.Join(src.Root, book.file), oldEntry{"01.jpg", book.file, 0}, oldEntry{"ComicInfo.xml", description, 0})
		applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: book.file, Action: "import"})
		for _, c := range localPreview(t, s, src).Items {
			if c.Item.Path == book.file {
				gids = append(gids, c.GID)
				if err := s.Organize(c.GID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	p, err := s.DetectSeries(gids)
	if err != nil || len(p.Groups) != 1 || p.Groups[0].Name != "四季" || len(p.Groups[0].Members) != 3 || len(p.Groups[0].Candidates) != 1 || p.Groups[0].Candidates[0].ID != series {
		t.Fatal(p, err)
	}
	for i, want := range []string{"2-3", "4", "2"} {
		m := p.Groups[0].Members[i]
		if m.GID != gids[i] || m.Chapter != want || m.IsSpecial != (i == 2) {
			t.Fatal(m)
		}
		if d, err := s.Detail(gids[i]); err != nil || d.IsSpecial || len(d.Series) != 0 {
			t.Fatal("预览改写了正式成员关系", d, err)
		}
	}
	if r, err := s.ApplyDetectedSeries(gids, p.Token, []library.SeriesChoice{{ExistingID: series}}); err != nil || r.Linked != 3 {
		t.Fatal(r, err)
	}
	s = desktop(t, filepath.Dir(s.Settings().Database))
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	if d, err := s.Detail(gids[2]); err != nil || !d.IsSpecial || len(d.Series) != 1 || d.Series[0].Label != "SP02" {
		t.Fatal(d, err)
	}
	for _, c := range localPreview(t, s, src).Items {
		if c.Current == nil || c.Current.Series != "四季" || c.Current.Number != c.Item.Metadata.Number {
			t.Fatal("正式成员关系覆盖了原始线索", c)
		}
	}
}

func TestLocalSeriesRecognizesVolumesChaptersAndSpecials(t *testing.T) {
	s, src := newLocalSource(t)
	cases := []struct {
		path, series, number, volume, name, chapter string
		special                                     bool
	}{
		{"四季 Ch.03", "", "", "", "四季", "3", false},
		{"四季 1.2", "", "", "", "四季", "1.2", false},
		{"四季 Vol.03", "", "", "", "四季", "3", false},
		{"四季 Vol.02 Ch.03", "", "", "", "四季 Vol.02", "3", false},
		{"四季 Ch.02-03", "", "", "", "四季", "2-3", false},
		{"四季 Ch.07-08 (第 2 版)", "", "", "", "四季", "7-8", false},
		{"四季 第 9 章 [ver. 2.0]", "", "", "", "四季", "9", false},
		{"四季 第 2 版", "四季", "4-5", "2", "四季 Vol.02", "4-5", false},
		{"四季 SP02", "", "", "", "四季", "2", true},
		{"四季 Ch.06", "四季", "", "1", "四季", "6", false},
		{"秋", "四季", "", "1", "四季", "1", false},
		{"春", "四季", "", "03", "四季", "3", false},
		{"夏", "四季", "03", "2", "四季 Vol.02", "3", false},
		{"四季/Ch.05", "", "", "", "四季", "5", false},
		{"冬/01", "四季", "", "", "四季", "1", false},
		{"四季/特典 3", "", "", "", "四季", "3", true},
	}
	var choices []library.LocalChoice
	for _, c := range cases {
		localPage(t, src.Root, c.path, c.path)
		choices = append(choices, library.LocalChoice{Path: c.path, Action: "import", Metadata: &local.Metadata{Title: filepath.Base(c.path), Series: c.series, Number: c.number, Volume: c.volume}})
	}
	applyLocal(t, s, src, localPreview(t, s, src), choices...)
	byPath := map[string]string{}
	var gids []string
	for _, c := range localPreview(t, s, src).Items {
		byPath[c.Item.Path] = c.GID
		gids = append(gids, c.GID)
	}
	p, err := s.DetectSeries(gids)
	if err != nil || len(p.Groups) != 2 || len(p.Singles) != 0 {
		t.Fatal(p, err)
	}
	for _, c := range cases {
		found := false
		for _, group := range p.Groups {
			for _, m := range group.Members {
				if m.GID == byPath[c.path] {
					found = true
					if group.Name != c.name || m.Chapter != c.chapter || m.IsSpecial != c.special {
						t.Errorf("%s 分到了 %s: %+v", c.path, group.Name, m)
					}
				}
			}
		}
		if !found {
			t.Error("未识别", c.path)
		}
	}
}

func TestLocalSeriesKeepsDatesVersionsAndDefaultVolumeIndependent(t *testing.T) {
	s, src := newLocalSource(t)
	if _, err := s.CreateSeries(library.NewSeries{Name: "四季"}); err != nil {
		t.Fatal(err)
	}
	var choices []library.LocalChoice
	for _, title := range []string{
		"四季 2026-04-01", "四季 2026.05.01", "四季 20250401", "四季 2026", "四季 12月26日",
		"四季 ２０２６年１２月２６日", "四季 ２０２６-１２-２６", "四季　１２月２６日",
		"四季 ver. 1.2", "四季 v2", "四季 版本 2", "四季 1.2版", "四季 ２版", "四季 单行本",
		"四季 第 2 版", "四季 第2 版", "四季 （版本 2）", "四季 [ver. 2.0]", "四季 初版 2.0",
		"四季 (第 2 版)", "四季 12-26-2026", "四季 26-12-2026",
	} {
		localPage(t, src.Root, title, title)
		// ComicInfo for a standalone book can repeat the title as its series.
		choices = append(choices, library.LocalChoice{Path: title, Action: "import", Metadata: &local.Metadata{Title: title, Series: title, Volume: "1"}})
	}
	applyLocal(t, s, src, localPreview(t, s, src), choices...)
	var gids []string
	for _, c := range localPreview(t, s, src).Items {
		gids = append(gids, c.GID)
	}
	p, err := s.DetectSeries(gids)
	if err != nil || len(p.Groups) != 0 || len(p.Singles) != len(gids) {
		t.Fatal(p, err)
	}
	for _, m := range p.Singles {
		if m.Chapter != "" {
			t.Errorf("把独立作品误识别为章节: %+v", m)
		}
	}
}

func TestLocalSeriesPreservesDistinctVolumeWhenChoosingAnAmbiguousSeries(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Folder: "作者"})
	var ids []int
	for _, candidate := range []library.NewSeries{{Name: "四季", TargetFolder: "作者"}, {Name: "四季 外传", TargetFolder: "作者"}, {Name: "四季", TargetFolder: "社团"}} {
		id, err := s.CreateSeries(candidate)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	var choices []library.LocalChoice
	for _, title := range []string{"四季 Ch.04", "四季 Vol.02 Ch.03", "四季 SP02"} {
		localPage(t, src.Root, title, title)
		choices = append(choices, library.LocalChoice{Path: title, Action: "import"})
	}
	applyLocal(t, s, src, localPreview(t, s, src), choices...)
	var gids []string
	for _, c := range localPreview(t, s, src).Items {
		gids = append(gids, c.GID)
		if err := s.Organize(c.GID); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.DetectSeries(gids)
	if err != nil || len(p.Groups) != 2 {
		t.Fatal(p, err)
	}
	var decisions []library.SeriesChoice
	var index int
	for i, g := range p.Groups {
		switch g.Name {
		case "四季":
			if len(g.Members) != 2 || len(g.Candidates) != 2 || g.Candidates[0].ID != ids[0] || g.Candidates[1].ID != ids[1] {
				t.Fatal(g)
			}
			index = i
		case "四季 Vol.02":
			if len(g.Members) != 1 || g.Members[0].Chapter != "3" || len(g.Candidates) != 0 {
				t.Fatal(g)
			}
		default:
			t.Fatal(g)
		}
		decisions = append(decisions, library.SeriesChoice{NewName: g.Name})
	}
	if _, err := s.ApplyDetectedSeries(gids, p.Token, decisions); err == nil {
		t.Fatal("歧义未处理仍能确认")
	}
	decisions[index] = library.SeriesChoice{ExistingID: ids[1]}
	if result, err := s.ApplyDetectedSeries(gids, p.Token, decisions); err != nil || result.Created != 1 || result.Linked != 3 {
		t.Fatal(result, err)
	}
}

func TestLocalSeriesMatchesChaptersOnlyToTheirOwnVolume(t *testing.T) {
	for _, tc := range []struct {
		title      string
		candidates int
	}{
		{"四季 Vol.03", 0},
		{"四季 Vol.12 Ch.03", 1},
		{"四季 Vol.120 Ch.03", 0},
	} {
		t.Run(tc.title, func(t *testing.T) {
			s, src := newLocalSource(t)
			localPage(t, src.Root, tc.title, "春")
			gid := groupedLocalBook(t, s, src, tc.title)
			if _, err := s.CreateSeries(library.NewSeries{Name: "四季 Vol.12", TargetFolder: "精选"}); err != nil {
				t.Fatal(err)
			}
			p, err := s.DetectSeries([]string{gid})
			if err != nil || len(p.Groups) != 1 || len(p.Groups[0].Candidates) != tc.candidates {
				t.Fatal(p, err)
			}
		})
	}
}

func TestLocalSeriesKeepsEhViewerChapterSeparateFromVolume(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, s.Settings().Download, "42-四季 Ch.01", "春")
	scan(t, s)
	var choices []library.LocalChoice
	for _, title := range []string{"四季 Vol.02 Ch.01", "四季 Vol.02 Ch.02"} {
		localPage(t, src.Root, title, title)
		choices = append(choices, library.LocalChoice{Path: title, Action: "import"})
	}
	applyLocal(t, s, src, localPreview(t, s, src), choices...)
	gids := []string{"ehv:42"}
	for _, c := range localPreview(t, s, src).Items {
		gids = append(gids, c.GID)
	}
	for _, gid := range gids {
		if err := s.MoveManga(gid, library.MangaMove{TargetFolder: new("作者")}); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.CreateSeries(library.NewSeries{Name: "四季", TargetFolder: "作者"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.DetectSeries(gids)
	if err != nil || len(p.Groups) != 2 {
		t.Fatal(p, err)
	}
	main, volume := p.Groups[0], p.Groups[1]
	if main.Name != "四季" || len(main.Members) != 1 || main.Members[0].GID != "ehv:42" ||
		len(main.Candidates) != 1 || main.Candidates[0].ID != id {
		t.Fatal("EhViewer 章节应保留原系列候选", main)
	}
	if volume.Name != "四季 Vol.02" || len(volume.Members) != 2 || len(volume.Candidates) != 0 {
		t.Fatal("卷内章节应独立成组", volume)
	}
}

func TestLocalSeriesFillsMissingHintsFromPathAndRechecksBeforeApplying(t *testing.T) {
	s, src := newLocalSource(t)
	const rel = "四季/SP02.zip"
	file := filepath.Join(src.Root, rel)
	write := func(number string) {
		writeLegacy(t, file, oldEntry{"01.jpg", "特别篇", 0}, oldEntry{"ComicInfo.xml", "<ComicInfo><Title>后日谈</Title><Number>" + number + "</Number></ComicInfo>", 0})
	}
	write("02")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: rel, Action: "import"})
	gids := []string{localPreview(t, s, src).Items[0].GID}
	p, err := s.DetectSeries(gids)
	if err != nil || len(p.Groups) != 1 || p.Groups[0].Name != "四季" || !p.Groups[0].Members[0].IsSpecial || p.Groups[0].Members[0].Chapter != "2" {
		t.Fatal(p, err)
	}
	write("03")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: rel, Action: "reapply"})
	if _, err := s.ApplyDetectedSeries(gids, p.Token, []library.SeriesChoice{{NewName: "四季"}}); err == nil {
		t.Fatal("接受了线索变更前的预览")
	}
}

func TestLocalSeriesPacksOriginalRangeDespiteSpecialFilename(t *testing.T) {
	s, src := newLocalSource(t)
	const rel = "SP02.zip"
	writeLegacy(t, filepath.Join(src.Root, rel), oldEntry{"1.jpg", "图", 0},
		oldEntry{"ComicInfo.xml", "<ComicInfo><Series>四季</Series><Number>2-3</Number></ComicInfo>", 0})
	gids := []string{groupedLocalBook(t, s, src, rel)}
	p, err := s.DetectSeries(gids)
	if err != nil || len(p.Groups) != 1 || p.Groups[0].Name != "四季" || len(p.Groups[0].Members) != 1 {
		t.Fatal(p, err)
	}
	if member := p.Groups[0].Members[0]; member.Chapter != "2-3" || member.IsSpecial {
		t.Errorf("原始范围应保留为普通章节：%+v", member)
	}
	if _, err := s.ApplyDetectedSeries(gids, p.Token, []library.SeriesChoice{{NewName: "四季"}}); err != nil {
		t.Fatal(err)
	}
	if packed, err := s.Pack(gids[0]); err != nil || packed.Path != "精选/四季/2-3.cbz" {
		t.Fatal(packed, err)
	}
}

func TestLocalSeriesDoesNotRepeatVolumeFromDirectory(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Children: "series"})
	const rel = "四季 Vol.02/春.zip"
	writeLegacy(t, filepath.Join(src.Root, rel), oldEntry{"1.jpg", "图", 0},
		oldEntry{"ComicInfo.xml", "<ComicInfo><Volume>2</Volume><Number>3</Number></ComicInfo>", 0})
	gid := groupedLocalBook(t, s, src, rel)
	p, err := s.DetectSeries([]string{gid})
	if err != nil || len(p.Groups) != 1 || p.Groups[0].Name != "四季 Vol.02" ||
		len(p.Groups[0].Members) != 1 || p.Groups[0].Members[0].Chapter != "3" {
		t.Fatal(p, err)
	}
}
