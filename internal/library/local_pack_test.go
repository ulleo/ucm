package library_test

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func groupedLocalBook(t *testing.T, s *library.Service, src local.Source, rel string) string {
	t.Helper()
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: rel, Action: "import"})
	page, err := s.List(1)
	if err != nil || page.Total != 1 {
		t.Fatal(page, err)
	}
	gid := page.Items[0].GID
	folder := "精选"
	if err := s.MoveManga(gid, library.MangaMove{TargetFolder: &folder}); err != nil {
		t.Fatal(err)
	}
	return gid
}

func checkLocalCBZ(t *testing.T, archive, gid string, want ...oldEntry) {
	t.Helper()
	z, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != len(want)+1 || z.File[0].Name != "ComicInfo.xml" {
		t.Fatalf("条目错误：%+v", z.File)
	}
	for i, entry := range z.File {
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if !strings.Contains(string(data), "<Gid>"+gid+"</Gid>") {
				t.Errorf("缺少编号：%s", data)
			}
			continue
		}
		if entry.Name != want[i-1].name || string(data) != want[i-1].data {
			t.Errorf("第 %d 页 = %s %q", i, entry.Name, data)
		}
	}
}

func TestPackLocalImagesInReadingOrder(t *testing.T) {
	for _, kind := range []string{"zip", "merge", "dir"} {
		t.Run(kind, func(t *testing.T) {
			s, src := newLocalSource(t, local.Rule{Path: "四季", Merge: kind == "merge"})
			pages := []oldEntry{{"10.jpg", "十", zip.Deflate}, {"2.jpg", "二", zip.Store}, {"说明.txt", "附件", zip.Store}, {"__MACOSX/2.jpg", "残留", zip.Store}, {"ComicInfo.xml", "<ComicInfo><Gid>ehv:42</Gid></ComicInfo>", zip.Store}, {".cover.jpg", "隐藏", zip.Store}}
			want := []oldEntry{{"2.jpg", "二", zip.Store}, {"10.jpg", "十", zip.Store}}
			if kind != "dir" {
				pages = append(pages, oldEntry{"章10/1.png", "末", zip.Store}, oldEntry{"章2/1.png", "中", zip.Store})
				want = []oldEntry{{"0001.jpg", "二", zip.Store}, {"0002.jpg", "十", zip.Store}, {"0003.png", "中", zip.Store}, {"0004.png", "末", zip.Store}}
			}
			rel := "四季"
			if kind == "zip" {
				rel += ".zip"
				writeLegacy(t, filepath.Join(src.Root, rel), pages...)
			} else {
				for _, p := range pages {
					path := filepath.Join(src.Root, rel, p.name)
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(p.data), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			gid := groupedLocalBook(t, s, src, rel)
			result, err := s.Pack(gid)
			if err != nil || result.Rebuild || result.Pages != len(want) {
				t.Fatal(result, err)
			}
			dest := filepath.Join(s.Settings().Kavita, result.Path)
			checkLocalCBZ(t, dest, gid, want...)
			if kind == "zip" {
				saved := readBytes(t, dest)
				writeLegacy(t, filepath.Join(src.Root, rel), oldEntry{"1.jpg", "新版", zip.Store})
				if _, err := s.Pack(gid); err == nil || !bytes.Equal(saved, readBytes(t, dest)) {
					t.Fatalf("待确认换图不应覆盖旧包：%v", err)
				}
			}
		})
	}
}
