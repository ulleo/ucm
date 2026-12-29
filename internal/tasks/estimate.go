package tasks

import "time"

// Measure before events are coalesced. The first report is either zero
// completed items or item one just starting. Both represent zero work done.
type stageClock struct {
	start time.Time
	first int
}

func (s *stageClock) estimate(prev *Progress, current, total int) int64 {
	if total <= 0 || prev.Phase == "packing" {
		return 0 // Packing has its own fractional, whole-batch progress.
	}
	if total != prev.Total || current < prev.Current {
		s.start, s.first = time.Now(), current
		return 0
	}
	if current == prev.Current {
		return prev.EstimatedEndMS // A message alone isn't another completed item.
	}
	done := current - s.first
	left := total - done
	now := time.Now()
	elapsed := now.Sub(s.start)
	if done <= 0 || left <= 0 || elapsed < time.Second {
		return 0
	}
	// Use an absolute deadline so delayed events and restored windows show
	// the same countdown, without polling or advancing the progress bar.
	return now.UnixMilli() + int64(float64(elapsed.Milliseconds())*float64(left)/float64(done))
}
