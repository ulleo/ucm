package library

import (
	"archive/zip"
	"errors"
	"strings"

	"github.com/ulleo/ucm/internal/local"
)

type localInput struct {
	record   local.Record
	src      local.Source
	previous string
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
	input.previous, err = archivePayload(db, gid)
	return input, err
}

func (j *packJob) writeLocal(z *zip.Writer, prior archivePath) error {
	input := j.local
	if input.record.SourceID != "" {
		item, err := local.Stream(input.src, input.record, z)
		if err != nil {
			return err
		}
		if item.Pages > 0 {
			if item.Hash != input.record.Hash {
				return errors.New("本地原件图片已变化，请先重新预览并确认换版。")
			}
			j.result.Pages = item.Pages
			j.digest = item.Payload
			return nil
		}
	}
	if prior.info == nil || input.previous == "" {
		return errors.New("本地原件缺失，未找到可确认归属的旧 CBZ。")
	}
	f, previous, err := prior.openOwned(j.book.GID, false)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := j.rebuildArchive(z, previous); err != nil {
		return err
	}
	j.digest = j.payload.Fingerprint()
	if j.digest != input.previous {
		return errPayloadChanged
	}
	return nil
}
