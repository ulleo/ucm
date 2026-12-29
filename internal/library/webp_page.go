package library

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"path"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/pagecodec"
)

func (j *packJob) writePage(z *zip.Writer, name string, size uint64, src io.Reader) error {
	return j.writeFile(z, name, size, src, j.webp && cbz.ImageName(name))
}

func (j *packJob) writeFile(z *zip.Writer, name string, size uint64, src io.Reader, convert bool) error {
	copyData := io.Copy
	output := name
	if convert {
		j.number++
		buffered := bufio.NewReaderSize(src, 64)
		prefix, err := buffered.Peek(int(min(size, 64)))
		if err != nil {
			return err
		}
		src = buffered
		ext, err := pagecodec.CheckedExtension(prefix, size)
		if err != nil {
			return fmt.Errorf("第 %d 页 %s：%w", j.number, name, err)
		}
		var warning string
		switch {
		case ext == ".webp":
			// An existing page is copied as a stream, even above the input limit.
		case size > pagecodec.MaxBytes:
			warning = "文件超过安全转换上限"
			if ext == ".png" {
				copyData = pagecodec.CopyPNG
			}
		default:
			data := make([]byte, int(size))
			if _, err := io.ReadFull(src, data); err != nil {
				return err
			}
			if n, err := io.Copy(io.Discard, src); err != nil {
				return err
			} else if n != 0 {
				return errors.New("读取时图片大小发生变化")
			}
			out, err := pagecodec.Convert(data)
			if err != nil {
				return fmt.Errorf("第 %d 页 %s：%w", j.number, name, err)
			}
			ext, warning = out.Extension, out.Warning
			src = bytes.NewReader(out.Data)
			size = uint64(len(out.Data))
		}
		if warning != "" {
			j.result.Skipped = append(j.result.Skipped, fmt.Sprintf("第 %d 页 %s 已保留原图：%s", j.number, name, warning))
		}
		output = fmt.Sprintf("%04d%s", j.number, cmp.Or(ext, path.Ext(name)))
	}
	page, err := z.CreateHeader(&zip.FileHeader{Name: output, Method: zip.Store})
	if err != nil {
		return err
	}
	n, err := copyData(io.MultiWriter(page, j.payload.Entry(output)), src)
	if err != nil && convert {
		return fmt.Errorf("第 %d 页 %s：%w", j.number, name, err)
	}
	if err == nil && uint64(n) != size {
		return errors.New("读取时文件大小发生变化")
	}
	return err
}
