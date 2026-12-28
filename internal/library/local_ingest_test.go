package library_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestLocalPreviewSeparatesParentCoverAndChildPages(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "四季", "春"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"四季/封面.jpg", "四季/春/1.jpg", "四季/春/2.png", "四季/春/.3.png", "四季/春/说明.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := scanLibrary(t, library.Paths{Database: filepath.Join(t.TempDir(), "work.db")})
	src, err := s.SaveLocalSource(local.Source{Name: "漫画", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewLocal(src.ID)
	if err != nil || len(preview.Items) != 2 {
		t.Fatal(preview, err)
	}
	for _, candidate := range preview.Items {
		item := candidate.Item
		switch item.Path {
		case "四季":
			if !item.Mixed || item.Pages != 1 {
				t.Errorf("封面应等待选择：%+v", item)
			}
		case "四季/春":
			if item.Mixed || item.Pages != 2 || item.Metadata.Title != "春" {
				t.Errorf("子目录：%+v", item)
			}
		default:
			t.Errorf("额外候选：%+v", item)
		}
	}
}

func TestLocalPreviewReadsOrderedImagesOnly(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "四季", "春.ZIP")
	writeLegacy(t, archive, oldEntry{"章10/1.jpg", "末", zip.Store}, oldEntry{"章2/2.png", "中", zip.Deflate}, oldEntry{"1.jpg", "首", zip.Store}, oldEntry{"__MACOSX/1.jpg", "元数据", zip.Store}, oldEntry{"讲解/目录.zip", "嵌套", zip.Store}, oldEntry{".hidden/p.jpg", "隐藏", zip.Store}, oldEntry{"说明.txt", "附件", zip.Store})
	writeLegacy(t, filepath.Join(root, "说明.zip"), oldEntry{"readme.txt", "说明", zip.Store})
	if err := os.WriteFile(filepath.Join(root, "四季", "封面.gif"), []byte("封面"), 0600); err != nil {
		t.Fatal(err)
	}
	s := scanLibrary(t, library.Paths{Database: filepath.Join(t.TempDir(), "work.db")})
	src, err := s.SaveLocalSource(local.Source{Name: "测试", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	read := func() local.Item {
		t.Helper()
		preview, err := s.PreviewLocal(src.ID)
		if err != nil || len(preview.Items) != 2 {
			t.Fatal(preview, err)
		}
		var book local.Item
		for _, c := range preview.Items {
			if !c.Item.Mixed {
				t.Errorf("混放时应等待选择：%+v", c.Item)
			}
			if c.Item.Kind == "zip" {
				book = c.Item
			}
		}
		if book.Path != "四季/春.ZIP" || book.Pages != 3 || book.Metadata.Title != "春" {
			t.Fatalf("ZIP 预览：%+v", book)
		}
		return book
	}
	book := read()
	writeLegacy(t, archive, oldEntry{"1.jpg", "首", zip.Deflate}, oldEntry{"章2/2.png", "中", zip.Store}, oldEntry{"章10/1.jpg", "末", zip.Store})
	if got := read(); got.Hash == "" || got.Hash != book.Hash {
		t.Fatalf("仅改变压缩、条目存储顺序和附件被误判换图：%+v", got)
	}
	writeLegacy(t, archive, oldEntry{"1.jpg", "首", zip.Store}, oldEntry{"章2/2.png", "末", zip.Store}, oldEntry{"章10/1.jpg", "中", zip.Store})
	if got := read(); got.Hash == book.Hash {
		t.Fatal("页序变化未识别")
	}
}

func TestLocalPreviewMergesImagesAndKeepsRulesScoped(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"四季/封面.jpg", "四季/春/1.jpg", "四季/夏/1.jpg", "四季/忽略/1.jpg", "四季/压缩/1.jpg", "其他/单篇/1.jpg"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"春", "忽略", "压缩"} {
		writeLegacy(t, filepath.Join(root, "四季", dir, "单本.zip"), oldEntry{"page.png", dir, zip.Store})
	}
	s := scanLibrary(t, library.Paths{Database: filepath.Join(t.TempDir(), "work.db")})
	src, err := s.SaveLocalSource(local.Source{Name: "测试", Root: root, Rules: []local.Rule{
		{Path: ".", Artist: "作者", Group: "社团", Children: "series", Language: "zh", Folder: "推荐"},
		{Path: "四季", Merge: true, Language: "ja"},
		{Path: "四季/春", Mode: "images"},
		{Path: "四季/忽略", Mode: "ignore"},
		{Path: "四季/压缩", Mode: "zip", Artist: "-"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewLocal(src.ID)
	if err != nil || len(preview.Items) != 3 {
		t.Fatal(preview, err)
	}
	for _, c := range preview.Items {
		item, m := c.Item, c.Item.Metadata
		if m.Folder != "推荐" || !slices.Contains(m.Tags, local.Tag{Namespace: "group", Name: "社团"}) {
			t.Errorf("逐项继承失败：%+v", item)
		}
		switch item.Path {
		case "四季":
			if item.Pages != 3 || item.Kind != "merge" || m.Series != "四季" || m.Language != "ja" {
				t.Errorf("合并失败：%+v", item)
			}
		case "四季/压缩/单本.zip":
			if m.Series != "四季" || m.Language != "ja" || slices.Contains(m.Tags, local.Tag{Namespace: "artist", Name: "作者"}) {
				t.Errorf("规则覆盖失败：%+v", item)
			}
		case "其他/单篇":
			if m.Series != "其他" || m.Language != "zh" {
				t.Errorf("仅直接子目录应用含义：%+v", item)
			}
		default:
			t.Errorf("额外候选：%+v", item)
		}
	}
}

func TestLocalPreviewUsesComicInfoWithPerFieldFallback(t *testing.T) {
	root := t.TempDir()
	const description = "\ufeff" + `<?xml version="1.0" encoding="utf-8"?>
<ComicInfo><Gid>ehv:42</Gid><Title>原作</Title><Series>册名</Series><Volume>02</Volume><Number>3-4</Number>
<Writer>甲, 乙</Writer><Penciller>甲, 丙</Penciller><Characters>丁</Characters>
<Tags>译名(artist:甲), female:标签, 自定义</Tags><Genre>Manga, Fantasy</Genre>
<LanguageISO>ja</LanguageISO><Notes>备注</Notes><Summary>简介</Summary><Web>https://example.org/</Web></ComicInfo>`
	writeLegacy(t, filepath.Join(root, "漫画.zip"), oldEntry{"包装/comicINFO.XML", description, zip.Deflate}, oldEntry{"包装/1.jpg", "页面", zip.Store})
	for _, name := range []string{"书/1.jpg", "书/ComicInfo.xml"} {
		if err := os.MkdirAll(filepath.Join(root, "书"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("<ComicInfo><Title>不完整"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := scanLibrary(t, library.Paths{Database: filepath.Join(t.TempDir(), "work.db")})
	src, err := s.SaveLocalSource(local.Source{Name: "测试", Root: root, Rules: []local.Rule{
		{Path: ".", Artist: "冲突", Group: "社团", Language: "zh", Series: "目录"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewLocal(src.ID)
	if err != nil || len(preview.Items) != 2 {
		t.Fatal(preview, err)
	}
	for _, c := range preview.Items {
		i, m := c.Item, c.Item.Metadata
		if len(i.Warnings) == 0 {
			t.Errorf("应提示冲突或无效 XML：%+v", i)
		}
		if i.Kind == "dir" {
			if m.Title != "书" || m.Series != "目录" || m.Language != "zh" {
				t.Errorf("损坏描述未回退：%+v", m)
			}
			continue
		}
		if m.Title != "原作" || m.Series != "册名" || m.Number != "3-4" || m.Volume != "02" || m.Category != "Manga" || m.Language != "ja" || m.URL != "https://example.org/" || !strings.Contains(m.Notes, "简介") || !strings.Contains(m.Notes, "备注") {
			t.Errorf("资料错误：%+v", m)
		}
		want := []local.Tag{{Namespace: "artist", Name: "甲"}, {Namespace: "artist", Name: "乙"}, {Namespace: "artist", Name: "丙"}, {Namespace: "character", Name: "丁"}, {Namespace: "group", Name: "社团"}, {Namespace: "female", Name: "标签"}, {Namespace: "tag", Name: "自定义"}, {Namespace: "tag", Name: "Fantasy"}}
		if len(m.Tags) != len(want) {
			t.Errorf("标签重复或缺失：%+v", m.Tags)
		}
		for _, tag := range want {
			if !slices.Contains(m.Tags, tag) {
				t.Errorf("缺少标签：%+v", tag)
			}
		}
	}
}

func TestLocalZipIgnoresDotComponentsWithoutAcceptingUnsafePaths(t *testing.T) {
	s, src := newLocalSource(t)
	legacyPacking(t, s)
	const rel = "卷.zip"
	file := filepath.Join(src.Root, rel)
	const xml = "<ComicInfo><Title>四季</Title></ComicInfo>"
	writeLegacy(t, file, oldEntry{"./包装/1.jpg", "壹", zip.Store}, oldEntry{"包装/./2.png", "贰", zip.Store},
		oldEntry{"./包装/ComicInfo.xml", xml, zip.Store}, oldEntry{"包装/../3.jpg", "上级", zip.Store},
		oldEntry{"/4.jpg", "绝对", zip.Store}, oldEntry{"C:/5.jpg", "盘符", zip.Store},
		oldEntry{"./.隐藏/6.jpg", "隐藏", zip.Store})
	p := localPreview(t, s, src)
	if len(p.Items) != 1 || p.Items[0].Item.Pages != 2 || p.Items[0].Item.Metadata.Title != "四季" {
		t.Fatal(p)
	}
	gid := groupedLocalBook(t, s, src, rel)
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	checkLocalCBZ(t, filepath.Join(s.Settings().Kavita, packed.Path), gid, oldEntry{"1.jpg", "壹", 0}, oldEntry{"2.png", "贰", 0})
	writeLegacy(t, file, oldEntry{"包装/1.jpg", "壹", zip.Deflate}, oldEntry{"包装/2.png", "贰", zip.Store},
		oldEntry{"包装/ComicInfo.xml", xml, zip.Store})
	if next := localPreview(t, s, src); len(next.Items) != 1 || next.Items[0].State != "same" || next.Items[0].GID != gid {
		t.Fatal(next)
	}
}

func TestLocalComicInfoKeepsNamesInTheirDedicatedFields(t *testing.T) {
	s, src := newLocalSource(t)
	const description = "<ComicInfo>" +
		"<Writer>Jane (edition: limited), Jane: Smith, 甲(artist:Jane), cosplayer:Echo</Writer>" +
		"<Penciller>Art: Table</Penciller><Teams>Studio: One, group:社团</Teams>" +
		"<Characters>雪 (series: Winter), 乙(character:雪)</Characters>" +
		"<Tags>female:标签, artist:Jane, cosplayer:Echo</Tags></ComicInfo>"
	writeLegacy(t, filepath.Join(src.Root, "书.zip"), oldEntry{"1.jpg", "图", 0}, oldEntry{"ComicInfo.xml", description, 0})
	p := localPreview(t, s, src)
	want := []local.Tag{
		{Namespace: "artist", Name: "Jane (edition: limited)"}, {Namespace: "artist", Name: "Jane: Smith"},
		{Namespace: "artist", Name: "Jane"}, {Namespace: "cosplayer", Name: "Echo"}, {Namespace: "artist", Name: "Art: Table"},
		{Namespace: "group", Name: "Studio: One"}, {Namespace: "group", Name: "社团"},
		{Namespace: "character", Name: "雪 (series: Winter)"}, {Namespace: "character", Name: "雪"},
		{Namespace: "female", Name: "标签"},
	}
	if len(p.Items) != 1 || !slices.Equal(p.Items[0].Item.Metadata.Tags, want) {
		t.Fatal(p)
	}
	gid := groupedLocalBook(t, s, src, "书.zip")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	data := readBytes(t, filepath.Join(s.Settings().Kavita, packed.Path))
	if err := os.WriteFile(filepath.Join(src.Root, "副本.zip"), data, 0600); err != nil {
		t.Fatal(err)
	}
	p = localPreview(t, s, src)
	if len(p.Items) != 2 {
		t.Fatal(p)
	}
	for _, c := range p.Items {
		tags := c.Item.Metadata.Tags
		if len(tags) != len(want) {
			t.Fatal(c.Item.Path, tags)
		}
		for _, tag := range want {
			if !slices.Contains(tags, tag) {
				t.Fatal(c.Item.Path, tag, tags)
			}
		}
	}
}

func TestLocalPreviewReadsOwnPackedTagsWithoutSplittingOrDuplicatingNames(t *testing.T) {
	s, src := newLocalSource(t, local.Rule{Path: ".", Artist: "Doe, Jane", Group: `Studio "2", West`})
	localPage(t, src.Root, "书", "图")
	gid := groupedLocalBook(t, s, src, "书")
	want := []local.Tag{
		{Namespace: "artist", Name: "Doe, Jane"},
		{Namespace: "group", Name: `Studio "2", West`},
		{Namespace: "character", Name: "Jane (edition: limited)"},
		{Namespace: "cosplayer", Name: "Echo、甲"},
		{Namespace: "tag", Name: `100%3A, "Jane" (artist:foo)`},
	}
	var keys []library.TagKey
	for _, tag := range want {
		keys = append(keys, library.TagKey{Namespace: tag.Namespace, Name: tag.Name})
	}
	if _, err := s.SaveManga(gid, library.MangaEdit{Tags: keys}); err != nil {
		t.Fatal(err)
	}
	defs, err := s.TagDefinitions("artist")
	if err != nil || len(defs) != 1 {
		t.Fatal(defs, err)
	}
	display := `译名:简, "珍"`
	if _, err := s.UpdateTagDefinition(defs[0].ID, &display); err != nil {
		t.Fatal(err)
	}
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	data := readBytes(t, filepath.Join(s.Settings().Kavita, packed.Path))
	if err := os.WriteFile(filepath.Join(src.Root, "副本.zip"), data, 0600); err != nil {
		t.Fatal(err)
	}
	p := localPreview(t, s, src)
	if len(p.Items) != 2 || p.Items[1].Item.Path != "副本.zip" || p.Items[1].State != "duplicate" ||
		p.Items[1].GID != "" || !slices.Equal(p.Items[1].Item.Metadata.Tags, want) {
		t.Fatal("副本应按包中原名读取各个标签，不能认领包内编号", p)
	}
}

func TestLocalPreviewPreservesForeignListsWithLocalLookingGid(t *testing.T) {
	s, src := newLocalSource(t)
	const xml = "<ComicInfo><Gid>local:42</Gid><Tags>female:雪；标签</Tags></ComicInfo>"
	writeLegacy(t, filepath.Join(src.Root, "外来.zip"), oldEntry{"1.jpg", "图", 0}, oldEntry{"ComicInfo.xml", xml, 0})
	p := localPreview(t, s, src)
	want := []local.Tag{{Namespace: "female", Name: "雪"}, {Namespace: "tag", Name: "标签"}}
	if len(p.Items) != 1 || !slices.Equal(p.Items[0].Item.Metadata.Tags, want) {
		t.Fatal(p)
	}
}
