package remote_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ulleo/ucm/internal/remote"
)

func phoneCoverJPEG(t *testing.T, width, height int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestEHSyncPhoneCoversOnlyWhileViewingSelection(t *testing.T) {
	opt, s, v, p := testBatch(t)
	dir := filepath.Join(p.Download, "82-电脑原件")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "001.jpg"), []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	requestEHSelection(t, v, "81", "82", "83")
	imageData := phoneCoverJPEG(t, 168, 232)
	covers := fmt.Sprintf(`,"covers":{"81":%q,"82":%q,"83":%q}`, imageData, imageData, imageData)
	visible := []string{"81", "82", "81", "999"}
	s.EHPhoneCovers(uuid.NewString(), visible)
	if out := v.op(t, "status", covers, 200); out["coverGids"] != nil {
		t.Fatal("未打开清单也请求了缩略图", out)
	}
	if got := s.EHPhoneCovers(v.batch, visible); len(got) != 0 {
		t.Fatal("显示了未请求的小图")
	}
	other := v
	other.token = v.login(t, "其他手机")
	other.op(t, "status", covers, 404)
	if out := v.op(t, "status", `,"brief":true`, 200); out["coverGids"] != nil {
		t.Fatal("简要心跳不应包含取图请求")
	}
	for range 2 {
		if got := fmt.Sprint(v.op(t, "status", "", 200)["coverGids"]); got != "[81]" {
			t.Fatalf("应只请求可见的待同步漫画，实际 %s", got)
		}
	}
	if out := v.op(t, "status", covers, 200); out["coverGids"] != nil || out["received"] != float64(0) || out["state"] != "waiting" {
		t.Fatal("预览改变了批次或重复取图", out)
	}
	if got := s.EHPhoneCovers(v.batch, append(visible, "83")); len(got) != 1 || got["81"] != "data:image/jpeg;base64,"+imageData {
		t.Fatal("预览应仅包含已请求的 81")
	}
	for _, file := range []string{"eh-sync.json", "eh-selection-a.json"} {
		data, err := os.ReadFile(filepath.Join(opt.StateDir, file))
		if err != nil || bytes.Contains(data, []byte(imageData)) || bytes.Contains(data, []byte("coverGids")) {
			t.Fatalf("核对清单时不应持久化缩略图数据或取图请求 %s %v", file, err)
		}
	}
	if got := fmt.Sprint(v.op(t, "status", "", 200)["coverGids"]); got != "[83]" {
		t.Fatalf("未按新可见范围请求 %s", got)
	}
	s.EHPhoneCovers(v.batch, nil)
	v.op(t, "status", covers, 200)
	if got := s.EHPhoneCovers(v.batch, []string{"81", "83"}); len(got) != 0 {
		t.Fatal("关闭后仍保留旧图或接受迟到的图片")
	}
	v.sendExport(t, *v.db, 409)
	v.book(t, "81", phoneZIP(t, "81"), 409)
	v.op(t, "status", "", 200)
	checkProgress(t, s, v.batch, "allow", "ready")
	if out := v.op(t, "status", covers, 200); out["coverGids"] != nil || out["state"] != "ready" || len(s.EHPhoneCovers(v.batch, visible)) != 0 {
		t.Fatal("同意后不应再交换预览", out)
	}
}

func TestEHSyncPhoneCoversLimitedAndEphemeral(t *testing.T) {
	opt, s, v, _ := testBatch(t)
	var gids []string
	for i := 1; i <= 25; i++ {
		gids = append(gids, fmt.Sprint(i))
	}
	requestEHSelection(t, v, gids...)
	s.EHPhoneCovers(v.batch, gids)
	if got := fmt.Sprint(v.op(t, "status", "", 200)["coverGids"]); got != "[1 2 3 4 5 6 7 8]" {
		t.Fatal(got)
	}
	cover := phoneCoverJPEG(t, 10, 20)
	bad := fmt.Sprintf(`,"covers":{"1":%q,"2":"","3":"bad","4":%q,"5":%q,"6":%q,"9":%q}`, cover,
		phoneCoverJPEG(t, 169, 232), phoneCoverJPEG(t, 168, 233), strings.Repeat("A", 45000), cover)
	if got := fmt.Sprint(v.op(t, "status", bad, 200)["coverGids"]); got != "[7 8 9 10 11 12 13 14]" {
		t.Fatal(got)
	}
	got := s.EHPhoneCovers(v.batch, gids)
	if len(got) != 6 || got["1"] == "" {
		t.Fatal("未区分已回传、未请求和仍在等待的封面")
	}
	for _, gid := range gids[1:6] {
		if data, done := got[gid]; !done || data != "" {
			t.Fatal("缺图、无效图片和超限图片应保留占位", gid)
		}
	}
	s.ServiceShutdown()
	v.client.CloseIdleConnections()
	reopened := remote.New(opt)
	defer reopened.ServiceShutdown()
	v.viewer = connect(t, reopened.State())
	if out := v.op(t, "status", "", 200); out["state"] != "waiting" || out["coverGids"] != nil || len(reopened.EHPhoneCovers(v.batch, gids)) != 0 {
		t.Fatal("重启后应保留确认请求，清空封面和可见范围", out)
	}
	reopened.EHPhoneCovers(v.batch, []string{"12"})
	if got := fmt.Sprint(v.op(t, "status", "", 200)["coverGids"]); got != "[12]" {
		t.Fatal(got)
	}
	checkProgress(t, reopened, v.batch, "stop", "stopped")
	if out := v.op(t, "status", `,"covers":{"12":"late"}`, 200); out["coverGids"] != nil || out["state"] != "stopped" || len(reopened.EHPhoneCovers(v.batch, gids)) != 0 {
		t.Fatal("拒绝后不应接收迟到图片", out)
	}
}
