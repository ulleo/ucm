package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

// Only traffic from the subnet of this approved listener is eligible. The
// client independently binds the TLS socket to its active Wi-Fi network.
func localSyncPeer(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Real-IP"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	peer := net.ParseIP(host)
	if !ok || err != nil || peer == nil {
		return false
	}
	if addr.IP.IsLoopback() {
		return peer.IsLoopback()
	}
	if !addr.IP.IsPrivate() || !peer.IsPrivate() {
		return false
	}
	networks, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range networks {
		if subnet, ok := a.(*net.IPNet); ok && addr.IP.Equal(subnet.IP) && subnet.Contains(peer) {
			return true
		}
	}
	return false
}

func (s *Service) handleSync(w http.ResponseWriter, r *http.Request, a *access, op string) {
	if !localSyncPeer(r) {
		fail(w, 403, "lan", "仅可在局域网内同步，请连接电脑所在的 Wi-Fi")
		return
	}
	if s.options.Books == nil || s.viewer == nil {
		fail(w, 409, "source", "请先在电脑设置 EhViewer 下载目录")
		return
	}
	var in ehCommand
	if op != "book" && op != "export" {
		limit := int64(16 << 10)
		switch op {
		case "preview", "request", "finish", "failed", "status", "pause", "stop":
			limit = 32 << 20
		case "source", "resume", "prepare", "claim", "release":
		default:
			fail(w, 404, "unavailable", "服务不可用")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if op == "request" {
			if !s.receiver.readSelection(w, r, a.id, &in) {
				return
			}
		} else if !decode(w, r, &in) {
			return
		}
	}
	if r.Context().Err() != nil {
		return
	}
	if op == "claim" || op == "release" || op == "preview" || op == "prepare" {
		lease, err := s.receiver.previewAccess(a.id, op, in)
		if err != nil {
			syncFailure(&ehReadResponse{writer: w}, err)
			return
		}
		if op == "claim" || op == "release" {
			reply(w, 200, struct{}{})
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stop := context.AfterFunc(lease, cancel)
		defer stop()
		r = r.WithContext(ctx)
	}
	if op == "source" || op == "pause" || op == "resume" || op == "status" && !in.Brief {
		s.viewer.ResumeForLogin()
	}
	var out ehStatus
	var err error
	progress := &ehReadResponse{writer: w}
	if op == "prepare" || op == "book" || op == "export" {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		progress.cancel = cancel
		progress.next = time.Now().Add(8 * time.Second)
		r = r.WithContext(library.WithEHReadProgress(ctx, progress.pulse))
	}
	switch op {
	case "source":
		scope, err := library.EHSource(s.options.Books)
		if err != nil {
			fail(w, 409, "unavailable", "请在电脑上打开可写工作库，并在「漫画来源 → 设置 EhViewer」选择可用的下载目录")
			return
		}
		reply(w, 200, shortLocation(scope))
		return
	case "preview":
		if in.Scope == "" || len(in.GIDs) > 20000 {
			fail(w, 400, "invalid", "每次最多检查 20000 本漫画")
			return
		}
		items, err := library.PreviewEHCandidates(r.Context(), s.options.Books, in.Scope, in.GIDs)
		if err != nil {
			fail(w, 409, "changed", "请检查电脑工作库和 EhViewer 下载目录，重新检查增量")
			return
		}
		reply(w, 200, map[string]any{"items": items})
		return
	case "prepare":
		if !plainGID(in.GID) || in.Identity == "" || in.Scope == "" {
			fail(w, 400, "invalid", "请重新检查增量")
			return
		}
		identity, prepareErr := library.PrepareEHRegistration(r.Context(), s.options.Books, in.Scope, in.GID, in.Identity)
		if errors.Is(prepareErr, library.ErrEHOriginalChanged) {
			progress.fail(409, "originalChanged", prepareErr.Error())
		} else if prepareErr != nil {
			progress.fail(409, "changed", "请检查电脑工作库和 EhViewer 下载目录，重新检查增量")
		} else {
			progress.reply(200, map[string]string{"identity": identity})
		}
		return
	case "request":
		out, err = s.receiver.request(r.Context(), a.id, in)
	case "book", "export":
		batch := r.Header.Get("X-Batch")
		if r.ContentLength < 0 || r.ContentLength > 8<<30 || !validBatch(batch) || op == "book" && !plainGID(r.Header.Get("X-Gid")) {
			fail(w, 400, "invalid", "请发送完整导出库或单本 ZIP，文件不超过 8 GiB")
			return
		}
		controller := http.NewResponseController(w)
		// Override the short reading API timeouts only for this transfer.
		// Refresh the idle deadline on progress, rather than timing a big book.
		_ = controller.SetWriteDeadline(time.Time{})
		upload := &ehUpload{reader: r.Body, control: controller}
		if op == "export" {
			out, err = s.receiver.receiveExport(r.Context(), a, batch, r.ContentLength, upload)
		} else {
			out, err = s.receiver.receive(r.Context(), a, batch, r.Header.Get("X-Gid"), r.ContentLength, upload)
		}
		_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
	default:
		out, err = s.receiver.command(a.id, op, in)
	}
	if err == nil {
		progress.reply(200, out)
		return
	}
	syncFailure(progress, err)
}

func syncFailure(progress *ehReadResponse, err error) {
	switch {
	case errors.Is(err, errOccupied):
		progress.fail(409, "occupied", err.Error())
	case errors.Is(err, errSyncUnknown):
		progress.fail(404, "unknown", err.Error())
	case errors.Is(err, errSyncInvalid):
		progress.fail(400, "invalid", err.Error())
	case errors.Is(err, errSyncChanged), errors.Is(err, library.ErrEHExportInvalid):
		progress.fail(409, "changed", err.Error())
	case errors.Is(err, library.ErrEHUnavailable):
		progress.fail(409, "unavailable", err.Error())
	default:
		progress.fail(409, "retry", err.Error())
	}
}

// A slow volume can take longer than the normal JSON read deadline. While
// reading local data after the upload, send occasional whitespace before the JSON
// object. No filesystem paths, image bytes or upload counts go over the wire.
// If the stream has begun, the client reads the same structured error from
// the JSON body instead of relying on a status change after the first flush.
type ehReadResponse struct {
	writer  http.ResponseWriter
	cancel  context.CancelFunc
	next    time.Time
	started bool
}

func (p *ehReadResponse) pulse(n int64) {
	if n <= 0 || time.Now().Before(p.next) {
		return
	}
	p.next = time.Now().Add(8 * time.Second)
	ctrl := http.NewResponseController(p.writer)
	_ = ctrl.SetWriteDeadline(time.Now().Add(90 * time.Second))
	if !p.started {
		p.writer.Header().Set("Content-Type", "application/json")
		p.started = true
	}
	// Revocation can race this progress write. The normal guarded writer
	// abort must still allow the receiver to finish recording cancellation.
	defer func() {
		if cause := recover(); cause != nil {
			if cause != http.ErrAbortHandler {
				panic(cause)
			}
			p.cancel()
		}
	}()
	if _, err := p.writer.Write([]byte("\n")); err != nil || ctrl.Flush() != nil {
		p.cancel()
	}
}

func (p *ehReadResponse) reply(status int, value any) {
	if !p.started {
		reply(p.writer, status, value)
		return
	}
	_ = json.NewEncoder(p.writer).Encode(value)
}

func (p *ehReadResponse) fail(status int, code, message string) {
	p.reply(status, map[string]string{"code": code, "message": message})
}

type ehUpload struct {
	reader     io.Reader
	control    *http.ResponseController
	ctx        context.Context
	deadline   time.Time
	onProgress func()
}

func (u *ehUpload) interruptible(ctx context.Context) func() {
	u.ctx = ctx
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = u.control.SetReadDeadline(time.Now())
	})
	return func() {
		if !stop() {
			<-done
		}
	}
}

func (u *ehUpload) Read(buf []byte) (int, error) {
	if u.deadline.IsZero() {
		u.extend()
	}
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := u.reader.Read(buf)
	if n > 0 && time.Until(u.deadline) < 25*time.Second && u.ctx.Err() == nil {
		u.extend()
		if u.onProgress != nil {
			u.onProgress()
		}
	}
	return n, err
}

func (u *ehUpload) extend() {
	u.deadline = time.Now().Add(30 * time.Second)
	_ = u.control.SetReadDeadline(u.deadline)
}

// Use an idle timeout for the approved phone's selection. A progress pulse
// can extend only the captured lease, never a later preview or a lapsed one.
func (e *ehReceiver) readSelection(w http.ResponseWriter, r *http.Request, device string, in *ehCommand) bool {
	batch := r.Header.Get("X-Batch")
	e.mu.Lock()
	claim := e.claim
	if claim != nil && claim.device == device && claim.batch == batch {
		in.lease = claim
	}
	e.mu.Unlock()
	ctrl := http.NewResponseController(w)
	_ = ctrl.SetWriteDeadline(time.Now().Add(90 * time.Second))
	u := &ehUpload{reader: r.Body, control: ctrl}
	u.onProgress = func() {
		_ = ctrl.SetWriteDeadline(time.Now().Add(90 * time.Second))
		if in.lease != nil {
			e.renewSelection(in.lease)
		}
	}
	defer u.interruptible(r.Context())()
	decoder := json.NewDecoder(u)
	err := decoder.Decode(in)
	if err == nil {
		err = decoder.Decode(new(any))
		if err == io.EOF && (batch == "" || batch == in.Batch) {
			return true
		}
	}
	var timeout net.Error
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &timeout) && timeout.Timeout() {
		fail(w, 408, "retry", "清单传输中断，请检查网络后继续")
	} else {
		fail(w, 400, "invalid", "清单无效或超过 32 MiB")
	}
	return false
}

func (e *ehReceiver) renewSelection(lease *ehClaim) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.claim == lease && time.Now().Before(lease.until) && lease.ctx.Err() == nil {
		lease.until = time.Now().Add(ehPreviewTTL)
	}
}
