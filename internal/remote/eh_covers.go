package remote

import (
	"bytes"
	"encoding/base64"
	"image/jpeg"
	"slices"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

const (
	ehCoverPage  = 25
	ehCoverPoll  = 8
	ehCoverBytes = 32 << 10
)

// The desktop replaces this window as rows enter or leave the viewport.
// Only the receiver owns it, under mu. It is never part of a plan or receipt.
type ehCoverWindow struct {
	until   time.Time
	visible []string
	asked   []string
	ready   map[string]string
}

func (w *ehCoverWindow) expire() {
	if len(w.visible) != 0 && time.Now().After(w.until) {
		*w = ehCoverWindow{}
	}
}

// EHPhoneCovers is a local Wails call. Missing keys are still pending,
// whereas an empty value means the phone could not supply a preview.
func (s *Service) EHPhoneCovers(batch string, gids []string) map[string]string {
	e := &s.receiver
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]string{}
	if e.closing || e.loadErr != nil || e.log.Batch != batch || e.log.State != "waiting" {
		return out
	}
	w := &e.covers
	w.expire()
	if len(gids) == 0 || len(gids) > ehCoverPage {
		*w = ehCoverWindow{}
		return out
	}
	// The phone status poll checks the source before every exchange.
	// Recheck on delivery, not on each scroll while no result is ready.
	if _, ok := e.grant(e.plan.Device.ID); !ok || len(w.ready) > 0 && library.VerifyEHSource(s.options.Books, e.scope()) != nil {
		*w = ehCoverWindow{}
		return out
	}
	next := ehCoverWindow{until: time.Now().Add(5 * time.Second), ready: make(map[string]string)}
	for _, gid := range gids {
		i, ok := e.index[gid]
		if !ok || e.plan.Items[i].Kind == "register" || slices.Contains(next.visible, gid) {
			continue
		}
		next.visible = append(next.visible, gid)
		if data, ok := w.ready[gid]; ok {
			next.ready[gid], out[gid] = data, data
		} else if slices.Contains(w.asked, gid) {
			next.asked = append(next.asked, gid)
		}
	}
	*w = next
	return out
}

func (w *ehCoverWindow) exchange(covers map[string]string) []string {
	w.expire()
	for _, gid := range w.asked {
		if data, ok := covers[gid]; ok {
			w.ready[gid] = ehPhoneJPEG(data)
		}
	}
	// Use a fresh slice: the HTTP response is encoded after releasing mu.
	w.asked = nil
	for _, gid := range w.visible {
		if _, ok := w.ready[gid]; !ok {
			w.asked = append(w.asked, gid)
			if len(w.asked) == ehCoverPoll {
				break
			}
		}
	}
	return w.asked
}

func ehPhoneJPEG(data string) string {
	if data == "" || len(data) > base64.StdEncoding.EncodedLen(ehCoverBytes) {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) > ehCoverBytes {
		return ""
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 168 || cfg.Height > 232 {
		return ""
	}
	if _, err := jpeg.Decode(bytes.NewReader(raw)); err != nil {
		return ""
	}
	return "data:image/jpeg;base64," + data
}
