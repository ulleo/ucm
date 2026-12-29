package remote_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

// Exercise a real registered CBZ over the same HTTPS routes used by Viewer.
// The desktop owns the book and revokes only the phone after a prefetch.
func TestRemoteRevocationAfterPagePrefetch(t *testing.T) {
	opt := options(t)
	books := library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	t.Cleanup(func() { books.ServiceShutdown() })
	opt.Books = books
	s, state := start(t, opt)
	want := packRemoteBook(t, books)
	v := connect(t, state)
	phone := v.login(t, "手机")
	device := s.State().Devices[0]
	tv := v.login(t, "电视")
	scope := v.post(t, "session", phone, protocols, 200)["library"].(map[string]any)
	epoch := scope["epoch"].(string)
	catalog := v.post(t, "catalog", phone, fmt.Sprintf(`{"epoch":%q}`, epoch), 200)
	card := catalog["cards"].([]any)[0].(map[string]any)
	detail := v.post(t, "detail", phone, fmt.Sprintf(`{"epoch":%q,"cardId":%q}`, epoch, card["cardId"]), 200)
	member := detail["card"].(map[string]any)["members"].([]any)[0].(map[string]any)
	if member["title"] != "雨" || member["readable"] != true {
		t.Fatal(member)
	}
	open := fmt.Sprintf(`{"epoch":%q,"bookId":%q,"pathId":%q,"seriesId":""}`, epoch, member["bookId"], member["pathId"])
	openBook := func(token string) map[string]any {
		t.Helper()
		book := v.post(t, "open", token, open, 200)
		if book["total"] != float64(2) {
			t.Fatal(book)
		}
		return book
	}
	page := func(book map[string]any, op string, prefetch bool) string {
		return fmt.Sprintf(`{"epoch":%q,"session":%q,"packageVersion":%q,"page":2,"part":0,"operation":%q,"prefetch":%t}`,
			epoch, book["session"], book["packageVersion"], op, prefetch)
	}
	phoneBook, tvBook := openBook(phone), openBook(tv)
	headers, data := v.fetch(t, "page", phone, page(phoneBook, "next", true), 200)
	if headers.Get("X-Operation") != "next" || headers.Get("X-Image-Id") == "" ||
		headers.Get("X-Version") != phoneBook["packageVersion"] || !bytes.Equal(data, want) {
		t.Fatal("预取没有返回指定的第二页或操作标识")
	}
	check := page(phoneBook, "display", false)
	v.post(t, "check", tv, check, 410)
	if _, err := s.RemoveDevice(device.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"check", "page"} {
		if got := v.post(t, path, phone, check, 401); got["code"] != "unauthorized" {
			t.Fatal("撤权后仍能使用原阅读会话", got)
		}
	}
	_, data = v.fetch(t, "page", tv, page(tvBook, "display", false), 200)
	if !bytes.Equal(data, want) {
		t.Fatal("手机撤权影响了电视阅读")
	}
}

func packRemoteBook(t *testing.T, books *library.Service) []byte {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	must(os.Mkdir(filepath.Join(root, "雨"), 0700))
	var page bytes.Buffer
	for i, name := range []string{"2.png", "10.png"} {
		page.Reset()
		must(png.Encode(&page, image.NewRGBA(image.Rect(0, 0, 4, 6+i))))
		must(os.WriteFile(filepath.Join(root, "雨", name), page.Bytes(), 0600))
	}
	paths := library.Paths{Database: filepath.Join(t.TempDir(), "工作库.db"), Kavita: t.TempDir(), DisableWebP: true}
	_, err := books.Configure(library.Setup{Mode: "create", Paths: paths})
	must(err)
	src, err := books.SaveLocalSource(local.Source{Root: root, Name: "合成"})
	must(err)
	preview, err := books.PreviewLocal(src.ID)
	must(err)
	must(books.ApplyLocal(src.ID, preview.Token, []library.LocalChoice{{Path: "雨", Action: "import"}}))
	list, err := books.List(1)
	must(err)
	gid := list.Items[0].GID
	must(books.MoveManga(gid, library.MangaMove{TargetFolder: new("甲")}))
	_, err = books.Pack(gid)
	must(err)
	return page.Bytes()
}
