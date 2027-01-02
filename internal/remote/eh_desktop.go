package remote

import (
	"errors"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

// Desktop-only presentation. Do not expose download tokens or the raw
// selection, even to the WebView.
type EHProgress struct {
	ExportName     string           `json:"exportName"`
	ExportSize     int64            `json:"exportSize"`
	ExportBytes    int64            `json:"exportBytes"`
	ExportReady    bool             `json:"exportReady"`
	ExportPath     string           `json:"exportPath"`
	PreviousExport string           `json:"previousExport"`
	Warning        string           `json:"warning"`
	HistoryPending bool             `json:"historyPending"`
	HistoryKey     string           `json:"historyKey"`
	HistoryUnknown bool             `json:"historyUnknown"`
	Batch          string           `json:"batch"`
	State          string           `json:"state"`
	Device         string           `json:"device"`
	Database       string           `json:"database"`
	Download       string           `json:"download"`
	Empty          bool             `json:"empty"`
	Reason         string           `json:"reason"`
	Total          int              `json:"total"`
	New            int              `json:"new"`
	Restore        int              `json:"restore"`
	Register       int              `json:"register"`
	Original       int64            `json:"original"`
	Unknown        int              `json:"unknown"`
	Received       int64            `json:"received"`
	Succeeded      int              `json:"succeeded"`
	Failed         int              `json:"failed"`
	Cleaned        int              `json:"cleaned"`
	Staged         int              `json:"staged"`
	Current        string           `json:"current"`
	Busy           bool             `json:"busy"`
	Dirty          bool             `json:"dirty"`
	PhoneClean     bool             `json:"phoneClean"`
	PhoneRevoked   bool             `json:"phoneRevoked"`
	Offline        bool             `json:"offline"`
	Books          []EHBookProgress `json:"books,omitempty"`
}

type EHBookProgress struct {
	GID    string `json:"gid"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Result string `json:"result"`
	Reason string `json:"reason"`
}

// EHSync is a local Wails endpoint. Mutating actions are bound to the
// displayed batch ID so a delayed click cannot approve a later invitation.
func (s *Service) EHSync(batch, action string, detail bool) (EHProgress, error) {
	e := &s.receiver
	e.mu.Lock()
	defer e.mu.Unlock()
	l, p := &e.log, &e.plan
	if e.loadErr != nil {
		if s.options.Books == nil {
			return EHProgress{}, nil
		}
		return EHProgress{}, e.loadErr
	}
	if l.Batch == "" {
		return EHProgress{}, nil
	}
	if action != "" && l.Batch != batch {
		return EHProgress{}, errors.New("同步批次已更换，请重新核对")
	}
	// A manual edit can change which files must be kept without changing
	// the batch. Only accept the history key shown alongside the action.
	historyKey, hasHistoryKey := strings.CutPrefix(action, "history:")
	if hasHistoryKey {
		action = "history"
	}
	var err error
	switch action {
	case "":
	case "allow":
		if l.State != "waiting" {
			return EHProgress{}, errors.New("本批不再等待接收确认")
		}
		err = e.start()
	case "stop":
		if l.State != "done" && l.State != "stopped" {
			reason := "电脑已终止本批"
			if l.State == "waiting" {
				reason = "电脑已拒绝本批接收"
			}
			err = e.halt("stopped", reason)
		}
	case "history":
		if !hasHistoryKey || historyKey == "" || !e.exportReady() {
			return EHProgress{}, errors.New("请重新核对旧导出库后再试")
		}
		if e.cancel != nil {
			return EHProgress{}, errSyncBusy
		}
		scope := p.Scope
		e.mu.Unlock()
		err = library.RetryEHBatchHistory(s.options.Books, scope, historyKey)
		e.mu.Lock()
		if batch != l.Batch {
			return EHProgress{}, errors.New("同步批次已更换，请重新核对")
		}
		if errors.Is(err, library.ErrEHScope) {
			return EHProgress{}, errors.New("导出库配置已变化，请核对最新提示后再试")
		}
		if err == nil && l.Export.Warning != "" {
			l.Export.Warning = ""
			err = e.save()
		}
	case "cleanup":
		err = e.cleanup()
	default:
		return EHProgress{}, errSyncInvalid
	}
	if err != nil {
		return EHProgress{}, err
	}
	out := EHProgress{Received: l.Received + e.reading.Load(), Batch: l.Batch, State: l.State, Device: p.Device.Name, Database: p.Scope.Database, Download: p.Scope.Download,
		Empty: p.Scope.Empty, Reason: l.Reason, Total: len(p.Items), Current: l.Pending, Busy: e.cancel != nil,
		Dirty: e.dirty(), Staged: e.staged(), PhoneClean: l.PhoneClean, Offline: time.Since(e.lastSeen) > 15*time.Second}
	if !l.PhoneClean && (l.State == "done" || l.State == "stopped") {
		// A grant can be revoked after the batch ends. Disabling the service
		// or going offline still lets the original phone acknowledge later.
		device, _ := e.grant(p.Device.ID)
		out.PhoneRevoked = device.ID == ""
	}
	if p.Export != nil {
		out.ExportName, out.ExportSize, out.ExportBytes = p.Export.Name, p.Export.Bytes, e.exportBytes()
		out.ExportReady, out.ExportPath = e.exportReady(), l.Export.Path
		if l.State == "done" {
			out.Warning = l.Warning
		}
		// A normal status poll must not reopen the profile and workspace.
		// Recover interrupted cleanup on detailed inspection after a restart.
		if out.ExportReady && (detail || l.Export.Warning != "") && s.options.Books.Settings().Database == p.Scope.Database {
			// The settings page can also retry cleanup or switch back. Do not
			// advertise a rollback path which can no longer be selected there.
			history, historyErr := s.options.Books.EHHistory()
			out.HistoryPending = history.Pending || historyErr != nil
			if detail && historyErr == nil {
				if history.Previous == l.Export.Previous {
					out.PreviousExport = history.Previous
				}
				if history.Pending {
					out.HistoryKey = history.Key
					// A different, verified rollback can belong to a newer
					// manual selection. Its path is omitted from this batch.
					out.HistoryUnknown = history.Previous == ""
				}
			}
		}
	}
	if e.unsaved {
		out.Reason = errSyncSave.Error()
	}
	for _, it := range p.Items {
		switch it.Kind {
		case "new":
			out.New++
		case "restore":
			out.Restore++
		case "register":
			out.Register++
		}
		if it.Kind != "register" {
			if it.Bytes < 0 {
				out.Unknown++
			} else {
				out.Original += it.Bytes
			}
		}
		r, ok := l.Results[it.GID]
		status := "未处理"
		switch {
		case r.OK:
			status = "成功"
			out.Succeeded++
			if it.Kind != "register" && it.GID != l.Pending {
				out.Cleaned++
			}
		case ok:
			status = "失败"
			out.Failed++
		case l.Pending == it.GID:
			status = "核对中"
		}
		if detail {
			out.Books = append(out.Books, EHBookProgress{it.GID, it.Kind, it.Title, status, r.Reason})
		}
	}
	return out, nil
}

// EHCover reads only verified desktop originals. Pending transfers use
// EHPhoneCovers instead, even if a new local directory appears meanwhile.
func (s *Service) EHCover(batch, gid string) string {
	e := &s.receiver
	e.mu.Lock()
	index, ok := e.index[gid]
	if !ok || e.closing || e.loadErr != nil || e.log.Batch != batch {
		e.mu.Unlock()
		return ""
	}
	scope, item, accepted := e.scope(), e.plan.Items[index], e.log.Results[gid].OK
	e.mu.Unlock()
	return library.EHLocalCover(s.options.Books, scope, item, accepted)
}
