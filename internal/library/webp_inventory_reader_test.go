package library

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/ulleo/ucm/internal/cbz"
)

type inventoryReadCounter struct {
	*bytes.Reader
	read, calls int
}

func (r *inventoryReadCounter) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.Reader.ReadAt(p, off)
	r.read += n
	r.calls++
	return n, err
}

type inventoryPage struct {
	name   string
	method uint16
	data   []byte
}

func inventoryZIP(t *testing.T, pages ...inventoryPage) (cbz.Book, []byte) {
	t.Helper()
	book := cbz.Book{GID: "ehv:1", ComicInfo: []byte("<ComicInfo><Gid>ehv:1</Gid></ComicInfo>")}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	if err := z.SetComment("盘点"); err != nil {
		t.Fatal(err)
	}
	entries := []inventoryPage{{"ComicInfo.xml", zip.Deflate, book.ComicInfo}, {"pages/", zip.Store, nil}}
	for _, p := range append(entries, pages...) {
		w, err := z.CreateHeader(&zip.FileHeader{Name: p.name, Method: p.method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(p.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return book, buf.Bytes()
}

func TestWebPInventoryReaderHashesPhysicalZIPInOnePass(t *testing.T) {
	data := make([]byte, 1<<20)
	rand.NewChaCha8([32]byte{}).Read(data)
	pages := []inventoryPage{
		{"pages/1.jpg", zip.Store, data[:1024]},
		{"pages/2.jpg", zip.Store, data[:len(data)/2]},
		{"pages/3.png", zip.Deflate, data[len(data)/2:]},
	}
	book, raw := inventoryZIP(t, pages...)
	check := func() int {
		t.Helper()
		var payload cbz.Payload
		for _, p := range pages {
			payload.AddDigest(p.name, sha256.Sum256(p.data))
		}
		old := webPArchive{book: book, registered: payload.Fingerprint()}
		src := &inventoryReadCounter{Reader: bytes.NewReader(raw)}
		if err := old.readInventory(src, int64(len(raw))); err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf("%x", sha256.Sum256(raw)); old.checksum != want {
			t.Fatalf("整包校验和 %s，预期 %s", old.checksum, want)
		}
		return src.read
	}
	// Allow independent reads of the ZIP directory and ComicInfo.
	n := check()
	t.Logf("顺序盘点读取 %d 字节，包大小 %d", n, len(raw))
	if n < len(raw) || n > len(raw)+(64<<10) {
		t.Fatal("顺序盘点读取量异常")
	}
	// A long leading gap must not cause all following pages to be read
	// again for the checksum. ZIP offsets can be relative to the first header.
	raw = append(make([]byte, 192<<10), raw...)
	n = check()
	t.Logf("跨过大间隔后读取 %d 字节，包大小 %d", n, len(raw))
	if n > len(raw)+(64<<10) {
		t.Fatalf("跨过大间隔后重复读取正文，读取 %d 字节，包大小 %d", n, len(raw))
	}

	// Reverse only the central directory's page records. Reading now jumps
	// forward over a large page, then backwards. Payload follows this order.
	end := bytes.LastIndex(raw, []byte("PK\x05\x06"))
	var reversed []byte
	for range pages {
		start := bytes.LastIndex(raw[:end], []byte("PK\x01\x02"))
		reversed = append(reversed, raw[start:end]...)
		end = start
	}
	copy(raw[end:], reversed)
	slices.Reverse(pages)
	check()
}

func TestWebPInventoryReaderRejectsTruncatedTail(t *testing.T) {
	// The archive was shortened after its directory was read. Entries can
	// still pass CRC, but the stream must not produce a partial ZIP checksum.
	r := inventoryReader{src: bytes.NewReader([]byte("page")), size: 5}
	r.start(true)
	var page [4]byte
	if _, err := r.ReadAt(page[:], 0); err != nil {
		t.Fatal(err)
	}
	if sum, err := r.checksum(); sum != "" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("包尾缺失却生成了整包校验和", sum, err)
	}
}

func TestWebPInventoryReaderChecksWebPBytesBeforeSkipping(t *testing.T) {
	picture, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	pages := make([]inventoryPage, 32)
	for i := range pages {
		pages[i] = inventoryPage{fmt.Sprintf("%04d.webp", i+1), zip.Store, picture}
	}
	book, raw := inventoryZIP(t, pages...)
	raw = append(make([]byte, 192<<10), raw...)
	old := webPArchive{book: book}
	src := &inventoryReadCounter{Reader: bytes.NewReader(raw)}
	if err := old.readInventory(src, int64(len(raw))); err != nil || !old.info.Ready || old.checksum != "" || old.info.Payload == "" {
		t.Fatal(old.info, old.checksum, err)
	}
	if src.calls >= len(pages) || src.read > 64<<10 {
		t.Fatal("规范 WebP 包未跳过大间隔或合并小块读取", src.calls, src.read)
	}
	old.registered = "旧版指纹"
	if err := old.readInventory(bytes.NewReader(raw), int64(len(raw))); !errors.Is(err, errPayloadChanged) {
		t.Fatal("已转换的包未核对登记指纹", err)
	}
	old.registered = ""
	raw[bytes.Index(raw, picture)+len(picture)-1] ^= 1
	if err := old.readInventory(bytes.NewReader(raw), int64(len(raw))); !errors.Is(err, zip.ErrChecksum) {
		t.Fatal("已转换的包未核对正文 CRC", err)
	}

	book, raw = inventoryZIP(t, inventoryPage{"0001.webp", zip.Store, []byte("\xff\xd8\xffJPEG")})
	old = webPArchive{book: book}
	if err := old.readInventory(bytes.NewReader(raw), int64(len(raw))); err != nil || old.info.Ready || old.checksum != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatal("伪 WebP 未补算整包校验和", old.info, old.checksum, err)
	}
}
