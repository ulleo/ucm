package library

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/pagecodec"
	"github.com/ulleo/ucm/internal/safepath"
)

const (
	imageBytes = pagecodec.PreviewBytes
	coverSide  = 480 // The preview is at most 160 CSS pixels tall.
)

// Rapid selection changes can leave several large pages decoding at once.
var imageSlots = make(chan struct{}, 2)

type imageLocation struct {
	title   string
	source  local.Source
	record  local.Record
	archive string
}

func imageLocationFor(s *Service, gid string) (imageLocation, error) {
	return readSnapshot(s, func(db sqliteReader) (imageLocation, error) {
		return readImageLocation(db, gid)
	})
}

func readImageLocation(db sqliteReader, gid string) (imageLocation, error) {
	var loc imageLocation
	var source, packed string
	err := db.QueryRow(`SELECT coalesce(nullif(final_title,''),nullif(title,''),gid),
		coalesce(source_path,''),coalesce(packed_path,'') FROM manga WHERE gid=?`, gid).Scan(&loc.title, &source, &packed)
	if err != nil {
		return loc, err
	}
	if packed != "" {
		loc.archive = imageArchivePath(db, gid, packed)
	}
	if !filepath.IsAbs(source) {
		return loc, nil
	}
	if strings.HasPrefix(gid, "local:") {
		input, err := localOriginal(db, gid)
		if err == nil && input.record.SourceID != "" && filepath.Join(input.src.Root, filepath.FromSlash(input.record.Path)) == source {
			loc.source, loc.record = input.src, input.record
		}
	} else {
		// EhViewer's images use the same top-level natural order as a single directory.
		loc.source.Root = source
		loc.record = local.Record{Path: ".", Kind: "dir"}
	}
	return loc, nil
}

func imageArchivePath(db sqliteReader, gid, packed string) string {
	name, err := filepath.Localize(strings.ReplaceAll(packed, "\\", "/"))
	if err != nil || strings.Contains(name, ":") || !strings.EqualFold(filepath.Ext(name), ".cbz") {
		return ""
	}
	root, err := archiveRoot(db, gid)
	if err != nil || !filepath.IsAbs(root) {
		return ""
	}
	dest := filepath.Join(root, name)
	if checkReview(db, dest) != nil {
		return ""
	}
	return dest
}

// Cover is separate from Detail so an offline drive or a damaged first page
// never blocks the editor. Release the snapshot before reading either copy.
func (s *Service) Cover(gid string) string {
	loc, err := imageLocationFor(s, gid)
	if err != nil {
		return ""
	}
	imageSlots <- struct{}{}
	defer func() { <-imageSlots }()
	if loc.source.Root != "" {
		data, _ := local.Cover(loc.source, loc.record, imageBytes)
		if preview := coverPreview(data); preview != "" {
			return preview
		}
	}
	f, z := loc.openArchive(gid)
	if f == nil {
		return ""
	}
	defer f.Close()
	data, err := local.ArchiveCover(z, imageBytes)
	if err != nil {
		return ""
	}
	return coverPreview(data)
}

func (loc imageLocation) openArchive(gid string) (*os.File, *zip.Reader) {
	if loc.archive == "" {
		return nil, nil
	}
	// Only read the registered physical location and require a matching Gid.
	dest, err := safepath.Physical(loc.archive)
	if err != nil || dest != loc.archive {
		return nil, nil
	}
	info, err := os.Lstat(dest)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil
	}
	// Root.Open shares delete access on Windows. A reader left open should
	// not prevent the organizer from publishing a replacement CBZ.
	f, err := os.OpenInRoot(filepath.Dir(dest), filepath.Base(dest))
	if err != nil {
		return nil, nil
	}
	archive := archivePath{dest: dest, info: info}
	z, err := archive.archiveReader(f)
	if err != nil || checkOwnership(z, gid, false) != nil {
		f.Close()
		return nil, nil
	}
	return f, z
}

func coverPreview(data []byte) string {
	preview := pagecodec.Cover(data, coverSide, 85)
	if preview == nil {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(preview.Data)
}

// EHLocalCover is called only by the desktop approval panel. Neither a
// directory name supplied by a phone nor a path from the WebView is used.
func EHLocalCover(s *Service, scope EHScope, item EHItem, accepted bool) string {
	if !ehGID.MatchString(item.GID) || item.Kind != "register" && !accepted || VerifyEHSource(s, scope) != nil {
		return ""
	}
	dirs, err := ehDirectories(scope.Physical)
	d := dirs[item.GID]
	if err != nil || d.path == "" || d.problem != "" {
		return ""
	}
	if item.Kind == "register" {
		if !ehOriginalMatches(context.Background(), d.path, item.Identity) {
			return ""
		}
	} else if filepath.Base(d.path) != item.GID {
		return ""
	}
	imageSlots <- struct{}{}
	defer func() { <-imageSlots }()
	if physical, err := safepath.Physical(d.path); err != nil || physical != d.path {
		return ""
	}
	data, err := local.Cover(local.Source{Root: d.path}, local.Record{Path: ".", Kind: "dir"}, imageBytes)
	if err != nil || VerifyEHSource(s, scope) != nil {
		return ""
	}
	return coverPreview(data)
}
