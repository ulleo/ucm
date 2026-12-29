package pagecodec

import (
	"sync"
	"testing"
	"testing/synctest"
)

func TestPixelBudgetSharesSmallPagesAndIsolatesLargeOnes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget := pixelBudget{cond: sync.NewCond(&sync.Mutex{}), limit: 12}
		first, second := budget.reserve(5), budget.reserve(6)
		claim := func(pixels int) chan func() {
			acquired := make(chan func(), 1)
			go func() { acquired <- budget.reserve(pixels) }()
			synctest.Wait()
			return acquired
		}
		third := claim(3)
		if len(third) != 0 {
			t.Fatal("超过并发像素预算")
		}
		first()
		release := <-third
		large := claim(20)
		second()
		synctest.Wait()
		if len(large) != 0 {
			t.Fatal("大图未等待其他编码完成")
		}
		release()
		alone := <-large
		small := claim(1)
		if len(small) != 0 {
			t.Fatal("大图未独占编码")
		}
		alone()
		(<-small)()
	})
}
