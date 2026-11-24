package skillpkg

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	skillpkgdom "github.com/Paca-AI/api/internal/domain/skillpkg"
)

// archiveMaxBytes caps a downloaded repository archive. A skill is a handful
// of files; anything near this is a repository that is not a skill, and
// buffering it would be the request's whole memory budget.
const archiveMaxBytes = skillpkgdom.MaxTotalSize

// archiveHosts are the hosts a download may touch, including the hosts each
// supported site redirects its archive endpoint to (GitHub hands off to
// codeload.github.com, GitLab and Bitbucket serve in place, Codeberg hands
// off to its own storage host). Checked on every hop, not just the first, so
// a redirect cannot walk the request somewhere else.
var archiveHosts = map[string]bool{
	"github.com":          true,
	"codeload.github.com": true,
	"gitlab.com":          true,
	"bitbucket.org":       true,
	"codeberg.org":        true,
}

// httpFetcher downloads repository archives.
type httpFetcher struct {
	client *http.Client
}

// NewHTTPFetcher returns the production archive fetcher: HTTPS only,
// redirects re-checked against archiveHosts, a hard size cap and a timeout
// short enough to keep an import inside a request's budget.
func NewHTTPFetcher() skillpkgdom.ArchiveFetcher {
	return &httpFetcher{client: &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("%w: too many redirects", skillpkgdom.ErrFetchFailed)
			}
			if req.URL.Scheme != "https" {
				return fmt.Errorf("%w: redirect left https", skillpkgdom.ErrUnsupportedSource)
			}
			if !archiveHosts[strings.ToLower(req.URL.Hostname())] {
				return fmt.Errorf("%w: redirect to unsupported host %s", skillpkgdom.ErrUnsupportedSource, req.URL.Hostname())
			}
			return nil
		},
	}}
}

// Fetch downloads url and returns its bytes.
func (f *httpFetcher) Fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", skillpkgdom.ErrUnsupportedSource, err)
	}
	req.Header.Set("Accept", "application/x-gzip, application/octet-stream")
	req.Header.Set("User-Agent", "paca-skill-import")

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", skillpkgdom.ErrFetchFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%w: the repository or ref was not found (HTTP 404)", skillpkgdom.ErrFetchFailed)
	case resp.StatusCode == http.StatusForbidden, resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("%w: the Git host refused the request (HTTP %d) — it may be rate-limiting this instance", skillpkgdom.ErrFetchFailed, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%w: the Git host answered HTTP %d", skillpkgdom.ErrFetchFailed, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, archiveMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", skillpkgdom.ErrFetchFailed, err)
	}
	if len(body) > archiveMaxBytes {
		return nil, fmt.Errorf("%w: the repository archive is larger than %d MiB", skillpkgdom.ErrTooLarge, archiveMaxBytes>>20)
	}
	return body, nil
}
