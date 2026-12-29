package library

import (
	"archive/zip"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"
)

func pageInfo(size uint64) fs.FileInfo {
	return (&zip.FileHeader{UncompressedSize64: size}).FileInfo()
}

func TestWebPPageWriterKeepsIndependentReadFailure(t *testing.T) {
	w := pageWriter{job: &packJob{webp: true}, zip: zip.NewWriter(io.Discard)}
	if err := w.writePage("bad.jpg", pageInfo(3), strings.NewReader("\xff\xd8\xff")); err != nil {
		t.Fatal(err)
	}
	// While the damaged page is encoding, the next input goes offline.
	err := w.finish(w.writePage("next.png", pageInfo(100), iotest.ErrReader(syscall.ENODEV)))
	if !errors.Is(err, syscall.ENODEV) || !stopWebPBatch(err) || !strings.Contains(err.Error(), "第 1 页 bad.jpg") {
		t.Fatal("坏页不能掩盖导致整批停止的读取故障", err)
	}
	if len(pageSlots) != 0 || w.inputBytes != 0 {
		t.Fatal("出错后未释放转码额度")
	}
}

func TestWebPPageWriterRejectsChangedAttachment(t *testing.T) {
	w := pageWriter{job: &packJob{webp: true}, zip: zip.NewWriter(io.Discard)}
	if err := w.writePage("notes.txt", pageInfo(1), strings.NewReader("ab")); err == nil || err.Error() != "读取时文件大小发生变化" {
		t.Fatal("附件应报告文件大小变化", err)
	}
}

func TestWebPPageWriterKeepsEmptyZIP64Attachment(t *testing.T) {
	w := pageWriter{job: &packJob{webp: true}, zip: zip.NewWriter(io.Discard)}
	info := (&zip.FileHeader{UncompressedSize: ^uint32(0), UncompressedSize64: 0}).FileInfo()
	if err := w.writePage("notes.txt", info, strings.NewReader("")); err != nil {
		t.Fatal("ZIP64 空附件不能按 32 位占位值校验大小", err)
	}
}

func TestWebPPageWriterReleasesSlotOnLateCRCError(t *testing.T) {
	w := pageWriter{job: &packJob{webp: true}, zip: zip.NewWriter(io.Discard)}
	// An entry may report a checksum failure only after its last byte.
	src := io.MultiReader(strings.NewReader(strings.Repeat("x", 64)), iotest.ErrReader(zip.ErrChecksum))
	err := w.finish(w.writePage("01.png", pageInfo(64), src))
	if !errors.Is(err, zip.ErrChecksum) || len(pageSlots) != 0 || w.inputBytes != 0 {
		t.Fatal("包内条目 CRC 错误或转码额度未正确处理", err)
	}
}

func TestWebPPageCanQueueBehindPendingJPEG(t *testing.T) {
	if cap(pageSlots) < 2 {
		t.Skip("单页预算")
	}
	// Hold the first page until the WebP has been read. A full drain here
	// would prevent the following JPEG from using a free worker.
	first := &pendingPage{name: "a.jpg", number: 1, info: pageInfo(1), done: make(chan struct{})}
	first.out.Extension, first.out.Data = ".webp", []byte{1}
	pageSlots <- struct{}{}
	w := pageWriter{job: &packJob{webp: true}, zip: zip.NewWriter(io.Discard), number: 1,
		pending: []*pendingPage{first}, inputBytes: 1}
	picture, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	webp := string(picture)
	done := make(chan error, 1)
	go func() { done <- w.writePage("b.webp", pageInfo(uint64(len(webp))), strings.NewReader(webp)) }()
	select {
	case err := <-done:
		if err != nil || len(w.pending) != 2 || w.inputBytes != 1+uint64(len(webp)) {
			t.Error("已有 WebP 应在原有额度内排队", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("已有 WebP 阻塞了转码队列")
		close(first.done)
		w.finish(<-done)
		return
	}
	close(first.done)
	if err := w.finish(nil); err != nil || len(pageSlots) != 0 || w.inputBytes != 0 {
		t.Fatal("未按序写完并释放额度", err)
	}
}

func TestWebPPageHeaderStopsBrokenOriginals(t *testing.T) {
	for _, tt := range []struct{ name, data string }{
		{"bad.jpg", "RIFF\x04\x00\x00\x00WEBP"}, {"empty.WEBP", ""}, {"bad.webp", "bad header"},
	} {
		w := pageWriter{job: &packJob{webp: true}, zip: zip.NewWriter(io.Discard)}
		if err := w.finish(w.writePage(tt.name, pageInfo(uint64(len(tt.data))), strings.NewReader(tt.data))); err == nil || !strings.Contains(err.Error(), "第 1 页 "+tt.name) || !strings.Contains(err.Error(), "WebP") {
			t.Fatal(tt.name, err)
		}
	}
}
