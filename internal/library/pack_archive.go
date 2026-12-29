package library

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
)

func (j *packJob) writeArchive(out io.Writer, prior archivePath) error {
	z := zip.NewWriter(out)
	xml, err := z.Create("ComicInfo.xml")
	if err != nil {
		return err
	}
	if _, err := xml.Write(j.book.ComicInfo); err != nil {
		return err
	}
	if err := j.writePayload(z, prior); err != nil {
		return err
	}
	if j.result.Pages == 0 {
		return errors.New("源目录没有可打包的文件，且没有可重建的 CBZ 内容")
	}
	if j.digest == "" {
		j.digest, err = cbz.SetOrigin(z, j.source, j.payload.Fingerprint(), j.book.ComicInfo)
		if err != nil {
			return err
		}
	}
	return z.Close()
}

func (j *packJob) writePayload(z *zip.Writer, prior archivePath) error {
	if j.local != nil {
		return j.writeLocal(z, prior)
	}
	book, result := j.book, &j.result
	files, err := sourceFiles(book.SourcePath, result, j.meter)
	if err != nil {
		return err
	}
	// Sidecars alone must never displace the only copy of the pages.
	if j.requirePages && !slices.ContainsFunc(files, cbz.ImageName) {
		return errors.New("源目录没有图片，当前书库也未找到可确认归属的 CBZ，请核对原书库或完整副本。")
	}
	if prior.info != nil && !slices.ContainsFunc(files, cbz.ImageName) {
		f, previous, err := prior.openOwned(book.GID, prior.rel == book.PackedPath)
		if err != nil {
			return err
		}
		defer f.Close()
		if len(files) == 0 {
			return j.rebuildArchive(z, previous)
		}
		for _, entry := range previous.File {
			if !entry.FileInfo().IsDir() && cbz.ImageName(entry.Name) {
				result.Skipped = append(result.Skipped, "源目录未找到图片，已沿用旧 CBZ 内容")
				return j.rebuildArchive(z, previous)
			}
		}
	}
	if len(files) == 0 {
		return nil
	}
	source, err := os.OpenRoot(book.SourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	var original cbz.Payload
	for _, name := range files {
		f, err := source.Open(name)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err == nil {
			var src io.Reader = f
			if j.webp {
				src = io.TeeReader(src, original.Entry(name))
			}
			err = j.writePage(z, name, uint64(info.Size()), src)
		}
		f.Close()
		if err != nil {
			return err
		}
		result.Pages++
	}
	j.source = original.Fingerprint()
	return nil
}

func (j *packJob) rebuildArchive(z *zip.Writer, previous *zip.Reader) error {
	j.result.Rebuild = true
	if meter := j.meter; meter != nil {
		// Sidecars from the download directory are ignored when rebuilding.
		meter.size = 0
		for _, entry := range previous.File {
			if !strings.EqualFold(entry.Name, "ComicInfo.xml") {
				meter.size += int64(entry.UncompressedSize64)
			}
		}
	}
	for _, entry := range previous.File {
		if strings.EqualFold(entry.Name, "ComicInfo.xml") {
			continue
		}
		page, err := z.CreateHeader(&zip.FileHeader{Name: entry.Name, Method: zip.Store})
		if err != nil {
			return err
		}
		if entry.Mode().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() {
			return errors.New("CBZ 包含非普通文件条目")
		}
		if err := cbz.CopyVerifiedEntry(io.MultiWriter(page, j.payload.Entry(entry.Name)), entry); err != nil {
			return err
		}
		j.result.Pages++
	}
	proof, err := cbz.CheckOrigin(previous, j.payload.Fingerprint())
	if err != nil {
		return err
	}
	if j.previous != "" && proof.Payload != j.previous {
		return errPayloadChanged
	}
	j.source = proof.Source
	j.digest, err = cbz.SetOrigin(z, j.source, proof.Actual, j.book.ComicInfo)
	return err
}

func sourceFiles(path string, result *PackResult, meter *archiveMeter) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	slices.SortStableFunc(entries, func(a, b os.DirEntry) int { return cbz.Natural(a.Name(), b.Name()) })
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasPrefix(name, "."):
			continue
		case entry.IsDir():
			result.Skipped = append(result.Skipped, "子目录跳过："+name+"/")
		case strings.EqualFold(name, "ComicInfo.xml"):
			result.Skipped = append(result.Skipped, "保留元数据文件跳过："+name)
		case entry.Type().IsRegular():
			files = append(files, name)
			if meter != nil {
				if info, err := entry.Info(); err == nil {
					meter.size += info.Size()
				}
			}
		}
	}

	return files, nil
}

// Validate the staged ZIP before publication, including the projected page
// names. A matching GID alone never permits replacing someone else's pages.
func (j *packJob) verifyOutput(db sqliteReader) error {
	staged := archivePath{dest: filepath.Join(j.dir.Name(), j.tmp), info: j.prepared}
	f, z, err := staged.openOwned(j.book.GID, false)
	if err != nil {
		return err
	}
	var hash, digest string
	if j.local != nil {
		hash, digest, err = local.Fingerprints(z)
	} else {
		digest, err = cbz.EhViewerFingerprint(z)
	}
	f.Close()
	if err != nil {
		return err
	}
	if digest != j.digest {
		return errors.New("CBZ 写入结果与预期页序或内容不一致。")
	}
	if j.local != nil && localImagesChanged(j.local.record, hash) {
		return errors.New("旧 CBZ 与已确认的新版图片不一致，请接回新版原件后重打。")
	}
	prior := j.old
	if prior.info == nil {
		prior = j.target
	}
	if prior.info == nil {
		return nil
	}
	previous, err := archivePayload(db, j.book.GID)
	if err != nil {
		return err
	}
	if j.previous != previous {
		return errPayloadChanged
	}
	if j.result.Rebuild || (previous == "" && j.local == nil) {
		return nil
	}
	f, z, err = prior.openArchive()
	if err != nil {
		return err
	}
	defer f.Close()
	if j.local != nil {
		previous, err = cbz.PayloadFingerprint(z)
	} else {
		previous, err = cbz.EhViewerFingerprint(z)
	}
	if err != nil {
		return err
	}
	if previous != j.previous {
		return errPayloadChanged
	}
	return nil
}
