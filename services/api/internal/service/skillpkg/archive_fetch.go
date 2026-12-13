package skillpkg

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	skillpkgdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/skillpkg"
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

// NewMirrorFetcher returns the fetcher an air-gapped or e2e deployment
// uses when repository archives are served by a local mirror instead of the
// public Git hosts (SKILL_IMPORT_ARCHIVE_MIRROR). The mirror speaks the same
// layout with the host as its first path segment, so the URL a normal import
// would have requested becomes
//
//	{mirror}/github.com/{owner}/{repo}/archive/{ref}.tar.gz
//
// and everything else about the import — the host allowlist in ParseRepoURL,
// the size cap, the recorded source coordinates — stays exactly as it is. A
// mirror is a deployment choice, not a new import format: the catalog still
// records the public repository URL, so Refresh against the real host keeps
// working once the stand is pointed back at it.
func NewMirrorFetcher(mirrorBase string) skillpkgdom.ArchiveFetcher {
	base, err := url.Parse(strings.TrimRight(strings.TrimSpace(mirrorBase), "/"))
	if err == nil && (base.Scheme == "" || base.Host == "") {
		err = fmt.Errorf("%q is not an absolute URL", mirrorBase)
	}
	return &mirrorFetcher{
		base:   base,
		err:    err,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

// mirrorFetcher downloads from a local archive mirror; see NewMirrorFetcher.
type mirrorFetcher struct {
	base   *url.URL
	err    error
	client *http.Client
}

// Fetch rewrites url onto the mirror and downloads it.
func (f *mirrorFetcher) Fetch(ctx context.Context, archiveURL string) ([]byte, error) {
	if f.err != nil {
		return nil, fmt.Errorf("%w: SKILL_IMPORT_ARCHIVE_MIRROR: %v", skillpkgdom.ErrUnsupportedSource, f.err)
	}
	source, err := url.Parse(archiveURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", skillpkgdom.ErrUnsupportedSource, err)
	}
	target := *f.base
	target.Path = strings.TrimRight(f.base.Path, "/") + "/" + source.Host + source.Path

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", skillpkgdom.ErrUnsupportedSource, err)
	}
	req.Header.Set("Accept", "application/x-gzip, application/octet-stream")
	req.Header.Set("User-Agent", "interstorm-skill-import")

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", skillpkgdom.ErrFetchFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()
	return readArchive(resp)
}

// Fetch downloads url and returns its bytes.
func (f *httpFetcher) Fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", skillpkgdom.ErrUnsupportedSource, err)
	}
	req.Header.Set("Accept", "application/x-gzip, application/octet-stream")
	req.Header.Set("User-Agent", "interstorm-skill-import")

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", skillpkgdom.ErrFetchFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()
	return readArchive(resp)
}

// readArchive turns a mirror's or a Git host's response into the archive bytes,
// applying the same status mapping and the same size cap either way.
func readArchive(resp *http.Response) ([]byte, error) {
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
