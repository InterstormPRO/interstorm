package sitesvc

// The live preview half of the CMS (growth-plan slice J, decision 7 — the
// astroadmin cherry-pick) plus the part the port-forward/TLS plan added: the
// address the browser embeds is decided here rather than assembled in the
// panel.
//
// That shift is the whole point. A dev server publishes itself over plain HTTP,
// so a panel on an https page that builds http://<host>:<port> itself gets its
// frame blocked as mixed content — and the only way to serve the dev server
// over TLS is to put it behind the instance's own gateway, which knows the
// deployment's base domain, its admin API and how the environment is reached
// from inside the cluster. None of that is information a browser should be
// trusted with, and all of it is information the API already has.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	caddyplatform "github.com/InterstormPRO/interstorm/services/api/internal/platform/caddy"
)

// previewContainerPort is the port astro dev answers on inside the environment,
// and the only container port the studio ever publishes on its own.
const previewContainerPort = 4321

// previewLabelPrefix is the DNS label a preview hostname starts with. It is
// reserved in validateSiteSlug, so a site can never be created with a slug that
// would collide with one of these.
const previewLabelPrefix = "pv-"

// previewLabelLength is how much of the forward's UUID goes into the label: 12
// hex characters, enough that guessing a live preview address is not a thing a
// person can do by chance, short enough that the whole hostname stays inside
// what a browser displays usefully.
const previewLabelLength = 12

// k8sEnvironmentNamePrefix mirrors agent-runner's sandbox/k8s
// environmentName — the Deployment and the Service an environment gets are both
// named this way, and the Service is what the gateway dials.
const k8sEnvironmentNamePrefix = "interstorm-env-"

// WithPreviewConfig wires the deployment facts the studio preview needs: the
// public address the panel is served on (PUBLIC_URL — its scheme decides
// whether a plain-HTTP dev port can be embedded at all), the host published
// port forwards are reachable on, and the Kubernetes namespace environments'
// Services live in (empty under Compose, where the docker host is used instead).
//
// Every piece is optional. Without a https PUBLIC_URL, or without the base
// domain and gateway admin that hosting wires, the preview falls back to the
// direct host:port address; a https deployment with no gateway gets no address
// at all rather than one the browser would refuse to load.
func (s *Service) WithPreviewConfig(publicURL, portForwardHost, sandboxNamespace string) *Service {
	s.previewPublicURL = strings.TrimSpace(publicURL)
	s.portForwardHost = strings.ToLower(strings.TrimSpace(portForwardHost))
	s.sandboxNamespace = strings.ToLower(strings.TrimSpace(sandboxNamespace))
	return s
}

// previewLabel is one forward's preview hostname label — derived from the
// forward's own ID, so the same forward keeps the same address across restarts
// and a recreated one is unreachable to whoever held the old link.
func previewLabel(forwardID uuid.UUID) string {
	hex := strings.ReplaceAll(strings.ToLower(forwardID.String()), "-", "")
	if len(hex) > previewLabelLength {
		hex = hex[:previewLabelLength]
	}
	return previewLabelPrefix + hex
}

// EnsurePreview makes the site reachable from the browser and reports the
// address to embed. Four steps, in this order because each one's failure mode
// depends on the previous:
//
//  1. the port forward. The dev server's port has to be published before
//     anything can reach it, and publishing means both the row and the
//     restart that applies it — the restart comes first because on the docker
//     backend it recreates the container and would otherwise kill the server
//     started in step 3.
//  2. preview-inject.mjs writes the click-to-edit runtime into the project and
//     patches the Astro config with it — idempotent, and a config it cannot
//     patch safely stays untouched, so a failure here never fails the call.
//  3. preview-dev.mjs installs the project's dependencies when the workspace
//     has none, launches astro dev detached (PACA_PREVIEW=1) when port 4321
//     isn't answering, and polls until it responds.
//  4. the address the browser embeds (see exposePreview).
//
// A restart that could not happen and an install that outlives the call are
// both reported as state rather than as errors: the panel's banner offers a
// retry for the first and polls through the second.
func (s *Service) EnsurePreview(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.PreviewState, error) {
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}

	// Step 1 — the published port.
	forward, env, err := s.ensurePreviewForward(ctx, site, env)
	if err != nil {
		return nil, err
	}
	if forward == nil {
		return &sitedom.PreviewState{Port: previewContainerPort, PendingRestart: true}, nil
	}

	// Step 2 — best effort: the runtime and the config patch. A failure here
	// never fails the call — the preview still works, only the click-to-edit
	// runtime is missing.
	_, _, _ = s.execContentScript(ctx, site, env, dir, "preview-inject.mjs")

	// Step 3 — the dev server.
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "preview-dev.mjs")
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: dev script failed (exit %d): %s", sitedom.ErrPreviewFailed, exitCode, tailOutput(out))
	}
	var parsed struct {
		Ready      bool   `json:"ready"`
		Installing bool   `json:"installing"`
		Log        string `json:"log"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		return nil, fmt.Errorf("%w: malformed dev output: %v", sitedom.ErrPreviewFailed, err)
	}
	if parsed.Installing {
		return &sitedom.PreviewState{Port: previewContainerPort, Installing: true}, nil
	}
	if !parsed.Ready {
		return nil, fmt.Errorf("%w: %s", sitedom.ErrPreviewFailed, strings.TrimSpace(parsed.Log))
	}

	// Step 4 — the address.
	previewURL, err := s.exposePreview(ctx, env, forward)
	if err != nil {
		return nil, err
	}
	return &sitedom.PreviewState{
		Ready:      true,
		Port:       previewContainerPort,
		PreviewURL: previewURL,
	}, nil
}

// ensurePreviewForward returns the forward that publishes the dev port, with
// the environment as it stands once that port is actually applied. A nil
// forward with a nil error means "a restart is owed and did not happen" — the
// caller reports PendingRestart.
func (s *Service) ensurePreviewForward(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment) (*environmentdom.EnvironmentPortForward, *environmentdom.Environment, error) {
	forward, err := s.findPreviewForward(ctx, site, env.ID)
	if err != nil {
		return nil, env, err
	}
	if forward == nil {
		created, err := s.contentEnv.AddPortForward(ctx, site.ProjectID, env.ID, environmentdom.AddPortForwardInput{
			Label:         "Site preview",
			ContainerPort: previewContainerPort,
			CreatedBy:     site.CreatedBy,
		})
		if err != nil {
			return nil, env, fmt.Errorf("%w: publish the preview port: %v", sitedom.ErrPreviewFailed, err)
		}
		forward = created
	}

	// Re-read the row: AddPortForward sets PortsPendingRestart, and the flag is
	// the only honest answer to "is this port live right now".
	env, err = s.contentEnv.GetEnvironment(ctx, site.ProjectID, env.ID)
	if err != nil {
		return nil, env, fmt.Errorf("%w: reload the environment: %v", sitedom.ErrPreviewFailed, err)
	}
	if !env.PortsPendingRestart && forward.HostPort != nil {
		return forward, env, nil
	}

	// The bindings the rows describe are not what the container publishes yet.
	// Restarting recreates it — which is why this happens before the dev server
	// is started, not after: on the docker backend the restart would otherwise
	// take the running server down with it.
	restarted, err := s.contentEnv.RestartEnvironment(ctx, site.ProjectID, env.ID)
	if err != nil {
		// Not a failure of the preview: an environment that is busy, or a
		// restart that agent-runner refused, still has a dev server the user can
		// reach once they restart it by hand. The panel's banner is the right
		// answer, and it is the one the old client-side flow already showed.
		return nil, env, nil
	}
	env = restarted

	forward, err = s.findPreviewForward(ctx, site, env.ID)
	if err != nil {
		return nil, env, err
	}
	if forward == nil {
		return nil, env, fmt.Errorf("%w: the preview port forward disappeared during the restart", sitedom.ErrPreviewFailed)
	}
	if forward.HostPort == nil {
		return nil, env, fmt.Errorf("%w: no free port for the preview — set PORT_FORWARD_RANGE_START/END on agent-runner to a range this host can offer", sitedom.ErrPreviewFailed)
	}
	return forward, env, nil
}

// findPreviewForward is the site's dev-port forward, nil when the environment
// has none yet. A user who added their own forward for 4321 counts: the oldest
// row for that port is the one already carrying the assigned host port.
func (s *Service) findPreviewForward(ctx context.Context, site *sitedom.Site, environmentID uuid.UUID) (*environmentdom.EnvironmentPortForward, error) {
	forwards, _, _, err := s.contentEnv.ListPortForwards(ctx, site.ProjectID, environmentID, nil, 100)
	if err != nil {
		return nil, fmt.Errorf("%w: list the environment's port forwards: %v", sitedom.ErrPreviewFailed, err)
	}
	for _, pf := range forwards {
		if pf.ContainerPort == previewContainerPort {
			return pf, nil
		}
	}
	return nil, nil
}

// exposePreview answers where the browser should point. Everything about the
// answer is a property of the deployment, not of the site:
//
//   - An https deployment with the gateway wired proxies the dev server behind
//     a per-forward hostname (pv-<id>.<base domain>) — the gateway's automatic
//     HTTPS gives it a certificate, so the frame loads as same-scheme TLS with
//     no port opened to the internet and no self-signed warning.
//   - A plain-HTTP deployment has no mixed content to avoid, so the published
//     host:port is the honest, and faster, answer.
//   - An https deployment without the gateway wired gets an empty URL: there is
//     no address that both works and is allowed, and reporting the one that
//     would be silently blocked is worse than reporting none.
func (s *Service) exposePreview(ctx context.Context, env *environmentdom.Environment, forward *environmentdom.EnvironmentPortForward) (string, error) {
	https := strings.HasPrefix(strings.ToLower(s.previewPublicURL), "https://")
	// The shared dist volume is not needed here: a preview is proxied, not
	// served from disk, which is why the gateway's admin client and the base
	// domain are the whole requirement.
	proxyConfigured := https && s.hostingBaseDomain != "" && s.caddyAdmin != nil

	if proxyConfigured {
		host := previewLabel(forward.ID) + "." + s.hostingBaseDomain
		upstream, err := s.previewUpstream(env, forward)
		if err != nil {
			return "", err
		}
		key := caddyplatform.PreviewKey(forward.ID)
		// A Caddy /load reloads the gateway's whole config and drops the
		// connections of every site it serves, and the panel polls this path
		// every second while a dev server boots — so an unchanged route is
		// deliberately not re-applied.
		if applied, ok := s.previewRoutes.Load(key); ok && applied.(string) == host+" "+upstream {
			return "https://" + host, nil
		}
		if err := s.caddyAdmin.UpsertPreviewRoute(ctx, caddyplatform.PreviewRoute{Key: key, Host: host, Upstream: upstream}); err != nil {
			return "", fmt.Errorf("%w: publish the preview route: %v", sitedom.ErrPreviewFailed, err)
		}
		s.previewRoutes.Store(key, host+" "+upstream)
		return "https://" + host, nil
	}

	if https {
		return "", nil
	}
	if s.portForwardHost != "" && forward.HostPort != nil {
		return fmt.Sprintf("http://%s:%d", s.portForwardHost, *forward.HostPort), nil
	}
	return "", nil
}

// previewUpstream is the address the gateway dials for one environment's dev
// server, which is a different address per backend because only one of them
// shares a network with the gateway:
//
//   - Kubernetes: the environment's own Service, by cluster DNS and its
//     container port. The NodePort is irrelevant here — the preview never
//     leaves the cluster, which is what keeps it reachable with no published
//     port and no firewall rule.
//   - Docker: the host, by the name the gateway container resolves through
//     host-gateway (see deploy/docker-compose.prod.yml's extra_hosts), at the
//     port agent-runner published the forward on.
func (s *Service) previewUpstream(env *environmentdom.Environment, forward *environmentdom.EnvironmentPortForward) (string, error) {
	if env.Backend == environmentdom.BackendKubernetes {
		if s.sandboxNamespace == "" {
			return "", fmt.Errorf("%w: the preview proxy needs INTERSTORM_SANDBOX_NAMESPACE set to the namespace the environments run in", sitedom.ErrPreviewFailed)
		}
		return fmt.Sprintf("%s%s.%s.svc.cluster.local:%d",
			k8sEnvironmentNamePrefix, env.ID, s.sandboxNamespace, previewContainerPort), nil
	}
	if forward.HostPort == nil {
		return "", fmt.Errorf("%w: the preview port is not published on the host", sitedom.ErrPreviewFailed)
	}
	return fmt.Sprintf("host.docker.internal:%d", *forward.HostPort), nil
}
