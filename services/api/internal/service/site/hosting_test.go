package sitesvc

// Slice F — the Paca hosting publish pass (variant A): the dist lands in the
// shared hosting volume, the gateway's server entry follows, and the
// request-side guards (hosting configured, custom domain vs subdomain).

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
	upserts  []caddyplatform.SiteServer
	removals []string
	err      error
}

func (f *fakeCaddyAdmin) UpsertSiteServer(_ context.Context, srv caddyplatform.SiteServer) error {
	f.upserts = append(f.upserts, srv)
	return f.err
}

func (f *fakeCaddyAdmin) RemoveSiteServer(_ context.Context, key string) error {
	f.removals = append(f.removals, key)
	return nil
}

// distArchive builds a real gzip tarball in the shape the build script
// emits: a top-level dist/ with two files.
func distArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range map[string]string{
		"dist/index.html":       "<html>home</html>",
		"dist/about/index.html": "<html>about</html>",
	} {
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

// -------------------------------------------------------------------------
// Connect-domain wizard status (slice F3)
// -------------------------------------------------------------------------

func TestGetSiteDomainStatusCustomDomain(t *testing.T) {
	svc, _, site := pacaReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	svc = svc.WithPublicIP("203.0.113.10")
	domain := "example.org"
	site.Domain = &domain
	svc.dnsLookup = func(_ context.Context, host string) ([]string, error) {
		if host != "example.org" {
			t.Errorf("lookup host = %q, want example.org", host)
		}
		return []string{"203.0.113.10"}, nil
	}
	svc.tlsProbe = func(_ context.Context, host string) bool {
		if host != "example.org" {
			t.Errorf("probe host = %q, want example.org", host)
		}
		return true
	}

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if st.Host != "example.org" || st.HostingMode != sitedom.HostingModePaca {
		t.Fatalf("status shape wrong: %+v", st)
	}
	if st.InstanceIP != "203.0.113.10" {
		t.Fatalf("instance ip = %q", st.InstanceIP)
	}
	if len(st.Records) != 1 || st.Records[0].Name != "@" || st.Records[0].Type != "A" ||
		st.Records[0].Value != "203.0.113.10" || st.Records[0].TTL != 300 {
		t.Fatalf("dns records wrong: %+v", st.Records)
	}
	if !st.ResolvesToInstance || st.AwaitsDNS {
		t.Fatalf("resolved domain must not await dns: %+v", st)
	}
	if !st.Certificate.Issued {
		t.Fatal("certificate not reported as issued")
	}
}

func TestGetSiteDomainStatusSubdomainAwaitsDNS(t *testing.T) {
	svc, _, site := pacaReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	svc = svc.WithPublicIP("203.0.113.10")
	// A failed lookup is best effort — it reads as "nothing resolves yet".
	svc.dnsLookup = func(context.Context, string) ([]string, error) {
		return nil, errors.New("no such host")
	}
	svc.tlsProbe = func(context.Context, string) bool { return false }

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if st.Host != "landing.example.com" {
		t.Fatalf("host = %q, want the subdomain", st.Host)
	}
	if len(st.Records) != 1 || st.Records[0].Name != "landing.example.com" || st.Records[0].Type != "A" {
		t.Fatalf("dns records wrong: %+v", st.Records)
	}
	if len(st.ResolvedIPs) != 0 {
		t.Fatalf("resolved ips = %v, want empty on a failed lookup", st.ResolvedIPs)
	}
	if st.ResolvesToInstance || !st.AwaitsDNS || st.Certificate.Issued {
		t.Fatalf("unresolved domain must await dns without a certificate: %+v", st)
	}
}

func TestGetSiteDomainStatusWithoutPublicIP(t *testing.T) {
	svc, _, site := pacaReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	svc.dnsLookup = func(context.Context, string) ([]string, error) { return []string{"198.51.100.7"}, nil }
	svc.tlsProbe = func(context.Context, string) bool { return false }

	st, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteDomainStatus: %v", err)
	}
	if st.InstanceIP != "" || len(st.Records) != 0 {
		t.Fatalf("without a configured address the records stay valueless: %+v", st)
	}
	if st.ResolvesToInstance || !st.AwaitsDNS {
		t.Fatalf("an unset instance address can never resolve: %+v", st)
	}
}

func TestGetSiteDomainStatusExternalRefused(t *testing.T) {
	svc, _, site := pacaReadySite(t, t.TempDir(), &fakeCaddyAdmin{})
	site.HostingMode = sitedom.HostingModeExternal

	if _, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID); !errors.Is(err, sitedom.ErrSiteDomainConnectUnsupported) {
		t.Fatalf("external site err = %v, want unsupported", err)
	}
}

func TestGetSiteDomainStatusHostingUnavailable(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Name: "X", Slug: "x", Status: sitedom.StatusReady, HostingMode: sitedom.HostingModePaca}
	repo.sites[site.ID] = site
	svc := New(repo, nil)

	if _, err := svc.GetSiteDomainStatus(context.Background(), site.ProjectID, site.ID); !errors.Is(err, sitedom.ErrSiteHostingUnavailable) {
		t.Fatalf("unconfigured hosting err = %v, want unavailable", err)
	}
}

func TestBuildDNSRecords(t *testing.T) {
	if recs := buildDNSRecords("example.com", true, ""); recs != nil {
		t.Fatalf("no address must yield no records: %+v", recs)
	}
	if recs := buildDNSRecords("example.com", true, "not-an-ip"); recs != nil {
		t.Fatalf("an invalid address must yield no records: %+v", recs)
	}
	v4 := buildDNSRecords("example.com", true, "203.0.113.10")
	if len(v4) != 1 || v4[0].Name != "@" || v4[0].Type != "A" {
		t.Fatalf("ipv4 apex record wrong: %+v", v4)
	}
	v6 := buildDNSRecords("landing.example.com", false, "2001:db8::1")
	if len(v6) != 1 || v6[0].Name != "landing.example.com" || v6[0].Type != "AAAA" {
		t.Fatalf("ipv6 subdomain record wrong: %+v", v6)
	}
	// The subdomain's record carries the full host — the copy-and-paste
	// shape DNS panels accept directly.
	v4sub := buildDNSRecords("landing.example.com", false, "203.0.113.10")
	if len(v4sub) != 1 || v4sub[0].Name != "landing.example.com" || v4sub[0].Type != "A" {
		t.Fatalf("ipv4 subdomain record wrong: %+v", v4sub)
	}
}

func TestDefaultTLSProbeUnreachable(t *testing.T) {
	// A host that does not resolve can never complete a handshake — the
	// probe must report false instead of hanging or panicking.
	if defaultTLSProbe(context.Background(), "nonexistent-domain.invalid") {
		t.Fatal("unreachable host reported as issued")
	}
}

// pacaReadySite is a ready site in 'paca' mode with the hosting collaborators
// wired — the shape a Paca-hosted publish runs on.
func pacaReadySite(t *testing.T, hostingDir string, admin caddyAdminAPI) (*Service, *fakeSiteRepo, *sitedom.Site) {
	t.Helper()
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"npm run build": buildSuccessResponse(string(distArchive(t))),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	site.HostingMode = sitedom.HostingModePaca
	svc = svc.WithPacaHosting("example.com", hostingDir, admin)
	return svc, repo, site
}

func TestPublishPacaShipsToHostingVolume(t *testing.T) {
	hostingDir := t.TempDir()
	admin := &fakeCaddyAdmin{}
	svc, repo, site := pacaReadySite(t, hostingDir, admin)

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if deploy.TargetID != nil {
		t.Fatalf("paca publish carries a target: %v", deploy.TargetID)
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

	stored := repo.sites[site.ID]
	if stored.PublicURL == nil || *stored.PublicURL != "https://landing.example.com" {
		t.Fatalf("public url = %v, want https://landing.example.com", stored.PublicURL)
	}
}

func TestPublishPacaUsesCustomDomain(t *testing.T) {
	admin := &fakeCaddyAdmin{}
	svc, repo, site := pacaReadySite(t, t.TempDir(), admin)
	domain := "www.example.org"
	site.Domain = &domain

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)
	if len(admin.upserts) != 1 || len(admin.upserts[0].Listen) != 1 || admin.upserts[0].Listen[0] != "www.example.org" {
		t.Fatalf("custom domain not used: %+v", admin.upserts)
	}
	stored := repo.sites[site.ID]
	if stored.PublicURL == nil || *stored.PublicURL != "https://www.example.org" {
		t.Fatalf("public url = %v", stored.PublicURL)
	}
}

func TestPublishPacaRefusedWithoutHosting(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	site.HostingMode = sitedom.HostingModePaca

	if _, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{}); !errors.Is(err, sitedom.ErrSiteHostingUnavailable) {
		t.Fatalf("Publish err = %v, want ErrSiteHostingUnavailable", err)
	}
	if len(repo.deploys) != 0 {
		t.Fatal("a refused publish still wrote a ledger row")
	}
}

func TestPublishPacaGatewayFailureLandsFailed(t *testing.T) {
	admin := &fakeCaddyAdmin{err: errors.New("admin api answered 500")}
	svc, repo, site := pacaReadySite(t, t.TempDir(), admin)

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
