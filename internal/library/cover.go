package library

import (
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
	coverBytes  = 24 << 20
	coverPixels = 24_000_000
	coverSide   = 480 // The preview is at most 160 CSS pixels tall.
)

// Rapid selection changes can leave several large pages decoding at once.
var coverSlots = make(chan struct{}, 2)

type coverLocation struct {
	source  local.Source
	record  local.Record
	archive string
}

func readCoverLocation(db sqliteReader, gid string) (coverLocation, error) {
	var loc coverLocation
	var source, packed string
	err := db.QueryRow("SELECT coalesce(source_path,''),coalesce(packed_path,'') FROM manga WHERE gid=?", gid).Scan(&source, &packed)
	if err != nil {
		return loc, err
	}
	if packed != "" {
		loc.archive = coverArchivePath(db, gid, packed)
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

func coverArchivePath(db sqliteReader, gid, packed string) string {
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
	loc, err := readSnapshot(s, func(db sqliteReader) (coverLocation, error) {
		return readCoverLocation(db, gid)
	})
	if err != nil {
		return ""
	}
	coverSlots <- struct{}{}
	defer func() { <-coverSlots }()
	if loc.source.Root != "" {
		data, _ := local.Cover(loc.source, loc.record, coverBytes)
		if preview := coverPreview(data); preview != "" {
			return preview
		}
	}
	if loc.archive == "" {
		return ""
	}
	// Only read the registered physical location and require a matching Gid.
	dest, err := safepath.Physical(loc.archive)
	if err != nil || dest != loc.archive {
		return ""
	}
	info, err := os.Lstat(dest)
	if err != nil {
		return ""
	}
	archive := archivePath{dest: dest, info: info}
	f, z, err := archive.openOwned(gid, false)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := local.ArchiveCover(z, coverBytes)
	if err != nil {
		return ""
	}
	return coverPreview(data)
}

// Check dimensions before allocating the decoded page. Only a bounded,
// re-encoded preview crosses the bridge, never the original file or its EXIF.
func coverPreview(data []byte) string {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > coverPixels/cfg.Height {
		return ""
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if side := max(w, h); side > coverSide {
		w, h = max(1, w*coverSide/side), max(1, h*coverSide/side)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); err != nil {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}
