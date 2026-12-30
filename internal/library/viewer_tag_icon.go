package library

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/image/webp"
)

const (
	iconDataPrefix = "data:image/png;base64,"
	iconBytes      = 256 << 10
	iconTimeout    = 4 * time.Second
)

// Markdown image descriptions and destinations can both nest or escape
// their delimiters. Return len(text) when the closing delimiter is missing.
func tagPartEnd(text string, start int, open, close byte) int {
	depth := 1
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(text)
}

// Drop truncated destinations to the end of the label so that partial URLs
// and image bytes cannot become searchable text.
func cutTagPicture(display string) (before, picture, after string) {
	for next := 0; next < len(display); {
		i := strings.Index(display[next:], "![")
		if i == -1 {
			break
		}
		start := next + i
		next = tagPartEnd(display, start+2, '[', ']') + 1
		if next >= len(display) || display[next] != '(' {
			continue
		}
		end := tagPartEnd(display, next+1, '(', ')')
		if end == len(display) {
			return display[:start], "", ""
		}
		return display[:start], display[next+1 : end], display[end+1:]
	}
	return display, "", ""
}

func hasTagPicture(text string) bool {
	before, _, _ := cutTagPicture(text)
	return len(before) != len(text)
}

func viewerTagText(display string) string {
	if !strings.Contains(display, "![") {
		return strings.TrimSpace(display)
	}
	var text strings.Builder
	for display != "" {
		before, _, after := cutTagPicture(display)
		text.WriteString(before)
		display = after
	}
	return strings.TrimSpace(text.String())
}

func (tag ShelfTag) iconSource() string {
	if source := tagIconSource(tag.DisplayName); source != "" {
		return source
	}
	return tagIconSource(tag.Name)
}

func (tag ShelfTag) cleaned() ShelfTag {
	if source := tag.iconSource(); source != "" {
		tag.Icon = viewerDigest([]byte(source))
	}
	if hasTagPicture(tag.Name) {
		tag.NameHash = viewerTagNameHash(tag.Name)
		tag.Name = viewerTagText(tag.Name)
	}
	tag.DisplayName = viewerTagText(tag.DisplayName)
	return tag
}

// Only the first Markdown image is a candidate. Neither its URL nor embedded
// image bytes belong in the structured tag sent with a detail response.
func tagIconSource(display string) string {
	_, picture, _ := cutTagPicture(display)
	if picture == "" {
		return ""
	}
	src, _, _ := strings.Cut(strings.TrimSpace(picture), " ")
	src = strings.TrimSuffix(strings.TrimPrefix(src, "<"), ">")
	if data, ok := strings.CutPrefix(src, iconDataPrefix); ok {
		if len(data) == 0 || len(data) > base64.StdEncoding.EncodedLen(iconBytes) {
			return ""
		}
		return src
	}
	if len(src) > 4096 {
		return ""
	}
	u, err := url.Parse(src)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" ||
		u.Fragment != "" || u.Port() != "" && u.Port() != "443" {
		return ""
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !publicIconIP(ip) {
		return ""
	}
	return src
}

func (v *Viewer) tagIcon(ctx context.Context, scope viewerScope, req viewerRequest) (viewerImage, *viewerError) {
	if req.Tag == nil || req.Tag.Namespace == "" || !req.Tag.valid() || req.Version == "" {
		return viewerImage{}, invalidRequest
	}
	select {
	case v.iconSlots <- struct{}{}:
		defer func() { <-v.iconSlots }()
	default:
		return viewerImage{}, busyViewer
	}
	// Validate the current association even on a cache hit. Never accept a URL
	// from the client or hold a database snapshot while fetching an image.
	src, err := readSnapshot(v.books, func(db sqliteReader) (string, error) {
		key, err := req.Tag.resolve(db)
		if err != nil || key == nil {
			return "", err
		}
		// Older schemas may have multiple definitions for this identity.
		// Match the icon the caller actually saw, once per attached definition.
		rows, err := db.Query(`SELECT coalesce(d.display_name,'') FROM tag_definitions d
 WHERE d.namespace=? AND d.name=? AND EXISTS (
 SELECT 1 FROM tags t JOIN manga m ON m.gid=t.manga_gid WHERE t.tag_def_id=d.id)`, key.Namespace, key.Name)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		var tag ShelfTag
		tag.Name = key.Name
		for rows.Next() {
			if err := rows.Scan(&tag.DisplayName); err != nil {
				return "", err
			}
			if source := tag.iconSource(); source != "" && viewerDigest([]byte(source)) == req.Version {
				return source, nil
			}
		}
		return "", rows.Err()
	})
	unavailable := &viewerError{403, "unavailable", "标签图标暂不可用。"}
	if err != nil || src == "" {
		return viewerImage{}, unavailable
	}

	v.mu.Lock()
	if scope != v.current {
		v.mu.Unlock()
		return viewerImage{}, changedLibrary
	}
	for _, img := range v.icons {
		if img.version == req.Version {
			v.mu.Unlock()
			return img, nil
		}
	}
	v.mu.Unlock()

	data := loadTagIcon(ctx, src, tagIconClient())
	if len(data) == 0 {
		return viewerImage{}, unavailable
	}
	img := viewerImage{version: req.Version, mime: "image/png", data: data}
	v.mu.Lock()
	defer v.mu.Unlock()
	if scope != v.current {
		return viewerImage{}, changedLibrary
	}
	if len(v.icons) == 64 {
		v.icons = slices.Delete(v.icons, 0, 1)
	}
	v.icons = append(v.icons, img)
	return img, nil
}

// IsGlobalUnicast includes non-public special-purpose and documentation ranges.
var iconReserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"), netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2620:4f:8000::/48"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicIconIP(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && ip.As16()[0]&0xe0 != 0x20 {
		return false
	}
	return !slices.ContainsFunc(iconReserved, func(p netip.Prefix) bool { return p.Contains(ip) })
}

func tagIconClient() *http.Client {
	// Check the final numeric address on each dial, after DNS resolution.
	// A dedicated transport uses no proxy settings, cookie jar or credentials.
	dialer := &net.Dialer{Timeout: iconTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		dst, err := netip.ParseAddrPort(address)
		if err != nil || dst.Port() != 443 || !publicIconIP(dst.Addr()) {
			return networkFailure
		}
		return nil
	}}
	return &http.Client{
		Timeout: iconTimeout,
		Transport: &http.Transport{
			DialContext: dialer.DialContext, MaxResponseHeaderBytes: 16 << 10,
			DisableKeepAlives: true, DisableCompression: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func loadTagIcon(ctx context.Context, src string, client *http.Client) []byte {
	var data []byte
	var err error
	if encoded, ok := strings.CutPrefix(src, iconDataPrefix); ok {
		data, err = base64.StdEncoding.DecodeString(encoded)
	} else {
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
		if e != nil {
			return nil
		}
		resp, e := client.Do(req)
		if e != nil {
			return nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength > iconBytes {
			return nil
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, iconBytes+1))
	}
	if err != nil || len(data) == 0 || len(data) > iconBytes {
		return nil
	}

	// Decode only the approved raster formats, checking dimensions before
	// allocation. Re-encoding sends one static frame and drops all metadata.
	config, decode := png.DecodeConfig, png.Decode
	switch http.DetectContentType(data) {
	case "image/png":
	case "image/jpeg":
		config, decode = jpeg.DecodeConfig, jpeg.Decode
	case "image/gif":
		config, decode = gif.DecodeConfig, gif.Decode
	case "image/webp":
		config, decode = webp.DecodeConfig, webp.Decode
	default:
		return nil
	}
	cfg, err := config(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 256 || cfg.Height > 256 {
		return nil
	}
	var out bytes.Buffer
	img, err := decode(bytes.NewReader(data))
	if err != nil || png.Encode(&out, img) != nil || out.Len() > iconBytes {
		return nil
	}
	return out.Bytes()
}
