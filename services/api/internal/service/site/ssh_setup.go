package sitesvc

// The SSH web-server wizard (growth plan slice F, variant B): the user has
// already registered an 'ssh' publish target; this configures the server on
// it to actually serve the site — fingerprint the web server, write the
// domain's vhost with the target's publish path as its docroot, reload and
// attempt the ACME certificate. The manual target stays the fallback: a
// site can keep publishing without ever running the wizard.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	webserverplatform "github.com/InterstormPRO/interstorm/services/api/internal/platform/webserver"
)

// sshWebServerClient is the target-facing surface the wizard uses —
// satisfied by *webserverplatform.Client, faked in tests.
type sshWebServerClient interface {
	SetupVHost(ctx context.Context, host string, port int, user, secret string, opts webserverplatform.SetupOptions) (*webserverplatform.SetupResult, error)
}

// WithSSHWebServer wires the SSH web-server wizard's client. Optional — unset
// keeps the wizard off, and SetupTargetWebServer fails with
// ErrSSHWebServerUnavailable.
func (s *Service) WithSSHWebServer(client sshWebServerClient) *Service {
	if client != nil {
		s.sshWebServers = client
	}
	return s
}

// SetupTargetWebServer runs the wizard against one publish target: the kind
// must be 'ssh', the domain a bare hostname, the docroot the target's own
// publish path (so a later publish lands exactly where the vhost serves
// from). The credential is unsealed only for the duration of the call.
func (s *Service) SetupTargetWebServer(ctx context.Context, projectID, targetID uuid.UUID, in sitedom.SSHWebServerSetupInput) (*sitedom.SSHWebServerSetup, error) {
	target, err := s.repo.FindVisiblePublishTarget(ctx, projectID, targetID)
	if err != nil {
		return nil, err
	}
	if target.Kind != sitedom.TargetKindSSH {
		return nil, sitedom.ErrPublishTargetKindInvalid
	}
	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	if len(domain) == 0 || len(domain) > maxDomainLength || !domainPattern.MatchString(domain) {
		return nil, sitedom.ErrSiteDomainInvalid
	}
	if s.sshWebServers == nil {
		return nil, sitedom.ErrSSHWebServerUnavailable
	}
	var cfg sshTargetConfig
	if err := json.Unmarshal(target.Config, &cfg); err != nil {
		return nil, fmt.Errorf("%w: parse ssh target config: %v", sitedom.ErrSSHWebServerSetupFailed, err)
	}
	secret, err := s.decryptSecret(target.Secret)
	if err != nil {
		return nil, fmt.Errorf("%w: unseal target credential: %v", sitedom.ErrSSHWebServerSetupFailed, err)
	}

	result, err := s.sshWebServers.SetupVHost(ctx, strings.TrimSpace(cfg.Host), cfg.Port, strings.TrimSpace(cfg.User), secret,
		webserverplatform.SetupOptions{Domain: domain, Docroot: strings.TrimSpace(cfg.Path)})
	if err != nil {
		if errors.Is(err, webserverplatform.ErrUndetected) {
			return nil, sitedom.ErrSSHWebServerUndetected
		}
		return nil, fmt.Errorf("%w: %v", sitedom.ErrSSHWebServerSetupFailed, err)
	}
	return &sitedom.SSHWebServerSetup{
		TargetID:          target.ID,
		Kind:              string(result.Kind),
		Domain:            domain,
		Docroot:           strings.TrimSpace(cfg.Path),
		Reloaded:          result.Reloaded,
		CertificateIssued: result.CertificateIssued,
		CertificateNote:   result.CertificateNote,
	}, nil
}
