package remote_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

func dbOnly(t *testing.T, v phoneBatch, title string) string {
	t.Helper()
	leaseOp(t, v, "claim", 200)
	return fmt.Sprintf(`,"scope":%q,"items":[]`, v.scope) + v.describeExport(t, []library.EHItem{
		{EHMatch: library.EHMatch{GID: "91"}, Title: title},
		{EHMatch: library.EHMatch{GID: "92"}, Title: "未选作品"},
	})
}

func TestEHExportOnlyConfirmationRestartAndHistory(t *testing.T) {
	opt, s, v, p := testBatch(t)
	initial := v.scope
	next := func(title string) string {
		t.Helper()
		v.batch = uuid.NewString()
		v.scope = v.op(t, "source", "", 200)["scope"].(string)
		invitation := dbOnly(t, v, title)
		v.op(t, "request", invitation, 200)
		return invitation
	}
	invitation := next("第一版")
	got := checkProgress(t, s, v.batch, "", "waiting")
	if got.Total != 0 || got.ExportName != "export.db" || got.ExportSize != int64(len(*v.db)) || got.ExportReady {
		t.Fatal(got)
	}
	v.sendExport(t, *v.db, 409)
	v.op(t, "finish", "", 409)
	if opt.Books.Settings() != p {
		t.Fatal("批准前变更了设置")
	}
	checkProgress(t, s, v.batch, "allow", "ready")
	v.op(t, "finish", "", 409)
	v.op(t, "pause", "", 200)
	v.sendExport(t, *v.db, 409)
	v.op(t, "resume", "", 200)
	answer := v.sendExport(t, *v.db, 200)
	first := opt.Books.Settings().Export
	scope := answer["effectiveScope"]
	if scope == initial || scope == nil || answer["exportReady"] != true || first == "" || answer["received"] != float64(0) {
		t.Fatal(answer)
	}
	if data, err := os.ReadFile(first); err != nil || !bytes.Equal(data, *v.db) {
		t.Fatal("未保存原文件", err)
	}
	if out := v.op(t, "request", invitation, 200); out["effectiveScope"] != scope {
		t.Fatal(out)
	}
	if out := v.sendExport(t, []byte("duplicate"), 200); out["effectiveScope"] != scope || opt.Books.Settings().Export != first {
		t.Fatal(out)
	}
	s.ServiceShutdown()
	v.client.CloseIdleConnections()
	// Recreate the durable receiver state immediately before the DB response,
	// after the independent workspace transaction has already committed.
	path := filepath.Join(opt.StateDir, "eh-sync.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var pending map[string]any
	if err = json.Unmarshal(raw, &pending); err != nil {
		t.Fatal(err)
	}
	delete(pending, "Export")
	pending["ExportPending"], pending["State"] = true, "ready"
	raw, _ = json.Marshal(pending)
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s = remote.New(opt)
	defer s.ServiceShutdown()
	v.viewer = connect(t, s.State())
	for range 2 {
		out := v.op(t, "status", "", 200)
		if out["state"] != "paused" || out["exportReady"] != true || out["effectiveScope"] != scope || out["dirty"] != false {
			t.Fatal(out)
		}
	}
	v.op(t, "resume", "", 200)
	out := v.op(t, "finish", `,"clean":true`, 200)
	if out["state"] != "done" || !strings.Contains(fmt.Sprint(out["warning"]), "2 条下载记录") || strings.Contains(fmt.Sprint(out), filepath.Dir(first)) {
		t.Fatal(out)
	}
	if got := checkProgress(t, s, v.batch, "", "done"); got.Warning == "" || got.Staged != 0 || got.ExportPath != first || got.Received != 0 || got.Succeeded != 0 {
		t.Fatal(got)
	}
	next("第二版")
	v.allowBooks(t, s)
	second := opt.Books.Settings().Export
	v.op(t, "stop", `,"clean":true`, 200)
	if first == second || opt.Books.PreviousEHExport() != first || opt.Books.Settings().Export != second {
		t.Fatal("终止后应保留已切换的导出库和上一份")
	}
	next("第二版")
	v.allowBooks(t, s)
	v.op(t, "finish", `,"clean":true`, 200)
	if opt.Books.PreviousEHExport() != first || opt.Books.Settings().Export != second {
		t.Fatal("相同内容不应挤掉旧文件")
	}
	next("第三版")
	v.allowBooks(t, s)
	v.op(t, "finish", `,"clean":true`, 200)
	if _, err := os.Stat(first); !os.IsNotExist(err) || opt.Books.PreviousEHExport() != second {
		t.Fatal("未清理更早副本或丢失上一份", err)
	}
	if got, err := opt.Books.List(1); err != nil || got.Total != 0 {
		t.Fatal("不应将未选书目写入整理列表", err)
	}
	if files, err := os.ReadDir(filepath.Dir(second)); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	if files, err := os.ReadDir(p.Download); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestEHExportInvalidRejectedOrMissing(t *testing.T) {
	for _, why := range []string{"rejected", "digest", "unrelated", "manual", "unapproved"} {
		t.Run(why, func(t *testing.T) {
			opt, s, v, p := testBatch(t)
			selection := v.selectBooks(t, []string{"38"})
			without, _, _ := strings.Cut(selection, `,"export":`)
			v.op(t, "request", without, 400)
			if why == "unrelated" {
				selection = without + v.describeExport(t, []library.EHItem{{EHMatch: library.EHMatch{GID: "38"}, Title: "无关标题"}})
			}
			v.op(t, "request", selection, 200)
			if why == "rejected" {
				checkProgress(t, s, v.batch, "stop", "stopped")
			} else {
				checkProgress(t, s, v.batch, "allow", "ready")
				v.book(t, "38", phoneZIP(t, "38"), 409)
				switch why {
				case "manual":
					p.Export = filepath.Join(t.TempDir(), "manual.db")
					if err := os.WriteFile(p.Export, *v.db, 0600); err != nil {
						t.Fatal(err)
					}
					if _, err := opt.Books.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
						t.Fatal(err)
					}
				case "unapproved":
					other := v
					other.token = v.login(t, "合成手机乙")
					other.sendExport(t, *v.db, 404)
					v.op(t, "stop", "", 200)
				case "digest":
					(*v.db)[0] ^= 1
				}
				if why != "unapproved" {
					if out := v.sendExport(t, *v.db, 409); out["code"] != "changed" {
						t.Fatal(out)
					}
				}
			}
			got := checkProgress(t, s, v.batch, "", "stopped")
			if got.ExportReady || got.Dirty || got.Succeeded != 0 || opt.Books.Settings().Export != p.Export {
				t.Fatal(got)
			}
			if files, err := os.ReadDir(p.Download); err != nil || len(files) != 0 {
				t.Fatal(files, err)
			}
		})
	}
}

// Keep the realistic TLS upload opt-in. At 20 Mbit/s the legal selection
// alone outlasts the reading service's normal twelve-second request limit.
type pacedSelection struct {
	*bytes.Reader
	next int
}

func (p *pacedSelection) Read(b []byte) (int, error) {
	if p.next >= 512<<10 {
		time.Sleep(210 * time.Millisecond)
		p.next = 0
	}
	n, err := p.Reader.Read(b)
	p.next += n
	return n, err
}

func TestEHSelection32MiBBoundary(t *testing.T) {
	if os.Getenv("UCM_TEST_EH_THOUSAND") != "1" {
		t.Skip("set UCM_TEST_EH_THOUSAND=1")
	}
	_, s, v, _ := testBatch(t)
	const limit = 32 << 20
	books := make([]library.EHItem, 2048)
	for i := range books {
		books[i] = library.EHItem{EHMatch: library.EHMatch{GID: fmt.Sprint(i + 1), Kind: "new"}, Files: 1, Bytes: 3, Title: strings.Repeat("图", 5300)}
	}
	// The SQLite length changes with the titles, but its digit count and
	// digest length stay constant. The test binds real matching DB bytes.
	body := func() []byte {
		meta, data := remote.SyntheticEHExport(t, books)
		*v.db = data
		raw, err := json.Marshal(map[string]any{"batch": v.batch, "scope": v.scope, "export": meta, "items": books})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	room := limit - len(body())
	for i := range books {
		n := min(room, 16384-len(books[i].Title))
		books[i].Title += strings.Repeat("x", n)
		room -= n
	}
	raw := body()
	if room != 0 || len(raw) != limit {
		t.Fatal(room, len(raw))
	}
	leaseOp(t, v, "claim", 200)
	v.client.Timeout = 60 * time.Second
	for _, over := range []bool{true, false} {
		size := int64(len(raw))
		var r io.Reader = &pacedSelection{Reader: bytes.NewReader(raw)}
		want := 200
		if over {
			size++
			want = 400
			r = io.MultiReader(bytes.NewReader(raw), strings.NewReader(" "))
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, v.url+"sync/request", r)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+v.token)
		req.Header.Set("X-Batch", v.batch)
		req.ContentLength = size
		start := time.Now()
		res, err := v.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		err = json.NewDecoder(res.Body).Decode(&out)
		res.Body.Close()
		if err != nil || res.StatusCode != want || over && out["code"] != "invalid" || !over && (out["state"] != "waiting" || time.Since(start) < 12*time.Second) {
			t.Fatal(res.StatusCode, out, err)
		}
		t.Logf("%d bytes status %d elapsed %v", size, res.StatusCode, time.Since(start))
	}
	v.allowBooks(t, s)
	if got := checkProgress(t, s, v.batch, "stop", "stopped"); !got.ExportReady || got.Total != len(books) {
		t.Fatal("完整选择未通过接收验证")
	}
}

func TestEHExportCompletionCountsDistinctFoldersOnly(t *testing.T) {
	opt, s, v, p := testBatch(t)
	for _, name := range []string{"41", "41-同一编号", "041-同一本", "0", "not-a-gallery"} {
		if err := os.Mkdir(filepath.Join(p.Download, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p.Download, "93"), []byte("not a folder"), 0600); err != nil {
		t.Fatal(err)
	}
	selection, _, _ := strings.Cut(v.selectBooks(t, []string{"38"}), `,"export":`)
	exported := []library.EHItem{
		{EHMatch: library.EHMatch{GID: "38"}, Title: "合成 38"},
		{EHMatch: library.EHMatch{GID: "41"}, Title: "跳过"},
		{EHMatch: library.EHMatch{GID: "92"}, Title: "仅导出记录"},
	}
	v.op(t, "request", selection+v.describeExport(t, exported), 200)
	v.allowBooks(t, s)
	v.book(t, "38", phoneZIP(t, "38"), 200)
	out := v.op(t, "finish", `,"clean":true`, 200)
	desktop := checkProgress(t, s, v.batch, "", "done")
	if out["warning"] != desktop.Warning || !strings.Contains(desktop.Warning, "3 条下载记录，下载目录中可识别 2 本漫画") || desktop.Succeeded != 1 {
		t.Fatal(out, desktop)
	}
	if page, err := opt.Books.List(1); err != nil || page.Total != 1 || page.Items[0].GID != "ehv:38" {
		t.Fatal(page, err)
	}
}

func TestEHCompletionWarningLifecycle(t *testing.T) {
	for _, stop := range []bool{false, true} {
		_, s, v, _ := testBatch(t)
		requestEHSelection(t, v, "38")
		v.allowBooks(t, s)
		out := v.op(t, "finish", `,"failed":[{"gid":"38","reason":"合成失败"}],"clean":true`, 200)
		if out["warning"] == nil || checkProgress(t, s, v.batch, "", "done").Warning == "" {
			t.Fatal("missing first completion warning", out)
		}
		check := func(op, state string) {
			t.Helper()
			out := v.op(t, op, "", 200)
			if out["state"] != state || out["warning"] != nil || checkProgress(t, s, v.batch, "", state).Warning != "" {
				t.Fatal("stale completion statistics", op, out)
			}
		}
		check("resume", "ready")
		check("pause", "paused")
		if stop {
			check("stop", "stopped")
		} else {
			check("resume", "ready")
			v.book(t, "38", phoneZIP(t, "38"), 200)
			check("finish", "done")
		}
	}
}

func TestEHExportRetryAndSettingsCleanup(t *testing.T) {
	opt, s, v, _ := testBatch(t)
	books := opt.Books
	approve := func(title string) {
		t.Helper()
		v.batch = uuid.NewString()
		v.scope = v.op(t, "source", "", 200)["scope"].(string)
		v.op(t, "request", dbOnly(t, v, title), 200)
		checkProgress(t, s, v.batch, "allow", "ready")
	}
	finish := func() string {
		t.Helper()
		v.sendExport(t, *v.db, 200)
		v.op(t, "finish", `,"clean":true`, 200)
		return books.Settings().Export
	}
	approve("A")
	a := finish()
	approve("B")
	b := finish()
	// Synthetic neighbor files owned solely by this test.
	hold := func(file string) func() {
		t.Helper()
		if err := os.WriteFile(file+"-wal", []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		return func() {
			if err := os.Remove(file + "-wal"); err != nil {
				t.Fatal(err)
			}
		}
	}
	approve("B")
	release := hold(b)
	if out := v.sendExport(t, *v.db, 409); out["code"] != "retry" {
		t.Fatal(out)
	}
	if p := checkProgress(t, s, v.batch, "", "paused"); !strings.Contains(p.Reason, "核实") || p.ExportReady || p.Dirty || books.Settings().Export != b || books.PreviousEHExport() != a {
		t.Fatal(p)
	}
	release()
	v.op(t, "resume", "", 200)
	if finish() != b || books.PreviousEHExport() != a {
		t.Fatal("duplicate export displaced a valid rollback")
	}
	release = hold(a)
	if p := checkProgress(t, s, v.batch, "", "done"); p.PreviousExport != "" {
		t.Fatal("advertised an unavailable rollback", p)
	}
	approve("C")
	c := finish()
	p := checkProgress(t, s, v.batch, "", "done")
	if !p.HistoryPending || p.HistoryKey == "" || p.PreviousExport != b || p.Warning == "" {
		t.Fatal(p)
	}
	external := filepath.Join(t.TempDir(), "外部.db")
	if err := os.WriteFile(external, *v.db, 0600); err != nil {
		t.Fatal(err)
	}
	current := p
	for _, path := range []string{"", external, c} {
		paths := books.Settings()
		paths.Export = path
		if _, err := books.Configure(library.Setup{Mode: "save", Paths: paths}); err != nil {
			t.Fatal(err)
		}
		before := current.HistoryKey
		current = checkProgress(t, s, v.batch, "", "done")
		if !current.HistoryPending || current.HistoryUnknown || current.HistoryKey == "" || current.HistoryKey == before {
			t.Fatal("重试应取得当前配置的回执", current)
		}
	}
	release()
	for _, action := range []string{"history", "history:" + p.HistoryKey} {
		if _, err := s.EHSync(v.batch, action, true); err == nil {
			t.Fatal("没有提交最新回执的清理请求应当失效")
		}
		if _, err := os.Stat(a); err != nil {
			t.Fatal("旧窗口触发了清理", err)
		}
	}
	h, err := books.EHHistory()
	if err != nil || !h.Pending || h.Key != current.HistoryKey {
		t.Fatal(h, err)
	}
	if err := books.RetryEHHistory(h.Key); err != nil {
		t.Fatal(err)
	}
	if after := checkProgress(t, s, v.batch, "", "done"); after.HistoryPending || after.Warning != p.Warning || after.PreviousExport != b {
		t.Fatal("settings cleanup did not refresh the sync view independently of the completion warning", after)
	}
}
