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
	query := fmt.Sprintf(`{"epoch":%q,"query":"雨"}`, epoch)
	tag := fmt.Sprintf(`{"epoch":%q,"tag":{"namespace":"artist","name":"合成作者"}}`, epoch)
	rejectSearch := func(token string) {
		t.Helper()
		for _, req := range []struct{ path, body string }{
			{"catalog", query}, {"catalog", tag}, {"tags", query}, {"tag-icon", tag},
		} {
			if got := v.post(t, req.path, token, req.body, 401); got["code"] != "unauthorized" || got["cards"] != nil || got["tags"] != nil {
				t.Fatal("未授权设备不应取得搜索结果或图标", req.path, got)
			}
		}
	}
	rejectSearch("")
	if got := v.post(t, "catalog", phone, query, 200); len(got["cards"].([]any)) != 1 {
		t.Fatal("已登录设备无法搜索标题", got)
	}
	v.post(t, "catalog", phone, tag, 200)
	v.post(t, "tags", phone, query, 200)
	catalog := v.post(t, "catalog", phone, fmt.Sprintf(`{"epoch":%q}`, epoch), 200)
	card := catalog["cards"].([]any)[0].(map[string]any)
	detail := v.post(t, "detail", phone, fmt.Sprintf(`{"epoch":%q,"cardId":%q}`, epoch, card["cardId"]), 200)
	member := detail["card"].(map[string]any)["members"].([]any)[0].(map[string]any)
	if member["title"] != "雨" || member["readable"] != true {
		t.Fatal(member)
	}
	open := fmt.Sprintf(`{"epoch":%q,"bookId":%q,"pathId":%q,"seriesId":"","operation":"partial","page":1}`, epoch, member["bookId"], member["pathId"])
	openBook := func(token string) map[string]any {
		t.Helper()
		book := v.post(t, "open", token, open, 200)
		if book["total"] != float64(2) || book["pages"].([]any)[1] != nil {
			t.Fatal(book)
		}
		return book
	}
	page := func(book map[string]any, op string, prefetch bool) string {
		return fmt.Sprintf(`{"epoch":%q,"session":%q,"packageVersion":%q,"page":2,"part":0,"operation":%q,"prefetch":%t}`,
			epoch, book["session"], book["packageVersion"], op, prefetch)
	}
	phoneBook, tvBook := openBook(phone), openBook(tv)
	lookup := page(phoneBook, "size", true)
	if got := v.post(t, "check", tv, lookup, 410); got["code"] != "expired" || got["size"] != nil {
		t.Fatal("其他设备不能补取此会话的尺寸", got)
	}
	size := v.post(t, "check", phone, lookup, 200)
	dimensions, ok := size["size"].(map[string]any)
	if !ok || dimensions["width"] != float64(4) || dimensions["height"] != float64(7) || dimensions["parts"] != float64(1) {
		t.Fatal("未补齐第 2 页尺寸", size)
	}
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
	rejectSearch(phone)
	v.post(t, "tags", tv, query, 200)
	for _, path := range []string{"check", "page"} {
		if got := v.post(t, path, phone, check, 401); got["code"] != "unauthorized" || got["size"] != nil {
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
