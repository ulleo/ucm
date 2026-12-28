package library

import (
	"archive/zip"
	"errors"
	"io"
	"strings"

	"github.com/ulleo/ucm/internal/local"
)

type localInput struct {
	record local.Record
	src    local.Source
}

// Detaching a source keeps the accepted image hash. A record with only an
// archive registration still relies on the separate payload check.
func localImagesChanged(record local.Record, hash string) bool {
	return record.Hash != "" && hash != record.Hash
}

func localOriginal(db sqliteReader, gid string) (*localInput, error) {
	if !strings.HasPrefix(gid, "local:") {
		return nil, nil
	}
	r, err := loadLocalRecord(db, gid)
	if err != nil {
		return nil, err
	}
	input := &localInput{record: r}
	if r.SourceID != "" {
		input.src, err = readLocalSource(db, r.SourceID)
		if err != nil {
			return nil, err
		}
	}
	return input, nil
}

func (j *packJob) writeLocal(z *zip.Writer, prior archivePath) error {
	input := j.local
	if input.record.SourceID != "" {
		item, err := local.Stream(input.src, input.record, func(name string, size uint64, src io.Reader) error {
			return j.writePage(z, name, size, src)
		})
		if err != nil {
			return err
		}
		if item.Pages > 0 {
			if item.Hash != input.record.Hash {
				return errors.New("本地原件图片已变化，请先重新预览并确认换版。")
			}
			j.result.Pages = item.Pages
			if j.webp {
				j.source = item.Hash
			}
			return nil
		}
	}
	if prior.info == nil || j.previous == "" {
		return errors.New("本地原件缺失，未找到可确认归属的旧 CBZ。")
	}
	f, previous, err := prior.openOwned(j.book.GID, false)
	if err != nil {
		return err
	}
	defer f.Close()
	return j.rebuildArchive(z, previous)
}
