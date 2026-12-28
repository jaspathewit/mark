package confluence_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/kovetskiy/mark/v17/confluence"
	"github.com/kovetskiy/mark/v17/confluence/confluencetest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cloudSiteURL = "https://example.atlassian.net/wiki"

// toServer carries requests for a Cloud site to the fake server, so that the
// API sees the site's own host name.
type toServer struct{ target *url.URL }

func (t toServer) RoundTrip(request *http.Request) (*http.Response, error) {
	redirected := request.Clone(request.Context())
	redirected.URL.Scheme, redirected.URL.Host = t.target.Scheme, t.target.Host
	redirected.Host = ""
	// The fake server serves the API at its root, not under the site's /wiki.
	redirected.URL.Path = strings.TrimPrefix(redirected.URL.Path, "/wiki")
	redirected.URL.RawPath = strings.TrimPrefix(redirected.URL.RawPath, "/wiki")

	return http.DefaultTransport.RoundTrip(redirected)
}

// newCloudSiteAPI is an API for a Cloud site on which the v1 content and space
// endpoints are gone, as Atlassian removed them.
func newCloudSiteAPI(t *testing.T) (*confluence.API, *confluencetest.Server) {
	t.Helper()

	server := confluencetest.New(t)
	server.SetFail(func(r *http.Request) (int, string, bool) {
		if strings.Contains(r.URL.Path, "/rest/api/content") || strings.Contains(r.URL.Path, "/rest/api/space") {
			return http.StatusGone, `{"message":"This deprecated endpoint has been removed."}`, true
		}

		return 0, "", false
	})

	target, err := url.Parse(server.URL)
	require.NoError(t, err)

	return confluence.NewAPI(cloudSiteURL, confluence.Options{
		Username:   "user",
		Password:   "token",
		HTTPClient: &http.Client{Transport: toServer{target: target}},
	}), server
}

func TestCloudSitePublishesThroughV2(t *testing.T) {
	api, server := newCloudSiteAPI(t)
	home := server.AddPage("DOCS", "Home", "page", "")
	server.SetHomepage("DOCS", home.ID)

	parent, err := api.FindHomePage(t.Context(), "DOCS")
	require.NoError(t, err)

	created, err := api.CreatePage(t.Context(), "DOCS", "page", parent, "Guide", "<p>first</p>")
	require.NoError(t, err)

	found, err := api.FindPage(t.Context(), "DOCS", "Guide", "page")
	require.NoError(t, err)
	require.NotNil(t, found)
	assert.Equal(t, created.ID, found.ID)

	require.NoError(t, api.UpdatePage(t.Context(), found, "<p>second</p>", confluence.UpdateOptions{}))
	assert.Equal(t, "<p>second</p>", server.Page(created.ID).Body)

	_, err = api.GetAttachments(t.Context(), created.ID)
	require.NoError(t, err)

	_, err = api.GetPageLabels(t.Context(), found, "global")
	require.NoError(t, err)
}

// Only the gateway has to download through the REST API: a site serves the
// attachment's own download link.
func TestCloudSiteDownloadsByTheDownloadLink(t *testing.T) {
	api, _ := newCloudSiteAPI(t)

	info := confluence.AttachmentInfo{ID: "att1", Filename: "image.png"}
	info.Links.Download = "/download/attachments/1/image.png"

	address, err := api.AttachmentURL("1", info)
	require.NoError(t, err)
	assert.Equal(t, cloudSiteURL+"/download/attachments/1/image.png", address)
}
