package pagecodec

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"sync"
	"testing"
	"testing/synctest"
)

func TestViewerSegmentCountFollowsHeight(t *testing.T) {
	// Cross the old client limit without allocating a huge image.
	before := systemMemory
	t.Cleanup(func() { systemMemory = before })
	systemMemory = 64 << 30
	header := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x00\x08\x02\x00\x00\x00\x00\x00\x00\x00")
	dimensions := func(height uint32) ViewerPage {
		binary.BigEndian.PutUint32(header[20:], height)
		binary.BigEndian.PutUint32(header[29:], crc32.ChecksumIEEE(header[12:29]))
		return ViewerDimensions(bytes.NewReader(header))
	}
	for _, n := range []int{1, 4096, 4097, 65536 * 4096, 65536*4096 + 1} {
		if p := dimensions(uint32(n)); p.Width != 1 || p.Height != n || p.Parts != (n+4095)/4096 {
			t.Fatalf("长图 %d 行的分段不正确：%+v", n, p)
		}
	}
}

func TestLargePageUsesHostMemoryAndFormatBounds(t *testing.T) {
	if systemMemory >= 16<<30 {
		if MaxBytes <= 64<<20 || checkSize(5800, 5800) != nil || !readerCanvas(5800, 5800) {
			t.Fatal("大图应能独立转码和阅读")
		}
	}
	if checkSize(16384, 1) == nil {
		t.Fatal("不得突破 WebP 编码尺寸上限")
	}
}

func TestCoverIndependentOfReaderBudget(t *testing.T) {
	before := systemMemory
	t.Cleanup(func() { systemMemory = before })
	systemMemory = 4 << 20 // Simulate a small reader budget with a small fixture.
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 256, 256))); err != nil {
		t.Fatal(err)
	}
	if Cover(buf.Bytes(), 480, 85) == nil {
		t.Fatal("正文内存预算不应缩减封面范围")
	}
	if Preview(buf.Bytes(), ReaderSide, 92, false) != nil {
		t.Fatal("静态首帧仍须遵守正文内存预算")
	}
}

func TestReaderCanvasMemoryBoundary(t *testing.T) {
	before := systemMemory
	t.Cleanup(func() { systemMemory = before })
	systemMemory = 65535 * 65535 * 128
	if !readerCanvas(65535, 65535) {
		t.Fatal("内存足够时应允许 GIF 的最大画布")
	}
	systemMemory--
	if readerCanvas(65535, 65535) {
		t.Fatal("未在解码前拦截超过内存预算的画布")
	}
}

func TestAnimationBudgetDependsOnCanvasAndOutput(t *testing.T) {
	// Both exceed the previous cumulative canvas allowance, but even a
	// small heap can accommodate each individual frame.
	for _, count := range []int{1024, 1025} {
		if err := checkAnimation(257, 257, count, 1); err != nil {
			t.Fatalf("可逐帧编码的 %d 帧动画被拒绝：%v", count, err)
		}
	}
	if checkAnimation(1, 1, MaxBytes, 1) == nil || checkAnimation(1, 1, 1, 65536) == nil {
		t.Fatal("应保留无法完整编码的动画")
	}
}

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
