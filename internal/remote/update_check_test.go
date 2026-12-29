package remote

import (
	"bytes"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

type countChecks struct{ n atomic.Int32 }

func (c *countChecks) RoundTrip(*http.Request) (*http.Response, error) {
	c.n.Add(1)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString("[]"))}, nil
}

func TestViewerUpdateOncePerLocalDayWhileRunning(t *testing.T) {
	d, err := library.NewViewerSettings(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	requests := new(countChecks)
	u := &viewerUpdates{cache: d, current: &viewerAPK{}, ready: make(chan struct{}), source: releaseSource{client: &http.Client{Transport: requests}}}
	close(u.ready)
	defer u.close()
	now := time.Date(2026, 12, 31, 23, 59, 0, 0, time.FixedZone("local", 8*3600))
	for _, step := range []struct {
		enabled bool
		after   time.Duration
		want    int32
	}{{false, 0, 0}, {true, 0, 1}, {true, 20 * time.Second, 1}, {true, time.Minute, 2}, {false, 25 * time.Hour, 2}, {true, 26 * time.Hour, 3}} {
		u.automatic(step.enabled, now.Add(step.after))
		u.workers.Wait()
		if got := requests.n.Load(); got != step.want {
			t.Fatalf("%+v 检查次数 %d", step, got)
		}
	}
}
