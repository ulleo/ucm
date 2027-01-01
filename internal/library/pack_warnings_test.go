package library_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestPackWarningsTrackLastSuccessfulPack(t *testing.T) {
	s, p := packSetup(t)
	const gid = "ehv:42"
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "色深.png"), []byte(gray16Page(t)), 0600); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "UPDATE manga SET source_path=?", src)
	first, err := s.Pack(gid)
	if err != nil || len(first.Skipped) != 1 || !strings.Contains(first.Skipped[0], "已保留原图") {
		t.Fatal(first, err)
	}
	check := func(kept bool, want []string) {
		t.Helper()
		d, err := s.Detail(gid)
		if err != nil || d.HasWarning != (len(want) > 0) || d.KeptOriginal != kept || !slices.Equal(d.PackWarnings, want) {
			t.Fatalf("警告应为 %v %v，实际 %+v %v", kept, want, d, err)
		}
	}
	check(true, first.Skipped)
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	s = desktop(t, filepath.Dir(p.Database))
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	legacyPacking(t, s)
	id, err := s.StartPackAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := awaitPack(t, s, id); got.Skipped != 1 || len(got.Warnings) != 0 {
		t.Fatal(got)
	}
	check(true, first.Skipped)
	if _, err := packWith(t, s, library.PackStorage{Commit: func(*sql.Tx) error { return errors.New("模拟提交失败") }}); err == nil {
		t.Fatal("预期提交失败")
	}
	check(true, first.Skipped)
	id, err = s.StartBatchRepack([]string{gid}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := awaitPack(t, s, id); got.Success != 1 || len(got.Warnings) != 0 {
		t.Fatal(got)
	}
	check(false, nil)

	// A similarly worded directory name must not be mistaken for a page warning.
	other := t.TempDir()
	if err := os.Mkdir(filepath.Join(other, "第 1 页 已保留原图：文件超过安全转换上限"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "1.png"), []byte(coverPNG(t, 5, 5)), 0600); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, "UPDATE manga SET source_path=?", other)
	second, err := s.Pack(gid)
	if err != nil || len(second.Skipped) != 1 || !strings.Contains(second.Skipped[0], "已保留原图") {
		t.Fatal(second, err)
	}
	check(false, second.Skipped)
}

func TestWebPConversionLeavesPackWarningsAlone(t *testing.T) {
	s, _ := webPBooks(t, "春")
	editPack(t, s, `INSERT INTO config(key,value,updated_at) VALUES
		('desktop.pack_warning:ehv:1','{"messages":["上次打包提示"],"original":false}',CURRENT_TIMESTAMP)`)
	id, _ := webPInventory(t, s)
	out := runScan(t, s, "webp_convert", func() (string, error) {
		return s.StartWebPConversion(id, []string{"ehv:1"}, "")
	})
	if out.Result == nil || out.Result.Success != 1 {
		t.Fatal(out, out.Result)
	}
	d, err := s.Detail("ehv:1")
	if err != nil || !slices.Equal(d.PackWarnings, []string{"上次打包提示"}) || d.KeptOriginal {
		t.Fatal(d, err)
	}
}
