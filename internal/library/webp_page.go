package library

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/pagecodec"
)

// Both batch writers share the same slots. Hold each one until the encoded
// page is written or discarded, including results waiting for earlier pages.
var pageSlots = make(chan struct{}, pagecodec.Parallelism())

type pageWriter struct {
	job        *packJob
	zip        *zip.Writer
	packedAt   time.Time
	number     int
	pending    []*pendingPage
	inputBytes uint64
	failed     error
}

type pendingPage struct {
	name   string
	number int
	info   fs.FileInfo
	done   chan struct{}
	out    pagecodec.Conversion
	err    error
}

func sourceSize(info fs.FileInfo) uint64 {
	if h, ok := info.Sys().(*zip.FileHeader); ok {
		// FileInfo.Size falls back to the 32-bit sentinel for empty ZIP64 files.
		return h.UncompressedSize64
	}
	return uint64(info.Size())
}

// A known signature wins over the suffix. A .webp with no recognizable
// header still needs to be checked, including zero-byte downloads.
func isWebPPage(name, ext string) bool {
	return ext == ".webp" || ext == "" && strings.EqualFold(path.Ext(name), ".webp")
}

func (w *pageWriter) writePage(name string, info fs.FileInfo, src io.Reader) error {
	return w.writeFile(name, info, src, w.job.webp && cbz.ImageName(name))
}

func (w *pageWriter) writeFile(name string, info fs.FileInfo, src io.Reader, convert bool) error {
	size := sourceSize(info)
	if !convert {
		if err := w.flush(); err != nil {
			return err
		}
		return w.store(name, info, size, src, io.Copy)
	}
	w.number++
	buffered := bufio.NewReaderSize(src, 64)
	prefix, err := buffered.Peek(int(min(size, 64)))
	if err != nil {
		return err
	}
	ext := pagecodec.Extension(prefix)
	if isWebPPage(name, ext) {
		if err := pagecodec.CheckWebPHeader(prefix, size); err != nil {
			return fmt.Errorf("第 %d 页 %s：%w", w.number, name, err)
		}
	}
	if ext != ".webp" && size <= uint64(pagecodec.MaxBytes) {
		return w.enqueue(name, info, buffered)
	}
	// In mixed archives a small WebP needn't stall the next JPEG. Only
	// buffer it behind an unfinished page and within the same queue limits.
	if ext == ".webp" && size <= 2<<20 {
		for len(w.pending) > 0 {
			select {
			case <-w.pending[0].done:
				if err := w.writeFirst(); err != nil {
					return err
				}
			default:
				return w.enqueue(name, info, buffered)
			}
		}
	}
	if err := w.flush(); err != nil {
		return err
	}
	page := pendingPage{name: name, number: w.number, info: info}
	page.out.Extension = ext
	copyData := io.Copy
	if ext != ".webp" {
		page.out.Warning = "文件超过安全转换上限"
		switch ext {
		case ".png":
			copyData = pagecodec.CopyPNG
		case "":
			copyData = pagecodec.CopyUnknown
		}
	}
	return w.write(&page, size, buffered, copyData)
}

func (w *pageWriter) enqueue(name string, info fs.FileInfo, src io.Reader) error {
	// A page larger than the normal queue runs without any neighbours.
	// Retire our own results before blocking on slots held by another book.
	for len(w.pending) > 0 {
		if w.inputBytes+sourceSize(info) <= pagecodec.QueueBytes {
			select {
			case pageSlots <- struct{}{}:
				return w.start(name, info, src)
			default:
			}
		}
		if err := w.writeFirst(); err != nil {
			return err
		}
	}
	pageSlots <- struct{}{}
	return w.start(name, info, src)
}

func (w *pageWriter) start(name string, info fs.FileInfo, src io.Reader) error {
	// Finish hashing and checking CRC before returning the borrowed reader.
	size := sourceSize(info)
	data := make([]byte, int(size))
	if _, err := io.ReadFull(src, data); err != nil {
		<-pageSlots
		return err
	}
	n, err := io.Copy(io.Discard, src)
	if err != nil || n != 0 {
		<-pageSlots
		return cmp.Or(err, errors.New("读取时图片大小发生变化"))
	}
	p := &pendingPage{name: name, number: w.number, info: info, done: make(chan struct{})}
	w.inputBytes += size
	w.pending = append(w.pending, p)
	convert := pagecodec.Convert
	if w.job.forceColor {
		convert = pagecodec.ConvertForceColor
	}
	go func() {
		p.out, p.err = convert(data)
		close(p.done)
	}()
	return nil
}

func (w *pageWriter) writeFirst() error {
	p := w.pending[0]
	w.pending[0] = nil
	w.pending = w.pending[1:]
	<-p.done
	w.inputBytes -= sourceSize(p.info)
	if w.failed == nil {
		w.failed = w.write(p, uint64(len(p.out.Data)), bytes.NewReader(p.out.Data), io.Copy)
	}
	<-pageSlots
	return w.failed
}

func (w *pageWriter) flush() error {
	for len(w.pending) > 0 {
		w.writeFirst()
	}
	return w.failed
}

// When a callback stopped the reader, readErr is the same failure, possibly
// rewritten as plain text by the local scanner or attributed to a later entry.
func (w *pageWriter) finish(readErr error) error {
	stoppedByWriter := w.failed != nil
	if err := w.flush(); err != nil {
		// A separate source failure (for example a disconnected volume)
		// must still be visible to the batch's stop decision.
		if readErr != nil && !stoppedByWriter {
			return errors.Join(err, readErr)
		}
		return err
	}
	return readErr
}

func (w *pageWriter) write(p *pendingPage, size uint64, src io.Reader, copyData func(io.Writer, io.Reader) (int64, error)) error {
	if p.err != nil {
		return fmt.Errorf("第 %d 页 %s：%w", p.number, p.name, p.err)
	}
	output := fmt.Sprintf("%04d%s", p.number, cmp.Or(p.out.Extension, path.Ext(p.name)))
	if err := w.store(output, p.info, size, src, copyData); err != nil {
		return fmt.Errorf("第 %d 页 %s：%w", p.number, p.name, err)
	}
	if p.out.ForcedColor {
		w.job.result.ForcedColorPages++
	}
	if p.out.Warning != "" {
		w.job.keptOriginal = true
		r := &w.job.result
		r.Skipped = append(r.Skipped, fmt.Sprintf("第 %d 页 %s 已保留原图：%s", p.number, p.name, p.out.Warning))
	}
	return nil
}

func (w *pageWriter) store(output string, info fs.FileInfo, size uint64, src io.Reader, copyData func(io.Writer, io.Reader) (int64, error)) error {
	page, err := w.createEntry(output, info)
	if err != nil {
		return err
	}
	n, err := copyData(io.MultiWriter(page, w.job.payload.Entry(output)), src)
	if err == nil && uint64(n) != size {
		return errors.New("读取时文件大小发生变化")
	}
	return err
}
