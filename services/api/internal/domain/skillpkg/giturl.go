package skillpkg

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// RepoRef is a parsed public-repository URL: what a user pastes into the
// "import from Git" form.
//
// Importing fetches the repository's archive over HTTPS rather than running
// git: the API image has no git binary, and a skill only needs the files at
// one ref, not history. The trade-off is that only hosts with a documented
// archive URL are supported (see ArchiveURL) — a private repository, or a
// self-hosted Git server, is out of scope for this phase and says so with a
// clear error instead of a mysterious clone failure.
type RepoRef struct {
	Host string
	// Path is everything after the host with no leading or trailing slash,
	// and no ".git" suffix: "org/repo", or "group/sub/repo" on GitLab.
	Path string
	// Repo is the last segment of Path — the repository's own name.
	Repo string
}

// supportedHosts are the hosts whose archive endpoint this package knows how
// to build. Anything else is rejected up front: fetching an arbitrary URL
// from a user-supplied string would be an SSRF hole, and guessing another
// host's archive layout would produce confusing 404s.
var supportedHosts = map[string]bool{
	"github.com":    true,
	"gitlab.com":    true,
	"bitbucket.org": true,
	"codeberg.org":  true,
}

// refPattern is what a branch, tag or commit may look like. Slashes are
// allowed (feature/x); ".." is not, and neither is anything that would
// escape the URL path.
var refPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)

// ParseRepoURL parses and validates the repository URL from the import form.
func ParseRepoURL(raw string) (*RepoRef, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%w: a repository URL is required", ErrUnsupportedSource)
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %q is not a URL", ErrUnsupportedSource, raw)
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("%w: use an https:// URL", ErrUnsupportedSource)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: credentials in the URL are not supported — only public repositories can be imported", ErrUnsupportedSource)
	}
	host := strings.ToLower(u.Hostname())
	if !supportedHosts[host] {
		return nil, fmt.Errorf("%w: %s is not a supported host (github.com, gitlab.com, bitbucket.org, codeberg.org)", ErrUnsupportedSource, host)
	}
	p := strings.Trim(strings.TrimSuffix(u.Path, ".git"), "/")
	if p == "" {
		return nil, fmt.Errorf("%w: the URL does not name a repository", ErrUnsupportedSource)
	}
	if _, ok := cleanPath(p); !ok {
		return nil, fmt.Errorf("%w: %q is not a valid repository path", ErrUnsupportedSource, p)
	}
	segments := strings.Split(p, "/")
	if len(segments) < 2 {
		return nil, fmt.Errorf("%w: the URL must include the owner and the repository name", ErrUnsupportedSource)
	}
	return &RepoRef{Host: host, Path: p, Repo: segments[len(segments)-1]}, nil
}

// ArchiveURL returns the URL that serves this repository's files at ref as a
// gzipped tarball, per each host's documented archive layout.
func (r *RepoRef) ArchiveURL(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = "main"
	}
	if !refPattern.MatchString(ref) || strings.Contains(ref, "..") {
		return "", fmt.Errorf("%w: %q is not a valid branch, tag or commit", ErrUnsupportedSource, ref)
	}
	switch r.Host {
	case "github.com", "codeberg.org":
		return fmt.Sprintf("https://%s/%s/archive/%s.tar.gz", r.Host, r.Path, ref), nil
	case "gitlab.com":
		return fmt.Sprintf("https://gitlab.com/%s/-/archive/%s/%s-%s.tar.gz", r.Path, ref, r.Repo, ref), nil
	case "bitbucket.org":
		return fmt.Sprintf("https://bitbucket.org/%s/get/%s.tar.gz", r.Path, ref), nil
	}
	return "", fmt.Errorf("%w: %s has no known archive endpoint", ErrUnsupportedSource, r.Host)
}

// ArchiveFetcher downloads a repository archive. It is an interface so the
// service can be tested without network access — see
// service/skillpkg/archive_fetch.go for the HTTPS implementation.
type ArchiveFetcher interface {
	// Fetch returns the archive's bytes. A non-nil error must wrap
	// ErrUnsupportedSource or ErrNotFound.
	Fetch(ctx context.Context, url string) ([]byte, error)
}
