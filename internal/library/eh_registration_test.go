package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEHPortableFileNames(t *testing.T) {
	for _, name := range []string{"COM¹.jpg", "lpt².png", "COM³.txt", "CONIN$.jpg", "conout$.JPG", "con .jpg", "PRN.txt", "LPT9.jpg", strings.Repeat("书", 84) + ".jpg"} {
		if ehFilename(name) {
			t.Error("允许了系统保留文件名", name)
		}
	}
	for _, name := range []string{"COM10.jpg", "com0.png", "COM¹A.jpg", "封面.jpg", strings.Repeat("书", 83) + "12.jpg"} {
		if !ehFilename(name) {
			t.Error("未允许可移植文件名", name)
		}
	}
}

// A future mtime forces the same digest path as an unversioned volume,
// without depending on the filesystem or the wall clock's resolution.
func ehSlowRegistration(t *testing.T, count int) (*Service, EHScope, []EHMatch) {
	t.Helper()
	s := benchmarkLibrary(t, t.TempDir(), 0)
	scope, err := EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	gids := make([]string, count)
	stamp := time.Now().Add(time.Hour)
	for i := range gids {
		gids[i] = strconv.Itoa(i + 1)
		dir := filepath.Join(scope.Download, gids[i])
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "001.jpg")
		size := 1024
		if i == 0 {
			size = 1 << 20
		}
		if err := os.WriteFile(file, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	var read int64
	ctx := WithEHReadProgress(t.Context(), func(n int64) { read += n })
	items, err := PreviewEHCandidates(ctx, s, scope.ID, gids)
	if err != nil || len(items) != len(gids) || read != 0 {
		t.Fatal("候选比对不应预读图片", len(items), read, err)
	}
	for _, item := range items {
		if item.Kind != "register" || item.Pages != 1 || item.Identity == "" || IsEHRegistrationPrepared(item.Identity) {
			t.Fatal("候选必须等待用户选择并校验内容", item)
		}
	}
	return s, scope, items
}

func TestEHRegistrationReadsOnlySelection(t *testing.T) {
	s, scope, items := ehSlowRegistration(t, 256)
	if err := Write(s, func(tx *sql.Tx, _ Paths) error {
		_, err := tx.Exec("INSERT INTO manga(gid,title,source_path,status,created_at,updated_at) VALUES('ehv:777','其他','','pending','old','old')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	item := EHItem{EHMatch: items[0], Title: "选中"}
	var read int64
	ctx := WithEHReadProgress(t.Context(), func(n int64) { read += n })
	identity, err := PrepareEHRegistration(ctx, s, scope.ID, item.GID, item.Identity)
	if err != nil || read != 1<<20 || !IsEHRegistrationPrepared(identity) {
		t.Fatal("仅应读取选中的原件", read, err)
	}
	for _, bad := range []string{item.Identity, identity + ".", identity[:len(identity)-1], "0." + strings.Repeat("a", 64) + "." + strings.Repeat("b", 64)} {
		if IsEHRegistrationPrepared(bad) {
			t.Fatal("接受了不完整的建档清单", bad)
		}
	}
	if err := BeginEH(s, scope.ID, "sample"); err != nil {
		t.Fatal(err)
	}
	if err := ReceiveEH(ctx, s, scope, "sample", item, nil, ctx.Err); err == nil {
		t.Fatal("仅有候选身份仍可提交")
	}
	item.Identity = identity
	read = 0
	ctx = WithEHReadProgress(t.Context(), func(n int64) {
		if read == 0 {
			// Hold up the actual stream until a foreground edit finishes.
			if err := Write(s, func(tx *sql.Tx, _ Paths) error {
				_, err := tx.Exec("UPDATE manga SET title='已编辑' WHERE gid='ehv:777'")
				return err
			}); err != nil {
				t.Fatal("读取本地原件阻塞编辑", err)
			}
		}
		read += n
	})
	if err := ReceiveEH(ctx, s, scope, "sample", item, nil, ctx.Err); err != nil || read != 1<<20 {
		t.Fatal("提交前应只在事务外完整复核一次", read, err)
	}
	if other, err := s.Detail("ehv:777"); err != nil || other.Title != "已编辑" {
		t.Fatal("未保留前台编辑", err)
	}
}

func TestEHRegistrationCancellation(t *testing.T) {
	s, scope, items := ehSlowRegistration(t, 1)
	for _, step := range []string{"prepare", "receive", "end"} {
		t.Run(step, func(t *testing.T) {
			item := EHItem{EHMatch: items[0], Title: "合成数据"}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var reads int
			ctx = WithEHReadProgress(ctx, func(int64) {
				reads++
				if step == "end" {
					EndEH(s, "sample")
				} else {
					cancel()
				}
			})
			var err error
			if step == "prepare" {
				_, err = PrepareEHRegistration(ctx, s, scope.ID, item.GID, item.Identity)
			} else {
				item.Identity, err = PrepareEHRegistration(t.Context(), s, scope.ID, item.GID, item.Identity)
				if err != nil {
					t.Fatal(err)
				}
				if err := BeginEH(s, scope.ID, "sample"); err != nil {
					t.Fatal(err)
				}
				err = ReceiveEH(ctx, s, scope, "sample", item, nil, ctx.Err)
			}
			want := context.Canceled
			if step == "end" {
				want = ErrEHScope
			}
			if !errors.Is(err, want) || reads != 1 {
				t.Fatal("首块取消后仍继续读取", reads, err)
			}
			if page, err := s.List(1); err != nil || page.Total != 0 {
				t.Fatal("取消后仍然建档", err)
			}
			if ok, err := RecoverEH(s, scope, "sample", item.GID); err != nil || ok {
				t.Fatal("取消后仍记录成功", err)
			}
		})
	}
}

func TestEHRegistrationRechecksVersionAtCommit(t *testing.T) {
	s, scope, items := ehSlowRegistration(t, 1)
	item := EHItem{EHMatch: items[0], Title: "合成数据"}
	var err error
	item.Identity, err = PrepareEHRegistration(t.Context(), s, scope.ID, item.GID, item.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if err := BeginEH(s, scope.ID, "sample"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(scope.Download, item.GID, "001.jpg")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	var read int64
	ctx := WithEHReadProgress(t.Context(), func(n int64) { read += n })
	changed := false
	check := func() error {
		if !changed && read == info.Size() {
			// Replace after all bytes were checked, preserving size and mtime.
			if err := os.Rename(file, filepath.Join(t.TempDir(), "old")); err != nil {
				t.Fatal(err)
			}
			data := make([]byte, info.Size())
			data[0] = 1
			if err := os.WriteFile(file, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			changed = true
		}
		return nil
	}
	if err := ReceiveEH(ctx, s, scope, "sample", item, nil, check); !changed || !errors.Is(err, ErrEHOriginalChanged) {
		t.Fatal("流式校验结束后换图仍被接受", changed, err)
	}
	if ok, err := RecoverEH(s, scope, "sample", item.GID); err != nil || ok {
		t.Fatal("来源变化仍记录成功", err)
	}
}
