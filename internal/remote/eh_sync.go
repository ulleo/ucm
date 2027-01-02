package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/ulleo/ucm/internal/library"
)

// Selection and credentials are immutable for the lifetime of a batch. Only
// a local Wails action can move a waiting batch to ready. The phone receives
// neither the paths nor the private staging identity.
type ehPlan struct {
	Batch  string
	Device Device
	Scope  library.EHScope
	Items  []library.EHItem
	// A phone can be offline when the desktop stops a batch. Preserve its
	// receipts even if a different phone subsequently starts a new batch.
	Previous map[string]ehPrevious
	Export   *library.EHExport `json:",omitempty"`
}

type ehPrevious struct {
	DeviceID string
	GIDs     []string
	Status   ehStatus
}

type ehResult struct {
	GID    string `json:"gid"`
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	Bytes  int64  `json:"bytes"`
}

type ehStatus struct {
	ExportReady    bool       `json:"exportReady,omitempty"`
	ExportBytes    int64      `json:"exportBytes,omitempty"`
	EffectiveScope string     `json:"effectiveScope,omitempty"`
	Staged         int        `json:"staged,omitempty"`
	Warning        string     `json:"warning,omitempty"`
	Superseded     bool       `json:"superseded,omitempty"`
	Received       int64      `json:"received"`
	PhoneClean     bool       `json:"phoneClean"`
	Batch          string     `json:"batch"`
	State          string     `json:"state"`
	Reason         string     `json:"reason"`
	Busy           bool       `json:"busy"`
	Dirty          bool       `json:"dirty"`
	Results        []ehResult `json:"results"`
	CoverGIDs      []string   `json:"coverGids,omitempty"`
}

type ehLog struct {
	ExportPending bool
	Export        library.EHExportReceipt
	Warning       string
	Received      int64
	Batch         string
	PlanHash      string
	Slot          int
	State, Reason string
	PhoneClean    bool
	Results       map[string]ehResult
	// Written before opening any ZIP. A missing result on restart must be
	// reconciled with the book transaction before attempting another book.
	Pending string
	Size    int64
	// The full pending ZIP is already included in Received, even if its
	// workspace transaction has not started or has no receipt yet.
	Counted bool
}

type ehReceiver struct {
	reading       atomic.Int64
	exportReading atomic.Int64
	mu            sync.Mutex
	claim         *ehClaim
	service       *Service
	loadErr       error
	lastSeen      time.Time
	lastRetry     time.Time
	plan          ehPlan
	log           ehLog
	index         map[string]int
	covers        ehCoverWindow
	cancel        context.CancelFunc
	finished      chan struct{}
	closing       bool
	unsaved       bool
}

var (
	errSyncSave    = errors.New("电脑无法保存同步进度，请检查磁盘和设置目录后重试")
	errSyncLoad    = errors.New("电脑无法核实上次同步记录，请检查设置目录")
	errSyncUnknown = errors.New("没有找到这台手机的同步批次")
	errSyncBusy    = errors.New("请等待当前一本处理完或重试清理")
	errSyncChanged = errors.New("电脑工作库、EhViewer 下载目录或导出库已变更，请重新检查增量")
	errSyncInvalid = errors.New("清单或同步请求无效，请重新检查增量")
)

func (e *ehReceiver) init(s *Service) {
	e.service = s
	e.log, e.plan, e.index = ehLog{}, ehPlan{}, nil
	e.covers = ehCoverWindow{}
	if s.options.Books == nil || s.settings == nil || s.failure != nil {
		e.loadErr = errSyncLoad
		return
	}
	// Pin both slots even when one is unused. SaveEHSync can only replace a
	// previously verified file, never an arbitrary existing profile entry.
	e.loadErr = errSyncLoad
	data, err := s.settings.LoadEHSync(0)
	if err != nil || data != nil && json.Unmarshal(data, &e.log) != nil {
		return
	}
	for i := 1; i <= 2; i++ {
		b, err := s.settings.LoadEHSync(i)
		if err != nil {
			return
		}
		if e.log.Slot == i && json.Unmarshal(b, &e.plan) != nil {
			return
		}
	}
	if data != nil {
		if !validBatch(e.log.Batch) || e.plan.Batch != e.log.Batch || e.plan.Scope.ID == "" || e.log.Results == nil ||
			e.log.PlanHash != e.plan.hash() ||
			!slices.Contains([]string{"ready", "paused", "waiting", "done", "stopped"}, e.log.State) {
			return
		}
		e.index, err = selectionIndex(e.plan.Items)
		if err != nil {
			return
		}
		if _, ok := e.index[e.log.Pending]; e.log.Pending != "" && !ok {
			return
		}
		for gid, r := range e.log.Results {
			if _, ok := e.index[gid]; !ok || r.GID != gid || r.Bytes < 0 {
				return
			}
		}
		if err := e.restoreReservations(); err != nil {
			return
		}
		if e.plan.Export == nil && e.log.State != "done" {
			e.log.State, e.log.Reason = "stopped", "旧版批次未确认整份导出库，请重新检查增量"
		}
		if e.log.State == "ready" {
			e.log.State, e.log.Reason = "paused", "电脑已重启，请在手机上继续同步"
		}
		if e.log.State != "done" {
			e.log.Warning = ""
		}
	}
	e.loadErr = nil
}

func validBatch(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && u.String() == id
}

func plainGID(gid string) bool {
	return len(gid) > 0 && len(gid) <= 19 && gid[0] != '0' && strings.Trim(gid, "0123456789") == ""
}

func selectionIndex(items []library.EHItem) (map[string]int, error) {
	if items == nil || len(items) > 20000 {
		return nil, errSyncInvalid
	}
	idx := make(map[string]int, len(items))
	for i, it := range items {
		if _, dup := idx[it.GID]; dup || !plainGID(it.GID) || !slices.Contains([]string{"new", "restore", "register"}, it.Kind) ||
			it.Bytes < -1 || it.Bytes > 8<<30 || it.Files < 0 || it.Files > 50000 || it.Kind != "register" && it.Files == 0 ||
			it.Kind == "register" && (it.Bytes != 0 || it.Files != 0) || (it.Kind == "new") != (it.Identity == "") ||
			len(it.Tags) > 4096 || len(it.Title) > 16384 || len(it.TitleJpn) > 16384 || len(it.Token) > 256 {
			return nil, errSyncInvalid
		}
		idx[it.GID] = i
	}
	return idx, nil
}

// The receiver lock never nests inside the service lock. In particular, a
// password reset must be able to cancel a stalled upload immediately.
func (e *ehReceiver) grant(id string) (Device, bool) {
	s := e.service
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.cfg.Grants {
		if g.Device.ID == id {
			return g.Device, s.cfg.Enabled && !s.closed && s.failure == nil
		}
	}
	return Device{}, false
}

func (e *ehReceiver) pinReceipt() error {
	if library.PinEHReceipt(e.service.options.Books, e.plan.Scope, e.log.Batch, false) != nil {
		if err := e.halt("stopped", errSyncChanged.Error()); err != nil {
			return err
		}
		return errSyncChanged
	}
	return nil
}

func (e *ehReceiver) save() error {
	e.unsaved = e.service.settings.SaveEHSync(0, e.log) != nil
	if e.unsaved {
		return errSyncSave
	}
	if !e.dirty() {
		library.ReleaseEHReceipt(e.service.options.Books, e.log.Batch)
	}
	return nil
}

func (e *ehReceiver) status(gid string, brief bool) ehStatus {
	l := &e.log
	out := ehStatus{Received: l.Received + e.reading.Load(), PhoneClean: l.PhoneClean, Batch: l.Batch, State: l.State, Reason: l.Reason, Busy: e.cancel != nil, Dirty: e.dirty(), Results: []ehResult{}, Staged: e.staged(), Warning: l.Warning, ExportReady: e.exportReady(), ExportBytes: e.exportBytes()}
	if out.ExportReady {
		out.EffectiveScope = l.Export.Scope.ID
	}
	if brief {
		return out
	}
	if gid != "" {
		if r, ok := l.Results[gid]; ok {
			out.Results = append(out.Results, r)
		}
		return out
	}
	for _, it := range e.plan.Items {
		if r, ok := l.Results[it.GID]; ok {
			out.Results = append(out.Results, r)
		}
	}
	return out
}

func (e *ehReceiver) request(ctx context.Context, deviceID string, in ehCommand) (ehStatus, error) {
	if !validBatch(in.Batch) || in.Export == nil || !library.ValidEHExport(*in.Export) {
		return ehStatus{}, errSyncInvalid
	}
	// Only the title is required for the desktop's restore confirmation.
	// Even if a client supplies more, do not persist unused metadata.
	for i := range in.Items {
		it := &in.Items[i]
		if it.Kind == "register" && !library.IsEHRegistrationPrepared(it.Identity) {
			return ehStatus{}, errSyncInvalid
		}
		it.Reason = ""
		if it.Kind == "restore" {
			it.Language, it.TitleJpn, it.Category, it.Token, it.Tags = "", "", 0, "", nil
		}
		if len(it.Tags) == 0 {
			it.Tags = nil
		}
	}
	idx, err := selectionIndex(in.Items)
	if err != nil {
		return ehStatus{}, err
	}
	books := e.service.options.Books
	scope, err := library.EHSource(books)
	if err != nil {
		return ehStatus{}, library.ErrEHUnavailable
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.loadErr != nil {
		return ehStatus{}, e.loadErr
	}
	if e.closing {
		return ehStatus{}, errSyncBusy
	}
	dev, ok := e.grant(deviceID)
	if !ok || ctx.Err() != nil {
		return ehStatus{}, errSyncUnknown
	}
	if e.log.Batch == in.Batch {
		if e.plan.Device.ID != deviceID || e.plan.Scope.ID != in.Scope || e.plan.Export == nil || *e.plan.Export != *in.Export || !reflect.DeepEqual(e.plan.Items, in.Items) {
			return ehStatus{}, errSyncInvalid
		}
		e.lastSeen = time.Now()
		return e.status("", false), nil
	}
	if _, seen := e.plan.Previous[in.Batch]; seen {
		return ehStatus{}, errSyncInvalid
	}
	if in.lease != nil && e.claim != in.lease {
		return ehStatus{}, errOccupied
	}
	if err := e.checkSlot(deviceID, in, false); err != nil {
		return ehStatus{}, err
	}
	if scope.ID != in.Scope {
		return ehStatus{}, errSyncChanged
	}
	// Old results are only needed while the other end may still be offline.
	previous := make(map[string]ehPrevious)
	for id, p := range e.plan.Previous {
		if p.DeviceID != deviceID {
			previous[id] = p
		}
	}
	if e.log.Batch != "" && e.plan.Device.ID != deviceID {
		gids := make([]string, 0, len(e.index))
		for _, item := range e.plan.Items {
			gids = append(gids, item.GID)
		}
		previous[e.log.Batch] = ehPrevious{e.plan.Device.ID, gids, e.status("", false)}
	}
	plan := ehPlan{Batch: in.Batch, Device: dev, Scope: scope, Items: in.Items, Previous: previous, Export: in.Export}
	log := ehLog{Batch: in.Batch, PlanHash: plan.hash(), Slot: 1 + e.log.Slot%2, State: "waiting", Results: make(map[string]ehResult)}
	if e.service.settings.SaveEHSync(log.Slot, plan) != nil || e.service.settings.SaveEHSync(0, log) != nil {
		return ehStatus{}, errSyncSave
	}
	e.log, e.plan, e.index, e.lastSeen = log, plan, idx, time.Now()
	e.covers = ehCoverWindow{}
	e.dropClaim()
	return e.status("", false), nil
}

func (p ehPlan) hash() string {
	data, _ := json.Marshal(p)
	return digest(string(data))
}

// Persist the decision before interrupting I/O. If a commit already crossed
// its last cancellation point, receive() will record the actual outcome.
func (e *ehReceiver) halt(state, reason string) error {
	e.covers = ehCoverWindow{}
	if state != "done" {
		e.log.Warning = ""
	}
	if state == "stopped" {
		// A paused phone may not have seen the termination. Preserve its
		// receipts until it has reconciled the final state and released its ZIPs.
		e.log.PhoneClean = false
	}
	e.log.State, e.log.Reason = state, reason
	err := e.save()
	if e.cancel != nil {
		e.cancel()
	} else {
		library.EndEH(e.service.options.Books, e.log.Batch)
	}
	return err
}

func (e *ehReceiver) start() error {
	dev, enabled := e.grant(e.plan.Device.ID)
	if dev.ID == "" {
		return e.halt("stopped", "设备授权已撤销")
	}
	if !enabled {
		return errors.New("请先开启电脑远程阅读服务")
	}
	if e.cancel != nil || e.dirty() {
		return errSyncBusy
	}
	if e.plan.Export == nil {
		return errSyncInvalid
	}
	if e.exportReady() {
		if err := library.VerifyEHExport(e.service.options.Books, e.plan.Scope, e.log.Batch, *e.plan.Export); err != nil {
			if errors.Is(err, library.ErrEHScope) {
				return e.halt("stopped", errSyncChanged.Error())
			}
			return err
		}
	}
	if err := library.BeginEH(e.service.options.Books, e.scope().ID, e.log.Batch); err != nil {
		if errors.Is(err, library.ErrEHScope) {
			return e.halt("stopped", errSyncChanged.Error())
		}
		return err
	}
	prev := e.log
	e.log.Warning = ""
	e.log.State, e.log.Reason, e.log.PhoneClean = "ready", "", false
	if err := e.save(); err != nil {
		e.log = prev
		library.EndEH(e.service.options.Books, e.log.Batch)
		return err
	}
	e.lastSeen = time.Now()
	e.covers = ehCoverWindow{}
	return nil
}

func (e *ehReceiver) cleanup() error {
	if e.cancel != nil {
		return errSyncBusy
	}
	if e.unsaved && e.save() != nil {
		return errSyncSave
	}
	l := &e.log
	if l.ExportPending {
		e.lastRetry = time.Now()
		return e.cleanupExport()
	}
	gid := l.Pending
	if gid == "" {
		return nil
	}
	e.lastRetry = time.Now()
	books := e.service.options.Books
	if _, known := l.Results[gid]; !known {
		ok, err := library.RecoverEH(books, e.scope(), l.Batch, gid)
		if err != nil {
			// Disconnected media can temporarily prevent reconciliation.
			// A closed, owned ZIP can still be released independently.
			if e.plan.Items[e.index[gid]].Kind != "register" {
				_ = library.CleanupEH(books, e.scope(), l.Batch, gid)
			}
			return errors.New("请先打开原工作库核对上一本的提交结果")
		}
		if ok {
			// Older journals did not checkpoint the final read. A successful
			// transaction still proves that the whole ZIP arrived.
			if !l.Counted {
				l.Received += l.Size
			}
			l.Results[gid] = ehResult{GID: gid, OK: true, Bytes: l.Size}
			if err := e.save(); err != nil {
				return err
			}
		}
	}
	if e.plan.Items[e.index[gid]].Kind != "register" {
		if err := library.CleanupEH(books, e.scope(), l.Batch, gid); err != nil {
			return errors.New("电脑暂存待清理，请检查目录和文件占用后重试")
		}
	}
	l.Pending, l.Size, l.Counted = "", 0, false
	return e.save()
}

func (e *ehReceiver) shutdown() {
	e.mu.Lock()
	e.closing = true
	e.covers = ehCoverWindow{}
	e.dropClaim()
	if e.loadErr == nil && e.log.State == "ready" {
		_ = e.halt("paused", "电脑已退出，请在手机上继续同步")
	}
	done := e.finished
	e.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (e *ehReceiver) tick() {
	if !e.mu.TryLock() {
		return
	}
	defer e.mu.Unlock()
	e.expireClaim()
	e.covers.expire()
	if e.closing || e.loadErr != nil || e.log.Batch == "" {
		return
	}
	if e.log.State != "done" && e.log.State != "stopped" {
		dev, enabled := e.grant(e.plan.Device.ID)
		if dev.ID == "" {
			_ = e.halt("stopped", "设备授权已撤销")
		} else if e.log.State == "ready" && (!enabled || time.Since(e.lastSeen) > 45*time.Second && e.cancel == nil) {
			_ = e.halt("paused", "等待手机重新连接并继续同步")
		}
	}
	if e.cancel == nil && e.dirty() && time.Since(e.lastRetry) > 10*time.Second {
		_ = e.cleanup()
	}
}

type ehCommand struct {
	lease         *ehClaim
	Export        *library.EHExport
	Batch, Scope  string
	GID, Identity string
	GIDs          []string
	Items         []library.EHItem
	Clean, Brief  bool
	Failed        []ehResult
	Covers        map[string]string
}

func (e *ehReceiver) command(deviceID, op string, in ehCommand) (ehStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	l := &e.log
	if e.loadErr != nil {
		return ehStatus{}, e.loadErr
	}
	if e.closing {
		return ehStatus{}, errSyncBusy
	}
	if old, ok := e.plan.Previous[in.Batch]; ok && old.DeviceID == deviceID {
		out, err := e.reconcilePrevious(old, in)
		if out.State != "done" {
			out.Warning = ""
		}
		out.Superseded = true
		return out, err
	}
	if in.Batch == "" || l.Batch != in.Batch || e.plan.Device.ID != deviceID {
		return ehStatus{}, errSyncUnknown
	}
	e.lastSeen = time.Now()
	if (op == "stop" || op == "pause" && l.State == "ready") && l.State != "done" && l.State != "stopped" {
		state, reason := "stopped", "手机已终止本批"
		if op == "pause" {
			state, reason = "paused", "已暂停，请在手机上继续同步"
		}
		if err := e.halt(state, reason); err != nil {
			return ehStatus{}, err
		}
	}
	if e.cancel == nil && e.dirty() {
		if err := e.cleanup(); err != nil {
			out := e.status("", in.Brief)
			out.Dirty, out.Reason = true, err.Error()
			return out, nil
		}
	}
	if e.cancel == nil && l.State != "done" && l.State != "stopped" {
		err := library.VerifyEHSource(e.service.options.Books, e.scope())
		if err != nil {
			e.covers = ehCoverWindow{}
		}
		if errors.Is(err, library.ErrEHScope) {
			if err := e.halt("stopped", errSyncChanged.Error()); err != nil {
				return ehStatus{}, err
			}
		} else if err != nil {
			if l.State == "ready" || l.State == "paused" && l.Reason != err.Error() {
				if err := e.halt("paused", err.Error()); err != nil {
					return ehStatus{}, err
				}
			}
			if op == "resume" {
				return ehStatus{}, library.ErrEHUnavailable
			}
		}
	}
	// Record phone cleanup after the final state transition (including
	// a source change), not before halt() clears the previous acknowledgment.
	changed := false
	if len(in.Failed) > 0 && l.State != "waiting" {
		var err error
		changed, err = mergePhoneFailures(e.index, l.Results, in.Failed, l.Pending)
		if err != nil {
			return ehStatus{}, err
		}
	}
	if in.Clean && !l.PhoneClean && e.cancel == nil && l.State != "ready" {
		l.PhoneClean = true
		changed = true
	}
	if changed {
		if err := e.save(); err != nil {
			return ehStatus{}, err
		}
	}
	if l.State == "stopped" {
		return e.status("", in.Brief), nil
	}
	switch op {
	case "status", "pause", "stop", "failed":
	case "resume":
		if l.State == "done" {
			retry := false
			for _, r := range l.Results {
				if !r.OK {
					retry = true
					break
				}
			}
			if !retry {
				break
			}
			if err := e.checkSlot(deviceID, in, true); err != nil {
				return ehStatus{}, err
			}
		}
		if l.State == "paused" || l.State == "done" {
			if err := e.start(); err != nil {
				return ehStatus{}, err
			}
		}
	case "finish":
		if l.State == "done" {
			break
		}
		if l.State != "ready" || e.cancel != nil || !e.exportReady() {
			return ehStatus{}, errSyncBusy
		}
		if len(l.Results) != len(e.index) {
			return ehStatus{}, errors.New("仍有未处理的漫画，请核对本批结果")
		}
		l.Warning = library.EHDirectoryWarning(e.scope(), l.Export.Count)
		l.PhoneClean = in.Clean
		if err := e.halt("done", ""); err != nil {
			return ehStatus{}, err
		}
	default:
		return ehStatus{}, errSyncInvalid
	}
	out := e.status("", in.Brief)
	// Only live approval polls can exchange thumbnails. Receipts and
	// previous batches use status() directly and never contain requests.
	if op == "status" && !in.Brief && l.State == "waiting" {
		out.CoverGIDs = e.covers.exchange(in.Covers)
	}
	return out, nil
}

// Count partial reads in memory. Persist the final read once, before the
// library can start validating the ZIP or writing a workspace transaction.
type ehCountedBody struct {
	io.Reader
	receiver  *ehReceiver
	remaining int64
}

func (b *ehCountedBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if n == 0 {
		return n, err
	}
	e := b.receiver
	e.reading.Add(int64(n))
	b.remaining -= int64(n)
	if b.remaining == 0 {
		e.mu.Lock()
		e.log.Received += e.reading.Swap(0)
		e.log.Counted = true
		saveErr := e.save()
		e.mu.Unlock()
		if saveErr != nil {
			return n, saveErr
		}
	}
	return n, err
}

// No receiver or workspace lock across a blocking read or extraction.
func (e *ehReceiver) receive(ctx context.Context, grant *access, batch, gid string, size int64, body io.Reader) (ehStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	l := &e.log
	if e.loadErr != nil {
		return ehStatus{}, e.loadErr
	}
	if e.closing {
		return ehStatus{}, errSyncBusy
	}
	if l.Batch != batch || e.plan.Device.ID != grant.id {
		return ehStatus{}, errSyncUnknown
	}
	i, ok := e.index[gid]
	if !ok {
		return ehStatus{}, errSyncInvalid
	}
	e.lastSeen = time.Now()
	if l.Results[gid].OK || l.State == "stopped" {
		return e.status(gid, false), nil
	}
	if l.State != "ready" || ctx.Err() != nil {
		return ehStatus{}, errors.New("本批尚未获得电脑接收确认或已暂停")
	}
	if e.cancel != nil || e.dirty() || !e.exportReady() {
		return ehStatus{}, errSyncBusy
	}
	it := e.plan.Items[i]
	if size < 0 || size > 8<<30 || (it.Kind == "register") != (size == 0) {
		return ehStatus{}, errSyncInvalid
	}
	if size == 0 {
		body = nil
	}
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	if u, ok := body.(*ehUpload); ok {
		defer u.interruptible(c)()
	}
	if body != nil {
		body = &ehCountedBody{Reader: body, receiver: e, remaining: size}
	}
	if err := e.pinReceipt(); err != nil {
		return ehStatus{}, err
	}
	delete(l.Results, gid)
	l.Pending, l.Size, l.Counted, l.PhoneClean = gid, size, false, false
	if err := e.save(); err != nil {
		return ehStatus{}, err
	}
	e.cancel = cancel
	e.finished = make(chan struct{})
	defer close(e.finished)
	scope := e.scope()
	e.mu.Unlock()
	// Revocation cancels the grant synchronously. Check it directly at
	// commit as well as interrupting the request via the HTTP context.
	err := library.ReceiveEH(c, e.service.options.Books, scope, batch, it, body, grant.ctx.Err)
	if err != nil && errors.Is(library.VerifyEHSource(e.service.options.Books, scope), library.ErrEHUnavailable) {
		err = library.ErrEHUnavailable
	}
	e.mu.Lock()
	e.cancel = nil
	actual := e.reading.Swap(0)
	l.Received += actual
	if l.Counted {
		actual += l.Size
	}
	e.lastSeen = time.Now()
	result := ehResult{GID: gid, OK: err == nil, Bytes: actual}
	if err != nil {
		result.Reason = err.Error()
		if c.Err() != nil {
			result.Reason = "本次传输中断，原件未提交"
		}
		if errors.Is(err, library.ErrEHScope) {
			l.State, l.Reason = "stopped", errSyncChanged.Error()
		} else if (errors.Is(err, library.ErrEHSpace) || errors.Is(err, library.ErrEHUnavailable)) && l.State == "ready" {
			l.State, l.Reason = "paused", err.Error()
		} else if c.Err() != nil && l.State == "ready" {
			l.State, l.Reason = "paused", "连接中断，请在手机上继续同步"
		}
	}
	l.Results[gid] = result
	if l.State != "ready" {
		library.EndEH(e.service.options.Books, batch)
	}
	if e.save() != nil {
		return ehStatus{}, errSyncSave
	}
	if err := e.cleanup(); err != nil {
		if l.State == "ready" {
			_ = e.halt("paused", err.Error())
		}
		out := e.status(gid, false)
		out.Dirty, out.Reason = true, err.Error()
		return out, nil
	}
	return e.status(gid, false), nil
}

func shortLocation(scope library.EHScope) map[string]any {
	return map[string]any{"scope": scope.ID, "empty": scope.Empty, "workspace": filepath.Base(scope.Database), "download": filepath.Base(scope.Download)}
}

// Compression failures are receipts too. They can arrive after a desktop
// stop, but must never mask an accepted or still unresolved transaction.
func mergePhoneFailures(index map[string]int, results map[string]ehResult, failed []ehResult, pending string) (bool, error) {
	for _, f := range failed {
		if _, ok := index[f.GID]; !ok || f.OK || len(f.Reason) > 2048 || f.Reason == "" {
			return false, errSyncInvalid
		}
	}
	changed := false
	for _, f := range failed {
		prior := results[f.GID]
		if prior.OK || f.GID == pending || prior.Reason == f.Reason {
			continue
		}
		results[f.GID] = ehResult{GID: f.GID, Reason: f.Reason, Bytes: prior.Bytes}
		changed = true
	}
	return changed, nil
}

// An offline phone can finish reconciliation after another phone has taken
// the receiver. Update the old receipts via the inactive slot, leaving the
// current plan and its transaction journal intact if either save fails.
func (e *ehReceiver) reconcilePrevious(old ehPrevious, in ehCommand) (ehStatus, error) {
	if len(in.Failed) == 0 && (!in.Clean || old.Status.PhoneClean) {
		return old.Status, nil
	}
	index := make(map[string]int, len(old.GIDs))
	for i, gid := range old.GIDs {
		index[gid] = i
	}
	results := map[string]ehResult{}
	for _, r := range old.Status.Results {
		results[r.GID] = r
	}
	changed, err := mergePhoneFailures(index, results, in.Failed, "")
	if err != nil {
		return ehStatus{}, err
	}
	if !changed && (!in.Clean || old.Status.PhoneClean) {
		return old.Status, nil
	}
	old.Status.Results = []ehResult{}
	for _, gid := range old.GIDs {
		if r, ok := results[gid]; ok {
			old.Status.Results = append(old.Status.Results, r)
		}
	}
	old.Status.PhoneClean = old.Status.PhoneClean || in.Clean
	plan, log := e.plan, e.log
	plan.Previous = maps.Clone(plan.Previous)
	plan.Previous[in.Batch] = old
	log.PlanHash = plan.hash()
	log.Slot = 1 + log.Slot%2
	if e.service.settings.SaveEHSync(log.Slot, plan) != nil || e.service.settings.SaveEHSync(0, log) != nil {
		return ehStatus{}, errSyncSave
	}
	e.plan, e.log = plan, log
	return old.Status, nil
}
