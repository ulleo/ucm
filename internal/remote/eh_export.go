package remote

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

// The selection stays bound to its original source. Only a committed
// receipt from this batch can authorize use of the new export path.
func (e *ehReceiver) exportReady() bool { return e.log.Export.Scope.ID != "" }
func (e *ehReceiver) scope() library.EHScope {
	if e.exportReady() {
		return e.log.Export.Scope
	}
	return e.plan.Scope
}
func (e *ehReceiver) exportBytes() int64 {
	if e.exportReady() {
		return e.plan.Export.Bytes
	}
	return e.exportReading.Load()
}
func (e *ehReceiver) dirty() bool { return e.unsaved || e.log.Pending != "" || e.log.ExportPending }
func (e *ehReceiver) staged() int {
	if gid := e.log.Pending; gid != "" && e.plan.Items[e.index[gid]].Kind != "register" {
		return 1
	}
	return 0
}

func (e *ehReceiver) restoreReservations() error {
	p, l := e.plan, e.log
	if p.Export != nil && !library.ValidEHExport(*p.Export) {
		return errSyncLoad
	}
	if e.exportReady() {
		expected := p.Scope
		expected.ID = l.Export.Scope.ID
		if p.Export == nil || l.Export.Path == "" || l.Export.Scope != expected {
			return errSyncLoad
		}
	}
	books := e.service.options.Books
	if l.ExportPending || l.Pending != "" {
		if err := library.PinEHReceipt(books, p.Scope, p.Batch, true); err != nil {
			return err
		}
	}
	if l.ExportPending {
		if p.Export == nil || l.Pending != "" {
			return errSyncLoad
		}
		return library.ReserveEHExport(books, p.Scope, p.Batch, *p.Export)
	}
	if l.Pending != "" && p.Items[e.index[l.Pending]].Kind != "register" {
		return library.ReserveEHStage(books, e.scope(), p.Batch, l.Pending)
	}
	return nil
}

// A process can exit between the workspace transaction and saving the
// network receipt. Reconcile before checking the changed source ID.
func (e *ehReceiver) cleanupExport() error {
	p, l, books := e.plan, &e.log, e.service.options.Books
	if !e.exportReady() {
		receipt, err := library.RecoverEHExport(books, p.Scope, p.Batch, *p.Export)
		if err != nil {
			return errors.New("请先恢复原工作库，核对导出库是否已经切换")
		}
		if receipt.Scope.ID != "" {
			l.Export = receipt
			if library.EHExportHistoryPending(books) {
				l.Export.Warning = "较早的导出库副本尚未清理"
			}
			if err := e.save(); err != nil {
				return err
			}
		}
	}
	if err := library.CleanupEHExport(books, p.Scope, p.Batch, *p.Export); err != nil {
		return errors.New("导出库暂存尚未清理，请检查目录和文件占用后重试")
	}
	l.ExportPending = false
	return e.save()
}

type ehExportBody struct {
	io.Reader
	receiver *ehReceiver
}

func (b ehExportBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.receiver.exportReading.Add(int64(n))
	return n, err
}

func (e *ehReceiver) receiveExport(ctx context.Context, grant *access, batch string, size int64, body io.Reader) (ehStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, p := &e.log, e.plan
	if e.loadErr != nil {
		return ehStatus{}, e.loadErr
	}
	if e.closing {
		return ehStatus{}, errSyncBusy
	}
	if batch == "" || l.Batch != batch || p.Device.ID != grant.id {
		return ehStatus{}, errSyncUnknown
	}
	e.lastSeen = time.Now()
	if e.exportReady() || l.State == "stopped" {
		return e.status("", false), nil
	}
	if p.Export == nil || size != p.Export.Bytes {
		return ehStatus{}, errSyncInvalid
	}
	if l.State != "ready" || ctx.Err() != nil {
		return ehStatus{}, errors.New("本批尚未获得电脑接收确认或已暂停")
	}
	if e.cancel != nil || e.dirty() {
		return ehStatus{}, errSyncBusy
	}
	if err := e.pinReceipt(); err != nil {
		return ehStatus{}, err
	}
	l.ExportPending = true
	if err := e.save(); err != nil {
		return ehStatus{}, err
	}
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	if u, ok := body.(*ehUpload); ok {
		defer u.interruptible(c)()
	}
	e.cancel = cancel
	e.finished = make(chan struct{})
	defer close(e.finished)
	books := e.service.options.Books
	e.mu.Unlock()
	receipt, err := library.ReceiveEHExport(c, books, p.Scope, batch, *p.Export, p.Items, ehExportBody{body, e}, grant.ctx.Err)
	e.mu.Lock()
	e.cancel = nil
	e.exportReading.Store(0)
	e.lastSeen = time.Now()
	if receipt.Scope.ID != "" {
		l.Export = receipt
		if err = e.save(); err != nil {
			if l.State != "ready" {
				library.EndEH(books, batch)
			}
			return ehStatus{}, err
		}
	}
	if l.State != "ready" {
		library.EndEH(books, batch)
	}
	if cleanupErr := e.cleanup(); cleanupErr != nil {
		if l.State == "ready" {
			_ = e.halt("paused", cleanupErr.Error())
		}
		return ehStatus{}, cleanupErr
	}
	if e.exportReady() || l.State == "stopped" {
		return e.status("", false), nil
	}
	if errors.Is(err, library.ErrEHScope) || errors.Is(err, library.ErrEHExportInvalid) {
		reason := errSyncChanged.Error()
		if errors.Is(err, library.ErrEHExportInvalid) {
			reason = "导出库与清单不符、文件不完整或无法使用，请重新检查增量"
		}
		if saveErr := e.halt("stopped", reason); saveErr != nil {
			return ehStatus{}, saveErr
		}
		if errors.Is(err, library.ErrEHExportInvalid) {
			return ehStatus{}, library.ErrEHExportInvalid
		}
		return ehStatus{}, errSyncChanged
	}
	reason := "导出库接收中断，请检查连接和电脑磁盘后手动继续"
	if errors.Is(err, library.ErrEHSpace) {
		reason = library.ErrEHSpace.Error()
	} else if errors.Is(err, library.ErrEHExportUnavailable) {
		reason = library.ErrEHExportUnavailable.Error()
	}
	if l.State == "ready" {
		if saveErr := e.halt("paused", reason); saveErr != nil {
			return ehStatus{}, saveErr
		}
	}
	return ehStatus{}, errors.New(l.Reason)
}
