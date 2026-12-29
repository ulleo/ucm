package library_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestLocalPreviewRanksRawNumbersAndVolumesIndependently(t *testing.T) {
	s, src := newLocalSource(t)
	books := []struct {
		path, number, volume   string
		numberRank, volumeRank int
	}{
		{"A", "16", "EX-2", 3, 3},
		{"B", "15.UH", "", 2, -1},
		{"C", "15", "ex-10", 0, 2},
		{"D", "15.HU", "1.2", 1, 1},
		{"E", "", "2-1.11", -1, 0},
		{"F", "SP10", "SP10", 5, 4},
		{"G", "SP2", "SP2", 4, 5},
	}
	for _, b := range books {
		localPage(t, src.Root, b.path, b.path)
		xml := "<ComicInfo><Number>" + b.number + "</Number><Volume>" + b.volume + "</Volume></ComicInfo>"
		if err := os.WriteFile(filepath.Join(src.Root, b.path, "ComicInfo.xml"), []byte(xml), 0600); err != nil {
			t.Fatal(err)
		}
	}
	direct := localPreview(t, s, src)
	task := previewTask(t, s, src)
	preview, err := s.LocalPreviewResult(task.ID)
	if err != nil || len(preview.Items) != len(books) || !reflect.DeepEqual(preview, direct) {
		t.Fatal(direct, preview, err)
	}
	rank := func(r *int) int {
		if r == nil {
			return -1
		}
		return *r
	}
	for i, b := range books {
		c := preview.Items[i]
		if c.Item.Path != b.path || c.Item.Metadata.Number != b.number || c.Item.Metadata.Volume != b.volume ||
			rank(c.NumberRank) != b.numberRank || rank(c.VolumeRank) != b.volumeRank {
			t.Errorf("预览 %s 的章节、卷号及排序为 %q (%d), %q (%d)，期望 %+v",
				c.Item.Path, c.Item.Metadata.Number, rank(c.NumberRank), c.Item.Metadata.Volume, rank(c.VolumeRank), b)
		}
	}
	applyLocal(t, s, src, preview, library.LocalChoice{Path: "D", Action: "import"})
}
