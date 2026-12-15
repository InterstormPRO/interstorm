package sitedom

import (
	"github.com/google/uuid"
)

// DNSRecord is one record of the connect-domain wizard's instruction set —
// the row the user copies into their DNS provider (growth plan slice F3).
type DNSRecord struct {
	// Name is the record's host part: '@' for a custom domain's apex, the
	// full host for the out-of-the-box subdomain.
	Name string
	// Type is the record type — 'A' or 'AAAA'.
	Type string
	// Value is the instance's public address the record points at.
	Value string
	// TTL is the suggested time-to-live in seconds.
	TTL int
}

// SiteDomainCertificate is the site's TLS certificate state as the wizard
// sees it: the certificate exists once the domain resolves to the instance
// and Caddy's automatic HTTPS finished its ACME challenge for the host.
type SiteDomainCertificate struct {
	// Issued reports whether a valid certificate for the site's host is in
	// place (the HTTPS handshake with the gateway succeeded).
	Issued bool
}

// SiteDomainStatus is the connect-domain wizard's view of a Paca-hosted
// site (slice F3): the host the site answers on, the DNS records pointing
// it at the instance, whether the domain already resolves there, and the
// certificate state. AwaitsDNS is true until the domain resolves to the
// instance's public address — Caddy only obtains the certificate once the
// ACME challenge can reach it, so the site stays unreachable until then.
type SiteDomainStatus struct {
	SiteID uuid.UUID
	// HostingMode mirrors the site's mode — the wizard only serves 'paca'
	// sites; the field travels so the UI can render the right panel.
	HostingMode string
	// Host is the effective hostname: the site's custom domain when one is
	// set, else {slug}.<base domain>.
	Host string
	// InstanceIP is the deployment's public address (PACA_SITES_PUBLIC_IP);
	// empty when the operator hasn't set it — the instructions then carry no
	// value to copy.
	InstanceIP string
	// Records are the DNS instructions for Host, empty when InstanceIP is
	// unset.
	Records []DNSRecord
	// ResolvedIPs are the addresses the host currently resolves to.
	ResolvedIPs []string
	// ResolvesToInstance reports whether the host already resolves to
	// InstanceIP (false while InstanceIP is unset).
	ResolvesToInstance bool
	// AwaitsDNS is the wizard's headline state: !ResolvesToInstance.
	AwaitsDNS bool
	// Certificate is the site's TLS certificate state.
	Certificate SiteDomainCertificate
}
