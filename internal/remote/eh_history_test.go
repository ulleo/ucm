package remote_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

func TestEHDetailHistoryFollowsSettingsAndExternalFile(t *testing.T) {
	opt, service, phone, paths := testBatch(t)
	books := opt.Books
	volume := filepath.Join(t.TempDir(), "external")
	if err := os.Mkdir(volume, 0700); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(volume, "external.db")
	_, data := remote.SyntheticEHExport(t, []library.EHItem{{EHMatch: library.EHMatch{GID: "80"}, Title: "旧资料"}})
	if err := os.WriteFile(previous, data, 0600); err != nil {
		t.Fatal(err)
	}
	paths.Export = previous
	if _, err := books.Configure(library.Setup{Mode: "save", Paths: paths}); err != nil {
		t.Fatal(err)
	}
	if err := library.Write(books, func(tx *sql.Tx, _ library.Paths) error {
		_, err := tx.Exec("INSERT INTO manga(gid,title,status,source_path,created_at,updated_at) VALUES('ehv:80','旧资料','pending',?,'2026-01-01','2026-01-01')", filepath.Join(paths.Download, "80"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	phone.scope = phone.op(t, "source", "", 200)["scope"].(string)
	phone.op(t, "request", dbOnly(t, phone, "新资料"), 200)
	phone.allowBooks(t, service)
	current := books.Settings().Export
	detail := func(state, want string, pending bool) string {
		t.Helper()
		got := checkProgress(t, service, phone.batch, "", state)
		if got.PreviousExport != want || got.HistoryPending != pending || got.HistoryUnknown != pending || (got.HistoryKey != "") != pending {
			t.Fatal("详情中的历史与当前可用版本不符", got)
		}
		return got.HistoryKey
	}
	detail("ready", previous, false)
	if got, err := service.EHSync(phone.batch, "", false); err != nil || got.PreviousExport != "" {
		t.Fatal("常规状态不应包含回退路径", got, err)
	}

	// Temporary loss of the external volume does not change the selected
	// DB. A subsequent detail refresh can offer the same verified version.
	if err := os.Rename(volume, volume+".offline"); err != nil {
		t.Fatal(err)
	}
	key := detail("ready", "", true)
	if _, err := service.EHSync(phone.batch, "history:"+key, true); err == nil {
		t.Fatal("历史文件离线时不能宣告清理成功")
	}
	if err := os.Rename(volume+".offline", volume); err != nil {
		t.Fatal(err)
	}
	if got := checkProgress(t, service, phone.batch, "history:"+key, "ready"); got.HistoryPending || got.HistoryKey != "" || got.PreviousExport != previous {
		t.Fatal("磁盘恢复后重试应重新显示可用的上一份", got)
	}

	// Exercise the real settings and edit endpoints during a live batch.
	poll := make(chan error, 1)
	go func() {
		for range 10 {
			got, err := service.EHSync(phone.batch, "", true)
			if err != nil || got.PreviousExport != previous {
				poll <- fmt.Errorf("刷新历史出错 %v %v", got.PreviousExport, err)
				return
			}
		}
		poll <- nil
	}()
	edited, err := books.SaveManga("ehv:80", library.MangaEdit{Notes: new("同步期间修改备注")})
	if err != nil || edited.Notes != "同步期间修改备注" {
		t.Fatal(edited, err)
	}
	if err := <-poll; err != nil {
		t.Fatal(err)
	}
	phone.op(t, "finish", `,"clean":true`, 200)

	rollback := func(want string) {
		t.Helper()
		h, err := books.EHHistory()
		if err != nil || h.Previous != want || h.Key == "" {
			t.Fatal(h, err)
		}
		p := books.Settings()
		from := p.Export
		p.Export = h.Previous
		if _, err := books.Configure(library.Setup{Mode: "save", Paths: p, ExpectedExport: &from, RollbackKey: &h.Key}); err != nil {
			t.Fatal(err)
		}
	}
	rollback(previous)
	detail("done", "", false)
	rollback(current)
	detail("done", previous, false)
	// Identical bytes at the old pathname are not the original file.
	if err := os.Rename(previous, previous+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(previous, data, 0600); err != nil {
		t.Fatal(err)
	}
	detail("done", "", true)
	if books.Settings().Export != current {
		t.Fatal("查询历史改变了当前导出库")
	}
}
