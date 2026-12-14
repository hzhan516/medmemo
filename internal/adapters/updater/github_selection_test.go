package updater

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/pkg/models"
)

// releasePages serves one JSON page per ?page=N and records nothing else.
type releasePages [][]githubRelease

func (p releasePages) RoundTrip(req *http.Request) (*http.Response, error) {
	page, _ := strconv.Atoi(req.URL.Query().Get("page"))
	page = max(page, 1)
	releases := []githubRelease{}
	if strings.Contains(req.URL.Path, "/tags/") {
		tag := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		for _, list := range p {
			for _, r := range list {
				if r.TagName == tag {
					return jsonResponse(r), nil
				}
			}
		}
	}
	if page <= len(p) {
		releases = p[page-1]
	}
	return jsonResponse(releases), nil
}

func jsonResponse(v any) *http.Response {
	data, _ := json.Marshal(v)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(data))), Header: http.Header{}}
}

func productRelease(tag string, prerelease bool) githubRelease {
	name := platformAssetName()
	return githubRelease{TagName: tag, Prerelease: prerelease, Assets: []githubAsset{{Name: name, BrowserDownloadURL: "https://example.com/" + tag}}}
}

func latestOf(t *testing.T, channel models.UpdateChannel, pages releasePages) string {
	t.Helper()
	info, err := NewGitHubUpdater(&http.Client{Transport: pages}).FetchLatest(context.Background(), channel)
	require.NoError(t, err)
	return info.Version
}

func TestFetchLatest_ReadsEveryPage(t *testing.T) {
	first := make([]githubRelease, releasesPerPage)
	for i := range first {
		first[i] = productRelease("v1.0.0-rc."+strconv.Itoa(i+1), true)
	}
	assert.Equal(t, "v1.1.0", latestOf(t, models.ChannelStable, releasePages{first, {productRelease("v1.1.0", false)}}))
}

func TestFetchLatest_IgnoresNonProductReleases(t *testing.T) {
	draft := productRelease("v9.0.0", false)
	draft.Draft = true
	pages := releasePages{{
		draft,
		productRelease("v0.0.0-rehearsal.3", true),
		productRelease("libtokenizers-v1.27.0", false),
		productRelease("v1.1.10-rc.9", true),
		productRelease("v1.1.10-rc.10", true),
	}}
	assert.Equal(t, "v1.1.10-rc.10", latestOf(t, models.ChannelBeta, pages))
}

func TestFetchLatest_StableIgnoresSuffixedTagsNotFlaggedAsPrerelease(t *testing.T) {
	pages := releasePages{{productRelease("v1.2.0-rc.1", false), productRelease("v1.1.10", false)}}
	assert.Equal(t, "v1.1.10", latestOf(t, models.ChannelStable, pages))
}

func TestFetchByTag_RejectsNonProductAndDraftReleases(t *testing.T) {
	draft := productRelease("v1.1.10", false)
	draft.Draft = true
	client := &http.Client{Transport: releasePages{{draft, productRelease("v0.0.0-rehearsal.1", true)}}}
	for _, tag := range []string{"v1.1.10", "v0.0.0-rehearsal.1"} {
		_, err := NewGitHubUpdater(client).FetchByTag(context.Background(), tag)
		assert.Error(t, err, tag)
	}
}

func TestFindTargetAsset_NeverCrossesArchitecture(t *testing.T) {
	for _, tc := range []struct{ goos, goarch, kind, asset string }{
		{"darwin", "arm64", "", "MedMemo_x86_64.dmg"},
		{"darwin", "amd64", "", "MedMemo_arm64.dmg"},
		{"linux", "arm64", "appimage", "MedMemo-x86_64.AppImage"},
		{"linux", "arm64", "deb", "MedMemo_v1.1.10_amd64.deb"},
		{"linux", "arm64", "rpm", "MedMemo-v1.1.10-1.x86_64.rpm"},
	} {
		assert.Nil(t, findTargetAsset([]githubAsset{{Name: tc.asset}}, tc.goos, tc.goarch, tc.kind), tc.asset)
	}
}
