package remote_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/pagecodec"
	"github.com/ulleo/ucm/internal/remote"
)

func TestDesktopClientReadsPackedBookUntilRevoked(t *testing.T) {
	ctx := t.Context()
	opt := options(t)
	opt.Books = library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	t.Cleanup(func() { opt.Books.ServiceShutdown() })
	s, state := start(t, opt)
	packed := packRemoteBook(t, opt.Books)
	hash := sha256.Sum256(packed)
	imageID := base64.RawURLEncoding.EncodeToString(hash[:])
	want := pagecodec.Preview(packed, pagecodec.ReaderSide, 92, true)
	expired := false
	client := remote.NewTestDesktopClient(t, func() { expired = true })
	probe, err := client.Probe(ctx, state.Networks[0].Address)
	if err != nil || probe.Code != state.Code {
		t.Fatal("未能核对主机", err)
	}
	host, err := client.Pair(ctx, probe.Address, state.Code, "测试")
	if err != nil || host.Library.Epoch == "" {
		t.Fatal("未能打开远程书库", err)
	}
	epoch := host.Library.Epoch
	post := func(path, request string, result any) {
		t.Helper()
		status, _, body, err := client.PostFor(ctx, host.ID, "/v1/"+path, []byte(request))
		if err != nil || status != http.StatusOK || json.Unmarshal(body, result) != nil {
			t.Fatalf("%s = %d %s %v", path, status, body, err)
		}
	}
	var catalog library.ShelfCatalog
	post("catalog", fmt.Sprintf(`{"epoch":%q}`, epoch), &catalog)
	if len(catalog.Cards) != 1 {
		t.Fatal(catalog)
	}
	var detail struct{ Card library.ShelfCard }
	post("detail", fmt.Sprintf(`{"epoch":%q,"cardId":%q}`, epoch, catalog.Cards[0].CardID), &detail)
	if len(detail.Card.Members) != 1 || detail.Card.Members[0].Title != "雨" || !detail.Card.Members[0].Readable {
		t.Fatal(detail.Card)
	}
	member := detail.Card.Members[0]
	var opened struct {
		Session, PackageVersion string
		DesktopPage             bool
		Total                   int
	}
	post("open", fmt.Sprintf(`{"epoch":%q,"bookId":%q,"pathId":%q,"operation":"desktop","page":1}`,
		epoch, member.BookID, member.PathID), &opened)
	if !opened.DesktopPage || opened.Total != 2 || opened.Session == "" || opened.PackageVersion == "" {
		t.Fatal("桌面整页协议未生效", opened)
	}
	request := []byte(fmt.Sprintf(`{"epoch":%q,"session":%q,"packageVersion":%q,"page":2,"operation":"desktop"}`,
		epoch, opened.Session, opened.PackageVersion))
	status, headers, data, err := client.PostFor(ctx, host.ID, "/v1/page", request)
	if err != nil || status != http.StatusOK || headers.Get("X-Operation") != "desktop" ||
		headers.Get("X-Image-Id") != imageID || headers.Get("X-Version") != opened.PackageVersion ||
		want == nil || headers.Get("Content-Type") != want.Type || !bytes.Equal(data, want.Data) {
		t.Fatalf("第二页与已入库 CBZ 不符 %d %v %v", status, headers, err)
	}
	if _, err := s.RemoveDevice(s.State().Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	if expired {
		t.Fatal("正常阅读不应退役书架")
	}
	status, _, data, err = client.PostFor(ctx, host.ID, "/v1/page", request)
	if err != nil || status != http.StatusUnauthorized || !bytes.Contains(data, []byte("unauthorized")) || !expired {
		t.Fatalf("撤权后仍允许取图 %d %v", status, err)
	}
}
