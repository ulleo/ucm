package library_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestEHBookTransactionOnlyChangesSelectedRows(t *testing.T) {
	for _, kind := range []string{"register", "new"} {
		for name, query := range map[string]string{
			"organized": "UPDATE manga SET status='organized' WHERE gid=NEW.gid",
			"other":     "UPDATE manga SET title='误改' WHERE gid='ehv:98'",
			"ordinary":  "",
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				s, scope := ehSetup(t)
				seedScanRows(t, s, "INSERT INTO manga(gid,title,source_path,status,created_at,updated_at) VALUES('ehv:98','保留','','pending','old','old')")
				if query != "" {
					seedScanRows(t, s, "CREATE TRIGGER legacy AFTER INSERT ON manga BEGIN "+query+"; END")
				}
				it := ehNew("99")
				it.Tags = append(it.Tags, it.Tags[0])
				var body io.Reader
				dir := filepath.Join(scope.Download, "99")
				if kind == "register" {
					if err := os.Mkdir(dir, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "1.jpg"), []byte("原件"), 0600); err != nil {
						t.Fatal(err)
					}
					m, err := library.PreviewEH(s, scope.ID, []string{"99"})
					if err != nil || m[0].Kind != kind {
						t.Fatal(m, err)
					}
					it.EHMatch, it.Files, it.Bytes = m[0], 0, 0
				} else {
					body = ehZip(t, "99/1.jpg")
				}
				ehBegin(t, s, scope)
				err := library.ReceiveEH(t.Context(), s, scope, ehBatch, it, body, t.Context().Err)
				if (err == nil) != (query == "") {
					t.Errorf("接收结果与合法变更范围不符 %v", err)
				}
				ok, err := library.RecoverEH(s, scope, ehBatch, "99")
				if err != nil || ok != (query == "") {
					t.Errorf("回执 %v %v", ok, err)
				}
				other, err := s.Detail("ehv:98")
				if err != nil || other.Title != "保留" {
					t.Errorf("已有记录发生变化 %v %v", other, err)
				}
				if query == "" {
					got, err := s.Detail("ehv:99")
					if err != nil || got.Status != "pending" || len(got.Tags) != 1 {
						t.Fatal(got, err)
					}
				}
				if kind == "register" {
					if string(readBytes(t, filepath.Join(dir, "1.jpg"))) != "原件" {
						t.Fatal("已有文件变化")
					}
				} else {
					if _, err := os.Stat(dir); query != "" && !os.IsNotExist(err) {
						t.Error("事务失败前发布了原件")
					}
					ehClean(t, s, scope, "99")
				}
			})
		}
	}
}

func TestEHExtractionProgressAndCancel(t *testing.T) {
	for _, cancelRead := range []bool{true, false} {
		s, scope := ehSetup(t)
		ehBegin(t, s, scope)
		ctx, cancel := context.WithCancel(t.Context())
		data := ehZip(t, "91/1.jpg", "91/2.jpg")
		var progress int64
		ctx = library.WithEHReadProgress(ctx, func(n int64) {
			if data.Len() != 0 || n <= 0 {
				t.Fatal("上传未完成时报告解压进度")
			}
			progress += n
			if cancelRead {
				cancel()
			}
		})
		it := ehNew("91")
		it.Files, it.Bytes = 2, 8
		err := library.ReceiveEH(ctx, s, scope, ehBatch, it, data, t.Context().Err)
		cancel()
		if cancelRead && (err == nil || progress != 4) || !cancelRead && (err != nil || progress != 8) {
			t.Errorf("取消 %v，进度 %v，结果 %v", cancelRead, progress, err)
		}
		ehClean(t, s, scope, "91")
	}
}

func TestEHOrdinaryScanLeavesSurplusRecordsAlone(t *testing.T) {
	p := library.Paths{Database: filepath.Join(t.TempDir(), "work.db"), Download: t.TempDir(), Export: database(t, `CREATE TABLE DOWNLOADS(GID,TITLE);
 INSERT INTO DOWNLOADS VALUES (1,'标题'),(2,'不应建档'),(2,'相同 GID'),(3,'不应建档');`)}
	if err := os.Mkdir(filepath.Join(p.Download, "1-文件夹名"), 0700); err != nil {
		t.Fatal(err)
	}
	s := scanLibrary(t, p)
	got := scan(t, s)
	if got.Status != "completed" || got.Result.New != 1 || len(got.Result.Warnings) != 0 {
		t.Fatal(got, got.Result)
	}
	if page, err := s.List(1); err != nil || page.Total != 1 {
		t.Fatal(page, err)
	}
	if detail, err := s.Detail("ehv:1"); err != nil || detail.Title != "标题" {
		t.Fatal(detail, err)
	}
}
