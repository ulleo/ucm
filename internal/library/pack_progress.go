package library

import (
	"io"
	"math"
	"sync"
	"time"

	"github.com/ulleo/ucm/internal/tasks"
)

// Only the batch owner advances committed counts. Workers report bytes accepted
// by the temporary files and completion of the write and sync stages.
type packTracker struct {
	mu         sync.Mutex
	update     func(tasks.PackProgress)
	state      tasks.PackProgress
	start      time.Time
	sample     time.Time
	sampleSize int64
	total      int
	base       int
	next       *groupMeter
}

const (
	writeShare = 0.90
	syncShare  = 0.05
)

func (t *packTracker) push(work float64) {
	now := time.Now()
	p := &t.state
	p.NextGroupDone, p.NextGroupSize = 0, 0
	if t.next != nil && p.Stage == "publishing" {
		p.NextGroupDone, p.NextGroupSize = t.next.done, t.next.size
		work += writeShare * t.next.written
	}
	p.ElapsedMS = now.Sub(t.start).Milliseconds()
	// Smooth the short bursts from the 4 MiB buffers across several seconds.
	if dt := now.Sub(t.sample).Seconds(); dt >= 1 {
		rate := float64(p.Bytes-t.sampleSize) / dt
		if t.sampleSize == 0 {
			p.Rate = rate
		} else {
			p.Rate += (rate - p.Rate) * (1 - math.Exp(-dt/3))
		}
		t.sample, t.sampleSize = now, p.Bytes
	}
	// Replanning can discard staged output. Never move backward or signal
	// completion while publication and database commits are still pending.
	p.Fraction = max(p.Fraction, min(0.999, work/float64(t.total)))
	t.update(*p)
}

// A prefetched group accumulates bytes and partial work under the same
// lock, but only the foreground stage sends updates during publication.
type groupMeter struct {
	tracker    *packTracker
	size, done int
	written    float64
}

func (t *packTracker) measure(group []*packJob) *groupMeter {
	g := &groupMeter{tracker: t, size: len(group)}
	for _, job := range group {
		job.meter = &archiveMeter{Writer: job.file, groupMeter: g}
	}
	return g
}

func (t *packTracker) prefetch(group []*packJob) {
	t.next = t.measure(group)
}

func (t *packTracker) begin(index int, group []*packJob) {
	t.measure(group).activate(index)
}

func (t *packTracker) promote(index int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g := t.next
	t.next = nil
	g.activate(index)
}

func (g *groupMeter) activate(index int) {
	t := g.tracker
	t.base = index
	t.state.Stage, t.state.GroupSize, t.state.GroupDone = "writing", g.size, g.done
	t.push(float64(index) + writeShare*g.written)
	if g.done == g.size {
		t.state.Stage, t.state.GroupDone = "syncing", 0
		t.push(float64(index) + writeShare*g.written)
	}
}

// A book contributes up to 90% while writing, 5% after sync and the rest
// after publication. This is a progress estimate, not a count of saved books.
func (g *groupMeter) advance(bytes int, delta float64, done bool) {
	t := g.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state.Bytes += int64(bytes)
	g.written += delta
	if done {
		g.done++
	}
	if t.next == g {
		return
	}
	t.state.GroupDone = g.done
	if g.done == g.size {
		t.state.Stage, t.state.GroupDone = "syncing", 0
	}
	t.push(float64(t.base) + writeShare*g.written)
}

func (t *packTracker) synced() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state.GroupDone++
	t.push(float64(t.base) + writeShare*float64(t.state.GroupSize) + syncShare*float64(t.state.GroupDone))
}

// Replanning may have replaced only the first of several pending archives.
func (t *packTracker) publish(index, pending int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.base = index
	t.state.Stage, t.state.GroupSize, t.state.GroupDone = "publishing", pending, 0
	t.push(float64(index) + (writeShare+syncShare)*float64(pending))
}

func (t *packTracker) processed(r tasks.Result) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := &t.state
	p.Success, p.Skipped, p.Failed = r.Success, r.Skipped, r.Failed
	done := p.Success + p.Skipped + p.Failed
	if p.Stage == "publishing" {
		p.GroupDone = done - t.base
		if p.GroupDone < p.GroupSize {
			t.push(float64(done) + (writeShare+syncShare)*float64(p.GroupSize-p.GroupDone))
			return
		}
	}
	p.Stage, p.GroupSize, p.GroupDone = "checking", 0, 0
	t.push(float64(done))
}

// Count after the reusable buffer, not on each zip.Write. Estimate each
// book's size from the directory entries already selected by the packer.
type archiveMeter struct {
	io.Writer
	*groupMeter
	size    int64
	written int64
	share   float64
}

func (m *archiveMeter) Write(data []byte) (int, error) {
	n, err := m.Writer.Write(data)
	m.written += int64(n)
	var share float64
	if m.size > 0 {
		share = min(1, float64(m.written)/float64(m.size))
	}
	m.advance(n, share-m.share, false)
	m.share = share
	return n, err
}
