package library_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ulleo/ucm/internal/library"
)

func syntheticExport(t *testing.T, n int) []byte {
	t.Helper()
	return readBytes(t, database(t, fmt.Sprintf("CREATE TABLE downloads(gid,title); INSERT INTO downloads VALUES(%d,'样本')", n)))
}

func exportMeta(data []byte) library.EHExport {
	return library.EHExport{Name: "样本 12:34.db", Bytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
}

func applyExport(t *testing.T, s *library.Service, data []byte, items ...library.EHItem) library.EHExportReceipt {
	t.Helper()
	scope, err := library.EHSource(s)
	if err != nil {
		t.Fatal(err)
	}
	batch := uuid.NewString()
	if err := library.BeginEH(s, scope.ID, batch); err != nil {
		t.Fatal(err)
	}
	defer library.EndEH(s, batch)
	meta := exportMeta(data)
	if err := library.ReserveEHExport(s, scope, batch, meta); err != nil {
		t.Fatal(err)
	}
	r, err := library.ReceiveEHExport(t.Context(), s, scope, batch, meta, items, bytes.NewReader(data), t.Context().Err)
	if err != nil {
		t.Fatal(err)
	}
	expected := scope
	expected.ID = r.Scope.ID
	if r.Scope != expected || expected.ID == "" || r.Path != s.Settings().Export || !bytes.Equal(data, readBytes(t, r.Path)) {
		t.Fatal(r)
	}
	if got, err := library.EHSource(s); err != nil || got.ID != r.Scope.ID {
		t.Fatal(got, err)
	}
	for range 2 {
		if err := library.CleanupEHExport(s, scope, batch, meta); err != nil {
			t.Fatal(err)
		}
		recovered, err := library.RecoverEHExport(s, scope, batch, meta)
		recovered.Warning = r.Warning
		if err != nil || recovered != r {
			t.Fatal(recovered, r, err)
		}
	}
	return r
}

func reopenExport(t *testing.T, s *library.Service) *library.Service {
	t.Helper()
	next := desktop(t, filepath.Dir(s.Settings().Database))
	if _, err := next.Resume(); err != nil {
		t.Fatal(err)
	}
	return next
}

func TestEHExportHistory(t *testing.T) {
	s, _ := ehSetup(t)
	original := database(t, "CREATE TABLE downloads(gid)")
	before := readBytes(t, original)
	p := s.Settings()
	p.Export = original
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	a := applyExport(t, s, syntheticExport(t, 1))
	if a.Warning != "" || a.Previous != original || s.PreviousEHExport() != original {
		t.Fatal(a)
	}
	s = reopenExport(t, s)
	bdata := syntheticExport(t, 2)
	b := applyExport(t, s, bdata)
	if b.Warning != "" || b.Previous != a.Path || s.PreviousEHExport() != a.Path {
		t.Fatal(b)
	}
	s = reopenExport(t, s)
	repeated := applyExport(t, s, bdata)
	if repeated.Path != b.Path || repeated.Previous != a.Path || repeated.Scope.ID != b.Scope.ID {
		t.Fatal(repeated)
	}
	c := applyExport(t, s, syntheticExport(t, 3))
	if c.Warning != "" || c.Previous != b.Path || s.PreviousEHExport() != b.Path || library.EHExportHistoryPending(s) {
		t.Fatal(c)
	}
	if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
		t.Fatal("更早的自建历史副本未清理", err)
	}
	if !bytes.Equal(before, readBytes(t, original)) {
		t.Fatal("手选原件被修改")
	}
	if files, err := os.ReadDir(filepath.Dir(c.Path)); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	s = reopenExport(t, s)
	p = s.Settings()
	p.Export = s.PreviousEHExport()
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p, ExpectedExport: &b.Path}); err == nil {
		t.Fatal("过期的设置窗口修改了新导出库")
	}
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p, ExpectedExport: &c.Path}); err != nil {
		t.Fatal(err)
	}
	if s.Settings().Export != b.Path || s.PreviousEHExport() != c.Path {
		t.Fatal(s.Settings())
	}
	d := applyExport(t, s, syntheticExport(t, 4))
	if d.Warning != "" || d.Previous != b.Path {
		t.Fatal(d)
	}
	if _, err := os.Stat(c.Path); !os.IsNotExist(err) {
		t.Fatal("回退后错误保留了更早版本", err)
	}
}

func TestEHExportRejectsWrongInputs(t *testing.T) {
	s, scope := ehSetup(t)
	ehBegin(t, s, scope)
	defer library.EndEH(s, ehBatch)
	base := syntheticExport(t, 1)
	for _, tc := range []struct {
		name string
		data []byte
		item library.EHItem
	}{
		{"invalid", []byte("synthetic"), library.EHItem{}},
		{"wrong database", readBytes(t, database(t, "CREATE TABLE manga(gid)")), library.EHItem{}},
		{"missing", base, library.EHItem{EHMatch: library.EHMatch{GID: "2", Kind: "new"}}},
		{"duplicate", readBytes(t, database(t, "CREATE TABLE downloads(gid); INSERT INTO downloads VALUES(1),(1)")), library.EHItem{EHMatch: library.EHMatch{GID: "1", Kind: "new"}}},
		{"title", base, library.EHItem{EHMatch: library.EHMatch{GID: "1", Kind: "new"}, Title: "另一条"}},
		{"token", base, library.EHItem{EHMatch: library.EHMatch{GID: "1", Kind: "register"}, Title: "样本", Token: "other"}},
		{"digest", base, library.EHItem{}},
		{"size", base, library.EHItem{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := exportMeta(tc.data)
			switch tc.name {
			case "digest":
				meta.SHA256 = exportMeta([]byte("x")).SHA256
			case "size":
				meta.Bytes++
			}
			var items []library.EHItem
			if tc.item.GID != "" {
				items = []library.EHItem{tc.item}
			}
			r, err := library.ReceiveEHExport(t.Context(), s, scope, ehBatch, meta, items, bytes.NewReader(tc.data), t.Context().Err)
			if !errors.Is(err, library.ErrEHExportInvalid) || r.Scope.ID != "" || s.Settings().Export != "" {
				t.Fatal(r, err)
			}
			if err := library.CleanupEHExport(s, scope, ehBatch, meta); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEHExportOtherLibraryAndChangedFiles(t *testing.T) {
	for _, mode := range []string{"shared", "alias", "modified", "hardlink", "sidecar"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := ehSetup(t)
			p := s.Settings()
			a := applyExport(t, s, syntheticExport(t, 1))
			before := readBytes(t, a.Path)
			switch mode {
			case "shared", "alias":
				export := a.Path
				if mode == "alias" {
					export = filepath.Join(t.TempDir(), "chosen.db")
					if err := os.Symlink(a.Path, export); err != nil {
						t.Skip(err)
					}
				}
				other := library.Paths{Database: filepath.Join(t.TempDir(), "other.db"), Download: t.TempDir(), Export: export}
				if _, err := s.Configure(library.Setup{Mode: "create", Paths: other}); err != nil {
					t.Fatal(err)
				}
				if s.PreviousEHExport() != "" {
					t.Fatal("另一个工作库获取到旧库回退路径")
				}
				other.Export = ""
				if _, err := s.Configure(library.Setup{Mode: "save", Paths: other}); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: p.Database}}); err != nil {
					t.Fatal(err)
				}
			}
			s = reopenExport(t, s)
			b := applyExport(t, s, syntheticExport(t, 2))
			switch mode {
			case "modified":
				before[25] ^= 1
				if err := os.WriteFile(a.Path, before, 0600); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(a.Path, filepath.Join(t.TempDir(), "other.db")); err != nil {
					t.Skip(err)
				}
			case "sidecar":
				if err := os.WriteFile(a.Path+"-wal", []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			c := applyExport(t, s, syntheticExport(t, 3))
			if c.Warning == "" || c.Previous != b.Path || s.PreviousEHExport() != b.Path || !library.EHExportHistoryPending(s) {
				t.Fatal(c)
			}
			s = reopenExport(t, s)
			if !library.EHExportHistoryPending(s) || library.RetryEHExportCleanup(s, c.Scope) == nil || !bytes.Equal(before, readBytes(t, a.Path)) {
				t.Fatal("不确定的历史副本未保留")
			}
			if mode == "sidecar" {
				if err := os.Remove(a.Path + "-wal"); err != nil {
					t.Fatal(err)
				}
				if err := library.RetryEHExportCleanup(s, library.EHScope{DatabaseID: "different"}); !errors.Is(err, library.ErrEHScope) || !bytes.Equal(before, readBytes(t, a.Path)) {
					t.Fatal("其他工作库的操作清理了当前工作库", err)
				}
				if err := library.RetryEHExportCleanup(s, c.Scope); err != nil || library.EHExportHistoryPending(s) {
					t.Fatal(err)
				}
				if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
					t.Fatal("清理障碍解除后仍有残留")
				}
			} else {
				d := applyExport(t, s, syntheticExport(t, 4))
				if d.Warning == "" || d.Previous != c.Path || !bytes.Equal(before, readBytes(t, a.Path)) {
					t.Fatal(d)
				}
				if _, err := os.Stat(b.Path); !os.IsNotExist(err) {
					t.Fatal("一个残留不应阻断其余历史清理")
				}
			}
		})
	}
}

func TestEHExportLostReceiptAndRollback(t *testing.T) {
	for _, commit := range []bool{false, true} {
		t.Run(fmt.Sprint(commit), func(t *testing.T) {
			s, scope := ehSetup(t)
			p := s.Settings()
			seedScanRows(t, s, "INSERT INTO manga(gid,title,status,source_path,created_at,updated_at) VALUES ('ehv:1','整理资料','pending',?,'2026-01-01','2026-01-01')", filepath.Join(p.Download, "1"))
			if !commit {
				seedScanRows(t, s, "CREATE TRIGGER bad AFTER INSERT ON config WHEN new.key='desktop.eh_export_receipt' BEGIN UPDATE manga SET title='错误'; END")
			}
			ehBegin(t, s, scope)
			data := syntheticExport(t, 1)
			meta := exportMeta(data)
			reader := bytes.NewReader(data)
			var progress int64
			ctx := library.WithEHReadProgress(t.Context(), func(n int64) {
				if reader.Len() != 0 {
					t.Fatal("手机上传期间发送了本地读取进度")
				}
				progress += n
			})
			receipt, err := library.ReceiveEHExport(ctx, s, scope, ehBatch, meta, nil, reader, ctx.Err)
			if (err == nil) != commit || progress == 0 {
				t.Fatal(receipt, err, progress)
			}
			// Simulate reopening before the remote log or temp cleanup sees
			// the outcome. Do not interrupt a real SQLite transaction.
			next := desktop(t, filepath.Dir(p.Database))
			if err := library.ReserveEHExport(next, scope, ehBatch, meta); err != nil {
				t.Fatal(err)
			}
			if _, err := next.Resume(); err != nil {
				t.Fatal(err)
			}
			recovered, err := library.RecoverEHExport(next, scope, ehBatch, meta)
			if err != nil || recovered != receipt || (recovered.Scope.ID != "") != commit {
				t.Fatal(recovered, err)
			}
			if !commit {
				// A complete unpublished DB exists, but the original source
				// is temporarily unavailable. Its removal must wait.
				if err := os.Rename(p.Download, p.Download+".offline"); err != nil {
					t.Fatal(err)
				}
				if err := library.CleanupEHExport(next, scope, ehBatch, meta); err == nil {
					t.Fatal("原来源离线时未保留待核实的副本")
				}
				store := filepath.Join(filepath.Dir(p.Database), "profile", "ehviewer-exports")
				if entries, err := os.ReadDir(store); err != nil || len(entries) != 1 {
					t.Fatal(entries, err)
				}
				if err := os.Rename(p.Download+".offline", p.Download); err != nil {
					t.Fatal(err)
				}
			}
			if err := library.CleanupEHExport(next, scope, ehBatch, meta); err != nil {
				t.Fatal(err)
			}
			if commit {
				if err := library.VerifyEHSource(next, scope); !errors.Is(err, library.ErrEHScope) {
					t.Fatal("原授权不能继续接收", err)
				}
				if err := library.VerifyEHSource(next, receipt.Scope); err != nil {
					t.Fatal(err)
				}
				p.Export = receipt.Path
			}
			if next.Settings() != p {
				t.Fatal("其他工作库设置被改变", next.Settings(), p)
			}
			if d, err := next.Detail("ehv:1"); err != nil || d.Title != "整理资料" {
				t.Fatal(d, err)
			}
			dir := filepath.Join(filepath.Dir(p.Database), "profile", "ehviewer-exports")
			if entries, err := os.ReadDir(dir); err != nil || commit && len(entries) != 1 || !commit && len(entries) != 0 {
				t.Fatal(entries, err)
			}
		})
	}
}

func TestEHExportSplitMetadataScanAndRefresh(t *testing.T) {
	s, _ := ehSetup(t)
	p := s.Settings()
	cookie := "synthetic=local"
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p, Cookie: &cookie}); err != nil {
		t.Fatal(err)
	}
	for _, gid := range []string{"1", "2"} {
		if err := os.Mkdir(filepath.Join(p.Download, gid), 0700); err != nil {
			t.Fatal(err)
		}
	}
	data := readBytes(t, database(t, `
	CREATE TABLE downloads(gid,title,title_jpn);
	INSERT INTO downloads VALUES(1,'合成测试',null),(2,'',null),(3,'未选',null),(3,'未选重复',null);
	CREATE TABLE galleries(gid,Title,TitleJpn,Token,Category,SimpleLanguage);
	INSERT INTO galleries VALUES(1,'被覆盖','日文名','0123456789',2,'JA'),(4,'无下载',null,null,1,null);
	CREATE TABLE gallery_tags(gid,Artist,FEMALE);
	INSERT INTO gallery_tags VALUES(1,' 作者 ',' one,two ')`))
	book := ehNew("1")
	book.Token = "0123456789"
	book.Kind = "register"
	book.Tags = append(book.Tags, library.TagKey{Namespace: "tag", Name: "one"}, library.TagKey{Namespace: "tag", Name: "two"})
	fallback := library.EHItem{EHMatch: library.EHMatch{GID: "2", Kind: "new"}, Title: "手机目录名"}
	r := applyExport(t, s, data, book, fallback)
	if r.Count != 3 {
		t.Fatal(r)
	}
	if _, err := s.Detail("ehv:1"); err == nil {
		t.Fatal("切换导出库触发了扫描")
	}
	if got := scan(t, s); got.Result == nil || got.Result.New != 2 {
		t.Fatal(got)
	}
	d, err := s.Detail("ehv:1")
	if err != nil || d.Title != "合成测试" || d.TitleJapanese != "日文名" || d.Language != "JA" || d.Category != "Manga" || !d.HasToken || len(d.Tags) != 3 {
		t.Fatal(d, err)
	}
	simulateWebsite(t, func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.URL.Path, "/g/1/0123456789") {
			return webPage(403, "")
		}
		return webPage(200, `<div id="gd2"><h1 id="gn">模拟刷新</h1></div>
		<div id="taglist"><table><tr><td class="tc">Artist:</td><td><div class="gt"><a>作者</a></div></td></tr></table></div>`)
	})
	if got := fetchTags(t, s, []string{"ehv:1"}); got.Result.Fetched != 1 {
		t.Fatal(got.Result)
	}
	if !bytes.Equal(readBytes(t, r.Path), data) {
		t.Fatal("扫描或标签刷新改动了导出库")
	}
}

func TestEHExportCancelOrChangeDuringTransfer(t *testing.T) {
	for _, mode := range []string{"cancel", "source", "verify", "temporary replacement"} {
		t.Run(mode, func(t *testing.T) {
			s, scope := ehSetup(t)
			ehBegin(t, s, scope)
			defer library.EndEH(s, ehBatch)
			data := syntheticExport(t, 1)
			meta := exportMeta(data)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := s.Settings()
			dir := filepath.Join(filepath.Dir(p.Database), "profile", "ehviewer-exports")
			var target string
			reader := &onEHRead{Reader: bytes.NewReader(data), first: func() {
				if _, err := s.List(1); err != nil {
					t.Fatal("上传中不能阅读", err)
				}
				switch mode {
				case "cancel":
					cancel()
				case "source":
					p.Download = t.TempDir()
					if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
						t.Fatal(err)
					}
				case "temporary replacement":
					files, err := os.ReadDir(dir)
					if err != nil || len(files) != 1 {
						t.Fatal(files, err)
					}
					target = filepath.Join(dir, files[0].Name())
					if err := os.Rename(target, target+".original"); err != nil {
						t.Skip(err)
					}
					if err := os.WriteFile(target, []byte("保留"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}}
			if mode == "verify" {
				ctx = library.WithEHReadProgress(ctx, func(int64) { cancel() })
			}
			if r, err := library.ReceiveEHExport(ctx, s, scope, ehBatch, meta, nil, reader, ctx.Err); err == nil || r.Scope.ID != "" || s.Settings().Export != "" {
				t.Fatal(r, err)
			}
			s = reopenExport(t, s)
			err := library.CleanupEHExport(s, scope, ehBatch, meta)
			if mode == "temporary replacement" {
				if err == nil || string(readBytes(t, target)) != "保留" {
					t.Fatal("不得删除同名替换件", err)
				}
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(target+".original", target); err != nil {
					t.Fatal(err)
				}
				err = library.CleanupEHExport(s, scope, ehBatch, meta)
			}
			if err != nil {
				t.Fatal(err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal(files, err)
			}
		})
	}
}

func TestEHExportBindingAcrossResume(t *testing.T) {
	s, scope := ehSetup(t)
	ehBegin(t, s, scope)
	data := syntheticExport(t, 1)
	meta := exportMeta(data)
	r, err := library.ReceiveEHExport(t.Context(), s, scope, ehBatch, meta, nil, bytes.NewReader(data), t.Context().Err)
	if err != nil {
		t.Fatal(err)
	}
	if err := library.CleanupEHExport(s, scope, ehBatch, meta); err != nil {
		t.Fatal(err)
	}
	s = reopenExport(t, s)
	if err := library.VerifyEHExport(s, scope, ehBatch, meta); err != nil {
		t.Fatal(err)
	}
	if err := library.VerifyEHExport(s, scope, uuid.NewString(), meta); !errors.Is(err, library.ErrEHScope) {
		t.Fatal(err)
	}
	meta.Name = "another"
	if err := library.VerifyEHExport(s, scope, ehBatch, meta); !errors.Is(err, library.ErrEHScope) {
		t.Fatal(err)
	}
	meta = exportMeta(data)
	info, err := os.Stat(r.Path)
	if err != nil {
		t.Fatal(err)
	}
	data[25] ^= 1
	if err := os.WriteFile(r.Path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(r.Path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := library.VerifyEHExport(s, scope, ehBatch, meta); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("等长改写不能沿用授权", err)
	}
	if got, err := library.RecoverEHExport(s, scope, ehBatch, meta); err != nil || got != r {
		t.Fatal("文件被改动不能抹去已提交回执", got, err)
	}
	ehBegin(t, s, r.Scope)
	defer library.EndEH(s, ehBatch)
	if err := library.ReceiveEH(t.Context(), s, r.Scope, ehBatch, ehNew("1"), ehZip(t, "1/001.jpg"), t.Context().Err); !errors.Is(err, library.ErrEHScope) {
		t.Fatal("提交漫画前未复核导出库", err)
	}
	ehClean(t, s, r.Scope, "1")
	if _, err := os.Stat(filepath.Join(scope.Download, "1")); !os.IsNotExist(err) {
		t.Fatal("导出库变化后仍写入了下载源")
	}
}

func TestEHExportStoreRejectsSourceAndAliases(t *testing.T) {
	for _, mode := range []string{"alias", "nested", "ancestor"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			store := filepath.Join(root, "profile", "ehviewer-exports")
			p := library.Paths{Database: filepath.Join(root, "work.db"), Download: t.TempDir()}
			switch mode {
			case "alias":
				if err := os.Mkdir(filepath.Dir(store), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(p.Download, store); err != nil {
					t.Skip(err)
				}
			case "nested":
				p.Download = filepath.Join(store, "other")
				if err := os.MkdirAll(p.Download, 0700); err != nil {
					t.Fatal(err)
				}
			case "ancestor":
				p.Download = store
				if err := os.MkdirAll(store, 0700); err != nil {
					t.Fatal(err)
				}
			}
			s := scanLibrary(t, p)
			scope, err := library.EHSource(s)
			if err != nil {
				t.Fatal(err)
			}
			ehBegin(t, s, scope)
			defer library.EndEH(s, ehBatch)
			data := syntheticExport(t, 1)
			meta := exportMeta(data)
			body := bytes.NewReader(data)
			if r, err := library.ReceiveEHExport(t.Context(), s, scope, ehBatch, meta, nil, body, t.Context().Err); err == nil || r.Scope.ID != "" || body.Len() != len(data) {
				t.Fatal(r, err)
			}
			if err := library.CleanupEHExport(s, scope, ehBatch, meta); err != nil {
				t.Fatal(err)
			}
			if entries, err := os.ReadDir(p.Download); err != nil || len(entries) != 0 {
				t.Fatal(entries, err)
			}
		})
	}
}
