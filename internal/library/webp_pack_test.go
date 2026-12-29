package library_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/pagecodec"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/webp"
)

func TestWebPPackKeepsLargerLosslessPage(t *testing.T) {
	page := image.NewGray(image.Rect(0, 0, 128, 32))
	text := font.Drawer{Dst: page, Src: image.White, Face: basicfont.Face7x13, Dot: fixed.P(1, 13)}
	text.DrawString("1a * #59")
	for y := 16; y < 32; y++ {
		for x := range 128 {
			shade := uint8(x * y)
			if (x+y)%4 == 0 {
				shade = 255
			}
			page.SetGray(x, y, color.Gray{Y: shade})
		}
	}
	var in bytes.Buffer
	if err := png.Encode(&in, page); err != nil {
		t.Fatal(err)
	}
	s, src := newLocalSource(t)
	localPage(t, src.Root, "网点", in.String())
	gid := groupedLocalBook(t, s, src, "网点")
	packed, err := s.Pack(gid)
	if err != nil || len(packed.Skipped) != 0 {
		t.Fatal(packed, err)
	}
	z, err := zip.OpenReader(filepath.Join(s.Settings().Kavita, packed.Path))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	out, err := fs.ReadFile(z, "0001.webp")
	if err != nil || len(out) <= in.Len() {
		t.Fatalf("应能打包体积增大的 WebP，原图 %d，成品 %d：%v", in.Len(), len(out), err)
	}
	t.Logf("细字网点样本 PNG %d 字节，包内 WebP %d 字节", in.Len(), len(out))
	got, err := webp.Decode(bytes.NewReader(out))
	if err != nil || got.Bounds() != page.Bounds() {
		t.Fatal(err)
	}
	for i, want := range page.Pix {
		x, y := i%page.Stride, i/page.Stride
		if color.NRGBAModel.Convert(got.At(x, y)) != (color.NRGBA{R: want, G: want, B: want, A: 255}) {
			t.Fatalf("细字或网点发生变化 (%d, %d)", x, y)
		}
	}
}

func TestWebPPreferenceSurvivesReopen(t *testing.T) {
	s, p := packSetup(t)
	if s.Settings().DisableWebP {
		t.Fatal("新配置应默认开启 WebP")
	}
	p.DisableWebP = true
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	next := desktop(t, filepath.Dir(p.Database))
	if _, err := next.Resume(); err != nil || !next.Settings().DisableWebP {
		t.Fatal("WebP 设置未保留", err)
	}
	other := library.Paths{Database: filepath.Join(t.TempDir(), "other.db")}
	if _, err := next.Configure(library.Setup{Mode: "create", Paths: other}); err != nil || !next.Settings().DisableWebP {
		t.Fatal("新建工作库丢失全局设置", err)
	}
	if _, err := next.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: p.Database}}); err != nil || !next.Settings().DisableWebP {
		t.Fatal("切换工作库丢失全局设置", err)
	}
}

func TestWebPPackNumbersOnlyPicturesAndHonorsDisable(t *testing.T) {
	s, p := packSetup(t)
	original, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, data := range map[string][]byte{"2.jpg": original, "2.png": original, "1.txt": []byte("附件")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	editPack(t, s, "UPDATE manga SET source_path=?", dir)
	r, err := s.Pack("ehv:42")
	if err != nil || r.Pages != 3 || len(r.Skipped) != 0 {
		t.Fatal(r, err)
	}
	path := filepath.Join(p.Kavita, r.Path)
	checkLocalCBZ(t, path, "ehv:42", oldEntry{"1.txt", "附件", 0}, oldEntry{"0001.webp", string(original), 0}, oldEntry{"0002.webp", string(original), 0})
	before := readBytes(t, path)
	p.DisableWebP = true
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	id, err := s.StartPackAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := awaitPack(t, s, id); got.Skipped != 1 || !bytes.Equal(readBytes(t, path), before) {
		t.Fatal("切换后误重打", got)
	}
	if _, err := s.Pack("ehv:42"); err != nil {
		t.Fatal(err)
	}
	checkLocalCBZ(t, path, "ehv:42", oldEntry{"1.txt", "附件", 0}, oldEntry{"2.jpg", string(original), 0}, oldEntry{"2.png", string(original), 0})
}

func TestWebPReconnectFromFormalArchiveAfterOfflineRebuild(t *testing.T) {
	s, p := packSetup(t)
	downloads := t.TempDir()
	src := filepath.Join(downloads, "42-Book")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	page, long := coverPNG(t, 16, 32), coverPNG(t, 16384, 1)
	for name, data := range map[string]string{"2.jpg": page, "10.jpg": long, "Z.txt": "notes"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	editPack(t, s, "UPDATE manga SET source_path=?", src)
	r, err := s.Pack("ehv:42")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0], "10.jpg") {
		t.Fatal("缺少回退警告", r)
	}
	z, err := zip.OpenReader(filepath.Join(p.Kavita, r.Path))
	if err != nil {
		t.Fatal(err)
	}
	converted, err := fs.ReadFile(z, "0001.webp")
	z.Close()
	if err != nil {
		t.Fatal(err)
	}
	if img, err := webp.Decode(bytes.NewReader(converted)); err != nil || img.Bounds().Size() != image.Pt(16, 32) {
		t.Fatal(err)
	}
	recovered := emptyTargetLibrary(t, p.Kavita)
	if got := targetScan(t, recovered); got.New != 1 || got.Verified != 1 {
		t.Fatal(got)
	}
	if _, err := recovered.SaveManga("ehv:42", library.MangaEdit{Notes: new("补录")}); err != nil {
		t.Fatal(err)
	}
	r, err = recovered.Pack("ehv:42")
	if err != nil || !r.Rebuild {
		t.Fatal(r, err)
	}
	checkLocalCBZ(t, filepath.Join(p.Kavita, r.Path), "ehv:42", oldEntry{"0001.webp", string(converted), 0}, oldEntry{"0002.png", long, 0}, oldEntry{"Z.txt", "notes", 0})
	recoverDownload := func() *library.Service {
		next := emptyTargetLibrary(t, p.Kavita)
		if got := targetScan(t, next); got.New != 1 || got.Verified != 1 {
			t.Fatal(got)
		}
		cfg := next.Settings()
		cfg.Download = downloads
		if _, err := next.Configure(library.Setup{Mode: "save", Paths: cfg}); err != nil {
			t.Fatal(err)
		}
		return next
	}
	next := recoverDownload()
	done := scan(t, next)
	d, err := next.Detail("ehv:42")
	if err != nil || d.Status != "packed" || d.SourcePath != src || d.Notes != "补录" {
		t.Fatal(d, err, done.Result)
	}
	if err := os.WriteFile(filepath.Join(src, "Z.txt"), []byte("换版"), 0600); err != nil {
		t.Fatal(err)
	}
	other := recoverDownload()
	done = scan(t, other)
	d, err = other.Detail("ehv:42")
	if err != nil || d.SourcePath != "" || len(done.Result.SourceCandidates) != 1 {
		t.Fatal(d, err, done.Result)
	}
}

func TestWebPLocalZIPRecoversConfirmedEdition(t *testing.T) {
	s, src := newLocalSource(t)
	path := filepath.Join(src.Root, "书.zip")
	first := coverPNG(t, 3, 4)
	second := coverPNG(t, 4, 3)
	writeLegacy(t, path, oldEntry{"子目录/1.png", second, zip.Store}, oldEntry{"2.jpg", first, zip.Deflate}, oldEntry{"附件.txt", "忽略", zip.Store})
	before := readBytes(t, path)
	gid := groupedLocalBook(t, s, src, "书.zip")
	id, err := s.StartBatchPack([]string{gid})
	if err != nil {
		t.Fatal(err)
	}
	if got := awaitPack(t, s, id); got.Success != 1 || len(got.Warnings) != 0 {
		t.Fatal(got)
	}
	d, err := s.Detail(gid)
	if err != nil || d.Status != "packed" {
		t.Fatal(d, err)
	}
	file := filepath.Join(s.Settings().Kavita, d.PackedPath)
	z, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 3 || !bytes.Equal(before, readBytes(t, path)) {
		t.Fatal("图片数量或原件不符")
	}
	for i, name := range []string{"0001.webp", "0002.webp"} {
		b, err := fs.ReadFile(z, name)
		if err != nil {
			t.Fatal(err)
		}
		img, err := webp.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds().Size() != image.Pt(3+i, 4-i) {
			t.Fatal(name, err)
		}
	}
	restored := emptyTargetLibrary(t, s.Settings().Kavita)
	if got := targetScan(t, restored); got.New != 1 || got.Verified != 1 {
		t.Fatal(got)
	}
	newSrc, err := restored.SaveLocalSource(local.Source{Name: "接回", Root: src.Root})
	if err != nil {
		t.Fatal(err)
	}
	preview := localPreview(t, restored, newSrc)
	if len(preview.Items) != 1 || preview.Items[0].GID != gid || preview.Items[0].State != "reconnect" {
		t.Fatal(preview)
	}
	applyLocal(t, restored, newSrc, preview, library.LocalChoice{Path: "书.zip", GID: gid, Action: "reconnect"})
	writeLegacy(t, path, oldEntry{"2.jpg", second, zip.Store}, oldEntry{"子目录/1.png", first, zip.Store})
	if got := localPreview(t, restored, newSrc); got.Items[0].State != "changed" {
		t.Fatal(got)
	}
}

// The ZIP entries and their CRCs alone cannot detect a lost or rewritten
// mapping. Even with the original available, leave the suspect copy in place.
func TestWebPArchiveRejectsChangedOrigin(t *testing.T) {
	for _, mode := range []string{"改写", "移除"} {
		t.Run(mode, func(t *testing.T) {
			s, p := packSetup(t)
			r, err := s.Pack("ehv:42")
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(p.Kavita, r.Path)
			data := readBytes(t, path)
			z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil || len(z.Comment) == 0 {
				t.Fatal("原件指纹未随包保存", err)
			}
			if strings.Contains(z.Comment, p.Download) {
				t.Fatal("原件路径泄露")
			}
			if mode == "改写" {
				data[len(data)-1] ^= 1
			} else {
				data = data[:len(data)-len(z.Comment)]
				data[len(data)-2], data[len(data)-1] = 0, 0
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PrepareRemoval("ehv:42"); err == nil {
				t.Error("允许移除存疑包")
			}
			if _, err := s.Pack("ehv:42"); err == nil || !bytes.Equal(data, readBytes(t, path)) {
				t.Error("覆盖了存疑包")
			}
			id, err := s.StartPackAll()
			if err != nil {
				t.Fatal(err)
			}
			if got := awaitPack(t, s, id); got.Failed != 1 || !bytes.Equal(data, readBytes(t, path)) {
				t.Fatal("批量未保护存疑包", got)
			}
			if got := targetScan(t, s); got.Review != 1 {
				t.Fatal(got)
			}
		})
	}
}

// Legacy fixtures assert the exact names and bytes written by the old packer.
func legacyPacking(t *testing.T, s *library.Service) {
	t.Helper()
	p := s.Settings()
	p.DisableWebP = true
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
}

func TestWebPRemovalReportsDifferentPackedBytesWithoutClaimingSourceChanged(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "原版", coverPNG(t, 10, 12))
	gid := groupedLocalBook(t, s, src, "原版")
	if _, err := s.Pack(gid); err != nil {
		t.Fatal(err)
	}
	if r, err := s.PrepareRemoval(gid); err != nil || !strings.Contains(r.Warning, "转换") || strings.Contains(r.Warning, "不一致") {
		t.Fatal(r, err)
	}
	localPage(t, src.Root, "原版", coverPNG(t, 13, 12))
	if r, err := s.PrepareRemoval(gid); err != nil || !strings.Contains(r.Warning, "已变化") {
		t.Fatal(r, err)
	}
}

func TestWebPStreamsOversizedPageAndKeepsItsActualFormat(t *testing.T) {
	// A valid 24-bit all-black BMP larger than 64 MiB, with a wrong suffix.
	const side = 4800
	const size = 54 + side*side*3
	var head [54]byte
	copy(head[:], "BM")
	for pos, value := range map[int]uint32{2: size, 10: 54, 14: 40, 18: side, 22: side, 26: 1 | (24 << 16), 34: size - 54} {
		binary.LittleEndian.PutUint32(head[pos:], value)
	}
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "1.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(head[:]); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	s, p := packSetup(t)
	editPack(t, s, "UPDATE manga SET source_path=?", dir)
	r, err := s.Pack("ehv:42")
	if err != nil || len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0], "1.png") {
		t.Fatal(r, err)
	}
	z, err := zip.OpenReader(filepath.Join(p.Kavita, r.Path))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 2 || z.File[1].Name != "0001.bmp" || z.File[1].UncompressedSize64 != size {
		t.Fatal("未保留 BMP 原图", z.File)
	}
	reader, err := z.File[1].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	digest := func(r io.Reader) []byte {
		h := sha256.New()
		if _, err := io.Copy(h, r); err != nil {
			t.Fatal(err)
		}
		return h.Sum(nil)
	}
	if !bytes.Equal(digest(io.NewSectionReader(f, 0, size)), digest(reader)) {
		t.Fatal("原图字节变化")
	}
}

func TestWebPRejectsTruncatedOversizedPNG(t *testing.T) {
	// A real IHDR followed by a 64 MiB IDAT that ends before its declared size.
	prefix := []byte(coverPNG(t, 1, 1))[:41]
	binary.BigEndian.PutUint32(prefix[33:], pagecodec.MaxBytes)
	dir := t.TempDir()
	name := filepath.Join(dir, "long.jpg")
	if err := os.WriteFile(name, prefix, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(name, pagecodec.MaxBytes+1); err != nil {
		t.Fatal(err)
	}
	s, _ := packSetup(t)
	editPack(t, s, "UPDATE manga SET source_path=?", dir)
	if _, err := s.Pack("ehv:42"); err == nil || !strings.Contains(err.Error(), "long.jpg") || !strings.Contains(err.Error(), "PNG") {
		t.Fatal("未拦截超限且截断的 PNG", err)
	}
}
