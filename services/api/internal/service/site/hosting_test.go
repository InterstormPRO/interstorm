package sitesvc

// The Interstorm hosting half of the suite (growth plan slice F, variant A, and
// the F3 connect-domain wizard): a site answers on {slug}.<base domain> with no
// configuration of its own, keeps that address when it gains a domain of its
// own, and the gateway entry follows the pair — without being reloaded for a
// config it already has.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	caddyplatform "github.com/InterstormPRO/interstorm/services/api/internal/platform/caddy"
)

// fakeCaddyAdmin records the server entries the service pushes to the
// gateway — the test double for *caddyplatform.Client.
type fakeCaddyAdmin struct {
	upserts     []caddyplatform.SiteServer
	removals    []string
	previews    []caddyplatform.PreviewRoute
	previewsOut []string
	err         error
}

func (f *fakeCaddyAdmin) UpsertSiteServer(_ context.Context, srv caddyplatform.SiteServer) error {
	f.upserts = append(f.upserts, srv)
	return f.err
}

func (f *fakeCaddyAdmin) RemoveSiteServer(_ context.Context, key string) error {
	f.removals = append(f.removals, key)
	return nil
}

func (f *fakeCaddyAdmin) UpsertPreviewRoute(_ context.Context, route caddyplatform.PreviewRoute) error {
	f.previews = append(f.previews, route)
	return f.err
}

func (f *fakeCaddyAdmin) RemovePreviewRoute(_ context.Context, key string) error {
	f.previewsOut = append(f.previewsOut, key)
	return nil
}

// distArchive builds a real gzip tarball in the shape the build script
// emits: a top-level dist/ with two files.
func distArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := map[string]string{
		"dist/index.html":       "<html>home</html>",
		"dist/about/index.html": "<html>about</html>",
	}
	for name, content := range files {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// publishedDist puts a site's published tree on the hosting volume without a
// build — the state the gateway entry and the advertised address depend on.
func publishedDist(t *testing.T, hostingDir, slug string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(hostingDir, "dist", slug), 0o755); err != nil {
		t.Fatal(err)
	}
}

// reachesEveryHost makes every hostname resolve to ip — the propagated-DNS
// world the wizard reports as connected.
func reachesEveryHost(svc *Service, ip string) {
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return []string{ip}, nil }
}

// -------------------------------------------------------------------------
// Connect-domain wizard status (slice F3)
// -------------------------------------------------------------------------

func TestGetSiteDomainStatusApexDomain(t *testing.T) {
	admin := &fakeCaddyAdmin{}
	hostingDir := t.TempDir()
	svc, repo, site := interstormReadySite(t, hostingDir, admin)
	publishedDist(t, hostingDir, site.Slug)
	svc = svc.WithPublicIP("203.0.113.10")
	domain := "example.org"
	site.Domain = &domain
	reachesEveryHost(svc, "203.0.113.10")
	var probed string
	svc.tlsProbe = func(_ context.Context, host string) bool {
		probed = host
		return true
	}

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if st.PlatformHost != "landing.example.com" || st.CustomDomain != "example.org" {
		t.Fatalf("hosts wrong: %+v", st)
	}
	if st.HostingMode != sitedom.HostingModeInterstorm {
		t.Fatalf("mode wrong: %+v", st)
	}
	// The probe follows the site's own domain — the address the user cares about.
	if probed != "example.org" {
		t.Fatalf("probed host = %q, want example.org", probed)
	}
	if len(st.InstanceIPs) != 1 || st.InstanceIPs[0] != "203.0.113.10" {
		t.Fatalf("instance ips = %v", st.InstanceIPs)
	}
	// An apex takes address records only: a CNAME is forbidden there.
	if len(st.Records) != 1 || st.Records[0].Name != "@" || st.Records[0].Type != "A" ||
		st.Records[0].Value != "203.0.113.10" || st.Records[0].TTL != 300 {
		t.Fatalf("dns records wrong: %+v", st.Records)
	}
	if !st.ResolvesToInstance || !st.DomainConnected || st.AwaitsDNS {
		t.Fatalf("a propagated apex must read as connected: %+v", st)
	}
	if !st.Certificate.Issued {
		t.Fatal("certificate not reported as issued")
	}
	// The advertised address moves to the prettier name, both hosts stay served.
	stored := repo.sites[site.ID]
	if stored.PublicURL == nil || *stored.PublicURL != "https://example.org" {
		t.Fatalf("public url = %v, want the custom domain", stored.PublicURL)
	}
	if len(admin.upserts) != 1 || len(admin.upserts[0].Listen) != 2 {
		t.Fatalf("gateway must serve both addresses: %+v", admin.upserts)
	}
}

func TestGetSiteDomainStatusSubdomainPrefersCNAME(t *testing.T) {
	admin := &fakeCaddyAdmin{}
	svc, repo, site := interstormReadySite(t, t.TempDir(), admin)
	svc = svc.WithPublicIP("203.0.113.10")
	domain := "www.example.org"
	site.Domain = &domain
	// A failed lookup is best effort — it reads as "nothing resolves yet".
	svc.dnsLookup = func(context.Context, string) ([]string, error) {
		return nil, errors.New("no such host")
	}
	svc.tlsProbe = func(context.Context, string) bool { return false }

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if st.DomainConnected || !st.AwaitsDNS {
		t.Fatalf("an unresolved domain must await dns: %+v", st)
	}
	if len(st.ResolvedIPs) != 0 {
		t.Fatalf("resolved ips = %v, want empty on a failed lookup", st.ResolvedIPs)
	}
	// A subdomain gets the CNAME first — it survives the instance changing IP —
	// with the address records beside it for providers that refuse a CNAME.
	if len(st.Records) != 2 || st.Records[0].Type != "CNAME" ||
		st.Records[0].Name != "www.example.org" || st.Records[0].Value != "landing.example.com" {
		t.Fatalf("cname record wrong: %+v", st.Records)
	}
	if st.Records[1].Type != "A" || st.Records[1].Name != "www.example.org" || st.Records[1].Value != "203.0.113.10" {
		t.Fatalf("fallback record wrong: %+v", st.Records)
	}
	// Nothing has been published, so the site has no address to advertise yet.
	if repo.sites[site.ID].PublicURL != nil {
		t.Fatalf("public url = %v, want none before the first publish", *repo.sites[site.ID].PublicURL)
	}
	// And an empty dist is never handed to the gateway.
	if len(admin.upserts) != 0 {
		t.Fatalf("gateway entries = %+v, want none without a published dist", admin.upserts)
	}
}

func TestGetSiteDomainStatusConnectedByCertificateAlone(t *testing.T) {
	hostingDir := t.TempDir()
	svc, repo, site := interstormReadySite(t, hostingDir, &fakeCaddyAdmin{})
	publishedDist(t, hostingDir, site.Slug)
	svc = svc.WithPublicIP("203.0.113.10")
	domain := "shop.example.org"
	site.Domain = &domain
	// A proxied record (CDN) never matches the instance's address, yet the
	// handshake proves the site is being served here.
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return []string{"198.51.100.9"}, nil }
	svc.tlsProbe = func(context.Context, string) bool { return true }

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if st.ResolvesToInstance {
		t.Fatal("a foreign address must not read as the instance")
	}
	if !st.DomainConnected || st.AwaitsDNS {
		t.Fatalf("a certificate proves the domain is connected: %+v", st)
	}
	if repo.sites[site.ID].PublicURL == nil || *repo.sites[site.ID].PublicURL != "https://shop.example.org" {
		t.Fatalf("public url = %v, want the connected domain", *repo.sites[site.ID].PublicURL)
	}
}

func TestGetSiteDomainStatusWithoutCustomDomain(t *testing.T) {
	svc, repo, site := interstormReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	svc = svc.WithPublicIP("203.0.113.10")
	reachesEveryHost(svc, "203.0.113.10")
	svc.tlsProbe = func(context.Context, string) bool { return false }

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if st.PlatformHost != "landing.example.com" || st.CustomDomain != "" {
		t.Fatalf("hosts wrong: %+v", st)
	}
	// The platform address is the instance's own domain: wildcard DNS covers it,
	// so the wizard asks for no records and reports no wait.
	if len(st.Records) != 0 {
		t.Fatalf("records = %+v, want none for the platform address", st.Records)
	}
	if st.AwaitsDNS || st.DomainConnected {
		t.Fatalf("nothing is being connected here: %+v", st)
	}
	if repo.sites[site.ID].PublicURL != nil {
		t.Fatalf("public url = %v, want none before the first publish", *repo.sites[site.ID].PublicURL)
	}
}

func TestGetSiteDomainStatusDomainUnderBaseDomainNeedsNoRecords(t *testing.T) {
	hostingDir := t.TempDir()
	svc, repo, site := interstormReadySite(t, hostingDir, &fakeCaddyAdmin{})
	publishedDist(t, hostingDir, site.Slug)
	svc = svc.WithPublicIP("203.0.113.10")
	domain := "shop.example.com"
	site.Domain = &domain
	reachesEveryHost(svc, "203.0.113.10")
	svc.tlsProbe = func(context.Context, string) bool { return true }

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if len(st.Records) != 0 {
		t.Fatalf("records = %+v, want none under the instance's own domain", st.Records)
	}
	if !st.DomainConnected {
		t.Fatalf("a name under the base domain reaches the instance: %+v", st)
	}
	if got := *repo.sites[site.ID].PublicURL; got != "https://shop.example.com" {
		t.Fatalf("public url = %q", got)
	}
}

func TestGetSiteDomainStatusDerivesInstanceIPFromBaseDomain(t *testing.T) {
	// No INTERSTORM_SITES_PUBLIC_IP: the base domain's own addresses stand in,
	// so the wizard still carries a value the operator never configured.
	svc, _, site := interstormReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	var looked []string
	svc.dnsLookup = func(_ context.Context, host string) ([]string, error) {
		looked = append(looked, host)
		return []string{"198.51.100.7"}, nil
	}
	svc.tlsProbe = func(context.Context, string) bool { return false }
	domain := "example.org"
	site.Domain = &domain

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if len(st.InstanceIPs) != 1 || st.InstanceIPs[0] != "198.51.100.7" {
		t.Fatalf("instance ips = %v, want the base domain's address", st.InstanceIPs)
	}
	if len(st.Records) != 1 || st.Records[0].Value != "198.51.100.7" {
		t.Fatalf("records = %+v, want an apex record for the derived address", st.Records)
	}
	if !st.DomainConnected || st.AwaitsDNS {
		t.Fatalf("the derived address still proves the site is here: %+v", st)
	}
	if !strings.Contains(strings.Join(looked, ","), "example.com") {
		t.Fatalf("lookups = %v, want the base domain among them", looked)
	}
}

func TestGetSiteDomainStatusWithoutAnyKnownAddress(t *testing.T) {
	// Nothing configured and nothing resolvable: the status is still readable,
	// it just cannot tell the user where to point DNS.
	svc, _, site := interstormReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return nil, errors.New("no such host") }
	svc.tlsProbe = func(context.Context, string) bool { return false }
	domain := "example.org"
	site.Domain = &domain

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if len(st.InstanceIPs) != 0 || len(st.Records) != 0 {
		t.Fatalf("without an address there is nothing to point at: %+v", st)
	}
	if st.DomainConnected || !st.AwaitsDNS {
		t.Fatalf("an unknown instance address can never be reached: %+v", st)
	}
}

func TestGetSiteDomainStatusExternalRefused(t *testing.T) {
	svc, _, site := interstormReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	site.HostingMode = sitedom.HostingModeExternal

	if _, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID); !errors.Is(err, sitedom.ErrSiteDomainConnectUnsupported) {
		t.Fatalf("external site err = %v, want unsupported", err)
	}
}

func TestGetSiteDomainStatusHostingUnavailable(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Name: "X", Slug: "x", Status: sitedom.StatusReady, HostingMode: sitedom.HostingModeInterstorm}
	repo.sites[site.ID] = site
	svc := New(repo, nil)

	if _, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID); !errors.Is(err, sitedom.ErrSiteHostingUnavailable) {
		t.Fatalf("unconfigured hosting err = %v, want unavailable", err)
	}
}

func TestBuildDNSRecords(t *testing.T) {
	svc, _, _ := interstormReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	platform := "landing.example.com"

	if recs := svc.buildDNSRecords(platform, "", []string{"203.0.113.10"}); recs != nil {
		t.Fatalf("no custom domain must yield no records: %+v", recs)
	}
	if recs := svc.buildDNSRecords(platform, "shop.example.com", []string{"203.0.113.10"}); recs != nil {
		t.Fatalf("a name under the base domain is already covered: %+v", recs)
	}
	// Without a known address an apex has nothing to offer; a subdomain still
	// gets its CNAME, which names a host rather than an address.
	if recs := svc.buildDNSRecords(platform, "example.org", nil); recs != nil {
		t.Fatalf("apex without an address must yield no records: %+v", recs)
	}
	if recs := svc.buildDNSRecords(platform, "www.example.org", nil); len(recs) != 1 || recs[0].Type != "CNAME" {
		t.Fatalf("cname must not depend on a known address: %+v", recs)
	}
	v4 := svc.buildDNSRecords(platform, "example.org", []string{"203.0.113.10"})
	if len(v4) != 1 || v4[0].Name != "@" || v4[0].Type != "A" || v4[0].TTL != 300 {
		t.Fatalf("ipv4 apex record wrong: %+v", v4)
	}
	v6 := svc.buildDNSRecords(platform, "example.org", []string{"2001:db8::1"})
	if len(v6) != 1 || v6[0].Name != "@" || v6[0].Type != "AAAA" {
		t.Fatalf("ipv6 apex record wrong: %+v", v6)
	}
	// Both families, one record each, and never a duplicate of the same address.
	both := svc.buildDNSRecords(platform, "example.org", []string{"203.0.113.10", "2001:db8::1", "203.0.113.10", "not-an-ip"})
	if len(both) != 2 || both[0].Type != "A" || both[1].Type != "AAAA" {
		t.Fatalf("dual-stack records wrong: %+v", both)
	}
	// A subdomain carries the CNAME and then the address records as fallback,
	// each named in the full copy-and-paste shape DNS panels accept.
	sub := svc.buildDNSRecords(platform, "www.example.org", []string{"203.0.113.10"})
	if len(sub) != 2 || sub[0].Type != "CNAME" || sub[1].Type != "A" || sub[1].Name != "www.example.org" {
		t.Fatalf("subdomain records wrong: %+v", sub)
	}
}

func TestDefaultTLSProbeUnreachable(t *testing.T) {
	// A host that does not resolve can never complete a handshake — the
	// probe must report false instead of hanging or panicking.
	if defaultTLSProbe(context.Background(), "nonexistent-domain.invalid") {
		t.Fatal("unreachable host reported as issued")
	}
}

// -------------------------------------------------------------------------
// Gateway entry lifecycle
// -------------------------------------------------------------------------

// A domain saved after the publish is served without waiting for the next
// build, and a site handed over to its own server leaves the instance's
// config entirely.
func TestUpdateSiteHostingMovesGatewayEntry(t *testing.T) {
	admin := &fakeCaddyAdmin{}
	hostingDir := t.TempDir()
	svc, repo, site := interstormReadySite(t, hostingDir, admin)
	publishedDist(t, hostingDir, site.Slug)
	svc = svc.WithPublicIP("203.0.113.10")
	reachesEveryHost(svc, "203.0.113.10")
	svc.tlsProbe = func(context.Context, string) bool { return true }

	domain := "www.example.org"
	domainPtr := &domain
	if _, err := svc.UpdateSiteHosting(context.Background(), site.ProjectID, site.ID, sitedom.UpdateSiteHostingInput{
		Domain: &domainPtr,
	}); err != nil {
		t.Fatalf("UpdateSiteHosting domain: %v", err)
	}
	if len(admin.upserts) != 1 {
		t.Fatalf("upserts = %d, want the saved domain to reach the gateway at once", len(admin.upserts))
	}
	want := []string{"landing.example.com", "www.example.org"}
	if got := admin.upserts[0].Listen; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("listen = %v, want the platform host beside the domain", got)
	}
	if stored := repo.sites[site.ID]; stored.PublicURL == nil || *stored.PublicURL != "https://www.example.org" {
		t.Fatalf("public url = %v, want the connected domain", stored.PublicURL)
	}

	// Clearing the domain retires the address and moves the advertised URL back.
	var clearDomain *string
	if _, err := svc.UpdateSiteHosting(context.Background(), site.ProjectID, site.ID, sitedom.UpdateSiteHostingInput{
		Domain: &clearDomain,
	}); err != nil {
		t.Fatalf("UpdateSiteHosting clear: %v", err)
	}
	if len(admin.upserts) != 2 {
		t.Fatalf("upserts = %d, want the platform host alone again", len(admin.upserts))
	}
	if got := admin.upserts[1].Listen; len(got) != 1 || got[0] != "landing.example.com" {
		t.Fatalf("listen = %v, want only the platform host", got)
	}
	if stored := repo.sites[site.ID]; stored.PublicURL == nil || *stored.PublicURL != "https://landing.example.com" {
		t.Fatalf("public url = %v, want the platform host back", stored.PublicURL)
	}

	// External hosting means the instance serves nothing under this site's name.
	mode := sitedom.HostingModeExternal
	if _, err := svc.UpdateSiteHosting(context.Background(), site.ProjectID, site.ID, sitedom.UpdateSiteHostingInput{
		HostingMode: &mode,
	}); err != nil {
		t.Fatalf("UpdateSiteHosting external: %v", err)
	}
	if len(admin.removals) != 1 || admin.removals[0] != caddyplatform.KeyPrefix+site.ID.String() {
		t.Fatalf("removals = %v, want the site's entry dropped", admin.removals)
	}
}

// The wizard polls, so an unchanged host set must never push the gateway a
// second time — a Caddy /load is a reload, not a patch.
func TestReconcileSiteServerIsIdempotent(t *testing.T) {
	admin := &fakeCaddyAdmin{}
	hostingDir := t.TempDir()
	svc, _, site := interstormReadySite(t, hostingDir, admin)
	publishedDist(t, hostingDir, site.Slug)
	svc = svc.WithPublicIP("203.0.113.10")
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return nil, nil }
	svc.tlsProbe = func(context.Context, string) bool { return false }

	for i := 0; i < 3; i++ {
		if _, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID); err != nil {
			t.Fatalf("GetSiteDomainStatus: %v", err)
		}
	}
	if len(admin.upserts) != 1 {
		t.Fatalf("upserts = %d, want one for an unchanged host set", len(admin.upserts))
	}
}

func TestDeleteSiteRemovesGatewayEntry(t *testing.T) {
	admin := &fakeCaddyAdmin{}
	hostingDir := t.TempDir()
	svc, _, site := interstormReadySite(t, hostingDir, admin)
	publishedDist(t, hostingDir, site.Slug)
	svc = svc.WithPublicIP("203.0.113.10")
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return nil, nil }
	svc.tlsProbe = func(context.Context, string) bool { return false }

	if _, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if err := svc.DeleteSite(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	if len(admin.removals) != 1 || admin.removals[0] != caddyplatform.KeyPrefix+site.ID.String() {
		t.Fatalf("removals = %v, want a deleted site to stop being served", admin.removals)
	}
}

// -------------------------------------------------------------------------
// Publish pass
// -------------------------------------------------------------------------

// interstormReadySite is a ready site in 'interstorm' mode with the hosting collaborators
// wired — the shape an Interstorm-hosted publish runs on.
func interstormReadySite(t *testing.T, hostingDir string, admin caddyAdminAPI) (*Service, *fakeSiteRepo, *sitedom.Site) {
	t.Helper()
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"npm run build": buildSuccessResponse(string(distArchive(t))),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	site.HostingMode = sitedom.HostingModeInterstorm
	svc = svc.WithInterstormHosting("example.com", hostingDir, admin)
	return svc, repo, site
}

func TestPublishInterstormShipsToHostingVolume(t *testing.T) {
	hostingDir := t.TempDir()
	admin := &fakeCaddyAdmin{}
	svc, repo, site := interstormReadySite(t, hostingDir, admin)
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return nil, nil }
	svc.tlsProbe = func(context.Context, string) bool { return false }

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if deploy.TargetID != nil {
		t.Fatalf("interstorm publish carries a target: %v", deploy.TargetID)
	}
	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)
	if final.ErrorMessage != nil {
		t.Fatalf("success deploy carries error: %v", *final.ErrorMessage)
	}

	if len(admin.upserts) != 1 {
		t.Fatalf("gateway upserts = %d, want 1", len(admin.upserts))
	}
	srv := admin.upserts[0]
	if srv.Key != caddyplatform.KeyPrefix+site.ID.String() {
		t.Fatalf("server key = %q", srv.Key)
	}
	if len(srv.Listen) != 1 || srv.Listen[0] != "landing.example.com" {
		t.Fatalf("server listen = %v, want [landing.example.com]", srv.Listen)
	}
	if srv.Root != filepath.Join(hostingDir, "dist", "landing") {
		t.Fatalf("server root = %q", srv.Root)
	}

	content, err := os.ReadFile(filepath.Join(hostingDir, "dist", "landing", "index.html"))
	if err != nil || string(content) != "<html>home</html>" {
		t.Fatalf("published index.html = %q (err %v)", content, err)
	}
	if _, err := os.Stat(filepath.Join(hostingDir, "dist", "landing", "about", "index.html")); err != nil {
		t.Fatalf("nested dist file missing: %v", err)
	}

	// The first publish is where the site gets its address: until then it had
	// nothing to serve.
	stored := repo.sites[site.ID]
	if stored.PublicURL == nil || *stored.PublicURL != "https://landing.example.com" {
		t.Fatalf("public url = %v, want the platform host", stored.PublicURL)
	}
}

// A custom domain adds an address, it never retires the platform one — both
// stay reachable, and only the advertised URL moves once the domain is live.
func TestPublishInterstormKeepsPlatformHostBesideCustomDomain(t *testing.T) {
	admin := &fakeCaddyAdmin{}
	svc, repo, site := interstormReadySite(t, t.TempDir(), admin)
	svc = svc.WithPublicIP("203.0.113.10")
	reachesEveryHost(svc, "203.0.113.10")
	svc.tlsProbe = func(context.Context, string) bool { return true }
	domain := "www.example.org"
	site.Domain = &domain

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)

	if len(admin.upserts) != 1 {
		t.Fatalf("gateway upserts = %d, want 1", len(admin.upserts))
	}
	got := admin.upserts[0].Listen
	if len(got) != 2 || got[0] != "landing.example.com" || got[1] != "www.example.org" {
		t.Fatalf("listen = %v, want both the platform host and the domain", got)
	}
	stored := repo.sites[site.ID]
	if stored.PublicURL == nil || *stored.PublicURL != "https://www.example.org" {
		t.Fatalf("public url = %v, want the connected domain", stored.PublicURL)
	}
}

// A domain that does not reach the instance yet must not become the advertised
// address: the site card would point at a name nobody serves.
func TestPublishInterstormWaitsForUnreachableDomain(t *testing.T) {
	admin := &fakeCaddyAdmin{}
	svc, repo, site := interstormReadySite(t, t.TempDir(), admin)
	svc = svc.WithPublicIP("203.0.113.10")
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return nil, errors.New("no such host") }
	domain := "www.example.org"
	site.Domain = &domain

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)

	if got := admin.upserts[0].Listen; len(got) != 2 {
		t.Fatalf("listen = %v, want the domain served as soon as it propagates", got)
	}
	stored := repo.sites[site.ID]
	if stored.PublicURL == nil || *stored.PublicURL != "https://landing.example.com" {
		t.Fatalf("public url = %v, want the platform host while the domain waits for dns", stored.PublicURL)
	}
}

func TestPublishInterstormRefusedWithoutHosting(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	site.HostingMode = sitedom.HostingModeInterstorm

	if _, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{}); !errors.Is(err, sitedom.ErrSiteHostingUnavailable) {
		t.Fatalf("Publish err = %v, want ErrSiteHostingUnavailable", err)
	}
	if len(repo.deploys) != 0 {
		t.Fatal("a refused publish still wrote a ledger row")
	}
}

func TestPublishInterstormGatewayFailureLandsFailed(t *testing.T) {
	admin := &fakeCaddyAdmin{err: errors.New("admin api answered 500")}
	svc, repo, site := interstormReadySite(t, t.TempDir(), admin)
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return nil, nil }

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusFailed)
	if final.ErrorMessage == nil || !strings.Contains(*final.ErrorMessage, "gateway config") {
		t.Fatalf("failed deploy error = %v, want the gateway failure", final.ErrorMessage)
	}
}

func TestExtractDistArchiveRepublishReplacesTree(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "dist", "landing")

	first := tarball(t, map[string]string{
		"dist/index.html": "v1",
		"dist/old.txt":    "gone-soon",
	})
	if err := extractDistArchive(first, root); err != nil {
		t.Fatalf("first extract: %v", err)
	}
	second := tarball(t, map[string]string{"dist/index.html": "v2"})
	if err := extractDistArchive(second, root); err != nil {
		t.Fatalf("second extract: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(root, "index.html"))
	if err != nil || string(content) != "v2" {
		t.Fatalf("index.html = %q (err %v)", content, err)
	}
	if _, err := os.Stat(filepath.Join(root, "old.txt")); !os.IsNotExist(err) {
		t.Fatal("the previous version's file survived the swap")
	}
	if _, err := os.Stat(dir + string(os.PathSeparator) + "dist" + string(os.PathSeparator) + "landing.old"); !os.IsNotExist(err) {
		t.Fatal("the .old staging dir survived")
	}
}

func TestExtractDistArchiveRefusesEscapes(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "dist", "landing")

	bad := tarball(t, map[string]string{"../escape.txt": "nope"})
	if err := extractDistArchive(bad, root); err == nil {
		t.Fatal("expected a path-escape archive to be refused")
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("the escaped file was written")
	}
	noDist := tarball(t, map[string]string{"index.html": "no dist wrapper"})
	if err := extractDistArchive(noDist, root); err == nil || !strings.Contains(err.Error(), "dist/") {
		t.Fatalf("archive without dist/ err = %v", err)
	}
}

// tarball builds a gzip tarball from name→content pairs (raw entries, no
// dist/ wrapper added).
func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
