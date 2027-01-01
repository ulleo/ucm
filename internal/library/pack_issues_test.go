package library_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func checkPackIssue(t *testing.T, s *library.Service, gid, reason string) *library.Detail {
	t.Helper()
	d, err := s.Detail(gid)
	if err != nil {
		t.Fatal(err)
	}
	if reason == "" {
		if len(d.Issues) != 0 {
			t.Fatalf("%s 意外保留错误 %+v", gid, d.Issues)
		}
	} else if len(d.Issues) != 1 || d.Issues[0].Kind != "pack" || d.Issues[0].Reason != reason {
		t.Fatalf("%s 应记录打包错误 %q，得到 %+v", gid, reason, d.Issues)
	}
	return d
}

func TestPackIssueTracksLatestFailureThroughRollbackAndRetry(t *testing.T) {
	s, p := packSetup(t)
	const gid = "ehv:42"
	editPack(t, s, "UPDATE manga SET source_path=''")
	_, err := s.PackForceColor(gid)
	if err == nil || !strings.Contains(err.Error(), "未找到原件图片") {
		t.Fatal(err)
	}
	checkPackIssue(t, s, gid, err.Error())
	editPack(t, s, "UPDATE manga SET source_path=?", filepath.Join(p.Download, "42-Book"))
	_, err = packWith(t, s, library.PackStorage{Commit: func(*sql.Tx) error { return errors.New("模拟提交失败") }})
	if err == nil || !strings.Contains(err.Error(), "模拟提交失败") {
		t.Fatal(err)
	}
	if d := checkPackIssue(t, s, gid, err.Error()); d.Status != "organized" || d.PackedPath != "" {
		t.Fatal(d)
	}
	if r, err := s.Pack(gid); err != nil || len(r.Skipped) == 0 {
		t.Fatal("打包成功并保留跳过警告", r, err)
	}
	checkPackIssue(t, s, gid, "")
}

func TestBatchPackIssuesFollowEachVerifiedOrRetriedBook(t *testing.T) {
	s, _ := packSetup(t)
	if _, err := s.Pack("ehv:42"); err != nil {
		t.Fatal(err)
	}
	_, err := packWith(t, s, library.PackStorage{Sync: func(*os.File) error { return errors.New("模拟同步失败") }})
	if err == nil {
		t.Fatal("重打应失败")
	}
	if d := checkPackIssue(t, s, "ehv:42", err.Error()); d.Status != "packed" || d.PackedPath != ordinary {
		t.Fatal("有效的原包应保持已入库", d)
	}
	editPack(t, s, `INSERT INTO manga(gid,title,source_path,target_folder,status,created_at,updated_at)
 SELECT 'ehv:43','Missing','',target_folder,'organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM manga WHERE gid='ehv:42'
 UNION ALL SELECT 'ehv:44','Other',source_path,target_folder,'organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM manga WHERE gid='ehv:42'`)
	id, err := s.StartBatchPack([]string{"ehv:42", "ehv:43", "ehv:44"})
	if err != nil {
		t.Fatal(err)
	}
	r := awaitPack(t, s, id)
	if r.Skipped != 1 || r.Success != 1 || r.Failed != 1 || len(r.Errors) != 1 || !strings.HasPrefix(r.Errors[0], "ehv:43：") {
		t.Fatal(r)
	}
	checkPackIssue(t, s, "ehv:42", "")
	checkPackIssue(t, s, "ehv:43", strings.TrimPrefix(r.Errors[0], "ehv:43："))
	checkPackIssue(t, s, "ehv:44", "")

	editPack(t, s, "UPDATE manga SET source_path=(SELECT source_path FROM manga WHERE gid='ehv:42') WHERE gid='ehv:43'")
	id, err = s.StartPackAll()
	if err != nil {
		t.Fatal(err)
	}
	if r := awaitPack(t, s, id); r.Skipped != 2 || r.Success != 1 || r.Failed != 0 {
		t.Fatal(r)
	}
	checkPackIssue(t, s, "ehv:43", "")
}

func TestPackIssueIgnoresCancellationAndSetupFailures(t *testing.T) {
	s, p := packSetup(t)
	legacyPacking(t, s)
	if _, err := s.PackForceColor("ehv:42"); err == nil {
		t.Fatal("已关闭转换")
	}
	checkPackIssue(t, s, "ehv:42", "")
	disk := library.PackStorage{Sync: func(*os.File) error { return context.Canceled }}
	if _, err := packWith(t, s, disk); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checkPackIssue(t, s, "ehv:42", "")
	editPack(t, s, `INSERT INTO manga(gid,title,source_path,status,created_at,updated_at)
 VALUES('ehv:1','Other',?,'organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, filepath.Join(p.Kavita, "Historical"))
	if _, err := s.Pack("ehv:42"); err == nil || !strings.Contains(err.Error(), "书库") {
		t.Fatal(err)
	}
	checkPackIssue(t, s, "ehv:42", "")
}
