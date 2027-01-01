package library_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/tasks"
)

func TestDeepScanSeparatesOriginalWebPFromCBZ(t *testing.T) {
	s, src := newLocalSource(t)
	good := webPPicture(t)
	localPage(t, src.Root, "本地", string(good))
	gid := groupedLocalBook(t, s, src, "本地")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	// Keep both RIFF and VP8 lengths correct, so only decoding sees the failure.
	broken := bytes.Clone(good[:32])
	binary.LittleEndian.PutUint32(broken[4:], uint32(len(broken)-8))
	binary.LittleEndian.PutUint32(broken[16:], uint32(len(broken)-20))
	localPage(t, src.Root, "本地", string(broken))
	localPage(t, src.Root, "未登记", string(broken))
	download := s.Settings().Download
	localPage(t, download, "1-春", string(good))
	for name, data := range map[string][]byte{"02.webp": nil, "03.WEBP": []byte("broken"), "04.webp": []byte(coverPNG(t, 2, 2)), ".hidden.webp": broken, "note.txt": broken} {
		if err := os.WriteFile(filepath.Join(download, "1-春", name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	localPage(t, download, "1-春/子目录", string(broken))
	quick := runScan(t, s, "scanning", s.StartScan)
	plain := runScan(t, s, "deep_scanning", s.StartDeepScan)
	if quick.Result == nil || plain.Result == nil || quick.Result.SourceWebP != nil || plain.Result.SourceWebP != nil || len(plain.Result.Errors) != 0 {
		t.Fatal(quick, plain)
	}
	done := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP)
	r := done.Result
	want := tasks.SourceWebPResult{Checked: 4, Damaged: 3}
	if r == nil || r.SourceWebP == nil || *r.SourceWebP != want || r.Verified != 1 || r.StalePacked != 0 || len(r.Errors) != 3 {
		t.Fatalf("原件与目标核验未分开：%+v %+v", done, r)
	}
	for i, want := range []string{"ehv:1：原件第 2 页 02.webp", "ehv:1：原件第 3 页 03.WEBP", gid + "：原件第 1 页"} {
		if !strings.Contains(r.Errors[i], want) {
			t.Fatalf("缺少 %s，实际 %v", want, r.Errors)
		}
	}
	r.SourceWebP.Checked = 0
	if next, err := s.TaskProgress(done.ID); err != nil || *next.Result.SourceWebP != want {
		t.Fatal("任务快照相互影响", next, err)
	}
	checkArchiveStatus(t, s, gid, packed.Path, "packed")
	checkScanIssue(t, s, "ehv:1", "webp", "原件第 2 页 02.webp", "原件第 3 页 03.WEBP")
	checkScanIssue(t, s, gid, "webp", "原件第 1 页")
	if !bytes.Equal(readBytes(t, filepath.Join(src.Root, "本地", "01.jpg")), broken) {
		t.Fatal("原件被修改")
	}
}

func TestDeepScanOriginalWebPZIPAndOffline(t *testing.T) {
	s, src := newLocalSource(t)
	z := filepath.Join(src.Root, "原件.zip")
	webp := webPPicture(t)
	writeLegacy(t, z, oldEntry{"1.jpg", string(webp), zip.Deflate}, oldEntry{"2.webp", string(webp[:25]), zip.Store})
	gid := groupedLocalBook(t, s, src, "原件.zip")
	r := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP).Result
	if r == nil || r.SourceWebP == nil || *r.SourceWebP != (tasks.SourceWebPResult{Checked: 2, Damaged: 1}) || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], gid+"：原件第 2 页 2.webp") {
		t.Fatal(r)
	}
	// The archive is still readable, but the header now gives the wrong CRC.
	raw := readBytes(t, z)
	central := bytes.LastIndex(raw, []byte("PK\x01\x02"))
	if central < 0 {
		t.Fatal("未找到 ZIP 目录")
	}
	raw[central+16] ^= 1
	if err := os.WriteFile(z, raw, 0600); err != nil {
		t.Fatal(err)
	}
	r = runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP).Result
	if r == nil || r.SourceWebP == nil || *r.SourceWebP != (tasks.SourceWebPResult{Checked: 2, Damaged: 1}) || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "CRC") {
		t.Fatal(r)
	}
	if err := os.Rename(z, z+".moved"); err != nil {
		t.Fatal(err)
	}
	r = runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP).Result
	if r == nil || r.SourceWebP == nil || *r.SourceWebP != (tasks.SourceWebPResult{Unverified: 1}) || len(r.Errors) > 0 || !strings.Contains(strings.Join(r.Warnings, " "), gid) {
		t.Fatal(r)
	}
	checkScanIssue(t, s, gid, "webp", "CRC")
	writeLegacy(t, z, oldEntry{"1.jpg", string(webp), zip.Deflate}, oldEntry{"2.webp", string(webp), zip.Store})
	if p := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP); p.Status != "completed" || p.Result.SourceWebP.Damaged != 0 {
		t.Fatal(p)
	}
	checkScanIssue(t, s, gid, "")
}

func TestDeepScanOriginalWebPLimitsAndConflicts(t *testing.T) {
	s, _ := newLocalSource(t)
	download := s.Settings().Download
	localPage(t, download, "1-春", string(webPPicture(t)))
	localPage(t, download, "2-夏", string(webPPicture(t)))
	if err := os.Truncate(filepath.Join(download, "1-春", "01.jpg"), 24<<20+1); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	localPage(t, download, "2-重复", "")
	r := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP).Result
	if r == nil || r.SourceWebP == nil || *r.SourceWebP != (tasks.SourceWebPResult{Unverified: 2}) || len(r.Errors) > 0 || !strings.Contains(strings.Join(r.Warnings, " "), "24 MiB") {
		t.Fatal(r)
	}
	checkScanIssue(t, s, "ehv:1", "")
	checkScanIssue(t, s, "ehv:2", "scan", "多个下载目录")
}

func TestDeepScanOriginalWebPWithoutTarget(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "本地", string(webPPicture(t)))
	groupedLocalBook(t, s, src, "本地")
	p := s.Settings()
	p.Kavita = ""
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err != nil {
		t.Fatal(err)
	}
	localPage(t, p.Download, "1-春", string(webPPicture(t)))
	for _, want := range []int{2, 1} {
		r := runScan(t, s, "deep_scanning", s.StartDeepScanWithWebP).Result
		if r == nil || r.SourceWebP == nil || *r.SourceWebP != (tasks.SourceWebPResult{Checked: want}) || r.Verified != 0 || r.Total != 1 {
			t.Fatal(r)
		}
		if !src.Disabled {
			src.Disabled = true
			if _, err := s.SaveLocalSource(src); err != nil {
				t.Fatal(err)
			}
		}
	}
}
