package sitedom

import (
	"github.com/google/uuid"
)

// DNSRecord is one record of the connect-domain wizard's instruction set —
// the row the user copies into their DNS provider (growth plan slice F3).
type DNSRecord struct {
	// Name is the record's host part: '@' for a custom domain's apex (where a
	// CNAME is forbidden), the full host otherwise — the shape provider
	// panels accept when pasted in.
	Name string
	// Type is the record type — 'A', 'AAAA' or 'CNAME'.
	Type string
	// Value is what the record points at: the instance's public address for
	// an A/AAAA record, the platform host for a CNAME.
	Value string
	// TTL is the suggested time-to-live in seconds.
	TTL int
}

// SiteDomainCertificate is the site's TLS certificate state as the wizard
// sees it: the certificate exists once the host answers from the instance and
// Caddy's automatic HTTPS finished its ACME challenge for it.
type SiteDomainCertificate struct {
	// Issued reports whether a valid certificate for the site's effective
	// host is in place (the HTTPS handshake with the gateway succeeded).
	Issued bool
}

// SiteDomainStatus is the connect-domain wizard's view of an Interstorm-hosted
// site (slice F3). A site always answers on the instance's own domain —
// PlatformHost is derived from its slug and never disappears — and a custom
// domain is added beside it rather than replacing it, so the wizard's job is
// to say what is live where: the platform address is ready out of the box (no
// DNS work at all), while a custom domain awaits its records until it reaches
// this instance. AwaitsDNS is true while the custom domain cannot be served
// yet — Caddy only obtains a certificate once the ACME challenge can reach the
// instance, so the site stays unreachable on that name until then.
type SiteDomainStatus struct {
	SiteID uuid.UUID
	// HostingMode mirrors the site's mode — the wizard only serves 'interstorm'
	// sites; the field travels so the UI can render the right panel.
	HostingMode string
	// PlatformHost is the out-of-the-box address: {slug}.<base domain>, where
	// <base domain> is the instance's own domain (or the operator's override).
	PlatformHost string
	// CustomDomain is the site's own hostname, empty when none is set.
	CustomDomain string
	// DomainConnected reports whether the custom domain already reaches this
	// instance — resolved to its address or answered HTTPS. False while no
	// custom domain is set.
	DomainConnected bool
	// InstanceIPs are the addresses this deployment answers on — the value the
	// wizard's A/AAAA records carry. Empty when neither an operator address is
	// configured nor the base domain resolves.
	InstanceIPs []string
	// Records are the DNS instructions for CustomDomain — empty while the site
	// has no custom domain, and while one sits under the instance's own
	// domain (its DNS already covers every subdomain).
	Records []DNSRecord
	// ResolvedIPs are the addresses the effective host currently resolves to.
	ResolvedIPs []string
	// ResolvesToInstance reports whether the effective host resolves to
	// InstanceIPs.
	ResolvesToInstance bool
	// AwaitsDNS is the wizard's headline state: a custom domain that does not
	// reach the instance yet. A site on the platform host never awaits DNS.
	AwaitsDNS bool
	// Certificate is the effective host's TLS certificate state — the custom
	// domain when one is set, the platform host otherwise.
	Certificate SiteDomainCertificate
}
