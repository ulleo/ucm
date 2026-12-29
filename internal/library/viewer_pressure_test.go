package library

import (
	"testing"

	"github.com/ulleo/ucm/internal/tasks"
)

// Hold enough encoder slots to pause new opens without stopping current pages.
func WithViewerPackingPressure(t *testing.T, s *Service, read func()) {
	t.Helper()
	if cap(pageSlots) < 2 {
		t.Skip("单槽环境无法区分新开册和现有会话")
	}
	n := (cap(pageSlots) + 1) / 2
	for range n {
		pageSlots <- struct{}{}
	}
	release := make(chan struct{})
	_, err := s.tasks.Start("packing", func(tasks.Report) (tasks.Result, error) {
		<-release
		return tasks.Result{}, nil
	})
	defer func() {
		close(release)
		s.tasks.Wait()
		for range n {
			<-pageSlots
		}
	}()
	if err != nil {
		t.Fatal(err)
	}
	read()
}
