package library

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/local"
)

func TestWebPInventoryReportsCompletedBooksInParallel(t *testing.T) {
	const count = 13
	s := benchmarkLibrary(t, sampleBooks(t, count), count)
	var gids []string
	for i := 1; i <= count; i++ {
		gid := fmt.Sprintf("ehv:%d", i)
		if _, err := s.Pack(gid); err != nil {
			t.Fatal(err)
		}
		gids = append(gids, gid)
	}
	slices.Sort(gids)
	err := WithWritable(s, func(db *sql.DB, p Paths) error {
		l, err := openWebPLibrary(db, p, func(int, int, string) {}, targetCheck{})
		if err != nil {
			return err
		}
		defer l.Close()
		// Simulate one archive going missing after conflict detection.
		for path, c := range l.files {
			if c.gid == "ehv:2" {
				if err := os.Remove(path); err != nil {
					return err
				}
			}
		}
		var progress []int
		inv, err := l.inventory(func(current, total int, _ string) {
			if total != count || current != len(progress) {
				t.Errorf("盘点进度 %d/%d，预期 %d/%d", current, total, len(progress), count)
			}
			progress = append(progress, current)
		})
		if err != nil {
			return err
		}
		if len(progress) != count+1 || len(inv.Items) != count {
			t.Fatal(progress, len(inv.Items))
		}
		for i, item := range inv.Items {
			if item.GID != gids[i] {
				t.Fatal(i, item.GID, gids[i])
			}
			if item.GID == "ehv:2" {
				if item.Status != "error" || item.Problem == "" {
					t.Fatal("缺包未报告", item)
				}
			} else if item.Status != "ready" || item.Backup || item.checksum == "" || item.payload == "" {
				t.Fatal("正常作品未完成核对", item)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWebPInventoryReusesOnlyStableDescriptions(t *testing.T) {
	s := benchmarkLibrary(t, sampleBooks(t, 2), 2)
	for _, gid := range []string{"ehv:1", "ehv:2"} {
		if _, err := s.Pack(gid); err != nil {
			t.Fatal(err)
		}
	}
	// A whole second separates the test files from the inventory cutoff.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second + 10*time.Millisecond)))
	id, err := s.StartWebPInventory()
	if err != nil {
		t.Fatal(err)
	}
	s.tasks.Wait()
	inv, err := s.WebPInventoryResult(id)
	if err != nil || len(inv.Items) != 2 {
		t.Fatal(inv, err)
	}
	path := filepath.Join(inv.root, inv.Items[0].Path)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, supported := local.SnapshotFile(f, time.Now().Unix())
	f.Close()
	check := func(want int) {
		t.Helper()
		if !supported {
			want = 0
		}
		got, err := inventoryTarget(inv.root, func(int, int, string) {}, targetCheck{reuse: inv.descriptions})
		if err != nil || got.reused != want || got.ids["ehv:1"] != 1 || got.ids["ehv:2"] != 1 {
			t.Fatalf("复用 %d 本，预期 %d 本，编号 %v，错误 %v", got.reused, want, got.ids, err)
		}
	}
	check(2)
	// Even an identical rewrite with the original mtime invalidates this
	// one description. Retrying must not mutate the initial snapshot.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(1)
	check(1)

	// On a slow volume even the first metadata read can take a while.
	var current int
	_, err = inventoryTarget(inv.root, func(index, total int, message string) {
		if strings.Contains(message, inv.Items[0].Path) {
			current = index
		}
	}, targetCheck{reuse: inv.descriptions})
	if err != nil || current != 1 {
		t.Fatal("复核时没有报告首本重读的作品", current, err)
	}

	t.Run("新增硬链接不能沿用原编号", func(t *testing.T) {
		second := filepath.Join(inv.root, inv.Items[1].Path)
		if err := os.Link(second, second+".link"); err != nil {
			t.Skip(err)
		}
		got, err := inventoryTarget(inv.root, func(int, int, string) {}, targetCheck{reuse: inv.descriptions})
		if err != nil || got.reused != 0 || got.ids["ehv:2"] != 0 || len(got.files) != 2 || got.files[1].problem == nil {
			t.Fatal(got, err)
		}
	})
}
