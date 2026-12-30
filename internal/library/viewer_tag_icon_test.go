package library

import (
	"bytes"
	"errors"
	"image"
	"image/gif"
	"image/png"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestViewerTagIconSources(t *testing.T) {
	const inner = "https://example.invalid/x(a(b(c))).png"
	label := "甲![图](" + inner + " \"预览\")乙"
	if tagIconSource(label) != inner || viewerTagText(label) != "甲乙" {
		t.Fatal("图标地址含括号时应保留完整地址和译名")
	}
	if got := viewerTagText(label + `![图](https://example.invalid/a\).png)丙`); got != "甲乙丙" {
		t.Fatal("应去掉全部图片，跳过转义括号", got)
	}
	for _, alt := range []string{"小[图[标]]", "小\\]图"} {
		display := "晴![" + alt + "](" + inner + ")天"
		if viewerTagText(display) != "晴天" || tagIconSource(display) != inner || !hasTagPicture(display) {
			t.Fatal("图标说明允许嵌套或转义括号", alt)
		}
	}
	for _, truncated := range []string{"甲![图](data:image/png;base64,QUJD", "甲![](https://example.invalid/a(b)"} {
		tag := ShelfTag{DisplayName: truncated}.cleaned()
		if tag.Icon != "" || tag.DisplayName != "甲" {
			t.Fatal("应去掉截断的图片标记", tag)
		}
	}
	for _, src := range []string{
		"file:///tmp/a", "http://example.invalid/a", "https://a:b@example.invalid/a",
		"https://example.invalid:8080/a", "https://127.0.0.1/a", "https://[::1]/a",
		"data:image/svg+xml;base64,QQ==", iconDataPrefix + strings.Repeat("A", 400000),
	} {
		tag := ShelfTag{DisplayName: "甲![alt](" + src + ")乙"}.cleaned()
		if tag.Icon != "" || tag.DisplayName != "甲乙" {
			t.Fatal("不支持的图片只保留译名文字", tag)
		}
	}
	for _, address := range []string{
		"10.1.1.1", "192.168.1.1", "169.254.169.254", "100.64.1.2", "198.18.1.2",
		"203.0.113.2", "240.0.0.1", "::ffff:127.0.0.1", "64:ff9b::1", "fc00::1",
		"fe80::1%en0", "2001:db8::1", "2002:7f00:1::1", "3fff::1",
	} {
		if publicIconIP(netip.MustParseAddr(address)) {
			t.Error("不应连接非公开地址", address)
		}
	}
	if !publicIconIP(netip.MustParseAddr("1.1.1.1")) || !publicIconIP(netip.MustParseAddr("2606:4700:4700::1111")) {
		t.Fatal("应允许公开地址")
	}
}

type iconTransport func(*http.Request) *http.Response

func (f iconTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req), nil }

func TestViewerTagIconTransport(t *testing.T) {
	client := tagIconClient()
	tr := client.Transport.(*http.Transport)
	if tr.Proxy != nil || client.Jar != nil || client.Timeout != iconTimeout {
		t.Fatal("图标连接必须独立并限时")
	}
	if _, err := tr.DialContext(t.Context(), "tcp", "127.0.0.1:443"); !errors.Is(err, networkFailure) {
		t.Fatal("连接前应复查解析出的实际地址", err)
	}
	var small bytes.Buffer
	if err := gif.Encode(&small, image.NewGray(image.Rect(0, 0, 5, 7)), nil); err != nil {
		t.Fatal(err)
	}
	const url = "https://example.invalid/icon"
	for _, test := range []struct {
		status int
		data   string
		valid  bool
	}{
		{200, small.String(), true}, {302, small.String(), false},
		{200, small.String() + strings.Repeat("x", iconBytes), false},
		{200, "<svg/>", false}, {200, "GIF89a", false},
	} {
		calls := 0
		client.Transport = iconTransport(func(req *http.Request) *http.Response {
			calls++
			if req.URL.String() != url || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
				t.Fatal("不得跟随重定向或携带登录凭据")
			}
			return &http.Response{StatusCode: test.status, Header: http.Header{"Location": {"https://example.invalid/next"}},
				ContentLength: -1, Body: io.NopCloser(strings.NewReader(test.data))}
		})
		data := loadTagIcon(t.Context(), url, client)
		if calls != 1 || (len(data) > 0) != test.valid {
			t.Fatalf("请求 %d 次，HTTP %d，返回 %d 字节", calls, test.status, len(data))
		}
		if test.valid {
			cfg, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.Width != 5 || cfg.Height != 7 {
				t.Fatal("小图标应转为静态 PNG", cfg, err)
			}
		}
	}
}
