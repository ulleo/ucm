package remote

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

type releaseSource struct {
	client       *http.Client
	pin, bundled string
	preview      bool
	apiReset     time.Time
	apiRoute     string
}

const (
	releaseList = "https://api.github.com/repos/ulleo/ucm/releases?per_page=100&page="
	releaseBase = "https://github.com/ulleo/ucm/releases"
	assetBase   = releaseBase + "/download/"
)

var errRelease = errors.New("无法核验 Viewer 更新")
var androidTag = regexp.MustCompile(`^android-(.+)-[1-9][0-9]*$`)

type githubRelease struct {
	ID        int64     `json:"id"`
	Tag       string    `json:"tag_name"`
	Published time.Time `json:"published_at"`
	Draft     bool      `json:"draft"`
	Preview   bool      `json:"prerelease"`
	Assets    []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

// Never use a URL supplied by a release, its notes or its manifest. Only
// GitHub's own release storage may receive redirects from the fixed asset URL.
func githubRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 4 || via[0].URL.Host != "github.com" || req.URL.Scheme != "https" || req.URL.User != nil ||
		(req.URL.Host != "release-assets.githubusercontent.com" && req.URL.Host != "objects.githubusercontent.com") {
		return errRelease
	}
	return nil
}

func (src *releaseSource) get(ctx context.Context, url string, limit int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ucm-viewer-updater")
	resp, err := src.client.Do(req)
	if err != nil {
		return nil, errRelease
	}
	defer resp.Body.Close()
	if strings.HasPrefix(url, releaseList) && resp.Header.Get("X-RateLimit-Remaining") == "0" &&
		(resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests) {
		reset, _ := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64)
		src.apiReset = time.Unix(reset, 0)
		if !src.apiReset.After(time.Now()) {
			src.apiReset = time.Now().Add(time.Minute)
		}
		return nil, errRateLimited
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > int64(limit) {
		return nil, errRelease
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(data) > limit || len(data) == 0 {
		return nil, errRelease
	}
	return data, nil
}

func (r githubRelease) eligible(preview bool) bool {
	if r.Draft || r.Published.IsZero() || r.Preview && !preview || r.Preview != strings.Contains(r.Tag, "-preview.") {
		return false
	}
	var manifest, apk int
	for _, a := range r.Assets {
		switch a.Name {
		case "ucm-viewer.json":
			manifest++
		case "ucm-viewer.apk":
			apk++
		}
	}
	if manifest != 1 || apk != 1 {
		return false
	}
	return validReleaseTag(r.Tag)
}

func validReleaseTag(name string) bool {
	if v, ok := strings.CutPrefix(name, "v"); ok {
		return validRelease(v)
	}
	tag := androidTag.FindStringSubmatch(name)
	return tag != nil && validRelease(tag[1])
}

func (src *releaseSource) releases(ctx context.Context) ([]githubRelease, error) {
	if time.Now().Before(src.apiReset) {
		return src.recentReleases(ctx)
	}
	src.apiReset = time.Time{}
	var releases []githubRelease
	for page := 1; ; page++ {
		data, err := src.get(ctx, releaseList+strconv.Itoa(page), 8<<20)
		if errors.Is(err, errRateLimited) {
			return src.recentReleases(ctx)
		}
		var batch []githubRelease
		if err != nil || json.Unmarshal(data, &batch) != nil || len(batch) > 100 {
			return nil, errRelease
		}
		for _, r := range batch {
			if r.eligible(src.preview) {
				releases = append(releases, r)
			}
		}
		if len(batch) < 100 {
			break
		}
	}
	slices.SortFunc(releases, func(a, b githubRelease) int {
		return cmp.Or(b.Published.Compare(a.Published), cmp.Compare(b.ID, a.ID))
	})
	return releases, nil
}

func (src *releaseSource) download(ctx context.Context, current int) (*viewerAPK, []byte, error) {
	releases, err := src.releases(ctx)
	if err != nil {
		return nil, nil, err
	}
	// Publication serializes both workflows. Within each channel codes only
	// increase or repeat, but a newer stable release can reuse a lower code
	// than the latest preview. Check each allowed channel independently.
	found := map[bool]bool{}
	var best *Package
	var manifest []byte
	var url string
	for _, r := range releases {
		// Atom only has the last edit time. Check every recent candidate
		// there, even when an older release appears first.
		if found[r.Preview] && src.apiReset.IsZero() {
			continue
		}
		base := assetBase + r.Tag + "/ucm-viewer."
		data, e := src.get(ctx, base+"json", library.MaxViewerManifestSize)
		if e != nil {
			err = errRelease
			continue
		}
		if viewerDigest(data) == src.bundled && strings.HasPrefix(r.Tag, "v") {
			found[r.Preview] = true
			continue
		}
		p := signedPackage(data, src.pin, r.Preview)
		if p == nil || strings.HasPrefix(r.Tag, "android-") && !strings.HasPrefix(p.VersionName, androidTag.FindStringSubmatch(r.Tag)[1]+"+") {
			err = errRelease
			continue
		}
		found[r.Preview] = true
		if p.VersionCode > current {
			current, best, manifest, url = p.VersionCode, p, data, base+"apk"
		}
	}
	if best == nil {
		return nil, nil, err
	}
	apk, err := src.get(ctx, url, best.Size)
	if err != nil || !best.matches(apk) {
		return nil, nil, errRelease
	}
	return &viewerAPK{*best, apk}, manifest, nil
}
