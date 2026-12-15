package sitesvc

// The Paca hosting half of the publish pipeline (growth plan slice F,
// variant A): a 'paca'-hosted site needs no publish target — the build's
// dist archive is unpacked into the deployment's shared hosting volume and
// the gateway Caddy picks the site up through its admin API (a server entry
// per site, hot-reloaded via /load). Automatic HTTPS covers the site's host:
// a Let's Encrypt certificate is requested per domain, so the site stays
// unreachable ("awaits DNS") until its domain resolves to the instance — the
// connect-domain wizard (slice F3) builds on exactly that state.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	caddyplatform "github.com/InterstormPRO/interstorm/services/api/internal/platform/caddy"
)

// caddyAdminAPI is the gateway admin surface the hosting publisher uses —
// satisfied by *caddyplatform.Client, faked in tests.
type caddyAdminAPI interface {
	UpsertSiteServer(ctx context.Context, srv caddyplatform.SiteServer) error
	RemoveSiteServer(ctx context.Context, key string) error
}

// WithPacaHosting wires the deployment's Paca hosting: the base domain
// subdomains are minted under ({slug}.<baseDomain>), the shared volume
// published dist lands in (both the api and the gateway containers mount it
// at the same path — the server entries' root is built from it), and the
// gateway's Caddy admin client. Hosting stays off until all three are set;
// a 'paca' publish on a service without them fails with
// ErrSiteHostingUnavailable.
func (s *Service) WithPacaHosting(baseDomain, hostingDir string, caddy caddyAdminAPI) *Service {
	s.hostingBaseDomain = strings.ToLower(strings.TrimSpace(baseDomain))
	s.hostingDir = strings.TrimSpace(hostingDir)
	if caddy != nil {
		s.caddyAdmin = caddy
	}
	return s
}

// pacaHostingConfigured reports whether the deployment can host sites at
// all — the same three pieces WithPacaHosting wires.
func (s *Service) pacaHostingConfigured() bool {
	return s.hostingBaseDomain != "" && s.hostingDir != "" && s.caddyAdmin != nil
}

// pacaHost is the hostname a site answers on: its custom domain when one is
// set (the connect-domain wizard's output), else the out-of-the-box
// {slug}.<base domain> subdomain.
func (s *Service) pacaHost(site *sitedom.Site) string {
	if site.Domain != nil {
		if host := strings.ToLower(strings.TrimSpace(*site.Domain)); host != "" {
			return host
		}
	}
	return site.Slug + "." + s.hostingBaseDomain
}

// publishToPacaHosting places the dist archive into the shared hosting volume
// and hot-reloads the gateway's server entry for the site. Called from the
// deploy pass when the publish has no target — the site's hosting mode is
// 'paca'.
func (s *Service) publishToPacaHosting(ctx context.Context, site *sitedom.Site, archive []byte) error {
	if !s.pacaHostingConfigured() {
		return fmt.Errorf("%w: hosting is not configured", sitedom.ErrPublishFailed)
	}
	root := filepath.Join(s.hostingDir, "dist", site.Slug)
	// Defense in depth: the slug is regex-constrained at CreateSite, but the
	// resolved target must still sit inside the hosting volume.
	if resolved, err := filepath.Abs(root); err == nil {
		if base, baseErr := filepath.Abs(s.hostingDir); baseErr == nil && !strings.HasPrefix(resolved, base+string(os.PathSeparator)) {
			return fmt.Errorf("%w: hosting path escapes the hosting volume", sitedom.ErrPublishFailed)
		}
	}
	if err := extractDistArchive(archive, root); err != nil {
		return fmt.Errorf("%w: place dist: %v", sitedom.ErrPublishFailed, err)
	}
	host := s.pacaHost(site)
	if err := s.caddyAdmin.UpsertSiteServer(ctx, caddyplatform.SiteServer{
		Key:    caddyplatform.KeyPrefix + site.ID.String(),
		Listen: []string{host},
		Root:   root,
	}); err != nil {
		return fmt.Errorf("%w: update gateway config: %v", sitedom.ErrPublishFailed, err)
	}
	s.recordPacaPublicURL(context.Background(), site, host)
	return nil
}

// recordPacaPublicURL persists the site's public URL after a successful
// Paca publish (https://<host>) — best effort: a failed write never fails
// the deploy, the URL is a convenience the site card surfaces, not a state
// the publish depends on.
func (s *Service) recordPacaPublicURL(ctx context.Context, site *sitedom.Site, host string) {
	publicURL := "https://" + host
	if site.PublicURL != nil && *site.PublicURL == publicURL {
		return
	}
	site.PublicURL = &publicURL
	site.UpdatedAt = s.now()
	_ = s.repo.UpdateSite(ctx, site)
}

// extractDistArchive unpacks the gzip tarball (a `tar -czf - dist` output)
// into root atomically: the archive lands in a staging directory next to the
// target and the swap is renames — a reader never sees a half-written dist,
// a failed unpack leaves the previous version serving, and a rename that
// fails after the old version was moved rolls it back.
func extractDistArchive(archive []byte, root string) error {
	base := filepath.Dir(root)
	staging := root + ".new"
	old := root + ".old"

	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	if err := untarGzip(archive, staging); err != nil {
		return err
	}
	// The archive's top level is 'dist/' — its contents are the site's files.
	src := filepath.Join(staging, "dist")
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("archive has no dist/ directory")
	}

	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if _, err := os.Stat(root); err == nil {
		if err := os.Rename(root, old); err != nil {
			return err
		}
	}
	if err := os.Rename(src, root); err != nil {
		// Roll the previous version back — the site keeps serving it.
		if _, statErr := os.Stat(old); statErr == nil {
			_ = os.Rename(old, root)
		}
		return err
	}
	return os.RemoveAll(old)
}

// untarGzip unpacks a gzip tarball into dir. Entries are sanitized against
// path escapes (absolute paths and '..' are refused — the archive comes from
// the site's own build environment, but the hosting volume is shared). Symlinks
// are skipped: an Astro build emits none, and following one would let the
// archive point the served tree anywhere.
func untarGzip(archive []byte, dir string) error {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return fmt.Errorf("read archive: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		name := filepath.Clean(hdr.Name)
		if filepath.IsAbs(name) || name == "." || name == ".." || strings.HasPrefix(name, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry escapes the target: %q", hdr.Name)
		}
		target := filepath.Join(dir, name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0o644
			}
			if err := writeExtractedFile(target, mode, tr); err != nil {
				return err
			}
		}
	}
}

// writeExtractedFile writes one tar entry to its target path.
func writeExtractedFile(target string, mode os.FileMode, src io.Reader) error {
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, src); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
