package library_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestEHRecheckSourceAliasBeforeAppend(t *testing.T) {
	for _, role := range []string{"active", "historical"} {
		t.Run(role, func(t *testing.T) {
			s, scope := ehSetup(t)
			alias := filepath.Join(t.TempDir(), "local")
			if err := os.Symlink(t.TempDir(), alias); err != nil {
				t.Skip(err)
			}
			src, err := s.SaveLocalSource(local.Source{Name: "合成来源", Root: alias})
			if err != nil {
				t.Fatal(err)
			}
			if role == "historical" {
				src.Root = t.TempDir()
				if _, err := s.SaveLocalSource(src); err != nil {
					t.Fatal(err)
				}
			}
			ehBegin(t, s, scope)
			switched := false
			check := func() error {
				if !switched {
					if err := os.Remove(alias); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(scope.Download, alias); err != nil {
						t.Fatal(err)
					}
					switched = true
				}
				return nil
			}
			err = library.ReceiveEH(t.Context(), s, scope, ehBatch, ehNew("73"), ehZip(t, "73/1.jpg"), check)
			if !switched || err == nil {
				t.Error("未在追加前拒绝来源重叠", err)
			}
			ehClean(t, s, scope, "73")
			if entries, err := os.ReadDir(scope.Download); err != nil || len(entries) != 0 {
				t.Error("向受保护来源追加了目录", err)
			}
			if page, err := s.List(1); err != nil || page.Total != 0 {
				t.Error("来源冲突仍建档", err)
			}
			if ok, err := library.RecoverEH(s, scope, ehBatch, "73"); err != nil || ok {
				t.Error("来源冲突仍记录成功", err)
			}
		})
	}
}

func TestEHRestoreChangesOnlySource(t *testing.T) {
	for _, tc := range []struct{ name, status, trigger string }{
		{"pending", "pending", ""},
		{"organized", "organized", ""},
		{"status and title", "organized", `AFTER UPDATE OF source_path ON manga BEGIN
			UPDATE manga SET status='pending',final_title='改写' WHERE gid=NEW.gid; END`},
		{"tags", "pending", `AFTER UPDATE OF source_path ON manga BEGIN
			DELETE FROM tags WHERE manga_gid=NEW.gid; END`},
		{"series", "organized", `AFTER INSERT ON config WHEN NEW.key LIKE 'desktop.eh_received:%' BEGIN
			UPDATE manga_series SET chapter='10' WHERE manga_gid='ehv:74'; END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, scope := ehSetup(t)
			seedScanRows(t, s, `INSERT INTO manga(gid,title,final_title,notes,source_path,status,created_at,updated_at)
				VALUES('ehv:74','已有标题','手动整理','保留备注',?,?,'old','old')`, filepath.Join(scope.Download, "74-旧目录"), tc.status)
			seedScanRows(t, s, `INSERT INTO series(id,name,created_at) VALUES(1,'保留系列','old');
				INSERT INTO manga_series(manga_gid,series_id,chapter) VALUES('ehv:74',1,'3-4');
				INSERT INTO tag_definitions(id,namespace,name,source,created_at,updated_at) VALUES(1,'artist','保留标签','manual','old','old');
				INSERT INTO tags(manga_gid,tag_def_id,origin,created_at) VALUES('ehv:74',1,'manual','old')`)
			if tc.trigger != "" {
				seedScanRows(t, s, "CREATE TRIGGER old_library "+tc.trigger)
			}
			before, err := s.Detail("ehv:74")
			if err != nil {
				t.Fatal(err)
			}
			matches, err := library.PreviewEH(s, scope.ID, []string{"74"})
			if err != nil || len(matches) != 1 || matches[0].Kind != "restore" {
				t.Fatal(matches, err)
			}
			item := ehNew("74")
			item.EHMatch = matches[0]
			ehBegin(t, s, scope)
			err = library.ReceiveEH(t.Context(), s, scope, ehBatch, item, ehZip(t, "74/1.jpg"), t.Context().Err)
			wantSuccess := tc.trigger == ""
			if (err == nil) != wantSuccess {
				t.Error("补回原件时未能保证只改动来源关联", err)
			}
			ehClean(t, s, scope, "74")
			dest := filepath.Join(scope.Download, "74")
			if wantSuccess {
				before.SourcePath, before.SourceExists = dest, true
			} else if _, err := os.Lstat(dest); !os.IsNotExist(err) {
				t.Error("补回失败仍发布了原件", err)
			}
			if after, err := s.Detail("ehv:74"); err != nil || !reflect.DeepEqual(after, before) {
				t.Error("整理资料、标签、系列或状态未完整保留", err)
			}
			if ok, err := library.RecoverEH(s, scope, ehBatch, "74"); err != nil || ok != wantSuccess {
				t.Error("回执与实际结果不符", err)
			}
		})
	}
}
