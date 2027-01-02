package remote_test

import (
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

func twoEHPhones(t *testing.T) (remote.Options, *remote.Service, phoneBatch, phoneBatch) {
	t.Helper()
	opt := options(t)
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	t.Cleanup(func() { opt.Books.ServiceShutdown() })
	packRemoteBook(t, opt.Books)
	p := opt.Books.Settings()
	p.Download = filepath.Join(t.TempDir(), "download")
	if err := os.Mkdir(p.Download, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := opt.Books.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	s, state := start(t, opt)
	login := func(name string) phoneBatch {
		v := connect(t, state)
		id := v.login(t, name)
		scope := v.post(t, "sync/source", id, "{}", 200)["scope"].(string)
		return phoneBatch{v, id, uuid.NewString(), scope, new([]byte)}
	}
	return opt, s, login("合成手机甲"), login("合成手机乙")
}

func checkEHOccupied(t *testing.T, out map[string]any) {
	t.Helper()
	message, _ := out["message"].(string)
	if out["code"] != "occupied" || !strings.Contains(message, "同步") || !strings.Contains(message, "手机") || !strings.Contains(message, "请") {
		t.Fatalf("缺少另一部手机正在同步的明确提示 %v", out)
	}
}

func leaseOp(t *testing.T, v phoneBatch, op string, status int) {
	t.Helper()
	out := v.op(t, op, fmt.Sprintf(`,"scope":%q`, v.scope), status)
	if status == 409 {
		checkEHOccupied(t, out)
	} else if len(out) != 0 {
		t.Fatalf("%s 应只返回空对象 %v", op, out)
	}
}

func requestEHSelection(t *testing.T, v phoneBatch, gids ...string) string {
	t.Helper()
	selection := v.selectBooks(t, gids)
	if out := v.op(t, "request", selection, 200); out["state"] != "waiting" {
		t.Fatal(out)
	}
	return selection
}

func TestEHExclusiveConcurrentClaims(t *testing.T) {
	_, s, a, b := twoEHPhones(t)
	phones := []phoneBatch{a, b}
	type response struct {
		index, status int
		out           map[string]any
		err           error
	}
	for range 5 {
		start := make(chan struct{})
		results := make(chan response, len(phones))
		for i := range phones {
			phones[i].batch = uuid.NewString()
			phone := phones[i]
			body := fmt.Sprintf(`{"batch":%q,"scope":%q}`, phone.batch, phone.scope)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, phone.url+"sync/claim", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+phone.token)
			go func() {
				<-start
				result := response{index: i}
				res, err := phone.client.Do(req)
				if err == nil {
					result.status = res.StatusCode
					err = json.NewDecoder(res.Body).Decode(&result.out)
					res.Body.Close()
				}
				result.err = err
				results <- result
			}()
		}
		close(start)
		win, lose := <-results, <-results
		if win.status != 200 {
			win, lose = lose, win
		}
		if win.err != nil || lose.err != nil || win.status != 200 || len(win.out) != 0 || lose.status != 409 {
			t.Fatalf("并发开启同步必须恰好一部成功，收到 %d、%d，错误 %v、%v", win.status, lose.status, win.err, lose.err)
		}
		checkEHOccupied(t, lose.out)
		owner := phones[win.index]
		leaseOp(t, owner, "claim", 200)
		leaseOp(t, owner, "release", 200)
	}
	if p, err := s.EHSync("", "", true); err != nil || p.Batch != "" {
		t.Fatal("占用检查阶段不应提交电脑确认请求", err)
	}
}

func TestEHExclusiveOwnershipAndDesktopRejection(t *testing.T) {
	opt, s, a, b := twoEHPhones(t)
	dir := filepath.Join(opt.Books.Settings().Download, "61")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.png"), []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	leaseOp(t, a, "claim", 200)
	preview := fmt.Sprintf(`,"scope":%q,"gids":["61"]`, a.scope)
	candidate := a.op(t, "preview", preview, 200)["items"].([]any)[0].(map[string]any)
	prepare := fmt.Sprintf(`,"scope":%q,"gid":"61","identity":%q`, a.scope, candidate["identity"])
	a.op(t, "prepare", prepare, 200)
	if src := b.post(t, "sync/source", b.token, "{}", 200); src["scope"] != b.scope {
		t.Fatal("占用期间另一部手机应能判断电脑来源")
	}
	leaseOp(t, b, "claim", 409)
	checkEHOccupied(t, b.op(t, "preview", preview, 409))
	checkEHOccupied(t, b.op(t, "prepare", prepare, 409))
	request := fmt.Sprintf(`,"scope":%q,"items":[{"gid":"62","kind":"new","files":1,"bytes":3,"title":"合成书目"}]`, b.scope)
	checkEHOccupied(t, b.op(t, "request", request+b.describeExport(t, nil), 409))
	wrongDevice, wrongBatch, wrongScope := b, a, a
	wrongDevice.batch = a.batch
	leaseOp(t, wrongDevice, "claim", 409)
	wrongBatch.batch = uuid.NewString()
	wrongScope.scope = strings.Repeat("0", 64)
	for _, other := range []phoneBatch{wrongDevice, wrongBatch, wrongScope} {
		leaseOp(t, other, "release", 200)
		leaseOp(t, b, "claim", 409)
	}
	leaseOp(t, a, "release", 200)
	leaseOp(t, b, "claim", 200)
	// A late release from A cannot take down B's new selection.
	leaseOp(t, a, "release", 200)
	leaseOp(t, a, "claim", 409)
	selection := requestEHSelection(t, b, "62")
	leaseOp(t, b, "release", 200)
	leaseOp(t, a, "claim", 409)
	if out := b.op(t, "request", selection, 200); out["state"] != "waiting" {
		t.Fatal("同一请求重发丢失原状态", out)
	}
	checkProgress(t, s, b.batch, "stop", "stopped")
	leaseOp(t, a, "claim", 200)
	requestEHSelection(t, a, "63")
	checkProgress(t, s, a.batch, "", "waiting")
}

func TestEHExclusiveDoneRetry(t *testing.T) {
	_, s, a, b := twoEHPhones(t)
	leaseOp(t, a, "claim", 200)
	requestEHSelection(t, a, "71", "72")
	a.allowBooks(t, s)
	b.scope = b.op(t, "source", "", 200)["scope"].(string)
	a.book(t, "71", phoneZIP(t, "71"), 200)
	a.op(t, "finish", `,"failed":[{"gid":"72","reason":"合成失败"}],"clean":true`, 200)
	leaseOp(t, b, "claim", 200)
	checkEHOccupied(t, a.op(t, "resume", "", 409))
	if out := a.op(t, "status", "", 200); out["state"] != "done" || len(out["results"].([]any)) != 2 {
		t.Fatal("对账未保留旧批次的成功和失败", out)
	}
	requestEHSelection(t, b, "73")
	if out := a.op(t, "resume", "", 200); out["state"] != "done" || out["superseded"] != true || len(out["results"].([]any)) != 2 {
		t.Fatal("旧批次未标记已被替代", out)
	}
	b.allowBooks(t, s)
	a.book(t, "72", phoneZIP(t, "72"), 404)
	b.book(t, "73", phoneZIP(t, "73"), 200)
	b.op(t, "finish", `,"clean":true`, 200)
	checkProgress(t, s, b.batch, "", "done")
}

func TestEHExclusiveClaimAfterSourceChange(t *testing.T) {
	opt, _, a, b := twoEHPhones(t)
	leaseOp(t, a, "claim", 200)
	p := opt.Books.Settings()
	p.Download = t.TempDir()
	if _, err := opt.Books.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	b.scope = b.post(t, "sync/source", b.token, "{}", 200)["scope"].(string)
	if b.scope == a.scope {
		t.Fatal("新来源沿用原工作库标识")
	}
	if out := a.op(t, "claim", fmt.Sprintf(`,"scope":%q`, a.scope), 409); out["code"] != "changed" {
		t.Fatal("旧来源不应允许延长占用", out)
	}
	leaseOp(t, b, "claim", 200)
	leaseOp(t, a, "release", 200)
	a.scope = b.scope
	leaseOp(t, a, "claim", 409)
	leaseOp(t, b, "release", 200)
}

// Run the checks after the receiver starts reading and before the last
// upload bytes arrive. Both phones use separate authenticated HTTPS clients.
func duringEHUpload(t *testing.T, s *remote.Service, v phoneBatch, gid string, check func()) {
	t.Helper()
	data := phoneZIP(t, gid)
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	done := make(chan error, 1)
	go func() {
		resp, err := v.upload(gid, r, int64(len(data)))
		if err == nil {
			if resp.StatusCode != 200 {
				err = fmt.Errorf("上传返回 %d", resp.StatusCode)
			}
			resp.Body.Close()
		}
		done <- err
	}()
	if _, err := w.Write(data[:1]); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(3 * time.Second)
	for !checkProgress(t, s, v.batch, "", "ready").Busy {
		if time.Now().After(until) {
			t.Fatal("上传未开始")
		}
		time.Sleep(10 * time.Millisecond)
	}
	check()
	if _, err := w.Write(data[1:]); err != nil {
		t.Fatal(err)
	}
	w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEHExclusiveDuringUploadPauseAndRestart(t *testing.T) {
	opt, s, a, b := twoEHPhones(t)
	selection := requestEHSelection(t, a, "51", "52")
	denied := func() {
		t.Helper()
		leaseOp(t, b, "claim", 409)
		checkEHOccupied(t, b.op(t, "request", selection, 409))
		other := b
		other.batch = a.batch
		for _, op := range []string{"status", "pause", "resume", "stop"} {
			other.op(t, op, "", 404)
		}
		other.book(t, "52", phoneZIP(t, "52"), 404)
	}
	denied()
	a.allowBooks(t, s)
	b.scope = b.op(t, "source", "", 200)["scope"].(string)
	duringEHUpload(t, s, a, "51", func() {
		denied()
		for _, phone := range []phoneBatch{a, b} {
			scope := phone.post(t, "session", phone.token, protocols, 200)["library"].(map[string]any)
			body := fmt.Sprintf(`{"epoch":%q,"query":"雨"}`, scope["epoch"])
			if got := phone.post(t, "catalog", phone.token, body, 200); len(got["cards"].([]any)) != 1 {
				t.Fatal("同步期间应能继续检索已有漫画", got)
			}
		}
	})
	a.client.CloseIdleConnections()
	denied()
	checkProgress(t, s, a.batch, "", "ready")
	a.op(t, "pause", `,"clean":true`, 200)
	a.client.CloseIdleConnections()
	denied()
	if got := checkProgress(t, s, a.batch, "", "paused"); got.Succeeded != 1 || got.Dirty {
		t.Fatal("断开连接不应丢失已完成的作品", got)
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	b.client.CloseIdleConnections()
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	a.viewer = connect(t, reopened.State())
	b.viewer = connect(t, reopened.State())
	denied()
	if out := a.op(t, "status", "", 200); out["state"] != "paused" || len(out["results"].([]any)) != 1 {
		t.Fatal(out)
	}
	a.op(t, "resume", "", 200)
	denied()
	checkProgress(t, reopened, a.batch, "stop", "stopped")
	leaseOp(t, b, "claim", 200)
	requestEHSelection(t, b, "53")
	b.allowBooks(t, reopened)
	if out := a.op(t, "stop", `,"clean":true`, 200); out["state"] != "stopped" || len(out["results"].([]any)) != 1 {
		t.Fatal("旧设备未能对账", out)
	}
	if got := checkProgress(t, reopened, b.batch, "", "ready"); got.Succeeded != 0 || got.Failed != 0 || got.PhoneClean {
		t.Fatal("旧设备对账影响了当前批次", got)
	}
	b.book(t, "53", phoneZIP(t, "53"), 200)
	b.op(t, "finish", `,"clean":true`, 200)
	assertNoStage(t, opt.Books.Settings())
}

func TestEHExclusiveStopWaitsForCleanup(t *testing.T) {
	opt, s, a, b := twoEHPhones(t)
	p := opt.Books.Settings()
	requestEHSelection(t, a, "81")
	a.allowBooks(t, s)
	b.scope = b.op(t, "source", "", 200)["scope"].(string)
	var foreign string
	duringEHUpload(t, s, a, "81", func() {
		until := time.Now().Add(3 * time.Second)
		for {
			paths, err := filepath.Glob(filepath.Join(filepath.Dir(p.Download), ".ucm-eh-*", "received.zip"))
			if err != nil || len(paths) > 1 || time.Now().After(until) {
				t.Fatal("未找到当前接收包", err)
			}
			if len(paths) == 1 {
				foreign = filepath.Join(filepath.Dir(paths[0]), "unrelated")
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := os.WriteFile(foreign, []byte("unrelated"), 0600); err != nil {
			t.Fatal(err)
		}
	})
	if got := checkProgress(t, s, a.batch, "stop", "stopped"); !got.Dirty || got.Succeeded != 1 {
		t.Fatal("未保留暂存清理和成功回执", got)
	}
	out := b.op(t, "claim", fmt.Sprintf(`,"scope":%q`, b.scope), 409)
	if message, _ := out["message"].(string); out["code"] != "occupied" || !strings.Contains(message, "清理") {
		t.Fatal("应提示等待上批清理", out)
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	if got := checkProgress(t, s, a.batch, "cleanup", "stopped"); got.Dirty || got.Cleaned != 1 {
		t.Fatal("重试后未完成清理", got)
	}
	assertNoStage(t, p)
	leaseOp(t, b, "claim", 200)
	leaseOp(t, b, "release", 200)
}
