package library

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/local"
)

func TestLocalApplyReusesOnlyMatchingPreviewForNewBooks(t *testing.T) {
	root := t.TempDir()
	s := NewDesktop(nil, filepath.Join(root, "desktop.yaml"))
	if _, err := s.Configure(Setup{Mode: "create", Paths: Paths{Database: filepath.Join(root, "work.db")}}); err != nil {
		t.Fatal(err)
	}
	src, err := s.SaveLocalSource(local.Source{Name: "本地", Root: sampleBooks(t, 3)})
	if err != nil {
		t.Fatal(err)
	}
	write := func(dir, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src.Root, dir, "1.jpg"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("1-Book1", "旧版")
	write("2-Book2", "新书")
	write("3-Book3", "旧版")
	first, err := s.PreviewLocal(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	importFirst := LocalChoice{Path: "1-Book1", Action: "import"}
	if err := s.ApplyLocal(src.ID, first.Token, []LocalChoice{importFirst}); err != nil {
		t.Fatal(err)
	}
	write("1-Book1", "换版")
	// The scanner excludes files changed within the preview second.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second + 10*time.Millisecond)))
	id, err := s.StartLocalPreview(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.tasks.Wait()
	preview, err := s.LocalPreviewResult(id)
	if err != nil || len(preview.Items) != 3 || preview.Items[0].State != "changed" ||
		preview.Items[1].State != "new" || preview.Items[2].State != "duplicate" {
		t.Fatal(preview, err)
	}
	// The test volume may not report trustworthy file versions.
	saved := s.preview.Load()
	if saved == nil || saved.cache == nil {
		t.Fatal("后台预览未保留缓存")
	}
	var supported bool
	_, err = saved.cache.Recheck(src, func(_, _ int, msg string) {
		supported = strings.Contains(msg, "复用 3 页")
	})
	if err != nil {
		t.Fatal(err)
	}
	// Capture the worker's report before task event throttling.
	apply := func(token string, reuse bool, choices ...LocalChoice) error {
		t.Helper()
		var progress string
		err := WithWritable(s, func(db *sql.DB, paths Paths) error {
			_, err := s.applyLocal(db, paths, src.ID, token, choices, s.preview.Load(), func(current, total int, msg string) {
				if total > 0 && current == total && strings.Contains(msg, "复核") {
					progress = msg
				}
			})
			return err
		})
		t.Log(progress)
		want := "、3 页 · 发现"
		if reuse && supported {
			want = "、1 页 · 复用 2 页"
		}
		if !strings.Contains(progress, want) {
			t.Fatalf("复核进度 %q 缺少 %q", progress, want)
		}
		return err
	}
	importNew := LocalChoice{Path: "2-Book2", Action: "import"}
	if err := apply(first.Token, false, importNew); !errors.Is(err, errLocalExpired) {
		t.Fatal("使用了其他预览的令牌", err)
	}
	// Importing a replacement as new without a GID must force a full read.
	// Fail the second choice to roll back the detachment and retry the preview.
	invalid := importNew
	invalid.Metadata = &local.Metadata{Title: " "}
	if err := apply(preview.Token, false, importFirst, invalid); err == nil || !strings.Contains(err.Error(), "原标题") {
		t.Fatal(err)
	}
	write("3-Book3", "新书")
	if err := apply(preview.Token, true, importNew); !errors.Is(err, errLocalExpired) {
		t.Fatal("未勾选的原件变化后仍接受旧预览", err)
	}
	if page, err := s.List(1); err != nil || page.Total != 1 || s.preview.Load() != saved {
		t.Fatal("失败后未保留工作库和预览", page, err)
	}
	write("3-Book3", "旧版")
	if err := apply(preview.Token, true, importNew, LocalChoice{Path: "3-Book3", Action: "ignore"}); err != nil {
		t.Fatal(err)
	}
	if page, err := s.List(1); err != nil || page.Total != 2 || s.preview.Load() != nil {
		t.Fatal("确认后未导入新书或未释放预览", page, err)
	}
}

func TestLocalPreviewCacheSelection(t *testing.T) {
	input := localScanInput{database: "work", src: local.Source{ID: "source"}}
	saved := &localPreviewTask{
		database: input.database, preview: LocalPreview{Source: input.src, Token: "preview"},
		cache: &local.PreviewCache{}, newPaths: map[string]bool{"book": true},
	}
	ordinary := []LocalChoice{{Path: "book", Action: "import"}}
	if saved.cacheFor(input, "preview", ordinary) != saved.cache {
		t.Fatal("普通导入未选用本次预览缓存")
	}
	for _, action := range []string{"cleanup", "move", "replace", "reconnect", "reapply"} {
		if saved.cacheFor(input, "preview", append(ordinary, LocalChoice{Path: "other", Action: action})) != nil {
			t.Fatalf("%s 混合批次必须完整读取", action)
		}
	}
	for _, other := range []localScanInput{
		{database: "other", src: input.src},
		{database: input.database, src: local.Source{ID: "other"}},
	} {
		if saved.cacheFor(other, "preview", ordinary) != nil {
			t.Fatal("跨库或跨来源复用缓存")
		}
	}
}
