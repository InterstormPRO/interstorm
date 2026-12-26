package sitesvc

// The Interstorm hosting half of the publish pipeline (growth plan slice F,
// variant A): an 'interstorm'-hosted site needs no publish target — the build's
// dist archive is unpacked into the deployment's shared hosting volume and the
// gateway Caddy picks the site up through its admin API (a server entry per
// site, hot-reloaded via /load). Automatic HTTPS covers the site's hosts: a
// Let's Encrypt certificate is requested per domain, so a name that does not
// reach this instance yet stays unreachable — exactly the state the
// connect-domain wizard (slice F3) reports on.
//
// A site answers on two addresses at once: {slug}.<base domain>, which works
// with no user configuration because the domain belongs to the instance, and
// the site's own domain once its DNS points here. Connecting one never retires
// the other — the gateway entry listens on both, and only the advertised
// public URL moves to the prettier name.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	caddyplatform "github.com/InterstormPRO/interstorm/services/api/internal/platform/caddy"
)

// caddyAdminAPI is the gateway admin surface the hosting publisher and the
// preview proxy use — satisfied by *caddyplatform.Client, faked in tests.
//
// The two halves share one client on purpose: a preview is proxied through the
// same public server that serves the published sites, so a deployment that can
// host a site already has everything the studio's HTTPS preview needs.
type caddyAdminAPI interface {
	UpsertSiteServer(ctx context.Context, srv caddyplatform.SiteServer) error
	RemoveSiteServer(ctx context.Context, key string) error
	UpsertPreviewRoute(ctx context.Context, route caddyplatform.PreviewRoute) error
	RemovePreviewRoute(ctx context.Context, key string) error
}

// WithInterstormHosting wires the deployment's own site hosting: the base
// domain subdomains are minted under ({slug}.<baseDomain> — the instance's
// domain unless the operator names a dedicated one), the shared volume
// published dist lands in (both the api and the gateway containers mount it at
// the same path — the server entries' root is built from it), and the gateway's
// Caddy admin client. Hosting stays off until all three are set; an
// 'interstorm' publish on a service without them fails with
// ErrSiteHostingUnavailable.
func (s *Service) WithInterstormHosting(baseDomain, hostingDir string, caddy caddyAdminAPI) *Service {
	s.hostingBaseDomain = strings.ToLower(strings.TrimSpace(baseDomain))
	s.hostingDir = strings.TrimSpace(hostingDir)
	if caddy != nil {
		s.caddyAdmin = caddy
	}
	return s
}

// interstormHostingConfigured reports whether the deployment can host sites at
// all — the same three pieces WithInterstormHosting wires.
func (s *Service) interstormHostingConfigured() bool {
	return s.hostingBaseDomain != "" && s.hostingDir != "" && s.caddyAdmin != nil
}

// WithPublicIP wires the instance's public address (INTERSTORM_SITES_PUBLIC_IP)
// — the value the connect-domain wizard's A/AAAA records point at. Empty makes
// the wizard fall back to the addresses the base domain resolves to; with
// neither, its records stay valueless: the status still resolves and probes, it
// just cannot tell the user where to point DNS. Invalid values are ignored (the
// config layer rejects them at startup anyway).
func (s *Service) WithPublicIP(ip string) *Service {
	ip = strings.TrimSpace(ip)
	if ip != "" {
		if _, err := netip.ParseAddr(ip); err == nil {
			s.hostingPublicIP = ip
		}
	}
	return s
}

// dnsRecordTTL is the suggested TTL the wizard's records carry — five
// minutes, the common default DNS providers offer.
const dnsRecordTTL = 300

// GetSiteDomainStatus is the connect-domain wizard's read (slice F3): the
// platform address the site already answers on, its custom domain and whether
// that one reaches this instance yet, the DNS records that would point it
// here, and the certificate state. The wizard only serves Interstorm-hosted
// sites — 'external' sites are refused, their DNS points at the user's own
// server. Reading the status also brings the gateway entry in step with the
// site's addresses, so a domain saved a moment ago is served without waiting
// for the next publish. The DNS lookup and the HTTPS probe are best effort: a
// failed lookup reports an empty resolution, a failed handshake reports no
// certificate — neither fails the status call.
func (s *Service) GetSiteDomainStatus(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteDomainStatus, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.HostingMode != sitedom.HostingModeInterstorm {
		return nil, sitedom.ErrSiteDomainConnectUnsupported
	}
	if !s.interstormHostingConfigured() {
		return nil, sitedom.ErrSiteHostingUnavailable
	}
	_ = s.reconcileSiteServer(ctx, site)

	platform := s.platformHost(site)
	custom := siteCustomDomain(site)
	instanceIPs := s.instanceIPs(ctx)
	status := &sitedom.SiteDomainStatus{
		SiteID:       site.ID,
		HostingMode:  site.HostingMode,
		PlatformHost: platform,
		CustomDomain: custom,
		InstanceIPs:  instanceIPs,
		Records:      s.buildDNSRecords(platform, custom, instanceIPs),
		ResolvedIPs:  []string{},
	}
	effective := platform
	if custom != "" {
		effective = custom
	}
	if s.dnsLookup != nil {
		if ips, lookupErr := s.dnsLookup(ctx, effective); lookupErr == nil {
			status.ResolvedIPs = ips
		}
	}
	status.ResolvesToInstance = ipsIntersect(status.ResolvedIPs, status.InstanceIPs)
	if s.tlsProbe != nil {
		status.Certificate.Issued = s.tlsProbe(ctx, effective)
	}
	if custom == "" {
		// Nothing to connect: the site is live on the instance's own domain as
		// soon as its certificate is issued, and no DNS work is asked of the
		// user — so the wizard never reports a wait here.
		status.AwaitsDNS = false
	} else {
		// A custom domain counts as connected when it resolves to this
		// instance or already answers HTTPS (a proxied record never matches the
		// instance's address, yet the certificate proves the site is served).
		status.DomainConnected = status.ResolvesToInstance || status.Certificate.Issued
		status.AwaitsDNS = !status.DomainConnected
	}
	s.syncPublicURL(ctx, site, status.DomainConnected)
	return status, nil
}

// buildDNSRecords is the wizard's instruction set for a site's own domain.
// Returns nothing when the site has no custom domain, and nothing when the
// domain sits under the instance's base domain — that DNS already covers every
// subdomain, so there is no record to copy. Apex domains (a bare
// example.com) get one address record per instance IP — a CNAME is forbidden
// there; a subdomain (www.example.com) gets a CNAME to the platform host,
// which survives the instance moving to another IP, plus the A/AAAA records as
// the fallback for providers that refuse a CNAME. No records without a known
// instance address, except the CNAME, which needs none.
//
// The apex test counts labels rather than resolving the public suffix: a
// domain like site.co.uk is offered the subdomain recipe (a CNAME with the A
// records beside it as fallback), which still gets its traffic here.
func (s *Service) buildDNSRecords(platform, custom string, instanceIPs []string) []sitedom.DNSRecord {
	if custom == "" || strings.HasSuffix(custom, "."+s.hostingBaseDomain) {
		return nil
	}
	var records []sitedom.DNSRecord
	if strings.Count(custom, ".") >= 2 {
		records = append(records, sitedom.DNSRecord{
			Name: custom, Type: "CNAME", Value: platform, TTL: dnsRecordTTL,
		})
	}
	seen := map[string]bool{}
	for _, ip := range instanceIPs {
		addr, err := netip.ParseAddr(ip)
		if err != nil || seen[ip] {
			continue
		}
		seen[ip] = true
		name := custom
		if strings.Count(custom, ".") < 2 {
			name = "@"
		}
		recordType := "AAAA"
		if addr.Is4() || addr.Is4In6() {
			recordType = "A"
		}
		records = append(records, sitedom.DNSRecord{Name: name, Type: recordType, Value: ip, TTL: dnsRecordTTL})
	}
	return records
}

// ipsIntersect reports whether a host's resolved addresses include one the
// instance answers on. Empty on either side never matches.
func ipsIntersect(resolved, instance []string) bool {
	for _, ip := range instance {
		for _, got := range resolved {
			if ip != "" && ip == got {
				return true
			}
		}
	}
	return false
}

// instanceIPs are the addresses this deployment answers on: the operator's
// configured INTERSTORM_SITES_PUBLIC_IP, else whatever the base domain
// resolves to — the instance is reachable there by definition, so the user
// needs no extra configuration for the wizard to carry a value.
func (s *Service) instanceIPs(ctx context.Context) []string {
	if s.hostingPublicIP != "" {
		return []string{s.hostingPublicIP}
	}
	if s.dnsLookup == nil {
		return nil
	}
	ips, err := s.dnsLookup(ctx, s.hostingBaseDomain)
	if err != nil {
		return nil
	}
	return ips
}

// defaultDNSLookup resolves a hostname through the system resolver.
func defaultDNSLookup(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

// domainProbeTimeout bounds both wizard probes — a site awaiting DNS must
// never hold the status request hostage.
const domainProbeTimeout = 5 * time.Second

// defaultTLSProbe reports whether the host already answers HTTPS with a
// trusted certificate: a successful handshake means Caddy's automatic HTTPS
// finished its ACME challenge, so the site is live. A connection failure
// (DNS not propagated yet, nothing listening) or a handshake failure both
// report false — the wizard's "awaits DNS" state.
func defaultTLSProbe(ctx context.Context, host string) bool {
	dialer := &net.Dialer{Timeout: domainProbeTimeout}
	conn, err := tls.DialWithDialer(dialer, "tcp4", net.JoinHostPort(host, "443"), &tls.Config{
		ServerName: host,
	})
	if err != nil {
		return false
	}
	defer conn.Close()
	return true
}

// platformHost is the address a site answers on out of the box: its slug under
// the instance's base domain. It never goes away — connecting a custom domain
// adds a second address, it does not replace this one.
func (s *Service) platformHost(site *sitedom.Site) string {
	return site.Slug + "." + s.hostingBaseDomain
}

// siteCustomDomain is the site's own hostname, "" when it has none.
func siteCustomDomain(site *sitedom.Site) string {
	if site.Domain == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*site.Domain))
}

// siteHostnames are every hostname the gateway must serve the site on: the
// platform address and, when one is set, the site's own domain.
func (s *Service) siteHostnames(site *sitedom.Site) []string {
	hosts := []string{s.platformHost(site)}
	if custom := siteCustomDomain(site); custom != "" && custom != hosts[0] {
		hosts = append(hosts, custom)
	}
	return hosts
}

// siteDistRoot is where the site's published dist lives on the shared hosting
// volume — the file_server root of its gateway entry. The slug is
// regex-constrained at CreateSite, but the resolved path must still sit inside
// the volume.
func (s *Service) siteDistRoot(site *sitedom.Site) (string, error) {
	root := filepath.Join(s.hostingDir, "dist", site.Slug)
	resolved, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	base, err := filepath.Abs(s.hostingDir)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(resolved, base+string(os.PathSeparator)) {
		return "", fmt.Errorf("%w: hosting path escapes the hosting volume", sitedom.ErrPublishFailed)
	}
	return root, nil
}

// reconcileSiteServer puts the site's gateway entry in step with the addresses
// it answers on — one entry per site, listening on all of them, rooted at its
// published dist. Called from the publish pass and from the domain wizard's
// read, so a domain a user just saved starts being served without waiting for
// the next publish, and a removed one stops. The last applied host set is
// remembered per site because Caddy /load is a reload, not a patch: pushing the
// same config on every poll would drop the site's connections for nothing.
// Best effort — a gateway that refuses leaves the previous config serving.
func (s *Service) reconcileSiteServer(ctx context.Context, site *sitedom.Site) error {
	if !s.interstormHostingConfigured() || site.HostingMode != sitedom.HostingModeInterstorm {
		return nil
	}
	if !s.siteHasDist(site) {
		// Nothing has been published yet: an entry rooted at an empty directory
		// would only answer 404 on the site's addresses (and start certificate work
		// for them), so the gateway picks the site up on its first publish.
		return nil
	}
	hosts := s.siteHostnames(site)
	key := strings.Join(hosts, " ")
	if applied, ok := s.hostingHosts.Load(site.ID.String()); ok && applied.(string) == key {
		return nil
	}
	root, err := s.siteDistRoot(site)
	if err != nil {
		return err
	}
	if err := s.caddyAdmin.UpsertSiteServer(ctx, caddyplatform.SiteServer{
		Key:    caddyplatform.KeyPrefix + site.ID.String(),
		Listen: hosts,
		Root:   root,
	}); err != nil {
		return err
	}
	s.hostingHosts.Store(site.ID.String(), key)
	return nil
}

// dropSiteServer retires a site's gateway entry — on deletion, so an address
// no longer serves, and on a move to 'external' hosting, so the instance stops
// answering for a domain the user's own server now owns. Best effort: a gateway
// that cannot be reached never fails the caller's write, and a site recreated
// later re-registers its entry on the next publish.
func (s *Service) dropSiteServer(ctx context.Context, siteID uuid.UUID) {
	if !s.interstormHostingConfigured() {
		return
	}
	s.hostingHosts.Delete(siteID.String())
	_ = s.caddyAdmin.RemoveSiteServer(ctx, caddyplatform.KeyPrefix+siteID.String())
}

// domainPointsAtInstance reports whether a hostname resolves to this instance.
// Cheap by design — one lookup, no handshake — because the publish pass calls
// it off the wizard's path; the status read probes HTTPS as well.
func (s *Service) domainPointsAtInstance(ctx context.Context, host string) bool {
	if host == "" || s.dnsLookup == nil {
		return false
	}
	ips, err := s.dnsLookup(ctx, host)
	if err != nil {
		return false
	}
	return ipsIntersect(ips, s.instanceIPs(ctx))
}

// syncPublicURL keeps the address the site advertises on one of the hosts it
// actually serves: its own domain once that reaches the instance, the platform
// address otherwise. A domain the user has connected is never dropped for a
// transient DNS or ACME failure — only clearing the domain (or moving the site
// to external hosting) moves the advertised address back.
func (s *Service) syncPublicURL(ctx context.Context, site *sitedom.Site, customLive bool) {
	custom := siteCustomDomain(site)
	want := s.platformHost(site)
	if custom != "" && (customLive || advertises(site, custom)) {
		want = custom
	}
	if site.PublicURL == nil && !s.siteHasDist(site) {
		// Nothing has been published yet: the site has no address to advertise,
		// and minting one now would only put a 404 on its card.
		return
	}
	s.recordPublicURL(ctx, site, want)
}

// siteHasDist reports whether the site's published tree is in place on the
// hosting volume — the precondition for advertising an address at all.
func (s *Service) siteHasDist(site *sitedom.Site) bool {
	root, err := s.siteDistRoot(site)
	if err != nil {
		return false
	}
	info, err := os.Stat(root)
	return err == nil && info.IsDir()
}

// advertises reports whether the site already publishes itself at https://host.
func advertises(site *sitedom.Site, host string) bool {
	return site.PublicURL != nil && strings.EqualFold(strings.TrimSpace(*site.PublicURL), "https://"+host)
}

// recordPublicURL persists the site's public URL (https://<host>) — best
// effort: a failed write never fails a publish or a status read, the URL is a
// convenience the site card surfaces, not a state those depend on.
func (s *Service) recordPublicURL(ctx context.Context, site *sitedom.Site, host string) {
	if host == "" {
		return
	}
	publicURL := "https://" + host
	if advertises(site, host) {
		return
	}
	site.PublicURL = &publicURL
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		return
	}
	s.record(ctx, site, events.TopicSiteUpdated)
}

// publishToInterstormHosting places the dist archive into the shared hosting
// volume and hot-reloads the gateway's server entry for the site. Called from
// the deploy pass when the publish has no target — the site's hosting mode is
// 'interstorm'.
func (s *Service) publishToInterstormHosting(ctx context.Context, site *sitedom.Site, archive []byte) error {
	if !s.interstormHostingConfigured() {
		return fmt.Errorf("%w: hosting is not configured", sitedom.ErrPublishFailed)
	}
	root, err := s.siteDistRoot(site)
	if err != nil {
		return fmt.Errorf("%w: hosting path escapes the hosting volume", sitedom.ErrPublishFailed)
	}
	if err := extractDistArchive(archive, root); err != nil {
		return fmt.Errorf("%w: place dist: %v", sitedom.ErrPublishFailed, err)
	}
	// The entry covers both of the site's addresses, so a custom domain added
	// since the last publish starts serving with this build.
	if err := s.reconcileSiteServer(ctx, site); err != nil {
		return fmt.Errorf("%w: update gateway config: %v", sitedom.ErrPublishFailed, err)
	}
	s.syncPublicURL(ctx, site, s.domainPointsAtInstance(ctx, siteCustomDomain(site)))
	return nil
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
