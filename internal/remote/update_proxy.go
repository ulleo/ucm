package remote

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

var errUpdateProxy = errors.New("无法使用已保存的代理地址")

func (u *viewerUpdates) setProxy(enabled bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.useProxy == enabled {
		return
	}
	u.useProxy = enabled
	if u.cancel != nil {
		u.cancel()
	} else {
		u.status = ""
	}
}

// Pin a single route for the release list, manifests, redirects and APK.
// Reload the saved address on every check and never share authenticated
// proxy connections with a later check or the ExHentai client.
func (u *viewerUpdates) download(ctx context.Context, current int, useProxy bool) (*viewerAPK, []byte, error) {
	src := u.source
	var route string
	if useProxy {
		proxy, err := library.ViewerUpdateProxy(u.books)
		if err != nil {
			return nil, nil, errUpdateProxy
		}
		route = proxy.Scheme + "://" + proxy.Host
		base := src.client.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		transport, ok := base.(*http.Transport)
		if !ok {
			return nil, nil, errUpdateProxy
		}
		tr := transport.Clone()
		tr.Proxy = http.ProxyURL(proxy)
		defer tr.CloseIdleConnections()
		src.client = &http.Client{Transport: tr, CheckRedirect: githubRedirect}
	}
	if route != src.apiRoute {
		src.apiReset = time.Time{}
	}
	next, manifest, err := src.download(ctx, current)
	// Checks are serialized. Keep only the API cooldown across checks,
	// never the per-check transport or its proxy credentials.
	u.source.apiReset, u.source.apiRoute = src.apiReset, route
	return next, manifest, err
}
