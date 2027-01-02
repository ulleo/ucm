package remote_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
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

type phoneBatch struct {
	viewer
	token, batch, scope string
	db                  *[]byte
}

func (v phoneBatch) op(t *testing.T, op string, extra string, code int) map[string]any {
	t.Helper()
	return v.post(t, "sync/"+op, v.token, fmt.Sprintf(`{"batch":%q%s}`, v.batch, extra), code)
}

func (v phoneBatch) selectBooks(t *testing.T, gids []string) string {
	t.Helper()
	v.op(t, "claim", fmt.Sprintf(`,"scope":%q`, v.scope), 200)
	data, _ := json.Marshal(gids)
	matches := v.post(t, "sync/preview", v.token, fmt.Sprintf(`{"batch":%q,"scope":%q,"gids":%s}`, v.batch, v.scope, data), 200)["items"].([]any)
	for _, raw := range matches {
		b := raw.(map[string]any)
		b["title"] = "合成 " + b["gid"].(string)
		b["files"], b["bytes"] = 1, 3
		if b["kind"] == "register" {
			b["files"], b["bytes"] = 0, 0
			req := fmt.Sprintf(`{"batch":%q,"scope":%q,"gid":%q,"identity":%q}`, v.batch, v.scope, b["gid"], b["identity"])
			b["identity"] = v.post(t, "sync/prepare", v.token, req, 200)["identity"]
		}
	}
	items, _ := json.Marshal(matches)
	var books []library.EHItem
	if err := json.Unmarshal(items, &books); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`,"scope":%q,"items":%s`, v.scope, items) + v.describeExport(t, books)
}

func (v phoneBatch) describeExport(t *testing.T, books []library.EHItem) string {
	t.Helper()
	meta, data := remote.SyntheticEHExport(t, books)
	*v.db = data
	raw, _ := json.Marshal(meta)
	return `,"export":` + string(raw)
}

func (v phoneBatch) sendExport(t *testing.T, data []byte, status int) map[string]any {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, v.url+"sync/export", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+v.token)
	req.Header.Set("X-Batch", v.batch)
	req.Header.Set("Content-Type", "application/octet-stream")
	response, err := v.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var out map[string]any
	if err = json.NewDecoder(response.Body).Decode(&out); err != nil || response.StatusCode != status {
		t.Fatalf("export %d %+v %v", response.StatusCode, out, err)
	}
	return out
}

func (v phoneBatch) allowBooks(t *testing.T, s *remote.Service) remote.EHProgress {
	t.Helper()
	p := checkProgress(t, s, v.batch, "allow", "ready")
	if p.ExportName != "export.db" || p.ExportSize != int64(len(*v.db)) || p.ExportReady {
		t.Fatal(p)
	}
	if out := v.sendExport(t, *v.db, 200); out["exportReady"] != true || out["dirty"] != false || out["effectiveScope"] == "" || out["exportBytes"] != float64(len(*v.db)) {
		t.Fatal(out)
	}
	return p
}

func phoneZIP(t *testing.T, gid string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, err := z.Create(gid + "/001.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (v phoneBatch) upload(gid string, body io.Reader, length int64) (*http.Response, error) {
	req, _ := http.NewRequest(http.MethodPost, v.url+"sync/book", body)
	req.ContentLength = length
	req.Header.Set("Authorization", "Bearer "+v.token)
	req.Header.Set("X-Batch", v.batch)
	req.Header.Set("X-Gid", gid)
	return v.client.Do(req)
}

func (v phoneBatch) book(t *testing.T, gid string, data []byte, code int) map[string]any {
	t.Helper()
	res, err := v.upload(gid, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	if err = json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != code {
		t.Fatalf("book %s: %d %+v %v", gid, res.StatusCode, out, err)
	}
	return out
}

func testBatch(t *testing.T) (remote.Options, *remote.Service, phoneBatch, library.Paths) {
	t.Helper()
	opt := options(t)
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	s, state := start(t, opt)
	v := connect(t, state)
	client := phoneBatch{v, v.login(t, "合成手机"), uuid.NewString(), "", new([]byte)}
	v.post(t, "sync/source", "", "{}", 401)
	v.post(t, "sync/source", client.token, "{}", 409)
	p := library.Paths{Database: filepath.Join(t.TempDir(), "合成.db"), Download: filepath.Join(t.TempDir(), "下载")}
	if err := os.Mkdir(p.Download, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := opt.Books.Configure(library.Setup{Mode: "create", Paths: p}); err != nil {
		t.Fatal(err)
	}
	src := v.post(t, "sync/source", client.token, "{}", 200)
	if src["empty"] != true || src["workspace"] != "合成.db" || src["download"] != "下载" {
		t.Fatal(src)
	}
	client.scope = src["scope"].(string)
	return opt, s, client, p
}

func checkProgress(t *testing.T, s *remote.Service, id, action, state string) remote.EHProgress {
	t.Helper()
	p, err := s.EHSync(id, action, true)
	if err != nil || p.State != state {
		t.Fatalf("%s: %+v %v", action, p, err)
	}
	return p
}

func assertNoStage(t *testing.T, p library.Paths) {
	t.Helper()
	if entries, err := os.ReadDir(filepath.Dir(p.Download)); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected staging residue: %v %v", entries, err)
	}
}

func TestEHSyncApprovalRetryResumeAndReconcile(t *testing.T) {
	opt, s, v, p := testBatch(t)
	d := filepath.Join(p.Download, "12-原名")
	if err := os.Mkdir(d, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "cover.jpg"), []byte("keep"), 0400); err != nil {
		t.Fatal(err)
	}
	items := v.selectBooks(t, []string{"11", "12", "13", "12"})
	for range 2 {
		if out := v.op(t, "request", items, 200); out["state"] != "waiting" {
			t.Fatal(out)
		}
	}
	v.op(t, "request", strings.Replace(items, "合成", "替换", 1), 400)
	v.op(t, "resume", "", 200)
	zip11 := phoneZIP(t, "11")
	v.book(t, "11", zip11, 409)
	v.op(t, "allow", "", 404)
	wrong := v
	wrong.token = v.login(t, "另一部手机")
	wrong.op(t, "status", "", 404)
	if _, err := s.EHSync(uuid.NewString(), "allow", false); err == nil {
		t.Fatal("stale approval")
	}
	state := v.allowBooks(t, s)
	if state.New != 2 || state.Register != 1 || state.Original != 6 || state.Database != p.Database || state.Download != p.Download {
		t.Fatal(state)
	}
	if _, err := opt.Books.StartScan(); err == nil {
		t.Fatal("did not exclude scan")
	}
	wrong.book(t, "11", zip11, 404)
	v.book(t, "14", phoneZIP(t, "14"), 400)
	v.book(t, "11", zip11, 200)
	assertNoStage(t, p)
	// Simulate a lost response. A second attempt must return the first result,
	// even if the retry itself is not a valid archive.
	again := v.book(t, "11", []byte("bad zip"), 200)
	if result := again["results"].([]any)[0].(map[string]any); result["ok"] != true || result["bytes"] != float64(len(zip11)) {
		t.Fatal(again)
	}
	if out := v.op(t, "pause", "", 200); out["state"] != "paused" {
		t.Fatal(out)
	}
	v.book(t, "12", nil, 409)
	if out := v.op(t, "resume", "", 200); out["state"] != "ready" {
		t.Fatal(out)
	}
	v.book(t, "12", nil, 200)
	assertNoStage(t, p)
	if b, err := os.ReadFile(filepath.Join(d, "cover.jpg")); err != nil || string(b) != "keep" {
		t.Fatal("existing original changed")
	}
	if b, err := os.ReadFile(filepath.Join(p.Download, "11", "001.png")); err != nil || string(b) != "abc" {
		t.Fatal("new original missing")
	}
	state = checkProgress(t, s, v.batch, "", "ready")
	if state.Succeeded != 2 || state.Cleaned != 1 || state.Dirty || state.Received != int64(len(zip11)) {
		t.Fatal(state)
	}
	s.ServiceShutdown()
	v.client.CloseIdleConnections()
	opt.Books = library.NewDesktop(nil, filepath.Join(filepath.Dir(opt.StateDir), "reopened.yaml"))
	if _, err := opt.Books.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: p.Database}}); err != nil {
		t.Fatal(err)
	}
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	v.viewer = connect(t, reopened.State())
	if out := v.op(t, "status", "", 200); out["state"] != "paused" || len(out["results"].([]any)) != 2 {
		t.Fatal(out)
	}
	v.book(t, "13", phoneZIP(t, "13"), 409)
	v.op(t, "resume", "", 200)
	// A wrong GID must fail alone and not accumulate a desktop ZIP.
	v.book(t, "13", zip11, 200)
	assertNoStage(t, p)
	if out := v.op(t, "finish", `,"clean":true`, 200); out["state"] != "done" {
		t.Fatal(out)
	}
	state = checkProgress(t, reopened, v.batch, "", "done")
	if state.Succeeded != 2 || state.Failed != 1 || !state.PhoneClean {
		t.Fatal(state)
	}
	v.op(t, "resume", "", 200)
	v.book(t, "13", phoneZIP(t, "13"), 200)
	v.op(t, "finish", `,"clean":true`, 200)
	state = checkProgress(t, reopened, v.batch, "", "done")
	if state.Succeeded != 3 || state.Failed != 0 || state.Cleaned != 2 || !state.PhoneClean {
		t.Fatal(state)
	}
	if page, err := opt.Books.List(1); err != nil || page.Total != 3 {
		t.Fatal(page, err)
	}
	assertNoStage(t, p)
}

func TestEHSyncOfflineStopRetainsReceiptsForPreviousDevice(t *testing.T) {
	_, s, first, p := testBatch(t)
	first.op(t, "request", first.selectBooks(t, []string{"11", "12"}), 200)
	first.allowBooks(t, s)
	first.book(t, "11", phoneZIP(t, "11"), 200)
	first.op(t, "pause", `,"clean":true`, 200)
	if status := checkProgress(t, s, first.batch, "stop", "stopped"); status.PhoneClean || status.PhoneRevoked {
		t.Fatal("offline phone should still be able to confirm cleanup", status)
	}
	second := first
	second.batch, second.token = uuid.NewString(), first.login(t, "第二部手机")
	second.scope = second.op(t, "source", "", 200)["scope"].(string)
	second.op(t, "request", second.selectBooks(t, []string{"13"}), 200)
	second.allowBooks(t, s)
	first.op(t, "stop", `,"clean":true,"failed":[{"gid":"12","reason":"离线压缩失败"}]`, 200)
	for _, op := range []string{"status", "resume", "stop"} {
		out := first.op(t, op, `,"clean":true`, 200)
		results := out["results"].([]any)
		if out["state"] != "stopped" || out["phoneClean"] != true || len(results) != 2 ||
			results[0].(map[string]any)["gid"] != "11" || results[0].(map[string]any)["ok"] != true ||
			results[1].(map[string]any)["gid"] != "12" || results[1].(map[string]any)["reason"] != "离线压缩失败" {
			t.Fatal(out)
		}
	}
	first.book(t, "12", phoneZIP(t, "12"), 404)
	if got := checkProgress(t, s, second.batch, "", "ready"); got.Succeeded != 0 || got.Failed != 0 || got.PhoneClean {
		t.Fatal(got)
	}
	second.book(t, "13", phoneZIP(t, "13"), 200)
	second.op(t, "finish", `,"clean":true`, 200)
	assertNoStage(t, p)
}

func TestEHSyncStopDuringUpload(t *testing.T) {
	_, s, v, p := testBatch(t)
	v.op(t, "request", v.selectBooks(t, []string{"11", "12"}), 200)
	v.allowBooks(t, s)
	v.book(t, "11", phoneZIP(t, "11"), 200)
	r, w := io.Pipe()
	defer w.Close()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		if resp, _ := v.upload("12", r, 1<<20); resp != nil {
			resp.Body.Close()
		}
	}()
	if _, err := w.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(3 * time.Second)
	for !checkProgress(t, s, v.batch, "", "ready").Busy {
		if time.Now().After(until) {
			t.Fatal("upload never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if out := v.op(t, "status", `,"brief":true`, 200); out["busy"] != true || len(out["results"].([]any)) != 0 {
		t.Fatal(out)
	}
	checkProgress(t, s, v.batch, "stop", "stopped")
	for checkProgress(t, s, v.batch, "", "stopped").Busy {
		if time.Now().After(until) {
			t.Fatal("stalled read was not interrupted")
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.Close()
	<-closed
	assertNoStage(t, p)
	for _, op := range []string{"status", "resume", "stop"} {
		if out := v.op(t, op, `,"clean":true`, 200); out["state"] != "stopped" {
			t.Fatal(out)
		}
	}
	v.book(t, "12", phoneZIP(t, "12"), 200)
	state := checkProgress(t, s, v.batch, "", "stopped")
	if !state.PhoneClean || state.Succeeded != 1 || state.Dirty {
		t.Fatal(state)
	}
	if entries, err := os.ReadDir(p.Download); err != nil || len(entries) != 1 || entries[0].Name() != "11" {
		t.Fatal(entries, err)
	}
}

func TestEHSyncScopeAndRevocation(t *testing.T) {
	opt, s, v, p := testBatch(t)
	v.op(t, "request", v.selectBooks(t, []string{"11"}), 200)
	v.allowBooks(t, s)
	other := p
	other.Download = t.TempDir()
	for _, paths := range []library.Paths{other, p} {
		if _, err := opt.Books.Configure(library.Setup{Mode: "save", Paths: paths}); err != nil {
			t.Fatal(err)
		}
	}
	if out := v.op(t, "status", "", 200); out["state"] != "stopped" {
		t.Fatal(out)
	}
	v.batch = uuid.NewString()
	v.scope = v.post(t, "sync/source", v.token, "{}", 200)["scope"].(string)
	v.op(t, "request", v.selectBooks(t, []string{"11"}), 200)
	if _, err := s.RemoveDevice(s.State().Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	v.book(t, "11", phoneZIP(t, "11"), 401)
	// Either the approval or the background monitor can notice removal first.
	// If the monitor already stopped this batch, a late approval must fail.
	got, err := s.EHSync(v.batch, "allow", true)
	if err != nil {
		if err.Error() != "本批不再等待接收确认" {
			t.Fatal(err)
		}
		got = checkProgress(t, s, v.batch, "", "stopped")
	}
	checkRevoked := func(p remote.EHProgress) {
		t.Helper()
		if p.Batch != v.batch || p.State != "stopped" || p.Reason != "设备授权已撤销" || !p.PhoneRevoked || p.PhoneClean || p.ExportReady || p.Succeeded != 0 {
			t.Fatal(p)
		}
	}
	checkRevoked(got)
	s.ServiceShutdown()
	opt.Interfaces = nil // Check the saved decision before another monitor can run.
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	checkRevoked(checkProgress(t, reopened, v.batch, "", "stopped"))
	if _, err := reopened.EHSync(v.batch, "allow", true); err == nil || err.Error() != "本批不再等待接收确认" {
		t.Fatal("late approval after restart", err)
	}
	if entries, err := os.ReadDir(p.Download); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestEHSyncRevocationAfterFinish(t *testing.T) {
	opt, s, v, _ := testBatch(t)
	v.op(t, "request", v.selectBooks(t, []string{"11"}), 200)
	v.allowBooks(t, s)
	v.book(t, "11", phoneZIP(t, "11"), 200)
	v.op(t, "finish", "", 200)
	if _, err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if got := checkProgress(t, s, v.batch, "", "done"); got.PhoneRevoked || got.PhoneClean {
		t.Fatal("disabling remote reading must preserve the original grant", got)
	}
	if _, err := s.RemoveDevice(s.State().Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	s.ServiceShutdown()
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	state, err := reopened.SetEnabled(true)
	if err != nil {
		t.Fatal(err)
	}
	v.viewer = connect(t, state)
	v.token = v.login(t, "合成手机")
	v.op(t, "status", `,"clean":true`, 404)
	if got := checkProgress(t, reopened, v.batch, "", "done"); !got.PhoneRevoked || got.PhoneClean || got.Succeeded != 1 {
		t.Fatal(got)
	}
}

// This exercises actual HTTPS requests, ZIP writes and individual commits,
// including confirmation of the final cleanup. Keep it opt-in for slow disks.
func TestEHSyncThousandBooks(t *testing.T) {
	if os.Getenv("UCM_TEST_EH_THOUSAND") != "1" {
		t.Skip("set UCM_TEST_EH_THOUSAND=1")
	}
	_, s, v, p := testBatch(t)
	gids := make([]string, 1000)
	for i := range gids {
		gids[i] = fmt.Sprint(1000000 + i)
	}
	v.op(t, "request", v.selectBooks(t, gids), 200)
	v.allowBooks(t, s)
	for i, gid := range gids {
		result := v.book(t, gid, phoneZIP(t, gid), 200)
		if result["dirty"] != false || result["results"].([]any)[0].(map[string]any)["ok"] != true {
			t.Fatal(i, result)
		}
		assertNoStage(t, p)
	}
	v.op(t, "finish", `,"clean":true`, 200)
	got := checkProgress(t, s, v.batch, "", "done")
	if got.Succeeded != len(gids) || got.Cleaned != len(gids) || got.Dirty {
		t.Fatal(got)
	}
}

func TestEHSyncRestartBetweenCommitAndReceipt(t *testing.T) {
	opt, s, v, p := testBatch(t)
	v.op(t, "request", v.selectBooks(t, []string{"15"}), 200)
	v.allowBooks(t, s)
	data := phoneZIP(t, "15")
	v.book(t, "15", data, 200)
	s.ServiceShutdown()
	v.client.CloseIdleConnections()
	// Restore exactly the pre-upload journal shape, as if the process died
	// just after committing SQLite, before publishing the HTTP receipt.
	path := filepath.Join(opt.StateDir, "eh-sync.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ledger map[string]any
	if err := json.Unmarshal(raw, &ledger); err != nil {
		t.Fatal(err)
	}
	ledger["Pending"], ledger["Size"], ledger["State"], ledger["Results"] = "15", len(data), "ready", map[string]any{}
	ledger["Received"] = 0
	raw, err = json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	v.viewer = connect(t, reopened.State())
	got := v.op(t, "status", "", 200)
	if got["state"] != "paused" || got["dirty"] != false || got["received"] != float64(len(data)) || len(got["results"].([]any)) != 1 {
		t.Fatal(got)
	}
	if result := got["results"].([]any)[0].(map[string]any); result["ok"] != true || result["bytes"] != float64(len(data)) {
		t.Fatal(result)
	}
	v.op(t, "resume", "", 200)
	v.op(t, "finish", `,"clean":true`, 200)
	assertNoStage(t, p)
}

func TestEHSyncDirtyLastBookAndForeignFile(t *testing.T) {
	opt, s, v, p := testBatch(t)
	v.op(t, "request", v.selectBooks(t, []string{"15"}), 200)
	v.allowBooks(t, s)
	data := phoneZIP(t, "15")
	r, w := io.Pipe()
	defer w.Close()
	done := make(chan error, 1)
	go func() {
		res, err := v.upload("15", r, int64(len(data)))
		if err == nil {
			defer res.Body.Close()
			var out map[string]any
			err = json.NewDecoder(res.Body).Decode(&out)
			if err == nil && (out["state"] != "paused" || out["dirty"] != true) {
				err = fmt.Errorf("%v", out)
			}
		}
		done <- err
	}()
	if _, err := w.Write(data[:1]); err != nil {
		t.Fatal(err)
	}
	var foreign string
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		paths, err := filepath.Glob(filepath.Join(filepath.Dir(p.Download), ".ucm-eh-*", "received.zip"))
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) > 0 {
			foreign = filepath.Join(filepath.Dir(paths[0]), "unrelated")
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(foreign, []byte("not UCM"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data[1:]); err != nil {
		t.Fatal(err)
	}
	w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := checkProgress(t, s, v.batch, "", "paused"); got.Succeeded != 1 || got.Cleaned != 0 || !got.Dirty {
		t.Fatal(got)
	}
	s.ServiceShutdown()
	v.client.CloseIdleConnections()
	bad := filepath.Join(opt.StateDir, "remote.json")
	healthy, err := os.ReadFile(bad)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	if _, err := reopened.EHSync("", "", false); err == nil {
		t.Fatal("broken settings accepted")
	}
	if err := os.WriteFile(bad, healthy, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Retry(); err != nil {
		t.Fatal(err)
	}
	if got := checkProgress(t, reopened, v.batch, "", "paused"); !got.Dirty || got.Succeeded != 1 {
		t.Fatal(got)
	}
	v.viewer = connect(t, reopened.State())
	if out := v.op(t, "resume", "", 200); out["dirty"] != true || out["state"] != "paused" {
		t.Fatal(out)
	}
	if content, err := os.ReadFile(foreign); err != nil || string(content) != "not UCM" {
		t.Fatal("unexpected file deleted")
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	got := checkProgress(t, reopened, v.batch, "cleanup", "paused")
	if got.Cleaned != 1 || got.Dirty || got.Succeeded != 1 {
		t.Fatal(got)
	}
	v.op(t, "resume", "", 200)
	if out := v.op(t, "finish", `,"clean":true`, 200); out["state"] != "done" {
		t.Fatal(out)
	}
	assertNoStage(t, p)
}

func TestEHSyncRejectForwardedAndOtherPeers(t *testing.T) {
	_, _, v, _ := testBatch(t)
	req, _ := http.NewRequest("POST", v.url+"sync/source", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+v.token)
	req.Header.Set("Forwarded", "for=203.0.113.8")
	response, err := v.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal(response.StatusCode)
	}
}

func TestEHSyncUnavailableDiskAndChangedSourceClean(t *testing.T) {
	opt, s, v, p := testBatch(t)
	v.op(t, "request", v.selectBooks(t, []string{"45"}), 200)
	v.allowBooks(t, s)
	if err := os.Rename(p.Download, p.Download+".away"); err != nil {
		t.Fatal(err)
	}
	out := v.op(t, "status", "", 200)
	if out["state"] != "paused" {
		t.Fatal(out)
	}
	if got := v.op(t, "resume", "", 409); got["code"] != "unavailable" {
		t.Fatal(got)
	}
	if err := os.Rename(p.Download+".away", p.Download); err != nil {
		t.Fatal(err)
	}
	if out := v.op(t, "resume", "", 200); out["state"] != "ready" {
		t.Fatal(out)
	}
	v.op(t, "pause", `,"clean":true`, 200)
	p.Download = t.TempDir()
	if _, err := opt.Books.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	if out := v.op(t, "pause", `,"clean":true`, 200); out["state"] != "stopped" || out["phoneClean"] != true {
		t.Fatal(out)
	}
	if got := checkProgress(t, s, v.batch, "", "stopped"); !got.PhoneClean {
		t.Fatal(got)
	}
}

func TestEHSyncAccountForRejectedAndRetriedUploads(t *testing.T) {
	_, s, v, p := testBatch(t)
	v.op(t, "request", v.selectBooks(t, []string{"46"}), 200)
	v.allowBooks(t, s)
	competing := filepath.Join(p.Download, "46-existing")
	if err := os.Mkdir(competing, 0700); err != nil {
		t.Fatal(err)
	}
	data := phoneZIP(t, "46")
	v.book(t, "46", data, 200)
	if got := checkProgress(t, s, v.batch, "", "ready"); got.Failed != 1 || got.Received != int64(len(data)) {
		t.Fatal(got)
	}
	// The user resolves the conflict, then retries the original selection.
	if err := os.Rename(competing, filepath.Join(t.TempDir(), "kept")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		out := v.book(t, "46", data, 200)
		if out["received"] != float64(2*len(data)) {
			t.Fatal(out)
		}
	}
	if got := checkProgress(t, s, v.batch, "", "ready"); got.Succeeded != 1 || got.Received != int64(2*len(data)) {
		t.Fatal(got)
	}
}

func TestEHSyncLocalFailuresAtBothStops(t *testing.T) {
	for _, side := range []string{"phone", "desktop", "disconnected"} {
		t.Run(side, func(t *testing.T) {
			_, s, v, _ := testBatch(t)
			v.op(t, "request", v.selectBooks(t, []string{"41", "42", "43"}), 200)
			v.allowBooks(t, s)
			failed := `,"failed":[{"gid":"41","reason":"压缩失败"}]`
			if side != "disconnected" {
				v.op(t, "failed", failed, 200)
				if got := checkProgress(t, s, v.batch, "", "ready"); got.Failed != 1 {
					t.Fatal(got)
				}
			}
			v.book(t, "42", phoneZIP(t, "42"), 200)
			if side != "phone" {
				checkProgress(t, s, v.batch, "stop", "stopped")
			}
			out := v.op(t, "stop", failed+`,"clean":true`, 200)
			if out["state"] != "stopped" || len(out["results"].([]any)) != 2 {
				t.Fatal(out)
			}
			v.op(t, "status", `,"failed":[{"gid":"42","reason":"延迟回报"}]`, 200)
			if got := checkProgress(t, s, v.batch, "", "stopped"); got.Failed != 1 || got.Succeeded != 1 || got.Total != 3 {
				t.Fatal(got)
			}
		})
	}
}

func TestEHSyncRestoreDoesNotStoreMetadata(t *testing.T) {
	opt, s, v, _ := testBatch(t)
	extra := fmt.Sprintf(`,"scope":%q,"items":[{"gid":"54","kind":"restore","identity":"test","files":1,"bytes":3,"title":"核对用标题","token":"unused-test","titleJpn":"unused-test","language":"unused-test","category":91,"tags":[{"name":"unused-test"}]}]`, v.scope)
	v.op(t, "claim", fmt.Sprintf(`,"scope":%q`, v.scope), 200)
	v.op(t, "request", extra+v.describeExport(t, nil), 200)
	got := checkProgress(t, s, v.batch, "", "waiting")
	if got.Restore != 1 || got.Books[0].Title != "核对用标题" {
		t.Fatal(got)
	}
	s.EHPhoneCovers(v.batch, []string{"54"})
	if ids := fmt.Sprint(v.op(t, "status", "", 200)["coverGids"]); ids != "[54]" {
		t.Fatal("补回原件也应能在接收前查看手机缩略图", ids)
	}
	raw, err := os.ReadFile(filepath.Join(opt.StateDir, "eh-selection-a.json"))
	if err != nil || bytes.Contains(raw, []byte("unused-test")) || bytes.Contains(raw, []byte("category")) {
		t.Fatalf("unneeded metadata stored, err=%v", err)
	}
}

func TestEHSyncDesktopThumbnailsStayLocal(t *testing.T) {
	_, s, v, p := testBatch(t)
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	create := func(gid string) {
		dir := filepath.Join(p.Download, gid)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "001.png"), pngBytes.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	create("82")
	v.op(t, "request", v.selectBooks(t, []string{"81", "82"}), 200)
	if !strings.HasPrefix(s.EHCover(v.batch, "82"), "data:image/jpeg;base64,") {
		t.Fatal("no existing local thumbnail")
	}
	create("81")
	if s.EHCover(v.batch, "81") != "" || s.EHCover(v.batch, "83") != "" || s.EHCover(uuid.NewString(), "82") != "" {
		t.Fatal("exposed unrelated image")
	}
	v.op(t, "cover", "", 404)
	if err := os.Rename(filepath.Join(p.Download, "82"), filepath.Join(p.Download, "kept")); err != nil {
		t.Fatal(err)
	}
	create("82")
	if s.EHCover(v.batch, "82") != "" {
		t.Fatal("exposed replacement")
	}
}

func TestEHSyncRetryWhileReaderIsHealthy(t *testing.T) {
	for _, name := range []string{"eh-sync.json", "eh-selection-a.json"} {
		t.Run(name, func(t *testing.T) {
			opt, s, v, _ := testBatch(t)
			v.op(t, "request", v.selectBooks(t, []string{"57"}), 200)
			v.allowBooks(t, s)
			s.ServiceShutdown()
			v.client.CloseIdleConnections()
			path := filepath.Join(opt.StateDir, name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
				t.Fatal(err)
			}
			next := remote.New(opt)
			defer next.ServiceShutdown()
			state := next.State()
			if !state.Running {
				t.Fatal("reader stopped")
			}
			v.viewer = connect(t, state)
			if _, err := next.EHSync("", "", true); err == nil {
				t.Fatal("missing sync error")
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := next.Retry(); err != nil {
				t.Fatal(err)
			}
			if next.State().Networks[0].Address != state.Networks[0].Address {
				t.Fatal("reader address changed")
			}
			if got := checkProgress(t, next, v.batch, "", "paused"); got.Total != 1 || got.Batch != v.batch {
				t.Fatal(got)
			}
			v.op(t, "status", "", 200)
		})
	}
}

func TestEHSyncSupersededDoneDoesNotWaitForApproval(t *testing.T) {
	_, s, first, p := testBatch(t)
	first.op(t, "request", first.selectBooks(t, []string{"32", "33"}), 200)
	first.allowBooks(t, s)
	first.book(t, "32", phoneZIP(t, "32"), 200)
	first.op(t, "finish", `,"failed":[{"gid":"33","reason":"压缩失败"}],"clean":true`, 200)
	second := first
	second.batch, second.token = uuid.NewString(), first.login(t, "第二部手机")
	second.scope = second.op(t, "source", "", 200)["scope"].(string)
	second.op(t, "request", second.selectBooks(t, []string{"41"}), 200)
	for _, op := range []string{"status", "resume"} {
		got := first.op(t, op, "", 200)
		if got["state"] != "done" || got["superseded"] != true || len(got["results"].([]any)) != 2 {
			t.Fatal("expected terminal history, got", got)
		}
	}
	first.book(t, "33", phoneZIP(t, "33"), 404)
	second.allowBooks(t, s)
	second.book(t, "41", phoneZIP(t, "41"), 200)
	second.op(t, "finish", `,"clean":true`, 200)
	assertNoStage(t, p)
}

func TestEHSyncRegistrationPreparedOnlyWhenSelected(t *testing.T) {
	opt, s, v, p := testBatch(t)
	dir := filepath.Join(p.Download, "95")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "1.jpg")
	if err := os.WriteFile(path, []byte("A"), 0600); err != nil {
		t.Fatal(err)
	}
	v.op(t, "claim", fmt.Sprintf(`,"scope":%q`, v.scope), 200)
	item := v.post(t, "sync/preview", v.token, fmt.Sprintf(`{"batch":%q,"scope":%q,"gids":["95"]}`, v.batch, v.scope), 200)["items"].([]any)[0].(map[string]any)
	old := item["identity"].(string)
	req := fmt.Sprintf(`{"batch":%q,"scope":%q,"gid":"95","identity":%q}`, v.batch, v.scope, old)
	v.post(t, "sync/prepare", "", req, 401)
	raw, _ := json.Marshal([]any{item})
	v.op(t, "request", fmt.Sprintf(`,"scope":%q,"items":%s`, v.scope, raw)+v.describeExport(t, nil), 400)
	proof := v.post(t, "sync/prepare", v.token, req, 200)["identity"]
	if proof == nil || proof == old {
		t.Fatal("no content binding")
	}
	if err := os.WriteFile(path, []byte("B"), 0600); err != nil {
		t.Fatal(err)
	}
	if out := v.post(t, "sync/prepare", v.token, req, 409); out["code"] != "originalChanged" {
		t.Fatal("单本原件变化未单独标识", out)
	}
	p.Download = t.TempDir()
	if _, err := opt.Books.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	if out := v.post(t, "sync/prepare", v.token, req, 409); out["code"] != "changed" {
		t.Fatal("整库变化被误认为单本原件变化", out)
	}
	if got, err := s.EHSync("", "", true); err != nil || got.Batch != "" {
		t.Fatal("preparation created a batch", err)
	}
}
