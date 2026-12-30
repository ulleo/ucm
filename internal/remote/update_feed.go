package remote

import (
	"context"
	"encoding/xml"
	"errors"
	"strings"
)

var errRateLimited = errors.New("GitHub 接口限流")

// The public Atom feed is a bounded, recent subset of published releases.
// Extract tags only. All requests still use fixed GitHub URLs and download
// still verifies each candidate's signed manifest and APK.
func (src *releaseSource) recentReleases(ctx context.Context) ([]githubRelease, error) {
	data, err := src.get(ctx, releaseBase+".atom", 2<<20)
	var feed struct {
		XMLName xml.Name `xml:"http://www.w3.org/2005/Atom feed"`
		Entries []struct {
			Link struct {
				Href string `xml:"href,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	if err != nil || xml.Unmarshal(data, &feed) != nil || len(feed.Entries) > 20 {
		return nil, errRateLimited
	}
	var releases []githubRelease
	for _, entry := range feed.Entries {
		tag, ok := strings.CutPrefix(entry.Link.Href, releaseBase+"/tag/")
		// The desktop previews before v0.1.0 did not ship Viewer.
		if !ok || !validReleaseTag(tag) || strings.HasPrefix(tag, "v0.1.0-preview.") {
			continue
		}
		preview := strings.Contains(tag, "-preview.")
		if !preview || src.preview {
			releases = append(releases, githubRelease{Tag: tag, Preview: preview})
		}
	}
	if len(releases) == 0 {
		return nil, errRateLimited
	}
	return releases, nil
}
