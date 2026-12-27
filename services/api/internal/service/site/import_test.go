package sitesvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

// -------------------------------------------------------------------------
// The source site: an ordinary HTTP host the importer crawls
// -------------------------------------------------------------------------

// importSource stands in for the site being imported. Its file map is read per
// request, so a test can announce its own address inside robots.txt, and every
// path it does not have answers 404 the way a real host does.
type importSource struct {
	*httptest.Server
	mu    sync.Mutex
	hits  map[string]int
	files map[string]string
}

func newImportSource(t *testing.T) *importSource {
	t.Helper()
	src := &importSource{hits: map[string]int{}, files: map[string]string{}}
	src.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		src.mu.Lock()
		src.hits[r.URL.Path]++
		src.mu.Unlock()
		body, ok := src.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(src.Server.Close)
	return src
}

// hit counts how many times one path was read.
func (s *importSource) hit(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// importReadyService wires a ready site whose content pipeline runs against
// fakeEnvs and whose outbound client may reach the loopback test server — the
// production client refuses loopback on purpose (see netguard).
func importReadyService(t *testing.T, envs siteEnvironmentAccess) (*Service, *fakeSiteRepo, *sitedom.Site) {
	t.Helper()
	svc, repo, site := contentReadySite(t, envs)
	return svc.WithImportHTTP(http.DefaultClient), repo, site
}

// -------------------------------------------------------------------------
// Discovery
// -------------------------------------------------------------------------

func TestDiscoverSiteImportBuildsTreeFromTheSitemap(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\nDisallow: /private/\nSitemap: " + src.URL + "/sitemap.xml\n"
	src.files["/sitemap.xml"] = fmt.Sprintf(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:image="http://www.google.com/schemas/sitemap-image/1.1">
  <url><loc>%s/</loc></url>
  <url><loc>%s/about/</loc></url>
  <url><loc>%s/blog</loc></url>
  <url><loc>%s/blog/hello-world</loc><image:image><image:title>Hello world</image:title></image:image></url>
  <url><loc>%s/private/secret</loc></url>
  <url><loc>%s/files/whitepaper.pdf</loc></url>
</urlset>`, src.URL, src.URL, src.URL, src.URL, src.URL, src.URL)

	svc, _, site := importReadyService(t, nil)
	found, err := svc.DiscoverSiteImport(context.Background(), site.ProjectID, site.ID, src.URL)
	if err != nil {
		t.Fatalf("discover: %v", err)
	}

	byPath := map[string]sitedom.SiteImportPage{}
	for _, p := range found {
		byPath[p.Path] = p
	}
	// robots.txt decides what the wizard even offers, and a binary is not a page.
	if _, ok := byPath["/private/secret"]; ok {
		t.Error("a disallowed path must not be offered for selection")
	}
	if _, ok := byPath["/files/whitepaper.pdf"]; ok {
		t.Error("a file, not a page, must not be offered")
	}
	for _, want := range []string{"", "/about", "/blog", "/blog/hello-world"} {
		if _, ok := byPath[want]; !ok {
			t.Errorf("missing discovered page %q in %+v", want, found)
		}
	}
	if got := byPath[""].Title; got != "Home" {
		t.Errorf("front page title = %q, want Home", got)
	}
	// The trailing slash of a <loc> collapses onto the same node the user
	// already has, and the humanized segment names it.
	if got := byPath["/about"].Title; got != "About" {
		t.Errorf("/about title = %q, want About", got)
	}
	// The sitemap's own caption beats the path.
	if got := byPath["/blog/hello-world"].Title; got != "Hello world" {
		t.Errorf("blog post title = %q, want the image:title", got)
	}
	if got := byPath["/blog/hello-world"].Parent; got != "/blog" {
		t.Errorf("parent = %q, want /blog", got)
	}
	// A path other pages live under is a catalog: the user may import the
	// section index without its contents (decision 13).
	if got := byPath["/blog"].Kind; got != sitedom.ImportPageKindCatalog {
		t.Errorf("/blog kind = %q, want %q", got, sitedom.ImportPageKindCatalog)
	}
	if got := byPath["/about"].Kind; got != sitedom.ImportPageKindPage {
		t.Errorf("/about kind = %q, want %q", got, sitedom.ImportPageKindPage)
	}
	// Shallowest first, so the wizard renders the tree in reading order.
	if len(found) != 4 || found[0].Path != "" || found[3].Path != "/blog/hello-world" {
		t.Fatalf("tree order = %+v", found)
	}
	if src.hit("/about") != 0 {
		t.Error("discovery must not fetch page bodies")
	}
}

func TestDiscoverSiteImportFollowsSitemapIndexes(t *testing.T) {
	src := newImportSource(t)
	src.files["/sitemap.xml"] = fmt.Sprintf(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <sitemap><loc>%s/sitemap-pages.xml</loc></sitemap>
  <sitemap><loc>https://elsewhere.example/sitemap.xml</loc></sitemap>
</sitemapindex>`, src.URL)
	src.files["/sitemap-pages.xml"] = fmt.Sprintf(`<urlset><url><loc>%s/pricing</loc></url></urlset>`, src.URL)

	svc, _, site := importReadyService(t, nil)
	found, err := svc.DiscoverSiteImport(context.Background(), site.ProjectID, site.ID, src.URL+"/not-a-page")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(found) != 1 || found[0].Path != "/pricing" {
		t.Fatalf("found = %+v, want the child sitemap's page", found)
	}
	// One level of index is followed, and only to sitemaps of the same host: an
	// index that points elsewhere is not the site the user named.
	if src.hit("/sitemap-pages.xml") != 1 {
		t.Fatalf("child sitemap reads = %d", src.hit("/sitemap-pages.xml"))
	}
	if found[0].URL != src.URL+"/pricing" {
		t.Fatalf("url = %q", found[0].URL)
	}
}

// A source that publishes no sitemap has nothing to import: that is an answer,
// not a failure, and the wizard reads it as an invitation to list pages by hand.
func TestDiscoverSiteImportWithoutSitemap(t *testing.T) {
	src := newImportSource(t)

	svc, _, site := importReadyService(t, nil)
	_, err := svc.DiscoverSiteImport(context.Background(), site.ProjectID, site.ID, src.URL)
	if !errors.Is(err, sitedom.ErrImportNothingDiscovered) {
		t.Fatalf("expected ErrImportNothingDiscovered, got %v", err)
	}
}

// A site that closed itself to this importer is refused as such, rather than
// reported as a site with no pages.
func TestDiscoverSiteImportRefusedByRobots(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\nDisallow: /\nSitemap: " + src.URL + "/sitemap.xml\n"
	src.files["/sitemap.xml"] = fmt.Sprintf(`<urlset><url><loc>%s/about</loc></url></urlset>`, src.URL)

	svc, _, site := importReadyService(t, nil)
	_, err := svc.DiscoverSiteImport(context.Background(), site.ProjectID, site.ID, src.URL)
	if !errors.Is(err, sitedom.ErrImportBlockedByRobots) {
		t.Fatalf("expected ErrImportBlockedByRobots, got %v", err)
	}
}

func TestDiscoverSiteImportUnreachableSource(t *testing.T) {
	src := newImportSource(t)
	src.Server.Close() // the host stops answering before the call

	svc, _, site := importReadyService(t, nil)
	_, err := svc.DiscoverSiteImport(context.Background(), site.ProjectID, site.ID, src.URL)
	if !errors.Is(err, sitedom.ErrImportUnreachable) {
		t.Fatalf("expected ErrImportUnreachable, got %v", err)
	}
}

func TestDiscoverSiteImportValidatesSource(t *testing.T) {
	svc, _, site := importReadyService(t, nil)
	for _, raw := range []string{"", "   ", "ftp://example.com", "not a host", "http://user:pass@example.com"} {
		if _, err := svc.DiscoverSiteImport(context.Background(), site.ProjectID, site.ID, raw); !errors.Is(err, sitedom.ErrImportURLInvalid) {
			t.Errorf("discover(%q) = %v, want ErrImportURLInvalid", raw, err)
		}
	}
	// A site that is not there answers with the site's own error.
	if _, err := svc.DiscoverSiteImport(context.Background(), site.ProjectID, uuid.New(), "https://example.com"); !errors.Is(err, sitedom.ErrSiteNotFound) {
		t.Fatalf("expected ErrSiteNotFound, got %v", err)
	}
}

// -------------------------------------------------------------------------
// Source and selection validation
// -------------------------------------------------------------------------

func TestImportOriginNormalizesAnAddressBarValue(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"example.com", "https://example.com"},
		{"https://example.com/blog/intro?utm=1#x", "https://example.com"},
		{"HTTP://Example.COM/", "http://example.com"},
		{"localhost:3000", "https://localhost:3000"},
	}
	for _, c := range cases {
		got, err := importOrigin(c.raw)
		if err != nil {
			t.Errorf("importOrigin(%q) = %v, want %s", c.raw, err, c.want)
			continue
		}
		if got.String() != c.want {
			t.Errorf("importOrigin(%q) = %q, want %q", c.raw, got.String(), c.want)
		}
	}
}

func TestImportPageListKeepsTheSelectionHonest(t *testing.T) {
	origin := &url.URL{Scheme: "https", Host: "example.com"}

	pages, err := importPageList(origin, []string{
		"https://example.com/blog/", "  ", "/blog", "https://example.com/about.html", "http://example.com/legacy",
	})
	if err != nil {
		t.Fatalf("page list: %v", err)
	}
	// Duplicates collapse, the caller's order survives, and a page spelled with
	// the other scheme is still this site's page.
	want := []string{"https://example.com/blog", "https://example.com/about.html", "https://example.com/legacy"}
	if len(pages) != len(want) {
		t.Fatalf("pages = %v, want %v", pages, want)
	}
	for i := range want {
		if pages[i] != want[i] {
			t.Fatalf("pages = %v, want %v", pages, want)
		}
	}

	for _, bad := range [][]string{
		{},
		{""},
		{"https://evil.example/about"},
		{"/handbook.pdf"},
	} {
		if _, err := importPageList(origin, bad); !errors.Is(err, sitedom.ErrImportPagesInvalid) {
			t.Errorf("importPageList(%v) = %v, want ErrImportPagesInvalid", bad, err)
		}
	}

	overflow := make([]string, 0, maxImportPages+2)
	for i := 0; i <= maxImportPages; i++ {
		overflow = append(overflow, fmt.Sprintf("/page-%d", i))
	}
	if _, err := importPageList(origin, overflow); !errors.Is(err, sitedom.ErrImportPagesInvalid) {
		t.Fatalf("an over-long selection must be refused, got %v", err)
	}
}

// TestImportPageListKeepsTheAliasHost is the other half of the fix: a manual
// selection that spells the site with "www." while the source box says the bare
// domain is accepted, and the page is then read from the "www." URL the user
// wrote — the one that answers — not rewritten onto the origin's spelling.
func TestImportPageListKeepsTheAliasHost(t *testing.T) {
	origin := &url.URL{Scheme: "https", Host: "interstorm.ru"}

	pages, err := importPageList(origin, []string{
		"https://www.interstorm.ru/about",
		"/blog",
		"https://www.interstorm.ru/",
	})
	if err != nil {
		t.Fatalf("page list: %v", err)
	}
	want := []string{
		"https://www.interstorm.ru/about",
		"https://interstorm.ru/blog",
		"https://www.interstorm.ru",
	}
	if len(pages) != len(want) {
		t.Fatalf("pages = %v, want %v", pages, want)
	}
	for i := range want {
		if pages[i] != want[i] {
			t.Fatalf("pages = %v, want %v", pages, want)
		}
	}

	// The alias is not a wildcard: a name that only ends with the site's own is a
	// different server, and the selection is refused as a whole.
	for _, bad := range []string{
		"https://interstorm.ru.evil.example/about",
		"https://www.interstorm.ru.evil.example/about",
		"https://www.evil.example/about",
	} {
		if _, err := importPageList(origin, []string{bad}); !errors.Is(err, sitedom.ErrImportPagesInvalid) {
			t.Errorf("importPageList(%q) = %v, want ErrImportPagesInvalid", bad, err)
		}
	}

	// Two spellings of one page are one page: the first spelling survives.
	both, err := importPageList(origin, []string{"/legal", "https://www.interstorm.ru/legal"})
	if err != nil {
		t.Fatalf("page list: %v", err)
	}
	if len(both) != 1 || both[0] != "https://interstorm.ru/legal" {
		t.Fatalf("pages = %v, want the single first spelling", both)
	}
}

// TestSourcePageURLKeepsTheWrittenHost pins the builder both the discovery walk
// and the selection share: origin scheme, written host, normalized path.
func TestSourcePageURLKeepsTheWrittenHost(t *testing.T) {
	origin := &url.URL{Scheme: "https", Host: "example.com"}
	cases := []struct {
		raw, p, want string
	}{
		{"https://www.example.com/sitemap-1.xml", "/sitemap-1.xml", "https://www.example.com/sitemap-1.xml"},
		{"https://example.com/a", "/a", "https://example.com/a"},
		{"/a", "/a", "https://example.com/a"},
		{"plain.html", "/plain.html", "https://example.com/plain.html"},
		// The other scheme is not kept: the origin's spelling is the one the user
		// asked the import to speak.
		{"http://www.example.com/a", "/a", "https://www.example.com/a"},
	}
	for _, c := range cases {
		if got := sourcePageURL(origin, c.raw, c.p); got != c.want {
			t.Errorf("sourcePageURL(%q, %q) = %q, want %q", c.raw, c.p, got, c.want)
		}
	}
}

// TestResolveOriginURLAcceptsTheAliasHost: the pictures of a www page are written
// with www, and refusing them there would leave the imported entry linking at
// the source instead of landing them in the library.
func TestResolveOriginURLAcceptsTheAliasHost(t *testing.T) {
	origin := &url.URL{Scheme: "https", Host: "example.com"}
	accepted := []struct {
		ref, want string
	}{
		{"https://www.example.com/i/logo.png", "https://www.example.com/i/logo.png"},
		{"https://example.com/i/logo.png", "https://example.com/i/logo.png"},
		{"/i/logo.png", "https://example.com/i/logo.png"},
		{"http://www.example.com/i/a.png", "https://www.example.com/i/a.png"},
	}
	for _, c := range accepted {
		got, ok := resolveOriginURL(origin, c.ref)
		if !ok || got != c.want {
			t.Errorf("resolveOriginURL(%q) = %q,%v, want %q,true", c.ref, got, ok, c.want)
		}
	}
	for _, ref := range []string{
		"https://cdn.example/i.png",
		"https://example.com.evil.example/i.png",
		"//cdn.example/i.png",
		"javascript:i.png",
		"data:image/png;base64,AAA",
	} {
		if got, ok := resolveOriginURL(origin, ref); ok {
			t.Errorf("resolveOriginURL(%q) = %q,true, want refused", ref, got)
		}
	}
}

// -------------------------------------------------------------------------
// The ledger
// -------------------------------------------------------------------------

func TestStartSiteImportRefusesWhatTheCallerCanFix(t *testing.T) {
	src := newImportSource(t)
	src.files["/about"] = "<h1>About</h1>"

	svc, repo, site := importReadyService(t, nil)
	for name, in := range map[string]sitedom.ImportSiteInput{
		"no source": {SourceURL: "", Pages: []string{src.URL + "/about"}},
		"no pages":  {SourceURL: src.URL, Pages: nil},
		"off-site":  {SourceURL: src.URL, Pages: []string{"https://other.example/about"}},
	} {
		if _, err := svc.StartSiteImport(context.Background(), site.ProjectID, site.ID, in); err == nil {
			t.Errorf("%s: expected a refusal", name)
		}
	}
	if len(repo.imports) != 0 {
		t.Fatalf("an invalid request must not queue work: %+v", repo.imports)
	}

	// A site that is still being built has no workspace to write into.
	site.Status = sitedom.StatusCreating
	if _, err := svc.StartSiteImport(context.Background(), site.ProjectID, site.ID, sitedom.ImportSiteInput{
		SourceURL: src.URL, Pages: []string{src.URL + "/about"},
	}); !errors.Is(err, sitedom.ErrSiteNotReady) {
		t.Fatalf("expected ErrSiteNotReady, got %v", err)
	}
}

// gatedEnvs is the content fake with a stop button: the pass parks on its first
// exec until the test lets it through, so a mid-flight ledger row is observable.
type gatedEnvs struct {
	inner   *fakeContentEnvs
	enter   chan struct{}
	unblock chan struct{}
	once    sync.Once
}

func (g *gatedEnvs) GetEnvironment(ctx context.Context, projectID, envID uuid.UUID) (*environmentdom.Environment, error) {
	return g.inner.GetEnvironment(ctx, projectID, envID)
}

func (g *gatedEnvs) StartEnvironment(ctx context.Context, projectID, envID uuid.UUID) (*environmentdom.Environment, error) {
	return g.inner.StartEnvironment(ctx, projectID, envID)
}

func (g *gatedEnvs) ListFolders(ctx context.Context, projectID, envID uuid.UUID, filter environmentdom.FolderFilter, cursorAfter *string, limit int) ([]*environmentdom.EnvironmentFolder, bool, int64, error) {
	return g.inner.ListFolders(ctx, projectID, envID, filter, cursorAfter, limit)
}

func (g *gatedEnvs) AddFolder(ctx context.Context, projectID, envID uuid.UUID, in environmentdom.AddFolderInput) (*environmentdom.EnvironmentFolder, error) {
	return g.inner.AddFolder(ctx, projectID, envID, in)
}

// The port-forward methods are not gated either: the import pass never publishes
// a port, and they only exist to satisfy siteEnvironmentAccess.
func (g *gatedEnvs) ListPortForwards(ctx context.Context, projectID, envID uuid.UUID, cursorAfter *string, limit int) ([]*environmentdom.EnvironmentPortForward, bool, int64, error) {
	return g.inner.ListPortForwards(ctx, projectID, envID, cursorAfter, limit)
}

func (g *gatedEnvs) AddPortForward(ctx context.Context, projectID, envID uuid.UUID, in environmentdom.AddPortForwardInput) (*environmentdom.EnvironmentPortForward, error) {
	return g.inner.AddPortForward(ctx, projectID, envID, in)
}

func (g *gatedEnvs) RestartEnvironment(ctx context.Context, projectID, envID uuid.UUID) (*environmentdom.Environment, error) {
	return g.inner.RestartEnvironment(ctx, projectID, envID)
}

func (g *gatedEnvs) ExecInEnvironment(ctx context.Context, projectID, envID uuid.UUID, cmd []string) (string, int, error) {
	g.once.Do(func() { close(g.enter) })
	select {
	case <-g.unblock:
	case <-ctx.Done():
		return "", 0, ctx.Err()
	}
	return g.inner.ExecInEnvironment(ctx, projectID, envID, cmd)
}

// CopyToEnvironment is not gated: the pass parks on its first exec, and a file
// upload is not the step any test here needs to hold still.
func (g *gatedEnvs) CopyToEnvironment(ctx context.Context, projectID, envID uuid.UUID, destPath string, tarStream io.Reader) error {
	return g.inner.CopyToEnvironment(ctx, projectID, envID, destPath, tarStream)
}

func TestStartSiteImportQueuesThePassAndGuardsTheSite(t *testing.T) {
	src := newImportSource(t)
	src.files["/about"] = "<html><body><h1>About</h1><p>Text.</p></body></html>"

	gated := &gatedEnvs{
		inner:   &fakeContentEnvs{env: runningEnv()},
		enter:   make(chan struct{}),
		unblock: make(chan struct{}),
	}
	svc, repo, site := importReadyService(t, gated)
	created, err := svc.StartSiteImport(context.Background(), site.ProjectID, site.ID, sitedom.ImportSiteInput{
		SourceURL: src.URL, Pages: []string{src.URL + "/about"},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	// The request answers with a row that is not yet worked on: the crawl and
	// the writing happen off the request path, because the API server's write
	// deadline is fifteen seconds and an import is minutes.
	if created.TotalCount != 1 || created.Collection != "" {
		t.Fatalf("queued row = %+v", created)
	}
	id := created.ID

	select {
	case <-gated.enter:
	case <-time.After(5 * time.Second):
		t.Fatal("the background pass never reached the workspace")
	}
	waitImportStatus(t, repo, id, sitedom.ImportStatusRunning)

	// Two passes of one site would write over each other's entries and race the
	// commit, so the second request is refused while the first works.
	if _, err := svc.StartSiteImport(context.Background(), site.ProjectID, site.ID, sitedom.ImportSiteInput{
		SourceURL: src.URL, Pages: []string{src.URL + "/about"},
	}); !errors.Is(err, sitedom.ErrImportInFlight) {
		t.Fatalf("expected ErrImportInFlight, got %v", err)
	}

	close(gated.unblock)
	waitImportStatus(t, repo, id, sitedom.ImportStatusSuccess, sitedom.ImportStatusFailed)
}

func TestGetSiteImportIsScopedToItsSite(t *testing.T) {
	svc, repo, site := importReadyService(t, nil)
	other := &sitedom.Site{
		ID: uuid.New(), ProjectID: site.ProjectID, Name: "Second", Slug: "second", Status: sitedom.StatusReady,
	}
	repo.sites[other.ID] = other
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: "https://example.com", Status: sitedom.ImportStatusSuccess}
	if err := repo.CreateSiteImport(context.Background(), imp); err != nil {
		t.Fatal(err)
	}

	got, err := svc.GetSiteImport(context.Background(), site.ProjectID, site.ID, imp.ID)
	if err != nil || got.SourceURL != imp.SourceURL {
		t.Fatalf("get = %+v, %v", got, err)
	}
	// Another site's row reads as missing, the same posture the deploys take.
	if _, err := svc.GetSiteImport(context.Background(), other.ProjectID, other.ID, imp.ID); !errors.Is(err, sitedom.ErrImportNotFound) {
		t.Fatalf("expected ErrImportNotFound, got %v", err)
	}
	if _, err := svc.GetSiteImport(context.Background(), site.ProjectID, site.ID, uuid.New()); !errors.Is(err, sitedom.ErrImportNotFound) {
		t.Fatalf("expected ErrImportNotFound, got %v", err)
	}
}

func TestListSiteImportsIsNewestFirst(t *testing.T) {
	svc, repo, site := importReadyService(t, nil)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 3; i++ {
		imp := &sitedom.SiteImport{
			ID: uuid.New(), SiteID: site.ID, SourceURL: fmt.Sprintf("https://old%d.example", i),
			Status: sitedom.ImportStatusSuccess, CreatedAt: base.Add(time.Duration(i) * time.Minute),
		}
		if err := repo.CreateSiteImport(context.Background(), imp); err != nil {
			t.Fatal(err)
		}
	}
	list, err := svc.ListSiteImports(context.Background(), site.ProjectID, site.ID, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].SourceURL != "https://old2.example" || list[1].SourceURL != "https://old1.example" {
		t.Fatalf("list = %+v", list)
	}
}

// waitImportStatus polls the ledger row until it carries one of the wanted
// statuses — the caller of a queued pass polls the same row for the same reason.
func waitImportStatus(t *testing.T, repo *fakeSiteRepo, id uuid.UUID, want ...string) sitedom.SiteImport {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, ok := repo.importSnapshot(id); ok {
			for _, status := range want {
				if got.Status == status {
					return got
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the import row never reached %v", want)
	return sitedom.SiteImport{}
}

// -------------------------------------------------------------------------
// The pass
// -------------------------------------------------------------------------

// importEnvs answers the content scripts the pass runs. The markers name the
// invocation, not the script's file name: every exec rewrites the whole scripts
// directory, so the bare names appear in all of them.
func importEnvs(dump string) *fakeContentEnvs {
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			nodeScript("dump.mjs"): func(string) (string, int, error) {
				return dump, 0, nil
			},
			nodeScript("images-write.mjs"): func(string) (string, int, error) {
				return `{"ok":true,"name":"logo.png","size":12}`, 0, nil
			},
			nodeScript("save.mjs"): func(string) (string, int, error) {
				return `{"ok":true}`, 0, nil
			},
		},
	}
}

// importDumpJSON reports one collection with the given schema and entries.
func importDumpJSON(collection, schema string, entryPaths ...string) string {
	out, _ := json.Marshal(map[string]any{"collections": []sitedom.ContentCollection{{
		Name: collection, Schema: json.RawMessage(schema), EntryPaths: entryPaths,
	}}})
	return string(out)
}

const importTitleSchema = `{"type":"object","properties":{"title":{"type":"string"}},"required":["title"]}`

func (s *importSource) serveAbout() {
	s.files["/robots.txt"] = "User-agent: *\n"
	s.files["/logo.png"] = "a picture, as far as the library cares"
	s.files["/about"] = `<html><head><title>About us</title></head><body>
		<h1>About the company</h1>
		<p>We build small tools for teams that ship every week.</p>
		<img src="/logo.png" alt="Logo">
		<img src="https://cdn.example/tracker.png" alt="Pixel">
		<ul><li>Founded 2019</li><li>Remote first</li></ul>
	</body></html>`
}

func TestExecuteImportWritesOneEntryPerPage(t *testing.T) {
	src := newImportSource(t)
	src.serveAbout()
	envs := importEnvs(importDumpJSON("posts", importTitleSchema, "src/content/posts/first.json"))
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"}); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if imp.Collection != "posts" {
		t.Errorf("collection = %q", imp.Collection)
	}
	if imp.ImportedCount != 1 || len(imp.Pages) != 1 {
		t.Fatalf("imported = %d over %d pages", imp.ImportedCount, len(imp.Pages))
	}
	page := imp.Pages[0]
	if page.EntryPath != "about.md" || page.Title != "About us" || page.Images != 1 {
		t.Fatalf("report = %+v", page)
	}
	if page.Blocks < 4 {
		t.Errorf("blocks = %d, want the page's headings, text, picture and list", page.Blocks)
	}
	// What could not be downloaded stays an honest remote link, reported.
	if !strings.Contains(page.Warning, "remote") {
		t.Errorf("warning = %q, want the remote picture noted", page.Warning)
	}
	if page.Error != "" {
		t.Errorf("error = %q", page.Error)
	}

	// The picture travelled into the library, and the entry was written once.
	if got := execCount(envs, nodeScript("images-write.mjs")); got != 1 {
		t.Errorf("image writes = %d, want the same-origin picture only", got)
	}
	saves := execCount(envs, nodeScript("save.mjs"))
	if saves != 1 {
		t.Fatalf("saves = %d, want one entry", saves)
	}
	// The body is too big for one exec argument, so it travels as a staged
	// file and save.mjs reads it from there.
	if body := lastExec(envs, nodeScript("save.mjs")); !strings.Contains(body, "@"+importBodyStaging) {
		t.Errorf("save invocation does not read the staged body:\n%s", body)
	}
	// No repository is linked: the pass must not try to push.
	if got := execCount(envs, "git push"); got != 0 {
		t.Errorf("git pushes = %d, want none without a repository", got)
	}
}

// TestExecuteImportStagesPayloadsAsUploads pins the transport a page needs: the
// markdown body and the picture each land as one uploaded file, and no exec argument
// carries page prose — which is what made a long article take dozens of round trips.
func TestExecuteImportStagesPayloadsAsUploads(t *testing.T) {
	src := newImportSource(t)
	src.serveAbout()
	envs := importEnvs(importDumpJSON("posts", importTitleSchema, "src/content/posts/first.json"))
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"}); err != nil {
		t.Fatalf("pass: %v", err)
	}
	copies := envs.copySnapshot()
	// Two files travel: the page's body and the picture's base64 staging file.
	if len(copies) != 2 {
		t.Fatalf("uploads = %d, want 2: %s", len(copies), copySummary(copies))
	}
	var body []byte
	for _, c := range copies {
		if c.dest != envScratchDir {
			t.Fatalf("upload destination = %q, want %q: %s", c.dest, envScratchDir, copySummary(copies))
		}
		if b, ok := c.files[importBodyStagingName]; ok {
			body = b
		}
	}
	if body == nil {
		t.Fatalf("the page body never landed as %s: %s", importBodyStagingName, copySummary(copies))
	}
	// Prose is uploaded as itself — no base64 layer, no decode exec.
	if !strings.Contains(string(body), "About the company") {
		t.Fatalf("staged body = %q", body)
	}
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "About the company") {
			t.Fatalf("page prose rode an exec argument: %q", script)
		}
	}
}

// An import appends to the starter's content; it never replaces a file the user
// can already edit.
func TestExecuteImportNeverOverwritesStarterEntries(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\n"
	src.files["/hello"] = "<html><body><h1>Hello</h1><p>There.</p></body></html>"
	envs := importEnvs(importDumpJSON("posts", importTitleSchema, "src/content/posts/hello.md"))
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/hello"}); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if got := imp.Pages[0].EntryPath; got != "hello-2.md" {
		t.Fatalf("entry = %q, want the collision to be resolved", got)
	}
}

// One unreadable page of a forty-page selection is a line in the report, not a
// failed import — the other pages still land.
func TestExecuteImportReportsUnreadablePages(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\n"
	src.files["/post"] = "<html><body><h1>Post</h1><p>Body.</p></body></html>"
	envs := importEnvs(importDumpJSON("posts", importTitleSchema))
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	pages := []string{src.URL + "/gone", src.URL + "/post"}
	if err := svc.executeImport(context.Background(), site, imp, pages); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if imp.ImportedCount != 1 || len(imp.Pages) != 2 {
		t.Fatalf("counts = %d over %d pages", imp.ImportedCount, len(imp.Pages))
	}
	if imp.Pages[0].Error == "" {
		t.Errorf("the dead page must be reported: %+v", imp.Pages[0])
	}
	if imp.Pages[1].EntryPath != "post.md" {
		t.Errorf("the live page did not land: %+v", imp.Pages[1])
	}
}

// The source's rules are re-read when the pass runs: a selection made an hour
// ago cannot smuggle a page the site has since closed off.
func TestExecuteImportRefusesAClosedSource(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\nDisallow: /\n"
	src.files["/about"] = "<html><body><h1>About</h1></body></html>"
	envs := importEnvs(importDumpJSON("posts", importTitleSchema))
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"})
	if !errors.Is(err, sitedom.ErrImportBlockedByRobots) {
		t.Fatalf("expected ErrImportBlockedByRobots, got %v", err)
	}
	if got := execCount(envs, nodeScript("save.mjs")); got != 0 {
		t.Fatalf("writes = %d, nothing may be written for a refused crawl", got)
	}
}

// A collection the site does not have is the caller's mistake, and a site whose
// workspace is unreachable fails the row rather than pretending.
func TestExecuteImportRefusesUnknownCollection(t *testing.T) {
	src := newImportSource(t)
	src.serveAbout()
	svc, _, site := importReadyService(t, importEnvs(importDumpJSON("posts", importTitleSchema)))
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Collection: "news", Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"}); !errors.Is(err, sitedom.ErrContentCollectionNotFound) {
		t.Fatalf("expected ErrContentCollectionNotFound, got %v", err)
	}
}

func TestExecuteImportNeedsAWorkspace(t *testing.T) {
	src := newImportSource(t)
	src.serveAbout()
	svc, _, site := importReadyService(t, nil) // no environment access wired
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"}); !errors.Is(err, sitedom.ErrContentExecFailed) {
		t.Fatalf("expected ErrContentExecFailed, got %v", err)
	}
}

// Nothing importable at all is a failed row, and the row says why — the wizard
// shows that instead of a silent empty content list.
func TestRunImportPassEndsTheRow(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\n"
	envs := importEnvs(importDumpJSON("posts", importTitleSchema))
	svc, repo, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{
		ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL,
		Status: sitedom.ImportStatusPending, TotalCount: 1,
	}
	if err := repo.CreateSiteImport(context.Background(), imp); err != nil {
		t.Fatal(err)
	}
	svc.runImportPass(context.Background(), site, imp, []string{src.URL + "/gone"})

	got, ok := repo.importSnapshot(imp.ID)
	if !ok {
		t.Fatal("the row vanished")
	}
	if got.Status != sitedom.ImportStatusFailed || got.ErrorMessage == nil {
		t.Fatalf("row = %+v, want a terminal failure with a reason", got)
	}
	if got.ImportedCount != 0 {
		t.Fatalf("imported = %d, want none", got.ImportedCount)
	}
}

func TestRunImportPassMarksSuccess(t *testing.T) {
	src := newImportSource(t)
	src.serveAbout()
	envs := importEnvs(importDumpJSON("posts", importTitleSchema))
	svc, repo, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{
		ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL,
		Status: sitedom.ImportStatusPending, TotalCount: 1,
	}
	if err := repo.CreateSiteImport(context.Background(), imp); err != nil {
		t.Fatal(err)
	}
	svc.runImportPass(context.Background(), site, imp, []string{src.URL + "/about"})

	got, ok := repo.importSnapshot(imp.ID)
	if !ok || got.Status != sitedom.ImportStatusSuccess || got.ImportedCount != 1 || got.ErrorMessage != nil {
		t.Fatalf("row = %+v, %v", got, ok)
	}
}

// -------------------------------------------------------------------------
// The render inside the pass (slice D)
// -------------------------------------------------------------------------

// renderAnswer is render.mjs's 'capture' reply for one page of src, written with
// the test source's own addresses so the pass applies its same-origin rules to it
// exactly as it does to a real site.
func renderAnswer(t *testing.T, src *importSource, html string, images []string) string {
	t.Helper()
	res := []map[string]any{}
	for _, img := range images {
		res = append(res, map[string]any{
			"url": img, "kind": "image", "status": 200, "sameOrigin": true, "dynamic": true,
		})
	}
	out, err := json.Marshal(map[string]any{
		"ok": true, "html": html, "finalUrl": src.URL + "/about", "status": 200,
		"resources": res,
	})
	if err != nil {
		t.Fatalf("render fixture: %v", err)
	}
	return string(out)
}

// renderedEnvs is the pass's script fake with a working browser underneath it.
func renderedEnvs(t *testing.T, dump string, src *importSource, html string, images []string) *fakeContentEnvs {
	t.Helper()
	envs := importEnvs(dump)
	envs.responses[nodeScript("render.mjs")] = func(string) (string, int, error) {
		return renderAnswer(t, src, html, images), 0, nil
	}
	return envs
}

// stagedImportBody is the markdown the pass uploaded for save.mjs to read — the
// only way a test sees the entry's body, since prose never rides an argument.
func stagedImportBody(t *testing.T, envs *fakeContentEnvs) string {
	t.Helper()
	for _, c := range envs.copySnapshot() {
		if b, ok := c.files[importBodyStagingName]; ok {
			return string(b)
		}
	}
	t.Fatalf("no staged body among the uploads")
	return ""
}

// Decision D3: the browser reads every selected page, once each, and what it
// saw is recorded on the page's ledger row.
func TestExecuteImportRendersEverySelectedPage(t *testing.T) {
	src := newImportSource(t)
	prose := strings.Repeat("We build small tools for teams that ship every week and keep the docs beside the code. ", 4)
	src.files["/robots.txt"] = "User-agent: *\n"
	src.files["/about"] = `<html><head><title>About us</title></head><body>` +
		`<h1>About the company</h1><p>` + prose + `</p><ul><li>Founded 2019</li></ul></body></html>`
	envs := renderedEnvs(t, importDumpJSON("posts", importTitleSchema), src,
		strings.Replace(src.files["/about"], "</body>", "<p>And this the app added.</p></body>", 1), nil)
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"}); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if got := execCount(envs, nodeScript("render.mjs")+" 'capture'"); got != 1 {
		t.Fatalf("captures = %d, want one per page", got)
	}
	page := imp.Pages[0]
	if !page.Rendered {
		t.Errorf("the page must be marked as rendered: %+v", page)
	}
	if page.Report == nil || page.Report.RenderFailed || !page.Report.Rendered {
		t.Fatalf("report = %+v, want the render recorded without a failure", page.Report)
	}
	// A page the source served complete stays a server page: the render agrees
	// with the static read, and that is the answer, not a shell.
	if page.Report.Mode != "server" {
		t.Errorf("mode = %q, want server", page.Report.Mode)
	}
	// The rendered DOM is what the entry is written from, whatever the mode — the
	// prose only the browser saw belongs to the page.
	if body := stagedImportBody(t, envs); !strings.Contains(body, "And this the app added.") {
		t.Errorf("the entry ignores the rendered DOM:\n%s", body)
	}
}

// The render is an improvement, never a requirement: without a browser the pass
// imports what the static read gave and says so on the row.
func TestExecuteImportDegradesWhenTheRenderFails(t *testing.T) {
	src := newImportSource(t)
	src.serveAbout()
	envs := importEnvs(importDumpJSON("posts", importTitleSchema)) // render answers nothing
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"}); err != nil {
		t.Fatalf("pass: %v", err)
	}
	page := imp.Pages[0]
	if page.Error != "" || page.EntryPath != "about.md" || page.Images != 1 {
		t.Fatalf("the static read must still land an entry: %+v", page)
	}
	if page.Rendered {
		t.Errorf("rendered = true for a page no browser read")
	}
	if page.Report == nil || !page.Report.RenderFailed || page.Report.RenderError == "" {
		t.Fatalf("report = %+v, want the missing render named", page.Report)
	}
	if page.Report.Mode != "server" {
		t.Errorf("mode = %q", page.Report.Mode)
	}
}

// Decision D1: for a page that only exists after its JavaScript ran, the entry is
// written from the rendered DOM, and the pictures the browser downloaded but the
// markup never named land in the page's own library folder.
func TestExecuteImportWritesTheEntryFromTheRenderedDOM(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\n"
	src.files["/about"] = `<html><head><title>About us</title></head><body>` +
		`<div id="root"></div><script src="/app.js"></script></body></html>`
	src.files["/img/hero.png"] = "a picture, as far as the library cares"
	html := `<html><head><title>About us (rendered)</title></head><body>` +
		`<h1>About the company</h1><p>We build small tools for teams that ship every week.</p>` +
		`<ul><li>Founded 2019</li><li>Remote first</li></ul>` +
		`<img alt="Hero"><script src="/app.js"></script></body></html>`
	envs := renderedEnvs(t, importDumpJSON("posts", importTitleSchema), src, html,
		[]string{src.URL + "/img/hero.png"})
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"}); err != nil {
		t.Fatalf("pass: %v", err)
	}
	page := imp.Pages[0]
	if page.Error != "" {
		t.Fatalf("page error = %q", page.Error)
	}
	if page.Title != "About us (rendered)" {
		t.Errorf("title = %q, want the one the rendered document carries", page.Title)
	}
	if page.Report == nil || page.Report.Mode != "client" {
		t.Fatalf("report = %+v, want the client branch named", page.Report)
	}
	if page.Images != 1 {
		t.Fatalf("images = %d, want the manifest's picture", page.Images)
	}
	body := stagedImportBody(t, envs)
	if !strings.Contains(body, "About the company") || !strings.Contains(body, "Founded 2019") {
		t.Errorf("the body was not built from the rendered DOM:\n%s", body)
	}
	// The picture belongs to this page (slice C): it lands under its own folder.
	if !strings.Contains(body, "/images/pages/about/") {
		t.Errorf("the manifest picture did not reach the page's folder:\n%s", body)
	}
	if got := lastExec(envs, nodeScript("images-write.mjs")); !strings.Contains(got, "about") {
		t.Errorf("images-write invocation = %q, want the page folder argument", got)
	}
}

// A picture the markup named and the browser saw is one file, not two: the
// manifest only adds what the extractor could not.
func TestAppendRenderedImagesAddsOnlyWhatTheMarkupMissed(t *testing.T) {
	origin, err := url.Parse("https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	blocks := []webfetch.Block{
		{Kind: webfetch.BlockHeading, Text: "Hero"},
		{Kind: webfetch.BlockImage, Src: "/img/hero.png"},
		{Kind: webfetch.BlockImage, Src: "https://cdn.other.example/pixel.png"},
	}
	manifest := []string{
		"https://example.com/img/hero.png",      // already referenced
		"https://example.com/img/gallery-2.png", // the browser's alone
		"https://other.example/img/other.png",   // not the source's
	}
	got := appendRenderedImages(origin, blocks, manifest)
	if len(got) != 4 {
		t.Fatalf("blocks = %+v, want exactly one added", got)
	}
	last := got[3]
	if last.Kind != webfetch.BlockImage || last.Src != "https://example.com/img/gallery-2.png" {
		t.Errorf("appended block = %+v", last)
	}
	if len(appendRenderedImages(origin, blocks, nil)) != 3 {
		t.Error("a page without a manifest must keep its blocks untouched")
	}
}

// -------------------------------------------------------------------------
// Exec recording helpers
// -------------------------------------------------------------------------

// nodeScript names the command line that runs one content script. The marker is
// the invocation, not the file name: every exec rewrites the whole scripts
// directory, so the bare name appears in all of them and the fake answers by
// first match.
func nodeScript(name string) string {
	return "node " + contentScriptsDir + "/" + name
}

// execCount counts the recorded invocations whose command line carries marker.
func execCount(f *fakeContentEnvs, marker string) int {
	n := 0
	for _, script := range f.execs {
		if strings.Contains(script, marker) {
			n++
		}
	}
	return n
}

// lastExec is the command line of the last invocation carrying marker.
func lastExec(f *fakeContentEnvs, marker string) string {
	last := ""
	for _, script := range f.execs {
		if strings.Contains(script, marker) {
			last = script
		}
	}
	return last
}
