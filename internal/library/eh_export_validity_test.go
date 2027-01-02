package library_test

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestEHExportManualRollbackValidity(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sql   string
		valid bool
	}{
		{"missing downloads", "CREATE TABLE other(gid); CREATE TABLE galleries(gid)", false},
		{"missing gid", "CREATE TABLE downloads(title)", false},
		{"not SQLite", "", false},
		{"valid external", `CREATE TABLE downloads(gid); INSERT INTO downloads VALUES(2);
		    CREATE TABLE galleries(gid,title,token); INSERT INTO galleries VALUES(2,'合成样本 X','0123456789')`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := ehSetup(t)
			a := applyExport(t, s, syntheticExport(t, 1))
			bdata := readBytes(t, database(t, "CREATE TABLE downloads(gid,title,token); INSERT INTO downloads VALUES(2,'合成样本 B','0123456789')"))
			b := applyExport(t, s, bdata)
			var x string
			if tc.sql != "" {
				x = database(t, tc.sql)
			} else {
				x = filepath.Join(t.TempDir(), "other.db")
				if err := os.WriteFile(x, []byte("合成文本文件"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			original := readBytes(t, x)
			chooseExportManually(t, s, x)
			want, title := b.Path, "合成样本 B"
			if tc.valid {
				want, title = x, "合成样本 X"
			}
			cdata := syntheticExport(t, 3)
			c := applyExport(t, s, cdata)
			h := manualHistory(t, s)
			if c.Previous != want || h.Previous != want || h.Pending {
				t.Fatalf("仅更新 C 后，回执保留 X=%v，设置保留 B=%v，待清理=%v", c.Previous == x, h.Previous == b.Path, h.Pending)
			}
			if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
				t.Fatal("未清理已过期的 A", err)
			}
			if tc.valid {
				if _, err := os.Stat(b.Path); !os.IsNotExist(err) {
					t.Fatal("可回退至有效 X 时不应继续保留 B", err)
				}
			} else if !bytes.Equal(bdata, readBytes(t, b.Path)) {
				t.Fatal("无效 X 挤掉或改变了 B")
			}
			s = reopenExport(t, s)
			if repeated := applyExport(t, s, cdata); repeated.Path != c.Path || repeated.Previous != want {
				t.Fatal("重启后重复同步 C 改变了当前版本或回退目标", repeated)
			}
			s = reopenExport(t, s)
			h = manualHistory(t, s)
			if h.Previous != want || h.Pending || h.Key == "" {
				t.Fatal("重启后未保留有效回退入口", h)
			}
			if _, err := s.Configure(rollbackRequest(t, s, want, h.Key)); err != nil {
				t.Fatal(err)
			}
			s = reopenExport(t, s)
			if s.Settings().Export != want || manualHistory(t, s).Previous != c.Path {
				t.Fatal("回退后未保留 C")
			}
			checkRollbackScanAndRefresh(t, s, title)
			if !tc.valid && !bytes.Equal(bdata, readBytes(t, b.Path)) {
				t.Fatal("回退后改写了 B")
			}
			if !bytes.Equal(original, readBytes(t, x)) || !bytes.Equal(cdata, readBytes(t, c.Path)) {
				t.Fatal("改写了外部文件 X 或已同步的 C")
			}
		})
	}
}

func checkRollbackScanAndRefresh(t *testing.T, s *library.Service, title string) {
	t.Helper()
	p := s.Settings()
	cookie := "synthetic=local"
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p, Cookie: &cookie}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p.Download, "2"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := scan(t, s); got.Result == nil || got.Result.New != 1 {
		t.Fatal(got)
	}
	if d, err := s.Detail("ehv:2"); err != nil || d.Title != title || !d.HasToken {
		t.Fatal("普通扫描没有读到回退版本的资料", d, err)
	}
	simulateWebsite(t, func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.URL.Path, "/g/2/0123456789") {
			return webPage(403, "")
		}
		return webPage(200, `<div id="gd2"></div><div id="taglist"><table><tr><td class="tc">Artist:</td><td><div class="gt">样本作者</div></td></tr></table></div>`)
	})
	if got := fetchTags(t, s, []string{"ehv:2"}); got.Result.Fetched != 1 {
		t.Fatal(got.Result)
	}
	if d, err := s.Detail("ehv:2"); err != nil || len(d.Tags) != 1 || d.Tags[0].Name != "样本作者" {
		t.Fatal("回退后刷新标签失败", d, err)
	}
}

func TestEHExportInvalidSelectionAfterExternalRollback(t *testing.T) {
	s, _ := ehSetup(t)
	// A previously differed from B by size alone. Once X is ruled out, A
	// must be compared with the incoming export before choosing the history.
	a := database(t, "CREATE TABLE downloads(gid,payload); INSERT INTO downloads VALUES(1,zeroblob(32768))")
	adata := readBytes(t, a)
	chooseExportManually(t, s, a)
	bdata := syntheticExport(t, 2)
	b := applyExport(t, s, bdata)
	if _, err := s.Configure(rollbackRequest(t, s, a, manualHistory(t, s).Key)); err != nil {
		t.Fatal(err)
	}
	x := database(t, "CREATE TABLE other(gid)")
	original := readBytes(t, x)
	chooseExportManually(t, s, x)
	s = reopenExport(t, s)
	r := applyExport(t, s, adata)
	h := manualHistory(t, s)
	if r.Previous != b.Path || h.Previous != b.Path || h.Pending {
		t.Fatalf("同步 A 后应保留不同内容的 B，回执保留 X=%v，回执保留 A=%v，设置保留 B=%v", r.Previous == x, r.Previous == a, h.Previous == b.Path)
	}
	if !bytes.Equal(adata, readBytes(t, a)) || !bytes.Equal(bdata, readBytes(t, b.Path)) || !bytes.Equal(original, readBytes(t, x)) {
		t.Fatal("外部 A、X 或可回退的 B 被改写")
	}
}

func TestEHExportExternalTemporarilyUnavailable(t *testing.T) {
	for _, mode := range []string{"volume", "file", "journal"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := ehSetup(t)
			adata, bdata, cdata := syntheticExport(t, 1), syntheticExport(t, 2), syntheticExport(t, 3)
			a := applyExport(t, s, adata)
			b := applyExport(t, s, bdata)
			x := database(t, "CREATE TABLE downloads(gid); INSERT INTO downloads VALUES(4)")
			original := readBytes(t, x)
			chooseExportManually(t, s, x)
			offline := x
			if mode == "volume" {
				offline = filepath.Dir(x)
			}
			if mode == "journal" {
				if err := os.WriteFile(x+"-wal", []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Rename(offline, offline+".offline"); err != nil {
				t.Fatal(err)
			}
			s = reopenExport(t, s)
			scope, err := library.EHSource(s)
			if err != nil {
				t.Fatal(err)
			}
			if err := library.BeginEH(s, scope.ID, ehBatch); err != nil {
				t.Fatal(err)
			}
			meta := exportMeta(cdata)
			r, receiveErr := library.ReceiveEHExport(t.Context(), s, scope, ehBatch, meta, nil, bytes.NewReader(cdata), t.Context().Err)
			if err := library.CleanupEHExport(s, scope, ehBatch, meta); err != nil {
				t.Fatal(err)
			}
			library.EndEH(s, ehBatch)
			var restored error
			if mode == "journal" {
				restored = os.Remove(x + "-wal")
			} else {
				restored = os.Rename(offline+".offline", offline)
			}
			if restored != nil {
				t.Fatal(restored)
			}
			if !errors.Is(receiveErr, library.ErrEHExportUnavailable) || r.Path != "" || s.Settings().Export != x ||
				!bytes.Equal(readBytes(t, a.Path), adata) || !bytes.Equal(readBytes(t, b.Path), bdata) {
				t.Fatal("无法核实手选文件时应保留配置和两份已知版本", receiveErr)
			}
			if c := applyExport(t, s, cdata); c.Previous != x || c.Warning != "" || !bytes.Equal(readBytes(t, x), original) {
				t.Fatal("恢复后未正常选用外部历史", c)
			}
		})
	}
}

func TestEHExportInvalidSelectionProtectsSharedVersion(t *testing.T) {
	s, _ := ehSetup(t)
	work := s.Settings()
	adata := syntheticExport(t, 1)
	a := applyExport(t, s, adata)
	other := library.Paths{Database: filepath.Join(t.TempDir(), "other.db"), Export: a.Path, Download: t.TempDir()}
	if _, err := s.Configure(library.Setup{Mode: "create", Paths: other}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: work.Database}}); err != nil {
		t.Fatal(err)
	}
	b := applyExport(t, s, syntheticExport(t, 2))
	x := database(t, "CREATE TABLE other(gid)")
	chooseExportManually(t, s, x)
	c := applyExport(t, s, syntheticExport(t, 3))
	h := manualHistory(t, s)
	if h.Previous != b.Path || !h.Pending || c.Warning == "" || s.RetryEHHistory(h.Key) == nil {
		t.Fatal("未同时保留可用 B 和其他工作库使用的 A", h)
	}
	if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: other.Database}}); err != nil {
		t.Fatal(err)
	}
	if s.Settings().Export != a.Path || !bytes.Equal(adata, readBytes(t, a.Path)) {
		t.Fatal("另一工作库的导出库被改动")
	}
}
