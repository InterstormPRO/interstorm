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
