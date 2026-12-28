package library

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/safepath"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	imageBytes  = 24 << 20
	imagePixels = 24_000_000
	coverSide   = 480 // The preview is at most 160 CSS pixels tall.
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
	preview := pageJPEG(data, coverSide, 85)
	if len(preview) == 0 {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(preview)
}

// Check dimensions before allocating the decoded page. Only a bounded,
// re-encoded image reaches the WebView, never the original file or its EXIF.
func pageJPEG(data []byte, maxSide, quality int) []byte {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > imagePixels/cfg.Height {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if side := max(w, h); side > maxSide {
		w, h = max(1, w*maxSide/side), max(1, h*maxSide/side)
	}
	if _, isYCbCr := src.(*image.YCbCr); !isYCbCr || w != src.Bounds().Dx() || h != src.Bounds().Dy() {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
		src = dst
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: quality}); err != nil {
		return nil
	}
	return buf.Bytes()
}
