package sitedom

import "github.com/google/uuid"

// SSHWebServerSetupInput carries the connect wizard's one required fact —
// the domain the target's web server should answer on (slice F, variant B).
// The docroot comes from the target's own publish path: the wizard configures
// the server the site already publishes to, so a publish after the setup
// lands exactly where the vhost serves from.
type SSHWebServerSetupInput struct {
	Domain string
}

// SSHWebServerSetup is the wizard's result: which server was found on the
// target, what was configured, whether it reloaded and the certificate
// state. Caddy never reports an issued certificate here — its automatic
// HTTPS issues one once the domain resolves, outside the setup call.
type SSHWebServerSetup struct {
	TargetID uuid.UUID
	// Kind is the detected web server ('caddy', 'nginx' or 'apache').
	Kind string
	// Domain is the hostname the vhost answers on.
	Domain string
	// Docroot is the directory the vhost serves from (the target's path).
	Docroot string
	// Reloaded reports whether the web server accepted the config and
	// reloaded around it.
	Reloaded bool
	// CertificateIssued reports whether certbot obtained a certificate
	// during this run.
	CertificateIssued bool
	// CertificateNote explains a missing certificate (certbot absent, its
	// failure tail, or Caddy's automatic posture).
	CertificateNote string
}
