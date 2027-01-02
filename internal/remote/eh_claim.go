package remote

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

// An unconfirmed preview is disposable. Once request is durable the log
// alone owns the slot, even across a restart or an indefinite pause.
type ehClaim struct {
	device, batch, scope string
	until                time.Time
	ctx                  context.Context
	cancel               context.CancelFunc
}

const ehPreviewTTL = 45 * time.Second

var errOccupied = errors.New("EhViewer 同步暂不可用")

func (c *ehClaim) matches(device string, in ehCommand) bool {
	return c != nil && c.device == device && c.batch == in.Batch && c.scope == in.Scope
}

// All claim and batch transitions share the receiver mutex. Cancel an
// outstanding read on release, without waiting under the mutex for I/O.
func (e *ehReceiver) dropClaim() {
	if e.claim != nil {
		e.claim.cancel()
		e.claim = nil
	}
}

func (e *ehReceiver) expireClaim() {
	if c := e.claim; c != nil {
		if _, enabled := e.grant(c.device); !enabled || !time.Now().Before(c.until) {
			e.dropClaim()
		}
	}
}

func (e *ehReceiver) checkSlot(device string, in ehCommand, acquire bool) error {
	if e.loadErr != nil {
		return e.loadErr
	}
	if e.closing {
		return errSyncBusy
	}
	if e.log.Batch != "" && e.log.State != "done" && e.log.State != "stopped" {
		if device == e.plan.Device.ID {
			return fmt.Errorf("%w，本机还有未完成的批次，请先继续或在电脑上终止原批次", errOccupied)
		}
		return fmt.Errorf("%w，另一部手机正在同步。请等待结束，或在电脑上终止原批次", errOccupied)
	}
	if e.cancel != nil || e.dirty() {
		return fmt.Errorf("%w，请等待电脑核对和清理上批暂存，或在电脑上重试清理", errOccupied)
	}
	e.expireClaim()
	if c := e.claim; c != nil && !c.matches(device, in) {
		return fmt.Errorf("%w，已有手机正在检查或准备。请等它完成或退出预览后再试", errOccupied)
	}
	if !acquire && e.claim == nil {
		return fmt.Errorf("%w，预览占用已过期，请重新请求", errOccupied)
	}
	return nil
}

func (e *ehReceiver) previewAccess(device, op string, in ehCommand) (context.Context, error) {
	if !validBatch(in.Batch) || in.Scope == "" {
		return nil, errSyncInvalid
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if op == "release" {
		if e.claim.matches(device, in) {
			e.dropClaim()
		}
		return nil, nil
	}
	if op == "claim" {
		if e.log.Batch != "" && e.log.State != "done" && e.log.State != "stopped" {
			return nil, e.checkSlot(device, in, true)
		}
		// Check the current source outside the receiver mutex. A response
		// from an older snapshot cannot cancel a newer reservation.
		prior := e.claim
		e.mu.Unlock()
		source, err := library.EHSource(e.service.options.Books)
		e.mu.Lock()
		if err != nil {
			return nil, library.ErrEHUnavailable
		}
		if prior != nil && e.claim == prior && prior.scope != source.ID {
			e.dropClaim()
		}
		if in.Scope != source.ID {
			return nil, errSyncChanged
		}
	}
	if err := e.checkSlot(device, in, op == "claim"); err != nil {
		return nil, err
	}
	if _, ok := e.grant(device); !ok {
		return nil, errSyncUnknown
	}
	if _, old := e.plan.Previous[in.Batch]; old || e.log.Batch == in.Batch {
		return nil, errSyncInvalid
	}
	if e.claim == nil {
		ctx, cancel := context.WithCancel(context.Background())
		e.claim = &ehClaim{device: device, batch: in.Batch, scope: in.Scope, ctx: ctx, cancel: cancel}
	}
	e.claim.until = time.Now().Add(ehPreviewTTL)
	return e.claim.ctx, nil
}
