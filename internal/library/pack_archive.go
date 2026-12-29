package library

import (
	"archive/zip"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
)

var errForceColorSource = errors.New("未找到原件图片，无法强制转换。请接回原件后重试。")

func (j *packJob) writeArchive(out io.Writer, prior archivePath) error {
	z := zip.NewWriter(out)
	pages := pageWriter{job: j, zip: z, packedAt: time.Now()}
	xml, err := z.CreateHeader(&zip.FileHeader{Name: "ComicInfo.xml", Method: zip.Deflate, Modified: pages.packedAt})
	if err != nil {
		return err
	}
	if _, err := xml.Write(j.book.ComicInfo); err != nil {
		return err
	}
	if err := pages.finish(pages.writePayload(prior)); err != nil {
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

// ZIP FileInfo.ModTime returns UTC even for a local DOS timestamp. Keep the
// original clock and only emit a time zone when the input supplied one.
func (pages *pageWriter) createEntry(name string, info os.FileInfo) (io.Writer, error) {
	h := &zip.FileHeader{Name: name, Method: zip.Store, Modified: pages.packedAt}
	modified := info.ModTime()
	src, fromZIP := info.Sys().(*zip.FileHeader)
	if fromZIP {
		modified = src.Modified
	}
	// A zero DOS date reads as 1979-11-30. Avoid wrapping the DOS year
	// or the extended timestamp's unsigned 32-bit seconds.
	hasDOS := fromZIP && src.ModifiedDate != 0
	dosOnly := hasDOS && modified.Location() == time.UTC
	if !dosOnly && modified.Year() >= 1980 && modified.Unix() <= math.MaxUint32 {
		h.Modified = modified
	} else if hasDOS {
		// Read DOS fields independently of an invalid extended timestamp.
		// Reject malformed fields that archive/zip normalized to another date.
		var check zip.FileHeader
		check.SetModTime(src.ModTime())
		if check.ModifiedDate == src.ModifiedDate && check.ModifiedTime == src.ModifiedTime {
			h.Modified = time.Time{}
			h.ModifiedDate, h.ModifiedTime = src.ModifiedDate, src.ModifiedTime
		}
	}
	return pages.zip.CreateHeader(h)
}

func (pages *pageWriter) writePayload(prior archivePath) error {
	j := pages.job
	if j.local != nil {
		return pages.writeLocal(prior)
	}
	book, result := j.book, &j.result
	files, err := sourceFiles(book.SourcePath, result, j.meter)
	if err != nil {
		return err
	}
	// Sidecars alone must never displace the only copy of the pages.
	hasImages := slices.ContainsFunc(files, cbz.ImageName)
	if j.forceColor && !hasImages {
		return errForceColorSource
	}
	if j.requirePages && !hasImages {
		return errors.New("源目录没有图片，当前书库也未找到可确认归属的 CBZ，请核对原书库或完整副本。")
	}
	if prior.info != nil && !hasImages {
		f, previous, err := prior.openOwned(book.GID, prior.rel == book.PackedPath)
		if err != nil {
			return err
		}
		defer f.Close()
		if len(files) == 0 {
			return pages.rebuildArchive(previous)
		}
		for _, entry := range previous.File {
			if !entry.FileInfo().IsDir() && cbz.ImageName(entry.Name) {
				result.Skipped = append(result.Skipped, "源目录未找到图片，已沿用旧 CBZ 内容")
				return pages.rebuildArchive(previous)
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
			err = pages.writePage(name, info, src)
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

func (pages *pageWriter) rebuildArchive(previous *zip.Reader) error {
	j := pages.job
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
		page, err := pages.createEntry(entry.Name, entry.FileInfo())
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
	j.digest, err = cbz.SetOrigin(pages.zip, j.source, proof.Actual, j.book.ComicInfo)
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
