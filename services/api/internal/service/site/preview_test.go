package sitesvc

// The live preview's service half (slice J plus the port-forward/TLS plan):
// EnsurePreview runs the config patch best-effort and the dev-server script for
// real, publishes the dev port, and answers with the address the panel embeds.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	caddyplatform "github.com/InterstormPRO/interstorm/services/api/internal/platform/caddy"
)

// previewHost is the port agent-runner publishes the dev server on in these
// fixtures — non-nil means "the range had a free port".
func previewHost(port int) *int { return &port }

// previewEnvs is a fake whose environment can actually be reached: its range has
// a free port, so the forward ends up published.
func previewEnvs(responses map[string]func(string) (string, int, error)) *fakeContentEnvs {
	return &fakeContentEnvs{
		env:       runningEnv(),
		responses: responses,
		hostPort:  previewHost(2301),
	}
}

const devReady = `{"ready":true}`

func TestEnsurePreviewBringsDevServerUp(t *testing.T) {
	envs := previewEnvs(map[string]func(string) (string, int, error){
		"node /tmp/paca-site-content/preview-inject.mjs": func(string) (string, int, error) {
			return `{"patched":true}`, 0, nil
		},
		"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
			return devReady, 0, nil
		},
	})
	svc, _, site := contentReadySite(t, envs)
	state, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
	if !state.Ready || state.Port != 4321 {
		t.Fatalf("expected a ready preview on 4321, got %+v", state)
	}
	var inject, dev bool
	for _, script := range envs.execs {
		if strings.Contains(script, "node /tmp/paca-site-content/preview-inject.mjs") {
			inject = true
		}
		if strings.Contains(script, "node /tmp/paca-site-content/preview-dev.mjs") {
			dev = true
		}
	}
	if !inject || !dev {
		t.Fatalf("expected both preview scripts to run, got %v", envs.execs)
	}
}

func TestEnsurePreviewFailsWhenServerNotReady(t *testing.T) {
	envs := previewEnvs(map[string]func(string) (string, int, error){
		"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
			return `{"ready":false,"log":"ENOENT: astro not found"}`, 0, nil
		},
	})
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrPreviewFailed) {
		t.Fatalf("expected ErrPreviewFailed, got %v", err)
	}
	if !strings.Contains(err.Error(), "astro not found") {
		t.Fatalf("expected the log tail in the error, got %v", err)
	}
}

// A workspace that has no dependencies is not a broken preview: the script
// starts installing them and the service says so, because the same npm keeps
// running and the next call will find the dev server startable.
func TestEnsurePreviewReportsInstalling(t *testing.T) {
	envs := previewEnvs(map[string]func(string) (string, int, error){
		"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
			return `{"ready":false,"installing":true,"log":"added 3 packages"}`, 0, nil
		},
	})
	svc, _, site := contentReadySite(t, envs)
	state, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("installing must not read as a failure: %v", err)
	}
	if !state.Installing || state.Ready {
		t.Fatalf("expected an installing, not-ready state, got %+v", state)
	}
	if state.Port != 4321 {
		t.Errorf("expected the dev port carried through, got %+v", state)
	}
}

// The dev server has to run the project's own astro: an npx-fetched one boots
// outside the workspace and cannot resolve its imports, which is what left a
// freshly provisioned site with an empty preview frame.
func TestPreviewDevScriptInstallsAndUsesLocalAstro(t *testing.T) {
	for _, want := range []string{
		"'npm', 'install'",
		"node_modules', '.bin', 'astro",
		"installing: isRunning(INSTALL_PID)",
	} {
		if !strings.Contains(previewDevScript, want) {
			t.Errorf("preview-dev script lost %q", want)
		}
	}
	if strings.Contains(previewDevScript, "'npx', 'astro'") {
		t.Error("preview-dev must not start astro through npx")
	}
}

func TestEnsurePreviewInjectFailureIsBestEffort(t *testing.T) {
	envs := previewEnvs(map[string]func(string) (string, int, error){
		"node /tmp/paca-site-content/preview-inject.mjs": func(string) (string, int, error) {
			return "", 1, errors.New("exec blew up")
		},
		"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
			return devReady, 0, nil
		},
	})
	svc, _, site := contentReadySite(t, envs)
	if _, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
}

// -------------------------------------------------------------------------
// The port forward (the half the panel used to own)
// -------------------------------------------------------------------------

// The dev server's port has to be published before the browser can reach it, and
// the restart that applies it has to happen first: on the docker backend it
// recreates the container, so restarting afterwards would take the server the
// call just started back down.
func TestEnsurePreviewPublishesThePortBeforeStartingTheServer(t *testing.T) {
	envs := previewEnvs(map[string]func(string) (string, int, error){
		"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
			return devReady, 0, nil
		},
	})
	svc, _, site := contentReadySite(t, envs)
	if _, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
	if envs.restarts != 1 {
		t.Errorf("expected exactly one restart, got %d", envs.restarts)
	}
	if len(envs.forwards) != 1 || envs.forwards[0].ContainerPort != previewContainerPort {
		t.Fatalf("expected one forward for %d, got %+v", previewContainerPort, envs.forwards)
	}
	if envs.forwards[0].HostPort == nil || *envs.forwards[0].HostPort != 2301 {
		t.Errorf("expected the restart to publish the assigned port, got %+v", envs.forwards[0])
	}
}

// A site whose forward is already live costs no restart — the studio polls this
// path every second and a restart would drop the very server it is watching.
func TestEnsurePreviewSkipsTheRestartWhenThePortIsAlreadyLive(t *testing.T) {
	host := 2305
	env := runningEnv()
	env.PortsPendingRestart = false
	envs := previewEnvs(map[string]func(string) (string, int, error){
		"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
			return devReady, 0, nil
		},
	})
	envs.env = env
	envs.forwards = []*environmentdom.EnvironmentPortForward{{
		ID: uuid.New(), EnvironmentID: env.ID, ContainerPort: previewContainerPort, HostPort: &host,
	}}
	svc, _, site := contentReadySite(t, envs)
	if _, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
	if envs.restarts != 0 {
		t.Errorf("expected no restart, got %d", envs.restarts)
	}
	if len(envs.forwards) != 1 {
		t.Errorf("expected the existing forward reused, got %d rows", len(envs.forwards))
	}
}

// A restart that cannot happen is the panel's retry banner, not a failed preview:
// the environment is there, the port simply is not applied yet.
func TestEnsurePreviewReportsPendingRestartWhenTheRestartFails(t *testing.T) {
	envs := previewEnvs(nil)
	envs.restartErr = errors.New("environment is busy")
	svc, _, site := contentReadySite(t, envs)
	state, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("a restart that is owed is not a failure: %v", err)
	}
	if !state.PendingRestart || state.Ready {
		t.Fatalf("expected pending_restart, got %+v", state)
	}
	// readyWorkspace itself runs git, so the claim has to be about the dev
	// server: nothing may launch it while the restart is still owed.
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "preview-dev.mjs") {
			t.Fatalf("the dev server must not start before the restart lands: %q", script)
		}
	}
}

// The production case this whole path exists for: rows whose host port was never
// assigned. After the restart there is still nowhere to publish, and the user has
// to be told that in deployment terms rather than shown a broken frame.
func TestEnsurePreviewFailsWhenTheRangeHasNoFreePort(t *testing.T) {
	envs := previewEnvs(nil)
	envs.hostPort = nil
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrPreviewFailed) {
		t.Fatalf("expected ErrPreviewFailed, got %v", err)
	}
	if !strings.Contains(err.Error(), "PORT_FORWARD_RANGE") {
		t.Fatalf("expected the range hint in the error, got %v", err)
	}
}

// -------------------------------------------------------------------------
// The address the browser embeds
// -------------------------------------------------------------------------

// previewService is the plain wiring: a site ready to work in, a dev server that
// answers, and no gateway — an https preview needs a base domain and an admin
// client, so the tests about their absence must be able to omit them.
func previewService(t *testing.T, envs *fakeContentEnvs) (*Service, *sitedom.Site) {
	t.Helper()
	if envs.responses == nil {
		envs.responses = map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
				return devReady, 0, nil
			},
		}
	}
	svc, _, site := contentReadySite(t, envs)
	return svc, site
}

func previewProxyService(t *testing.T, envs *fakeContentEnvs, admin *fakeCaddyAdmin, publicURL, portForwardHost, namespace string) (*Service, *sitedom.Site) {
	t.Helper()
	svc, site := previewService(t, envs)
	svc.WithInterstormHosting("interstorm.site", t.TempDir(), admin)
	svc.WithPreviewConfig(publicURL, portForwardHost, namespace)
	return svc, site
}

func TestEnsurePreviewProxiesDockerUpstreamOverHTTPS(t *testing.T) {
	envs := previewEnvs(nil)
	admin := &fakeCaddyAdmin{}
	svc, site := previewProxyService(t, envs, admin, "https://agent.interstorm.site", "agent.interstorm.site", "")
	state, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
	if len(admin.previews) != 1 {
		t.Fatalf("expected one preview route, got %+v", admin.previews)
	}
	route := admin.previews[0]
	if !strings.HasPrefix(route.Host, "pv-") || !strings.HasSuffix(route.Host, ".interstorm.site") {
		t.Errorf("unexpected preview host %q", route.Host)
	}
	if len(route.Host) != len("pv-")+12+len(".interstorm.site") {
		t.Errorf("expected a 12-hex label, got %q", route.Host)
	}
	if route.Upstream != "host.docker.internal:2301" {
		t.Errorf("expected the published docker port as upstream, got %q", route.Upstream)
	}
	if route.Key != caddyplatform.PreviewKey(envs.forwards[0].ID) {
		t.Errorf("expected the route keyed by the forward, got %q", route.Key)
	}
	if state.PreviewURL != "https://"+route.Host {
		t.Errorf("expected the proxied https address, got %q", state.PreviewURL)
	}
}

func TestEnsurePreviewProxiesKubernetesUpstream(t *testing.T) {
	env := runningEnv()
	env.Backend = environmentdom.BackendKubernetes
	envs := previewEnvs(nil)
	envs.env = env
	admin := &fakeCaddyAdmin{}
	svc, site := previewProxyService(t, envs, admin, "https://agent.interstorm.site", "", "interstorm-sandbox")
	if _, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
	if len(admin.previews) != 1 {
		t.Fatalf("expected one preview route, got %+v", admin.previews)
	}
	// The NodePort is irrelevant on this path: the gateway reaches the dev
	// server inside the cluster, which is what keeps a preview reachable with no
	// port open to the internet.
	if want := k8sEnvironmentNamePrefix + env.ID.String() + ".interstorm-sandbox.svc.cluster.local:4321"; admin.previews[0].Upstream != want {
		t.Errorf("upstream = %q, want %q", admin.previews[0].Upstream, want)
	}
}

func TestEnsurePreviewKubernetesWithoutNamespaceFails(t *testing.T) {
	env := runningEnv()
	env.Backend = environmentdom.BackendKubernetes
	envs := previewEnvs(nil)
	envs.env = env
	svc, site := previewProxyService(t, envs, &fakeCaddyAdmin{}, "https://agent.interstorm.site", "", "")
	_, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrPreviewFailed) {
		t.Fatalf("expected ErrPreviewFailed, got %v", err)
	}
	if !strings.Contains(err.Error(), "INTERSTORM_SANDBOX_NAMESPACE") {
		t.Fatalf("expected the namespace hint, got %v", err)
	}
}

// The panel polls this endpoint every second and a half while a dev server boots.
// A Caddy /load reloads the whole gateway config — dropping the connections of
// every published site — so a route that is already applied must not be pushed
// again.
func TestEnsurePreviewDoesNotReloadTheGatewayOnPoll(t *testing.T) {
	envs := previewEnvs(nil)
	admin := &fakeCaddyAdmin{}
	svc, site := previewProxyService(t, envs, admin, "https://agent.interstorm.site", "", "")
	for i := 0; i < 3; i++ {
		if _, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID); err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
	}
	if len(admin.previews) != 1 {
		t.Fatalf("expected the route applied once across 3 polls, got %d", len(admin.previews))
	}
}

// An https page cannot frame a plain-HTTP address: the browser blocks it. With no
// gateway to proxy through there is no honest URL to hand back, so the service
// reports none rather than one that would silently fail.
func TestEnsurePreviewHTTPSWithoutProxyHasNoURL(t *testing.T) {
	envs := previewEnvs(nil)
	svc, site := previewService(t, envs)
	svc.WithPreviewConfig("https://agent.interstorm.site", "agent.interstorm.site", "")
	state, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
	if !state.Ready {
		t.Fatalf("the dev server is up; only the address is missing: %+v", state)
	}
	if state.PreviewURL != "" {
		t.Errorf("expected no embeddable address, got %q", state.PreviewURL)
	}
}

// A plain-HTTP installation has no mixed content to avoid, so the direct host:port
// is both the working and the faster answer.
func TestEnsurePreviewPlainHTTPUsesTheDirectAddress(t *testing.T) {
	envs := previewEnvs(nil)
	admin := &fakeCaddyAdmin{}
	svc, site := previewProxyService(t, envs, admin, "http://192.168.1.20", "192.168.1.20", "")
	state, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
	if state.PreviewURL != "http://192.168.1.20:2301" {
		t.Errorf("expected the direct address, got %q", state.PreviewURL)
	}
	if len(admin.previews) != 0 {
		t.Errorf("a plain-HTTP install must not touch the gateway, got %+v", admin.previews)
	}
}

// A gateway that refuses is a real failure: there is no other address to fall
// back to on an https install, and reporting a preview that cannot be opened
// would be worse.
func TestEnsurePreviewRouteFailureIsReported(t *testing.T) {
	envs := previewEnvs(nil)
	svc, site := previewProxyService(t, envs, &fakeCaddyAdmin{err: errors.New("admin unavailable")},
		"https://agent.interstorm.site", "", "")
	_, err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrPreviewFailed) {
		t.Fatalf("expected ErrPreviewFailed, got %v", err)
	}
}

// The label has to be unguessable and stable: it is the preview's only access
// control in v1, and the panel polls the same forward repeatedly.
func TestPreviewLabelIsStableAndUnguessable(t *testing.T) {
	id := uuid.MustParse("0a1b2c3d-4e5f-6789-abcd-ef0123456789")
	if got, want := previewLabel(id), "pv-0a1b2c3d4e5f"; got != want {
		t.Errorf("previewLabel = %q, want %q", got, want)
	}
	if previewLabel(id) != previewLabel(id) {
		t.Error("previewLabel is not stable")
	}
	if previewLabel(uuid.New()) == previewLabel(uuid.New()) {
		t.Error("two different forwards share a label")
	}
}

// pv- is the preview's namespace under the base domain. A site allowed to mint
// one could shadow a live preview — or be served one belonging to someone else.
func TestValidateSiteSlugRejectsThePreviewPrefix(t *testing.T) {
	for _, slug := range []string{"pv-0a1b2c3d4e5f", "PV-x", " pv-y"} {
		if _, err := validateSiteSlug(slug); !errors.Is(err, sitedom.ErrSiteSlugInvalid) {
			t.Errorf("validateSiteSlug(%q) = %v, want ErrSiteSlugInvalid", slug, err)
		}
	}
	// The reservation is a prefix, not a substring: an ordinary slug that happens
	// to contain the letters keeps working.
	if got, err := validateSiteSlug("stack-pv-1"); err != nil || got != "stack-pv-1" {
		t.Errorf("validateSiteSlug(\"stack-pv-1\") = %q, %v; want it accepted", got, err)
	}
}
