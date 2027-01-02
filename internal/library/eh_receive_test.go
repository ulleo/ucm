package library_test

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

const ehBatch = "75cfa65d-fd62-4093-a3e0-9369ade02dcd"

func ehSetup(t *testing.T) (*library.Service, library.EHScope) {
	t.Helper()
	root := t.TempDir()
	p := library.Paths{Database: filepath.Join(root, "test.db"), Download: filepath.Join(root, "下载"), Kavita: filepath.Join(root, "target")}
	for _, d := range []string{p.Download, p.Kavita} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	s := scanLibrary(t, p)
	scope, err := library.EHSource(s)
	if err != nil || scope.ID == "" || !scope.Empty {
		t.Fatal(scope, err)
	}
	return s, scope
}

func ehZip(t *testing.T, names ...string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range names {
		h := zip.FileHeader{Name: name, Method: zip.Store}
		if strings.HasSuffix(name, "link.jpg") {
			h.SetMode(os.ModeSymlink | 0600)
		}
		f, err := z.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte("page")); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func ehBegin(t *testing.T, s *library.Service, scope library.EHScope) {
	t.Helper()
	if err := library.BeginEH(s, scope.ID, ehBatch); err != nil {
		t.Fatal(err)
	}
}

func ehNew(gid string) library.EHItem {
	return library.EHItem{EHMatch: library.EHMatch{GID: gid, Kind: "new"}, Files: 1, Bytes: 4, Title: "合成测试", TitleJpn: "日文名", Category: 2, Token: "test", Language: "JA", Tags: []library.TagKey{{Namespace: "artist", Name: "作者"}}}
}

func ehClean(t *testing.T, s *library.Service, scope library.EHScope, gid string) {
	t.Helper()
	for range 2 {
		if err := library.CleanupEH(s, scope, ehBatch, gid); err != nil {
			t.Fatal(err)
		}
	}
	if matches, err := filepath.Glob(filepath.Join(filepath.Dir(scope.Download), ".ucm-eh-*")); err != nil || len(matches) != 0 {
		t.Fatal("残留暂存", matches, err)
	}
}

func TestEHPreviewAndSelectiveReceive(t *testing.T) {
	for _, mode := range []string{"delete", "wal"} {
		t.Run(mode, func(t *testing.T) { checkEHSelectiveReceive(t, mode) })
	}
}

func checkEHSelectiveReceive(t *testing.T, mode string) {
	s, scope := ehSetup(t)
	if err := library.WithWritable(s, func(db *sql.DB, _ library.Paths) error {
		_, err := db.Exec("PRAGMA user_version=137; PRAGMA journal_mode=" + mode)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"1-已有", "2", "4", "4-重复", "8-异常"} {
		d := filepath.Join(scope.Download, name)
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(name, "8") {
			if err := os.WriteFile(filepath.Join(d, "1.jpg"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(s.Settings().Kavita, "existing.cbz"), []byte("archive"), 0600); err != nil {
		t.Fatal(err)
	}
	seedScanRows(t, s, `INSERT INTO manga(gid,title,source_path,status,packed_path,created_at,updated_at) VALUES
		('ehv:1','保留',?,'pending',NULL,'old','old'),
		('ehv:3','手工标题',?,'organized',NULL,'old','old'),
		('ehv:5','待重打','','organized','existing.cbz','old','old'),
		('ehv:6','缺包','','packed','missing.cbz','old','old'),
		('ehv:9','无关记录',?,'pending',NULL,'old','old')`,
		filepath.Join(scope.Download, "1-已有"), filepath.Join(scope.Download, "3-已删除"), filepath.Join(scope.Download, "9-不得清理"))
	before := readBytes(t, scope.Database)
	preview, err := library.PreviewEH(s, scope.ID, []string{"1", "2", "3", "4", "5", "6", "7", "8", "2"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range preview {
		got = append(got, m.Kind)
		if m.Kind == "skip" && m.Reason == "" {
			t.Fatal(m)
		}
	}
	if preview[0].Pages != 1 || preview[1].Pages != 1 || preview[2].Pages != 0 {
		t.Fatal(preview)
	}
	if !slices.Equal(got, []string{"existing", "register", "restore", "skip", "packed", "skip", "new", "skip"}) || !bytes.Equal(before, readBytes(t, scope.Database)) {
		t.Fatal(preview)
	}
	ehBegin(t, s, scope)
	if _, err := s.StartScan(); err == nil {
		t.Fatal("同步中启动了扫描")
	}
	if _, err := s.StartPackAll(); err == nil {
		t.Fatal("同步中启动了打包")
	}
	if _, err := s.Pack("ehv:3"); err == nil || !strings.Contains(err.Error(), "同步") {
		t.Fatal("同步中启动了单本打包", err)
	}
	ctx := t.Context()
	for _, m := range []library.EHMatch{preview[1], preview[2], preview[6]} {
		item := ehNew(m.GID)
		item.EHMatch = m
		var reader io.Reader
		if item.Kind == "register" {
			item.Files, item.Bytes = 0, 0
		} else {
			reader = ehZip(t, m.GID+"/1.jpg", m.GID+"/附录.txt")
			item.Files, item.Bytes = 2, 8
		}
		if err := library.ReceiveEH(ctx, s, scope, ehBatch, item, reader, ctx.Err); err != nil {
			t.Fatal(m, err)
		}
		if ok, err := library.RecoverEH(s, scope, ehBatch, m.GID); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := library.RecoverEH(s, scope, "other", m.GID); err != nil || ok {
			t.Fatal(ok, err)
		}
		if item.Kind == "register" {
			if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(scope.Download), ".ucm-eh-*")); len(matches) > 0 {
				t.Fatal(matches)
			}
		} else {
			ehClean(t, s, scope, m.GID)
			for _, name := range []string{"1.jpg", "附录.txt"} {
				if string(readBytes(t, filepath.Join(scope.Download, m.GID, name))) != "page" {
					t.Fatal("原件变化")
				}
			}
		}
		d, err := s.Detail("ehv:" + m.GID)
		if err != nil || !d.SourceExists {
			t.Fatal(d, err)
		}
		if m.Kind == "restore" {
			if d.Status != "organized" || d.Title != "手工标题" || d.HasToken || len(d.Tags) != 0 {
				t.Fatal(d)
			}
		} else if d.Status != "pending" || d.Title != "合成测试" || !d.HasToken || len(d.Tags) != 1 || d.Category != "Manga" || d.Language != "JA" || d.TitleJapanese != "日文名" {
			t.Fatal(d)
		}
	}
	if _, err := s.Detail("ehv:9"); err != nil {
		t.Fatal("同步误删了未选择记录", err)
	}
	if string(readBytes(t, filepath.Join(scope.Download, "2", "1.jpg"))) != "original" {
		t.Fatal("仅建档改写原件")
	}
	library.EndEH(s, ehBatch)
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, err := os.Lstat(scope.Database + suffix); !os.IsNotExist(err) {
			t.Fatal("sidecar left by receiver", suffix, err)
		}
	}
	if err := library.WithWritable(s, func(db *sql.DB, _ library.Paths) error {
		var current string
		var version int
		if err := db.QueryRow("PRAGMA journal_mode").Scan(&current); err != nil || current != mode {
			t.Fatal(current, err)
		}
		if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 137 {
			t.Fatal(version, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if done := scan(t, s); done.Status != "completed" || done.Result.SourceConflicts != 1 {
		t.Fatal(done)
	}
}

func TestEHRejectsBadZIPAndCollisions(t *testing.T) {
	s, scope := ehSetup(t)
	item := ehNew("42")
	ctx := t.Context()
	if err := library.ReceiveEH(ctx, s, scope, ehBatch, item, ehZip(t, "42/1.jpg"), ctx.Err); !errors.Is(err, library.ErrEHScope) {
		t.Fatal(err)
	}
	ehBegin(t, s, scope)
	for _, names := range [][]string{{"43/1.jpg"}, {"42/../1.jpg"}, {"42/1.jpg", "42/1.JPG"}, {"42/.hidden.jpg"}, {"42/dir/1.jpg"}, {"42/link.jpg"}, {"42/CON.jpg"}, {"42/1.txt"}, {"42/1.jpg", "42/1.jpg"}, {"42/1.jpg", "42/2.txt"}} {
		item.Files = len(names)
		if err := library.ReceiveEH(ctx, s, scope, ehBatch, item, ehZip(t, names...), ctx.Err); err == nil {
			t.Fatal("不应接收", names)
		}
		ehClean(t, s, scope, "42")
	}
	item.Files = 1
	data, err := io.ReadAll(ehZip(t, "42/1.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Replace(data, []byte("page"), []byte("oops"), 1)
	if err := library.ReceiveEH(ctx, s, scope, ehBatch, item, bytes.NewReader(corrupt), ctx.Err); err == nil {
		t.Fatal("未检查 CRC")
	}
	ehClean(t, s, scope, "42")
	// Simulate a second writer introducing a titled original immediately
	// before the exclusive publish, after SQLite already accepted the row.
	check := func() error { return os.Mkdir(filepath.Join(scope.Download, "42-新增"), 0700) }
	if err := library.ReceiveEH(ctx, s, scope, ehBatch, item, bytes.NewReader(data), check); err == nil {
		t.Fatal("同 GID 目录冲突")
	}
	ehClean(t, s, scope, "42")
	if _, err := s.Detail("ehv:42"); err == nil {
		t.Fatal("失败时留下了记录")
	}
	if _, err := os.Stat(filepath.Join(scope.Download, "42")); !os.IsNotExist(err) {
		t.Fatal("不应留下原件", err)
	}
	if ok, err := library.RecoverEH(s, scope, ehBatch, "42"); err != nil || ok {
		t.Fatal(ok, err)
	}
}

func TestEHRestartCleanupAndScope(t *testing.T) {
	s, scope := ehSetup(t)
	ehBegin(t, s, scope)
	ctx := t.Context()
	if err := library.ReceiveEH(ctx, s, scope, ehBatch, ehNew("10"), ehZip(t, "10/1.jpg"), ctx.Err); err != nil {
		t.Fatal(err)
	}
	next := desktop(t, filepath.Dir(scope.Database))
	if ok, err := library.RecoverEH(next, scope, ehBatch, "10"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	ehClean(t, next, scope, "10")
	if _, err := next.Resume(); err != nil {
		t.Fatal(err)
	}
	ehBegin(t, next, scope)
	reject := func() error { return context.Canceled }
	if err := library.ReceiveEH(ctx, next, scope, ehBatch, ehNew("11"), ehZip(t, "11/1.jpg"), reject); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(scope.Download), ".ucm-eh-*"))
	if len(matches) != 1 {
		t.Fatal(matches)
	}
	extra := filepath.Join(matches[0], "book", "unknown.jpg")
	if err := os.WriteFile(extra, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := library.CleanupEH(next, scope, ehBatch, "11"); err == nil {
		t.Fatal("不应删除未知文件")
	}
	if string(readBytes(t, extra)) != "other" {
		t.Fatal("未知文件已变更")
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	ehClean(t, next, scope, "11")
	old := next.Settings()
	changed := old
	changed.Download = t.TempDir()
	for _, p := range []library.Paths{changed, old} {
		if _, err := next.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
			t.Fatal(err)
		}
	}
	if err := library.BeginEH(next, scope.ID, ehBatch); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("切回后旧授权仍有效", err)
	}
	restart := desktop(t, filepath.Dir(scope.Database))
	if _, err := restart.Resume(); err != nil {
		t.Fatal(err)
	}
	if err := library.BeginEH(restart, scope.ID, ehBatch); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("切回后重启恢复旧授权", err)
	}
}

func TestEHNoSourceOrLocalOverlap(t *testing.T) {
	root := t.TempDir()
	s := scanLibrary(t, library.Paths{Database: filepath.Join(root, "test.db"), Export: filepath.Join(root, "export.db")})
	if _, err := library.EHSource(s); err == nil {
		t.Fatal("仅有导出库时不应开放同步")
	}
	p := s.Settings()
	parent := t.TempDir()
	p.Download = filepath.Join(parent, "nested")
	if err := os.Mkdir(p.Download, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveLocalSource(local.Source{Name: "保护", Root: parent}); err != nil {
		t.Fatal(err)
	}
	if _, err := library.EHSource(s); err == nil {
		t.Fatal("与本地来源重叠")
	}
}

func TestEHThousandPreview(t *testing.T) {
	s, scope := ehSetup(t)
	var gids []string
	for i := 1; i <= 1200; i++ {
		gids = append(gids, fmt.Sprint(i))
	}
	items, err := library.PreviewEH(s, scope.ID, gids)
	if err != nil || len(items) != len(gids) {
		t.Fatal(len(items), err)
	}
	for i, item := range items {
		if item.GID != gids[i] || item.Kind != "new" {
			t.Fatal(item)
		}
	}
}

func TestEHStageIntegrityAndCleanupRetry(t *testing.T) {
	s, scope := ehSetup(t)
	ehBegin(t, s, scope)
	ctx := t.Context()
	findStage := func() string {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(filepath.Dir(scope.Download), ".ucm-eh-*"))
		if err != nil || len(found) != 1 {
			t.Fatalf("缺少逐本暂存 %v %v", found, err)
		}
		return found[0]
	}
	// No directories, including the staged one, may count as accepted
	// originals if a local process changes a file before publication.
	change := func() error { return os.WriteFile(filepath.Join(findStage(), "book", "1.jpg"), []byte("other"), 0600) }
	if err := library.ReceiveEH(ctx, s, scope, ehBatch, ehNew("21"), ehZip(t, "21/1.jpg"), change); err == nil {
		t.Fatal("提交前原件已变化")
	}
	if entries, err := os.ReadDir(scope.Download); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	ehClean(t, s, scope, "21")
	// Simulate a decomposed name on a normalizing filesystem.
	if err := library.ReceiveEH(ctx, s, scope, ehBatch, ehNew("22"), ehZip(t, "22/cafe\u0301.jpg"), ctx.Err); err != nil {
		t.Fatal(err)
	}
	stage := findStage()
	// The ZIP is already gone, while cleanup crashed before removing
	// the empty root. A substituted empty directory is still unowned.
	if err := os.Remove(filepath.Join(stage, "received.zip")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(stage, stage+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := library.CleanupEH(s, scope, ehBatch, "22"); err == nil {
		t.Fatal("删除了不属于本批的同名空目录")
	}
	if err := os.Remove(stage); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(stage+"-saved", stage); err != nil {
		t.Fatal(err)
	}
	ehClean(t, s, scope, "22")
	// Only the ownership journal survived the second interruption.
	if err := library.ReceiveEH(ctx, s, scope, ehBatch, ehNew("23"), ehZip(t, "23/1.jpg"), ctx.Err); err != nil {
		t.Fatal(err)
	}
	stage = findStage()
	if err := os.Remove(filepath.Join(stage, "received.zip")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stage); err != nil {
		t.Fatal(err)
	}
	ehClean(t, s, scope, "23")
	if markers, _ := filepath.Glob(filepath.Join(filepath.Dir(scope.Download), ".ucm-owner-*")); len(markers) > 0 {
		t.Fatal(markers)
	}
}

func TestEHStageDoesNotFollowLinks(t *testing.T) {
	s, scope := ehSetup(t)
	ehBegin(t, s, scope)
	ctx := t.Context()
	if err := library.ReceiveEH(ctx, s, scope, ehBatch, ehNew("24"), ehZip(t, "24/1.jpg"), ctx.Err); err != nil {
		t.Fatal(err)
	}
	found, err := filepath.Glob(filepath.Join(filepath.Dir(scope.Download), ".ucm-eh-*"))
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	tmp := filepath.Join(found[0], "received.zip")
	original := filepath.Join(scope.Download, "24", "1.jpg")
	if err := os.Rename(tmp, tmp+"-held"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, tmp); err != nil {
		t.Skip(err)
	}
	if err := library.CleanupEH(s, scope, ehBatch, "24"); err == nil {
		t.Fatal("不应清理被替换的文件")
	}
	if string(readBytes(t, original)) != "page" {
		t.Fatal("清理触及原件")
	}
	if _, err := os.Readlink(tmp); err != nil {
		t.Fatal("不能删除外来链接", err)
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp+"-held", tmp); err != nil {
		t.Fatal(err)
	}
	ehClean(t, s, scope, "24")
}

func TestEHUploadAllowsForegroundEditing(t *testing.T) {
	s, scope := ehSetup(t)
	ehBegin(t, s, scope)
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	result := make(chan error, 1)
	go func() { result <- library.ReceiveEH(t.Context(), s, scope, ehBatch, ehNew("25"), r, t.Context().Err) }()
	z := ehZip(t, "25/1.jpg")
	if _, err := io.CopyN(w, z, 5); err != nil {
		t.Fatal(err)
	}
	// An ordinary edit is allowed during the transfer. Finish sending
	// while the foreground transaction is still holding the writer.
	if err := library.Write(s, func(tx *sql.Tx, _ library.Paths) error {
		if _, err := tx.Exec(`INSERT INTO manga(gid,title,source_path,status,created_at,updated_at)
			VALUES('ehv:26','桌面编辑','','pending','now','now')`); err != nil {
			return err
		}
		if _, err := io.Copy(w, z); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		select {
		case err := <-result:
			t.Fatalf("同步没有等待前台写入 %v", err)
		case <-time.After(80 * time.Millisecond):
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	ehClean(t, s, scope, "25")
	if page, err := s.List(1); err != nil || page.Total != 2 {
		t.Fatal(page, err)
	}
}

func TestEHHistoryAndDownloadIdentity(t *testing.T) {
	s, scope := ehSetup(t)
	_, err := library.NewViewer(s, filepath.Join(filepath.Dir(scope.Database), "viewer"))
	if err != nil {
		t.Fatal(err)
	}
	p := s.Settings()
	p.Download = filepath.Join(scope.Download, "nested")
	if err := os.Mkdir(p.Download, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := library.EHSource(s); err == nil {
		t.Fatal("向历史下载源内部追加")
	}
	other, scope := ehSetup(t)
	ehBegin(t, other, scope)
	swap := func() error {
		if err := os.Rename(scope.Download, scope.Download+"-old"); err != nil {
			return err
		}
		return os.Mkdir(scope.Download, 0700)
	}
	if err := library.ReceiveEH(t.Context(), other, scope, ehBatch, ehNew("27"), ehZip(t, "27/1.jpg"), swap); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("接收期间根目录替换", err)
	}
	for _, root := range []string{scope.Download, scope.Download + "-old"} {
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
	ehClean(t, other, scope, "27")
}

func TestEHRegistrationRejectsChangedFiles(t *testing.T) {
	for _, mode := range []string{"larger", "same-size", "attachment", "new-page", "during"} {
		t.Run(mode, func(t *testing.T) {
			s, scope := ehSetup(t)
			dir := filepath.Join(scope.Download, "52")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			page := filepath.Join(dir, "001.jpg")
			for _, name := range []string{page, filepath.Join(dir, "note.txt")} {
				if err := os.WriteFile(name, []byte("abcd"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			info, err := os.Stat(page)
			if err != nil {
				t.Fatal(err)
			}
			preview, err := library.PreviewEH(s, scope.ID, []string{"52"})
			if err != nil || preview[0].Kind != "register" {
				t.Fatal(preview, err)
			}
			item := library.EHItem{EHMatch: preview[0], Title: "合成测试"}
			ehBegin(t, s, scope)
			update := func() error {
				switch mode {
				case "larger":
					return os.WriteFile(page, []byte("other content"), 0600)
				case "attachment":
					return os.WriteFile(filepath.Join(dir, "note.txt"), []byte("efgh"), 0600)
				case "new-page":
					return os.WriteFile(filepath.Join(dir, "002.jpg"), []byte("new"), 0600)
				}
				if err := os.WriteFile(page, []byte("dcba"), 0600); err != nil {
					return err
				}
				return os.Chtimes(page, info.ModTime(), info.ModTime())
			}
			check := t.Context().Err
			if mode == "during" {
				check = update
			} else if err := update(); err != nil {
				t.Fatal(err)
			}
			if err := library.ReceiveEH(t.Context(), s, scope, ehBatch, item, nil, check); err == nil {
				t.Fatal("changed original accepted")
			}
			if ok, err := library.RecoverEH(s, scope, ehBatch, "52"); err != nil || ok {
				t.Fatal(ok, err)
			}
			if p, err := s.List(1); err != nil || p.Total != 0 {
				t.Fatal(p, err)
			}
		})
	}
}
