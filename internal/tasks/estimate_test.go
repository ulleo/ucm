package tasks_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/ulleo/ucm/internal/tasks"
)

func TestEstimatedEndByStage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var m tasks.Manager
		id, err := m.Start("test", func(report tasks.Report) (tasks.Result, error) {
			check := func(current, total int, message string, want int64) {
				t.Helper()
				report(current, total, message)
				p, err := m.Progress("")
				if err != nil || p.EstimatedEndMS != want {
					t.Errorf("%s %d/%d: estimated end = %d, want %d (err %v)", message, current, total, p.EstimatedEndMS, want, err)
				}
			}

			// Completed counts start at zero. More detail about the same
			// directory must not move the deadline.
			check(0, 4, "扫描根目录", 0)
			time.Sleep(time.Second)
			end := time.Now().Add(3 * time.Second).UnixMilli()
			check(1, 4, "已读 10 页", end)
			time.Sleep(time.Second)
			check(1, 4, "已读 20 页", end)
			check(1, 3, "更换总量", 0)
			time.Sleep(time.Second)
			check(2, 3, "核对记录", time.Now().Add(2*time.Second).UnixMilli())
			check(3, 0, "盘点书库", 0)

			// Ordinals count the item just started. The last item still
			// needs time, and the next stage may have the same total.
			time.Sleep(5 * time.Second)
			check(1, 3, "核验", 0)
			time.Sleep(500 * time.Millisecond)
			check(2, 3, "核验", 0)
			time.Sleep(500 * time.Millisecond)
			check(3, 3, "核验", time.Now().Add(500*time.Millisecond).UnixMilli())
			check(1, 3, "核对登记", 0)
			time.Sleep(2 * time.Second)
			check(2, 3, "核对登记", time.Now().Add(4*time.Second).UnixMilli())
			return tasks.Result{}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		m.Wait()
		if p, err := m.Progress(id); err != nil || p.EstimatedEndMS != 0 {
			t.Fatal(p, err)
		}
	})
}
