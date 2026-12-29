package library_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestWebPRestoreChecksOrganizingChangesOutsideComicInfo(t *testing.T) {
	for _, change := range []string{"tag", "series", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			s, p := webPBooks(t, "春", "夏")
			const gid, other = "ehv:1", "ehv:2"
			gids := []string{gid, other}
			series, err := s.CreateSeries(library.NewSeries{Name: "四季", GIDs: gids})
			if err != nil {
				t.Fatal(err)
			}
			tag := library.TagKey{Namespace: "artist", Name: "画师"}
			for _, book := range gids {
				if _, err := s.SaveManga(book, library.MangaEdit{Tags: []library.TagKey{tag}}); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Pack(book); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Rename(p.Download, p.Download+"离线"); err != nil {
				t.Fatal(err)
			}
			id, inv := webPInventory(t, s)
			backups := t.TempDir()
			done := runScan(t, s, "webp_convert", func() (string, error) {
				return s.StartWebPConversion(id, []string{gid}, backups)
			})
			if done.Result == nil || done.Result.Success != 1 {
				t.Fatal(done, done.Result)
			}
			path := filepath.Join(p.Kavita, inv.Items[0].Path)
			backup := filepath.Join(done.Result.WebP.BackupDir, inv.Items[0].Path+".bak")
			converted, original := readBytes(t, path), readBytes(t, backup)

			if _, err := s.SetTagManual(gid, tag, change != "tag"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SetTagManual(other, tag, false); err != nil {
				t.Fatal(err)
			}
			order := 0
			if change == "series" {
				order = 3
			}
			if err := s.ReorderSeries(series, []library.SeriesEdit{
				{GID: gid, SortOrder: &order}, {GID: other, SortOrder: new(2)},
			}); err != nil {
				t.Fatal(err)
			}
			targetScan(t, s)
			restored := runScan(t, s, "webp_restore", func() (string, error) { return s.StartWebPRestore(backup) })
			if change == "unchanged" {
				if restored.Status != "completed" || !bytes.Equal(readBytes(t, path), original) {
					t.Fatal(restored)
				}
			} else if restored.Status != "failed" || !strings.Contains(restored.Message, "整理") ||
				!bytes.Equal(readBytes(t, path), converted) || !bytes.Equal(readBytes(t, backup), original) {
				t.Fatal(restored)
			}
		})
	}
}
