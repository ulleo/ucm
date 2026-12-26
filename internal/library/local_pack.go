package library

import (
	"archive/zip"
	"errors"
	"path/filepath"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
)

type localInput struct {
	record   local.Record
	src      local.Source
	previous string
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

// Validate the staged ZIP before publication, including the projected page
// names. A matching GID alone never permits replacing someone else's pages.
func (j *packJob) verifyLocalOutput() error {
	staged := archivePath{dest: filepath.Join(j.dir.Name(), j.tmp), info: j.prepared}
	f, z, err := staged.openOwned(j.book.GID, false)
	if err != nil {
		return err
	}
	hash, digest, err := local.Fingerprints(z)
	f.Close()
	if err != nil {
		return err
	}
	if digest != j.digest {
		return errors.New("本地 CBZ 写入结果与预期页序或内容不一致。")
	}
	if localImagesChanged(j.local.record, hash) {
		return errors.New("旧 CBZ 与已确认的新版图片不一致，请接回新版原件后重打。")
	}
	prior := j.old
	if prior.info == nil {
		prior = j.target
	}
	if prior.info == nil || j.result.Rebuild {
		return nil
	}
	f, z, err = prior.openOwned(j.book.GID, false)
	if err != nil {
		return err
	}
	defer f.Close()
	previous, err := cbz.PayloadFingerprint(z)
	if err != nil {
		return err
	}
	if previous != j.local.previous {
		return errPayloadChanged
	}
	return nil
}
