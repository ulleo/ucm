package local

import (
	"archive/zip"
	"slices"
)

// Cover selects the first page as Stream would, without reading metadata or
// hashing the other pages. A missing or oversized cover returns no bytes.
func Cover(src Source, rec Record, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, nil
	}
	pages, err := listPages(src, rec)
	if err != nil {
		return nil, err
	}
	defer pages.Close()
	if pages.Len() == 0 {
		return nil, nil
	}
	return pages.read(slices.MinFunc(pages.files, pageOrder), limit)
}

// ArchiveCover reads a previously identified CBZ in stored page order.
func ArchiveCover(z *zip.Reader, limit int64) ([]byte, error) {
	for _, entry := range z.File {
		if archiveImage(entry) {
			return readPageEntry(entry, limit)
		}
	}
	return nil, nil
}
