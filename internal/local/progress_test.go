package local_test

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ulleo/ucm/internal/local"
)

func TestScanProgressEmptyRoot(t *testing.T) {
	reports := 0
	_, err := local.ScanWithProgress(local.Source{Root: t.TempDir()}, func(current, total int, message string) {
		reports++
		if current != 0 || total != 0 || !strings.Contains(message, "0 本") {
			t.Fatal(current, total, message)
		}
	})
	if err != nil || reports != 1 {
		t.Fatal(err, reports)
	}
}

func TestScanProgressFollowsRootRulesAndPreservesInventory(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"私密/1.jpg", "忽略/1.jpg", ".隐藏/1.jpg", "1.jpg", "2.png", "损坏.ZIP", "说明.txt"} {
		name := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(rel), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		rule                local.Rule
		units, pages, books int
	}{
		{local.Rule{Path: "."}, 3, 3, 2},
		{local.Rule{Path: ".", Merge: true}, 1, 3, 1},
		{local.Rule{Path: ".", Mode: "images"}, 2, 3, 2},
		{local.Rule{Path: ".", Mode: "zip"}, 2, 0, 0},
	} {
		src := local.Source{Root: root, Rules: []local.Rule{tc.rule, {Path: "忽略", Mode: "ignore"}}}
		want, err := local.Scan(src)
		if err != nil {
			t.Fatal(err)
		}
		prev := -1
		var last string
		var advanced bool
		got, err := local.ScanWithProgress(src, func(current, total int, message string) {
			if total != tc.units || current < prev || current > total || prev == total || prev == -1 && current != 0 {
				t.Fatalf("%+v：进度 %d → %d/%d", tc, prev, current, total)
			}
			if strings.Contains(message, "私密") || strings.Contains(message, root) || strings.Contains(message, "损坏") {
				t.Fatalf("进度泄露原件路径：%s", message)
			}
			advanced = advanced || current > 0 && current < total
			prev, last = current, message
		})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("带进度扫描结果变化：%+v，%v", got, err)
		}
		if prev != tc.units || tc.units > 1 && !advanced || last != fmt.Sprintf("根目录项 · 已读 2 个目录、%d 页 · 发现 %d 本", tc.pages, tc.books) {
			t.Fatalf("%+v：进度 %d，%s", tc, prev, last)
		}
	}
}

func TestScanProgressUpdatesWithinOneLargeZIP(t *testing.T) {
	root := t.TempDir()
	file, err := os.Create(filepath.Join(root, "私密.zip"))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(file)
	for i := range 100 {
		page, err := z.Create(fmt.Sprintf("%d.jpg", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprint(page, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		var reports []string
		_, err := local.ScanWithProgress(local.Source{Root: root}, func(current, total int, message string) {
			reports = append(reports, fmt.Sprintf("%d/%d %s", current, total, message))
			if strings.Contains(message, "、1 页") {
				time.Sleep(200 * time.Millisecond)
			}
		})
		want := []string{
			"0/1 根目录项 · 已读 1 个目录、0 页 · 发现 0 本",
			"0/1 根目录项 · 已读 1 个目录、1 页 · 发现 0 本",
			"0/1 根目录项 · 已读 1 个目录、2 页 · 发现 0 本",
			"1/1 根目录项 · 已读 1 个目录、100 页 · 发现 1 本",
		}
		if err != nil || !reflect.DeepEqual(reports, want) {
			t.Fatal(reports, err)
		}
	})
}
