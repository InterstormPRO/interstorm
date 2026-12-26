// environment_handlers.go adds agent-runner's internal, server-to-server
// static-environment provisioning logic — split out of server.go so that
// file (already covering the ACP bridge WebSocket, its status/disconnect
// endpoints, and the LLM model catalog) doesn't grow unbounded.
//
// Two transports coexist here, split by whether an operation waits on a
// Pod/container becoming ready: stop/delete/folders/browse/ssh-keys-sync/
// port-forwards-assign are each a single fast, bounded call, registered as
// ordinary HTTP handlers on the shared mux Server.Routes builds (see
// registerEnvironmentRoutes below, called from there) — called only by
// services/api, over the docker-internal/cluster-internal network, guarded
// by the same requireInternalToken check (X-Internal-Token) as
// /agent-bridge/status/* and /agent-bridge/disconnect/*. create, start,
// and restart-ports, in contrast, each wait on
// waitForPodIP/sandbox.WaitForReady (up to several minutes) — those are
// dispatched via ExecuteEnvironmentCommand, called from
// messaging.EnvironmentCommandConsumer over StreamAgentEnvironmentCommands
// instead of HTTP (see that consumer's own doc comment for why). Contrast
// both with terminal.go's browser terminal WebSocket, which is reached
// directly by a browser and therefore can't use requireInternalToken —
// it's authenticated by a short-lived signed ticket instead.
//
// agent-runner's job here is intentionally thin either way: services/api's
// own Postgres layer owns the canonical `environments` row lifecycle,
// including the INSERT — this file only provisions or changes the backend
// resource (a Docker container + volume, or a Kubernetes Deployment +
// PersistentVolumeClaim) and reports back what was created/changed.
// Nothing in this file touches Postgres.
package acpbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/executor/providercli"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/messaging"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/portcheck"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
)

// registerEnvironmentRoutes adds the internal environment-provisioning
// endpoints to mux. create/start/restart-ports are deliberately absent —
// each waits on a Pod/container becoming ready (waitForPodIP/
// sandbox.WaitForReady, up to several minutes), which doesn't fit a
// synchronous HTTP call from services/api well; those 3 are instead
// dispatched via ExecuteEnvironmentCommand, called from
// messaging.EnvironmentCommandConsumer (see cmd/agent-runner/main.go's
// wiring). The endpoints registered here are each a single fast, bounded
// operation, so a direct HTTP call still fits them fine.
func (s *Server) registerEnvironmentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /internal/environments/{id}/stop", s.requireInternalToken(s.handleStopEnvironment))
	mux.HandleFunc("DELETE /internal/environments/{id}", s.requireInternalToken(s.handleDeleteEnvironment))
	mux.HandleFunc("POST /internal/environments/{id}/folders", s.requireInternalToken(s.handleCreateEnvironmentFolder))
	mux.HandleFunc("POST /internal/environments/{id}/exec", s.requireInternalToken(s.handleExecEnvironment))
	mux.HandleFunc("POST /internal/environments/{id}/files", s.requireInternalToken(s.handleCopyEnvironmentFiles))
	mux.HandleFunc("GET /internal/environments/{id}/browse", s.requireInternalToken(s.handleBrowseEnvironment))
	mux.HandleFunc("GET /internal/environments/{id}/cli-auth/verify", s.requireInternalToken(s.handleVerifyCLIAuth))
	mux.HandleFunc("POST /internal/environments/{id}/ssh-keys/sync", s.requireInternalToken(s.handleSyncEnvironmentSSHKeys))
	mux.HandleFunc("POST /internal/environments/{id}/port-forwards/assign", s.requireInternalToken(s.handlePortForwardsAssign))
}

// writeJSON encodes v as the response body with the given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeJSONError writes {"error": msg} — the error shape every endpoint in
// this file uses on a 4xx/5xx response.
func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) requireSandboxMgr(w http.ResponseWriter) bool {
	if s.SandboxMgr != nil {
		return true
	}
	writeJSONError(w, http.StatusInternalServerError, "sandbox backend not configured")
	return false
}

// -----------------------------------------------------------------------
// SSH port assignment and port-forward mapping (docs/ai-agent/
// environment-management.md's "Terminal / SSH Access" and "Port
// Forwarding" sections) — deciding which host port maps to which
// container port. Nothing in this file relays any traffic itself: once a
// mapping is decided, the backend (docker or kubernetes) is what actually
// publishes it (see sandbox.EnvironmentConfig.PortMappings and
// EnvironmentBackend.RestartEnvironmentPorts's own doc comments) — no
// separate register/deregister step against anything agent-runner's own
// process holds open.
// -----------------------------------------------------------------------

// portForwardStore is the slice of *postgres.PortForwardRepository this file
// actually uses — declared as a seam so Server.PortForwardRepo can be
// faked, which is the only way the port-collision reassignment below (release →
// rebuild → retry once) gets a test without a live database. The real
// repository satisfies it as-is; nothing else needs to.
type portForwardStore interface {
	ListForEnvironment(ctx context.Context, environmentID uuid.UUID) ([]*postgres.PortForward, error)
	AssignHostPort(ctx context.Context, id uuid.UUID, rangeStart, rangeEnd int, exclude []int) (int, error)
	ReleaseHostPort(ctx context.Context, id uuid.UUID) error
}

// assignSSHPort assigns environmentID's ssh_port if it doesn't have one
// yet and the feature is configured on this deployment (both
// SSHPortRangeStart/End nonzero — see config.Settings.SSHBastionPortRangeStart's
// own doc comment), returning 0 otherwise. Only ever called once per
// environment in practice (from ExecuteCreateEnvironment, before the
// backing container/Pod exists at all — the port must be known before
// CreateEnvironment can bake it in as a published binding), but written to
// be a safe no-op if called again against an environment that already has
// one.
func (s *Server) assignSSHPort(ctx context.Context, id uuid.UUID) int {
	if s.EnvironmentRepo == nil || s.SSHPortRangeStart == 0 || s.SSHPortRangeEnd < s.SSHPortRangeStart {
		return 0
	}
	env, err := s.EnvironmentRepo.FindEnvironmentByID(ctx, id)
	if err != nil {
		s.Log.Warn("acpbridge: assignSSHPort: failed to look up environment", "environment_id", id, "error", err)
		return 0
	}
	if env.SSHPort != nil {
		return *env.SSHPort
	}
	port, err := s.EnvironmentRepo.AssignSSHPort(ctx, id, s.SSHPortRangeStart, s.SSHPortRangeEnd,
		s.portExcludes(ctx, s.SSHPortRangeStart, s.SSHPortRangeEnd))
	if err != nil {
		s.Log.Warn("acpbridge: failed to assign ssh port", "environment_id", id, "error", err)
		return 0
	}
	return port
}

// portExcludes asks Server.PortProbe which ports inside [start, end] are held by
// something the environments/port-forward tables can't see, for passing straight
// into AssignSSHPort/AssignHostPort. Best effort in every direction: no probe
// configured, a degenerate range, or a probe failure all mean "exclude nothing",
// because a port that turns out to be taken is a retryable create failure while
// refusing to pick any port at all is an environment with no preview.
func (s *Server) portExcludes(ctx context.Context, start, end int) []int {
	exclude, err := portcheck.Excluded(ctx, s.PortProbe, start, end)
	if err != nil {
		s.Log.Warn("acpbridge: port probe failed, assigning without host-side exclusions",
			"range_start", start, "range_end", end, "error", err)
	}
	return exclude
}

// reassignConflictingHostPorts frees every port this environment holds that the
// host says is already taken, so the caller's single retry of a failed
// create/start/restart-ports gets freshly assigned numbers instead of the same
// ones. It runs *after* the backend call failed, which matters: on docker the
// container has by then been stopped or removed (so its own released bindings
// aren't counted as busy), and on kubernetes the Service update never landed.
//
// Reports whether anything was released — false means a retry would rebuild the
// identical PortMappings set and is therefore pointless.
func (s *Server) reassignConflictingHostPorts(ctx context.Context, environmentID uuid.UUID) bool {
	if s.PortProbe == nil {
		return false
	}
	released := false

	if s.PortForwardRepo != nil && s.PortForwardRangeEnd >= s.PortForwardRangeStart && s.PortForwardRangeStart != 0 {
		busy, err := s.PortProbe.Busy(ctx, s.PortForwardRangeStart, s.PortForwardRangeEnd)
		if err != nil {
			s.Log.Warn("acpbridge: port probe failed while reassigning port forwards", "environment_id", environmentID, "error", err)
		}
		forwards, err := s.PortForwardRepo.ListForEnvironment(ctx, environmentID)
		if err != nil {
			s.Log.Warn("acpbridge: failed to list port forwards while reassigning", "environment_id", environmentID, "error", err)
		}
		for _, pf := range forwards {
			if pf.HostPort == nil || !busy[*pf.HostPort] {
				continue
			}
			if err := s.PortForwardRepo.ReleaseHostPort(ctx, pf.ID); err != nil {
				s.Log.Warn("acpbridge: failed to release conflicting host port",
					"environment_id", environmentID, "port_forward_id", pf.ID, "host_port", *pf.HostPort, "error", err)
				continue
			}
			s.Log.Info("acpbridge: released a port the host already holds, reassigning on retry",
				"environment_id", environmentID, "port_forward_id", pf.ID, "host_port", *pf.HostPort)
			released = true
		}
	}

	if s.EnvironmentRepo != nil && s.SSHPortRangeEnd >= s.SSHPortRangeStart && s.SSHPortRangeStart != 0 {
		busy, err := s.PortProbe.Busy(ctx, s.SSHPortRangeStart, s.SSHPortRangeEnd)
		if err != nil {
			s.Log.Warn("acpbridge: ssh port probe failed while reassigning", "environment_id", environmentID, "error", err)
		}
		env, err := s.EnvironmentRepo.FindEnvironmentByID(ctx, environmentID)
		if err != nil {
			s.Log.Warn("acpbridge: failed to read environment while reassigning its ssh port",
				"environment_id", environmentID, "error", err)
		} else if env.SSHPort != nil && busy[*env.SSHPort] {
			if err := s.EnvironmentRepo.ReleaseSSHPort(ctx, environmentID); err != nil {
				s.Log.Warn("acpbridge: failed to release conflicting ssh port",
					"environment_id", environmentID, "ssh_port", *env.SSHPort, "error", err)
			} else {
				s.Log.Info("acpbridge: released an ssh port the host already holds, reassigning on retry",
					"environment_id", environmentID, "ssh_port", *env.SSHPort)
				released = true
			}
		}
	}

	return released
}

// ensureCLIHomeDirs creates the provider-CLI home directories on the
// environment's volume (see sandbox.EnsureCLIHomeDirs) so a CLI login made
// from the environment terminal before any conversation has run lands on
// the persistent volume. Best-effort, like bootstrapSSHKeys: a failure is
// logged, and syncProviderCLIConfig repeats the mkdir for its own provider
// on every conversation attach.
func (s *Server) ensureCLIHomeDirs(ctx context.Context, environmentID uuid.UUID, backendRef string) {
	var dirs []string
	for _, a := range providercli.All() {
		dirs = append(dirs, providercli.HomeRoot+"/"+a.Name())
	}
	if err := sandbox.EnsureCLIHomeDirs(ctx, s.SandboxMgr, backendRef, dirs); err != nil {
		s.Log.Warn("acpbridge: failed to create cli home dirs", "environment_id", environmentID, "error", err)
	}
}

// bootstrapSSHKeys renders backendRef's authorized_keys from every SSH key
// registered on environmentID and starts its sshd — reached only through
// runPostStartBootstrap, i.e. right after a fresh container/Pod exists with
// nothing pushed to it yet: from ExecuteCreateEnvironment (a brand-new
// container), from StartEnvironmentByID (a container that may have been
// recreated by StartEnvironment's own self-heal) and, on the docker backend
// only, from ExecuteRestartEnvironmentPorts (a recreated container — the
// kubernetes backend never touches the Pod on a restart, so its own
// authorized_keys are already intact and this is skipped there). Best-effort:
// a failure here is logged, never returned as the caller's own error — the
// container/Pod lifecycle operation itself already succeeded by the time this
// runs, and the handleSyncEnvironmentSSHKeys
// endpoint (unchanged by this file's port-mapping rework) can always
// re-push authorized_keys later.
func (s *Server) bootstrapSSHKeys(ctx context.Context, environmentID uuid.UUID, backendRef string) {
	if s.SSHKeyRepo == nil {
		return
	}
	keys, err := s.SSHKeyRepo.ListPublicKeys(ctx, environmentID)
	if err != nil {
		s.Log.Warn("acpbridge: failed to list ssh keys", "environment_id", environmentID, "error", err)
		keys = nil
	}
	if err := sandbox.BootstrapEnvironmentSSH(ctx, s.SandboxMgr, backendRef, keys); err != nil {
		s.Log.Warn("acpbridge: failed to bootstrap environment sshd", "environment_id", environmentID, "error", err)
	}
}

// environmentBootstrapTimeout bounds the post-create/post-start in-container
// steps runPostStartBootstrap performs. Both steps are best-effort — neither
// can fail the lifecycle operation that already succeeded — but they run
// while ExecuteStartEnvironment holds the environment's advisory start lock
// and while the command consumer holds one of its semaphore slots, and each
// one shells into the container via sandbox.Backend.Exec. Without a ceiling
// of their own, a container that accepts an exec but never completes one
// would hold that lock and that slot for as long as the process lives, which
// is how a single wedged start starved every later environment command.
const environmentBootstrapTimeout = 60 * time.Second

// runPostStartBootstrap performs the two per-environment preparations every
// freshly running container/Pod needs: the provider-CLI home directories (see
// ensureCLIHomeDirs) and, for environments that have an SSH port published,
// the authorized_keys render plus sshd start (see bootstrapSSHKeys). They are
// independent of each other, so they run concurrently under one shared
// deadline rather than back-to-back under two.
//
// sshPort of 0 means SSH isn't configured for this environment, so the sshd
// step is skipped rather than attempted and failed. Callers that must skip
// both steps entirely — the kubernetes backend on a port-mapping restart,
// where the Pod was never recreated and kept everything it needs — guard the
// call itself instead of passing flags that would always travel together.
func (s *Server) runPostStartBootstrap(ctx context.Context, environmentID uuid.UUID, backendRef string, sshPort int) {
	if backendRef == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, environmentBootstrapTimeout)
	defer cancel()

	started := time.Now()
	var wg sync.WaitGroup
	steps := []func(context.Context){
		func(ctx context.Context) { s.ensureCLIHomeDirs(ctx, environmentID, backendRef) },
	}
	if sshPort != 0 {
		steps = append(steps, func(ctx context.Context) { s.bootstrapSSHKeys(ctx, environmentID, backendRef) })
	}
	for _, step := range steps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			step(ctx)
		}()
	}
	wg.Wait()

	s.Log.Info("acpbridge: environment bootstrap finished",
		"environment_id", environmentID, "backend_ref", backendRef,
		"duration", time.Since(started).String())
}

// BootstrapEnvironment is runPostStartBootstrap for callers outside this
// package's own lifecycle handlers — in practice the executor's conversation
// attach path, which starts a container through sandbox.Backend directly and so
// otherwise never performs these preparations at all (see
// executor.Options.PostStartBootstrap).
//
// sshPort is read back from the environment row rather than passed in: an attach
// has it as a database value, not as a freshly assigned one. The read failing is
// the only error this returns, and the only step it then skips — the SSH part is
// the one a wrong ssh_port would get wrong, so guessing 0 (silently leaving
// sshd unbootstrapped) is worse than reporting it. Both in-container steps stay
// best-effort inside runPostStartBootstrap, which logs rather than failing.
func (s *Server) BootstrapEnvironment(ctx context.Context, environmentID uuid.UUID, backendRef string) error {
	if s.EnvironmentRepo == nil {
		s.Log.Warn("acpbridge: no environment repository, skipping requested bootstrap",
			"environment_id", environmentID, "backend_ref", backendRef)
		return nil
	}
	env, err := s.EnvironmentRepo.FindEnvironmentByID(ctx, environmentID)
	if err != nil {
		return fmt.Errorf("acpbridge: read environment %s for bootstrap: %w", environmentID, err)
	}
	sshPort := 0
	if env.SSHPort != nil {
		sshPort = *env.SSHPort
	}
	s.runPostStartBootstrap(ctx, environmentID, backendRef, sshPort)
	return nil
}

// buildPortMappings assembles the full desired container-port -> host-port
// set for environmentID: sshPort (0 if SSH isn't configured or not yet
// assigned) plus one entry per environment_port_forwards row, self-
// assigning a host port for any row that doesn't have one yet (mirrors
// assignSSHPort's own "safe to call repeatedly" idiom) when
// PortForwardRangeStart/End are configured. Used by ExecuteCreateEnvironment
// (sshPort only — a brand-new environment has no forwards yet) and
// ExecuteRestartEnvironmentPorts (the full set).
//
// The second return value reports whether this call assigned at least one
// host port to a row that had none. StartEnvironmentByID uses it to flag
// ports_pending_restart: assigning a port is only bookkeeping until the
// backend publishes it, and a plain start of an already-existing container/
// Pod never applies a new binding (see EnvironmentConfig.PortMappings).
func (s *Server) buildPortMappings(ctx context.Context, environmentID uuid.UUID, sshPort int) ([]sandbox.PortMapping, bool) {
	var mappings []sandbox.PortMapping
	if sshPort != 0 {
		mappings = append(mappings, sandbox.PortMapping{ContainerPort: sandbox.EnvironmentSSHPort, HostPort: sshPort})
	}
	if s.PortForwardRepo == nil {
		return mappings, false
	}
	forwards, err := s.PortForwardRepo.ListForEnvironment(ctx, environmentID)
	if err != nil {
		s.Log.Warn("acpbridge: buildPortMappings: failed to list port forwards", "environment_id", environmentID, "error", err)
		return mappings, false
	}
	// Asked once for the whole set, not once per row: a fresh bind per row would
	// re-ask the kernel about ports this same call is about to hand out.
	exclude := s.portExcludes(ctx, s.PortForwardRangeStart, s.PortForwardRangeEnd)
	assigned := false
	for _, pf := range forwards {
		if pf.HostPort == nil {
			if s.PortForwardRangeStart == 0 || s.PortForwardRangeEnd < s.PortForwardRangeStart {
				// Feature not configured on this deployment — see
				// config.Settings.PortForwardRangeStart's own doc comment.
				// Never assign a port, never publish this row.
				continue
			}
			port, err := s.PortForwardRepo.AssignHostPort(ctx, pf.ID, s.PortForwardRangeStart, s.PortForwardRangeEnd, exclude)
			if err != nil {
				s.Log.Warn("acpbridge: failed to assign port forward host port", "environment_id", environmentID, "port_forward_id", pf.ID, "error", err)
				continue
			}
			pf.HostPort = &port
			assigned = true
			// Keep the freshly claimed number out of the next row's pick too —
			// the probe's answer predates this call's own assignments.
			exclude = append(exclude, port)
		}
		mappings = append(mappings, sandbox.PortMapping{ContainerPort: pf.ContainerPort, HostPort: *pf.HostPort})
	}
	return mappings, assigned
}

// -----------------------------------------------------------------------
// create — dispatched from StreamAgentEnvironmentCommands, see
// ExecuteEnvironmentCommand
// -----------------------------------------------------------------------

type createEnvironmentRequest struct {
	EnvironmentID string `json:"environment_id"`
	ProjectID     string `json:"project_id"`
	Image         string `json:"image"`
	CPULimit      string `json:"cpu_limit"`
	MemoryLimit   string `json:"memory_limit"`
	DiskLimitGB   int    `json:"disk_limit_gb"`
	DockerEnabled bool   `json:"docker_enabled"`
	SecretKey     string `json:"secret_key"`
}

type createEnvironmentResponse struct {
	Backend    string `json:"backend"`
	BackendRef string `json:"backend_ref"`
	VolumeRef  string `json:"volume_ref"`
	BaseURL    string `json:"base_url"`
	// SSHPort is 0 when the SSH feature isn't configured on this
	// deployment (config.Settings.SSHBastionPortRangeStart/End) — see
	// assignSSHPort's own doc comment. Port forwards have no equivalent
	// field here — they're user-managed, possibly many per environment,
	// so the frontend reads them back via their own list endpoint instead
	// of this lifecycle response.
	SSHPort int `json:"ssh_port"`
}

// ExecuteCreateEnvironment provisions environment_id's backing
// container/Pod and volume via sandbox.EnvironmentBackend.CreateEnvironment
// and reports back what was created — backend, backend_ref, and volume_ref
// all come straight from the returned EnvironmentHandle, which the docker
// and kubernetes implementations populate with the real, authoritative
// values (not reconstructed here by naming-convention guesswork — see
// EnvironmentHandle's own doc comment for why that matters for a later
// DeleteEnvironment call). Called only from ExecuteEnvironmentCommand,
// dispatched from messaging.EnvironmentCommandConsumer — see that
// consumer's own doc comment for why this runs over a Valkey stream
// rather than as an HTTP handler like this file's other endpoints
// (CreateEnvironment's waitForPodIP/sandbox.WaitForReady wait can take
// several minutes).
//
// The SSH port, if configured, is assigned *before* CreateEnvironment is
// even called — a real ordering requirement, not a stylistic choice:
// unlike the old relay design (which registered a port against an
// already-running container after the fact), the port must already be
// known so CreateEnvironment can bake it in as a published binding (a
// Docker -p flag, a Kubernetes Service entry — see
// sandbox.EnvironmentConfig.PortMappings). A brand-new environment has no
// port-forward rows yet (nothing to add one against before it exists), so
// buildPortMappings only ever contributes the SSH entry here.
func (s *Server) ExecuteCreateEnvironment(ctx context.Context, req createEnvironmentRequest) (*createEnvironmentResponse, error) {
	if s.SandboxMgr == nil {
		return nil, errors.New("sandbox backend not configured")
	}
	if req.EnvironmentID == "" {
		return nil, errors.New("environment_id is required")
	}
	environmentID, err := uuid.Parse(req.EnvironmentID)
	if err != nil {
		return nil, errors.New("invalid environment_id")
	}

	sshPort := s.assignSSHPort(ctx, environmentID)

	cfg := sandbox.EnvironmentConfig{
		EnvironmentID:   req.EnvironmentID,
		Image:           req.Image,
		CPULimit:        req.CPULimit,
		MemoryLimit:     req.MemoryLimit,
		DiskLimitGB:     req.DiskLimitGB,
		DockerEnabled:   req.DockerEnabled,
		SecretKey:       req.SecretKey,
		MCPDevSourceDir: s.MCPDevSourceDir,
	}
	cfg.PortMappings, _ = s.buildPortMappings(ctx, environmentID, sshPort)

	handle, err := s.SandboxMgr.CreateEnvironment(ctx, cfg)
	if err != nil && portcheck.IsPortAllocationError(err) &&
		s.reassignConflictingHostPorts(ctx, environmentID) {
		// A port the tables considered free was already taken on the host. Its
		// row has been released above, so rebuild the set (which re-assigns
		// around the now-known-busy ports) and give the create one more try.
		s.Log.Warn("acpbridge: environment port collided with the host, reassigning and retrying create",
			"environment_id", req.EnvironmentID, "error", err)
		sshPort = s.assignSSHPort(ctx, environmentID)
		cfg.PortMappings, _ = s.buildPortMappings(ctx, environmentID, sshPort)
		handle, err = s.SandboxMgr.CreateEnvironment(ctx, cfg)
	}
	if err != nil {
		s.Log.Error("acpbridge: failed to create environment", "environment_id", req.EnvironmentID, "error", err)
		return nil, err
	}

	s.runPostStartBootstrap(ctx, environmentID, handle.BackendRef, sshPort)

	return &createEnvironmentResponse{
		Backend:    handle.Backend,
		BackendRef: handle.BackendRef,
		VolumeRef:  handle.VolumeRef,
		BaseURL:    handle.BaseURL,
		SSHPort:    sshPort,
	}, nil
}

// -----------------------------------------------------------------------
// start — dispatched from StreamAgentEnvironmentCommands, see
// ExecuteEnvironmentCommand
// -----------------------------------------------------------------------

type startEnvironmentRequest struct {
	EnvironmentID string `json:"environment_id"`
	BackendRef    string `json:"backend_ref"`
	Image         string `json:"image"`
	CPULimit      string `json:"cpu_limit"`
	MemoryLimit   string `json:"memory_limit"`
	DiskLimitGB   int    `json:"disk_limit_gb"`
	DockerEnabled bool   `json:"docker_enabled"`
	SecretKey     string `json:"secret_key"`
}

type startEnvironmentResponse struct {
	BaseURL string `json:"base_url"`
	// SSHPort — see createEnvironmentResponse's own doc comment.
	SSHPort int `json:"ssh_port"`
	// BackendRef is only ever different from the request's own when the
	// docker backend had to self-heal a container removed outside of Interstorm PRO
	// (see docker.Manager.recreateGoneEnvironmentContainer) — a plain
	// restart of a still-existing container always echoes req.BackendRef
	// back unchanged. Empty in that ordinary case so services/api's own
	// "did this change" check (mirroring ExecuteRestartEnvironmentPorts's
	// response) has nothing to act on.
	BackendRef string `json:"backend_ref,omitempty"`
}

// ExecuteStartEnvironment validates req, then hands off to
// StartEnvironmentByID for the actual work — see that method's own doc
// comment for what happens (port-mapping republishing, self-heal, SSH
// re-bootstrap). Called only from ExecuteEnvironmentCommand, dispatched
// from messaging.EnvironmentCommandConsumer — see that consumer's own doc
// comment for why this runs over a Valkey stream rather than as an HTTP
// handler like this file's other endpoints (StartEnvironmentByID's
// waitForPodIP/sandbox.WaitForReady wait can take several minutes).
//
// Holds EnvironmentRepo.LockEnvironmentForStart across the
// StartEnvironmentByID call below — blocking, not
// TryLockEnvironmentForStart's non-blocking sibling, since an explicit
// user-triggered Start has no "skip it, a later pass will retry" option
// the way cmd/agent-runner/main.go's boot reconciler does; a caller that
// asked for a Start needs an actual result back. This is what keeps a
// concurrent boot-time reconcile pass (or a concurrent conversation attach
// via coldStartEnvironment, which acquires this exact same lock — see its
// own doc comment) from racing this handler's own self-heal attempt: both
// backends give a self-heal's ContainerCreate/Deployment-Create a
// deterministic, environment-derived name, so two callers racing to
// recreate the same gone container/Deployment would otherwise have one of
// them fail on a name conflict instead of both converging on the same,
// already-fixed environment. Skipped (falls back to the pre-lock behavior)
// when EnvironmentRepo is nil — the same tests/tooling contexts every
// other EnvironmentRepo-reading handler in this file already tolerates.
func (s *Server) ExecuteStartEnvironment(ctx context.Context, req startEnvironmentRequest) (*startEnvironmentResponse, error) {
	if s.SandboxMgr == nil {
		return nil, errors.New("sandbox backend not configured")
	}
	if req.EnvironmentID == "" {
		return nil, errors.New("environment_id is required")
	}
	environmentID, err := uuid.Parse(req.EnvironmentID)
	if err != nil {
		return nil, errors.New("invalid environment id")
	}
	if req.BackendRef == "" {
		return nil, errors.New("backend_ref is required")
	}

	if s.EnvironmentRepo != nil {
		release, err := s.EnvironmentRepo.LockEnvironmentForStart(ctx, environmentID)
		if err != nil {
			s.Log.Error("acpbridge: failed to acquire start lock", "environment_id", req.EnvironmentID, "error", err)
			return nil, err
		}
		defer release()
	}

	handle, sshPort, recreatedBackendRef, err := s.StartEnvironmentByID(ctx, environmentID, req.BackendRef, sandbox.EnvironmentConfig{
		EnvironmentID:   req.EnvironmentID,
		Image:           req.Image,
		CPULimit:        req.CPULimit,
		MemoryLimit:     req.MemoryLimit,
		DiskLimitGB:     req.DiskLimitGB,
		DockerEnabled:   req.DockerEnabled,
		SecretKey:       req.SecretKey,
		MCPDevSourceDir: s.MCPDevSourceDir,
	})
	if err != nil {
		s.Log.Error("acpbridge: failed to start environment", "environment_id", req.EnvironmentID, "error", err)
		return nil, err
	}

	return &startEnvironmentResponse{BaseURL: handle.BaseURL, SSHPort: sshPort, BackendRef: recreatedBackendRef}, nil
}

// StartEnvironmentByID starts (or self-heals) environmentID's backing
// container/Pod — factored out of ExecuteStartEnvironment so
// cmd/agent-runner/main.go's startup reconciliation
// (reconcileEnvironmentsOnStartup) can drive the exact same sequence
// in-process, without a loopback HTTP call: look up ssh_port, build the
// environment's full port-mapping set, call SandboxMgr.StartEnvironment,
// detect a self-heal-changed backend_ref, and re-bootstrap SSH keys.
// Requires s.SandboxMgr to be set — ExecuteStartEnvironment already
// checked before calling this, but main.go's caller has no equivalent
// check, so this checks for itself rather than assuming every caller
// already has.
//
// cfg.PortMappings is overwritten with the freshly-built set regardless of
// what the caller passed in: an ordinary restart of a still-existing
// container/Pod ignores it completely (see
// sandbox.EnvironmentConfig.PortMappings's own doc comment), but a
// self-heal path on either backend — recreating a container/Deployment
// removed outside of Interstorm PRO (see docker.Manager.recreateGoneEnvironmentContainer
// and k8s.Manager.recreateGoneEnvironmentDeployment) — builds a brand-new
// one with no bindings of its own, so without this it would come back
// reachable over ACP but with none of the environment's real SSH/
// port-forward bindings republished.
//
// SSH is unconditionally re-bootstrapped whenever sshPort != 0 — not only
// when StartEnvironment signals a self-heal recreate. sshd itself does not
// survive an ordinary stop: Docker's ContainerStop SIGKILLs everything in
// the container's PID namespace, and Kubernetes' scale-0→1 always
// schedules a brand-new Pod, so a plain stop→start leaves sshd dead on
// both backends even when nothing else about the container/Pod changed.
// BootstrapEnvironmentSSH is idempotent/safe to call on an already-running
// environment (see its own doc comment) — the same unconditional treatment
// ExecuteCreateEnvironment already gives it.
//
// Returns the handle StartEnvironment produced, the environment's
// currently-assigned ssh_port (0 if unconfigured/unassigned), and
// recreatedBackendRef — only non-empty when the backend actually had to
// self-heal (see startEnvironmentResponse.BackendRef's own doc comment).
//
// backendRef, the parameter, is only actually used when this process's own
// environments row doesn't have one to offer (EnvironmentRepo nil, or its
// FindEnvironmentByID call fails) — otherwise the freshly-read row's own
// BackendRef wins. That matters for ExecuteStartEnvironment specifically:
// it acquires EnvironmentRepo.LockEnvironmentForStart before calling this,
// but req.BackendRef itself was decoded from the request body before that
// lock was acquired, so it can already be stale by the time this runs — a
// concurrent self-heal elsewhere (the boot reconciler, or
// coldStartEnvironment's own attach path, both contending for the same
// lock — see LockEnvironmentForStart's own doc comment) can have persisted
// a new BackendRef via ClaimEnvironmentRunning while the request was in
// flight. On docker, where BackendRef is a container ID that changes on
// every self-heal recreate (unlike k8s, where it's the stable, deterministic
// Deployment name), starting the stale ID would fail not-found, re-enter
// the gone-container self-heal branch, and collide with the exact
// deterministic name the winner already claimed. This process's own row is
// the one thing every StartEnvironment-family caller's self-heal writes
// back to, so it's the freshest source available here regardless of how
// old the caller's own copy is.
func (s *Server) StartEnvironmentByID(ctx context.Context, environmentID uuid.UUID, backendRef string, cfg sandbox.EnvironmentConfig) (handle *sandbox.EnvironmentHandle, sshPort int, recreatedBackendRef string, err error) {
	if s.SandboxMgr == nil {
		return nil, 0, "", errors.New("sandbox backend not configured")
	}
	if s.EnvironmentRepo != nil {
		if env, err := s.EnvironmentRepo.FindEnvironmentByID(ctx, environmentID); err == nil {
			if env.SSHPort != nil {
				sshPort = *env.SSHPort
			}
			if env.BackendRef != nil && *env.BackendRef != "" {
				backendRef = *env.BackendRef
			}
		}
	}
	var assigned bool
	cfg.PortMappings, assigned = s.buildPortMappings(ctx, environmentID, sshPort)

	handle, err = s.SandboxMgr.StartEnvironment(ctx, backendRef, cfg)
	if err != nil && portcheck.IsPortAllocationError(err) &&
		s.reassignConflictingHostPorts(ctx, environmentID) {
		// Same one-shot retry as ExecuteCreateEnvironment: the failed start
		// already tore the old container down, so the ports it held show as
		// free to the probe and get reassigned by the rebuild below.
		s.Log.Warn("acpbridge: environment port collided with the host, reassigning and retrying start",
			"environment_id", environmentID, "error", err)
		if s.EnvironmentRepo != nil {
			// Re-derive rather than reuse: a released ssh_port comes back
			// reassigned here. 0 only ever means "no port", which is never an
			// improvement on the one this call already had.
			if p := s.assignSSHPort(ctx, environmentID); p != 0 {
				sshPort = p
			}
		}
		cfg.PortMappings, assigned = s.buildPortMappings(ctx, environmentID, sshPort)
		handle, err = s.SandboxMgr.StartEnvironment(ctx, backendRef, cfg)
	}
	if err != nil {
		return nil, sshPort, "", err
	}

	if handle.BackendRef != "" && handle.BackendRef != backendRef {
		recreatedBackendRef = handle.BackendRef
	}
	// A host port assigned above is only bookkeeping until the backend
	// publishes it. A plain start of an already-existing container/Pod never
	// changes its bindings (see EnvironmentConfig.PortMappings), so unless
	// StartEnvironment had to recreate it, the freshly assigned ports are not
	// live yet — flag them so the API's Restart/EnsurePreview path recreates
	// the backend with the full mapping set. Without this, boot reconciliation
	// after PORT_FORWARD_RANGE_* is configured assigns host ports that no
	// container ever binds, and the preview answers 502 while all bookkeeping
	// says the port is published.
	if assigned && recreatedBackendRef == "" {
		if err := s.setPortsPendingRestart(ctx, environmentID, true); err != nil {
			s.Log.Warn("acpbridge: failed to mark ports pending restart after assigning host port",
				"environment_id", environmentID, "error", err)
		} else {
			s.Log.Info("acpbridge: assigned host port(s) to an existing backend, marked ports pending restart",
				"environment_id", environmentID)
		}
	}
	s.runPostStartBootstrap(ctx, environmentID, firstNonEmpty(recreatedBackendRef, backendRef), sshPort)
	return handle, sshPort, recreatedBackendRef, nil
}

// setPortsPendingRestart records whether environmentID has port bindings the
// backend still owes — hands off to EnvironmentRepo (nil means there is no
// row to update, as in tests) unless portsPendingRestartSetter is set, which
// lets unit tests observe the write without a database.
func (s *Server) setPortsPendingRestart(ctx context.Context, environmentID uuid.UUID, pending bool) error {
	if s.portsPendingRestartSetter != nil {
		return s.portsPendingRestartSetter(ctx, environmentID, pending)
	}
	if s.EnvironmentRepo == nil {
		return nil
	}
	return s.EnvironmentRepo.SetPortsPendingRestart(ctx, environmentID, pending)
}

// -----------------------------------------------------------------------
// POST /internal/environments/{id}/stop
// -----------------------------------------------------------------------

type stopEnvironmentRequest struct {
	BackendRef string `json:"backend_ref"`
}

// handleStopEnvironment stops the backing container/Pod — nothing else to
// do: stopping it already stops whatever was publishing its ports (a
// stopped Docker container's -p bindings accept no connections; a
// kubernetes Service's endpoint simply has no ready Pod behind it), so
// there is no separate deregister step the way the old relay design
// needed.
func (s *Server) handleStopEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.requireSandboxMgr(w) {
		return
	}
	id := r.PathValue("id")
	var req stopEnvironmentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.BackendRef == "" {
		writeJSONError(w, http.StatusBadRequest, "backend_ref is required")
		return
	}
	if err := s.SandboxMgr.StopEnvironment(r.Context(), req.BackendRef); err != nil {
		s.Log.Error("acpbridge: failed to stop environment", "environment_id", id, "error", err)
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{})
}

// -----------------------------------------------------------------------
// DELETE /internal/environments/{id}
// -----------------------------------------------------------------------

type deleteEnvironmentRequest struct {
	BackendRef string `json:"backend_ref"`
	VolumeRef  string `json:"volume_ref"`
}

func (s *Server) handleDeleteEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.requireSandboxMgr(w) {
		return
	}
	id := r.PathValue("id")
	var req deleteEnvironmentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.BackendRef == "" {
		writeJSONError(w, http.StatusBadRequest, "backend_ref is required")
		return
	}
	if err := s.SandboxMgr.DeleteEnvironment(r.Context(), req.BackendRef, req.VolumeRef); err != nil {
		s.Log.Error("acpbridge: failed to delete environment", "environment_id", id, "error", err)
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{})
}

// -----------------------------------------------------------------------
// Folder provisioning — POST /internal/environments/{id}/folders
//
// A "folder" is just a pointer to a working directory inside the
// environment's filesystem an agent should use — services/api's own
// `environment_folders` row owns that pointer. Deleting a folder therefore
// only ever means "stop tracking this directory" (a services/api-only DB
// delete, no call into this package at all — see
// environmentsvc.Service.DeleteFolder) — never "destroy its contents", so
// there is deliberately no DELETE endpoint here.
//
// mkdir -p on create still needs a top-level-system-directory guard (an
// agent-supplied path landing on /etc or /root would be surprising even
// though mkdir itself isn't destructive) — ports
// apps/mcp/src/tools/repo-tools.ts's FORBIDDEN_DELETE_TARGETS guard to Go
// for that purpose. environmentHomeRoot below is the environment
// filesystem root (see docs/ai-agent/environment-management.md's Docker
// section — deliberately not /home/goose, so the ephemeral conversation
// path and the environment path never collide).
// -----------------------------------------------------------------------

// environmentHomeRoot is the fixed mount root every static environment's
// folders live under — see internal/sandbox/docker/environment.go /
// internal/sandbox/k8s/environment.go (owned by a parallel change; not
// read here, just relied on as a documented constant both are expected to
// honor).
const environmentHomeRoot = "/home/interstorm/workspaces"

// forbiddenFolderTargets is FORBIDDEN_DELETE_TARGETS
// (apps/mcp/src/tools/repo-tools.ts) ported for the environment
// filesystem: the goose sandbox image's own top-level directories, plus
// /home/interstorm and /home/interstorm/workspaces (this environment's actual home and
// its folders root, the direct analogs of that file's own /home/goose
// entry) — never a valid mkdir target, however a caller's path got there.
var forbiddenFolderTargets = map[string]bool{
	"/":                 true,
	"/bin":              true,
	"/boot":             true,
	"/dev":              true,
	"/etc":              true,
	"/home":             true,
	"/home/interstorm":  true,
	environmentHomeRoot: true,
	"/lib":              true,
	"/lib64":            true,
	"/opt":              true,
	"/proc":             true,
	"/root":             true,
	"/run":              true,
	"/sbin":             true,
	"/srv":              true,
	"/sys":              true,
	"/tmp":              true,
	"/usr":              true,
	"/var":              true,
}

// safeFolderTarget mirrors repo-tools.ts's assertSafeDeleteTarget: resolves
// targetDir (normalizing "../"/"./" segments against root) and refuses it
// if that resolved path is one of forbiddenFolderTargets. Returns the
// resolved path so the caller execs *that* — not the raw, unnormalized
// targetDir — closing the traversal a caller could otherwise use to slip
// e.g. "../etc" past this check (which normalizes to "/etc", correctly
// refused) while a raw exec would still act on the literal ".." segments.
func safeFolderTarget(targetDir string) (string, error) {
	resolved := path.Clean("/" + targetDir)
	if forbiddenFolderTargets[resolved] {
		return "", fmt.Errorf("refusing to operate on %s — it's a protected system directory, not a valid folder path", resolved)
	}
	return resolved, nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

type createEnvironmentFolderRequest struct {
	BackendRef string `json:"backend_ref"`
	Path       string `json:"path"`
}

// handleCreateEnvironmentFolder runs `mkdir -p <path>` inside backend_ref —
// mirrors docs/ai-agent/environment-management.md's Folders section.
// Folders are path-only (no repo-clone step) — cloning a repo into a
// folder, if wanted, is left to the agent's own tool use or a manual `git
// clone` over SSH/terminal once the folder exists.
func (s *Server) handleCreateEnvironmentFolder(w http.ResponseWriter, r *http.Request) {
	if !s.requireSandboxMgr(w) {
		return
	}
	id := r.PathValue("id")
	var req createEnvironmentFolderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.BackendRef == "" || req.Path == "" {
		writeJSONError(w, http.StatusBadRequest, "backend_ref and path are required")
		return
	}
	resolved, err := safeFolderTarget(req.Path)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	out, exitCode, err := s.SandboxMgr.ExecEnvironment(r.Context(), req.BackendRef, []string{"mkdir", "-p", resolved})
	if err != nil || exitCode != 0 {
		s.Log.Error("acpbridge: failed to mkdir environment folder",
			"environment_id", id, "path", resolved, "output", out, "error", err)
		writeJSONError(w, http.StatusInternalServerError,
			fmt.Sprintf("mkdir -p %s failed: %s", resolved, firstNonEmpty(errString(err), out)))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{})
}

// -----------------------------------------------------------------------
// POST /internal/environments/{id}/exec
// -----------------------------------------------------------------------

type execEnvironmentRequest struct {
	BackendRef string   `json:"backend_ref"`
	Cmd        []string `json:"cmd"`
}

type execEnvironmentResponse struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
}

// handleExecEnvironment runs an arbitrary argv command inside backend_ref's
// running container/Pod and reports its combined output and exit code —
// the general-purpose exec surface services/api needs for platform-owned
// background work (the site-provisioning worker scaffolds an Astro starter
// into the site's environment; content saves will write files back the same
// way). Internal-only like every endpoint in this file: guarded by
// requireInternalToken and reachable only over the docker-internal/
// cluster-internal network, never by a browser or a project member — the
// same trust domain handleCreateEnvironmentFolder's mkdir already lives in,
// only with the command spelled out by the caller instead of fixed.
//
// A non-zero exit code is a 200 response carrying exit_code/output, not an
// error: the caller asked to RUN a command and read what it printed, so
// "the command failed" is data. Only a transport/exec failure (the backend
// refused to run the command at all) is a 5xx.
func (s *Server) handleExecEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.requireSandboxMgr(w) {
		return
	}
	var req execEnvironmentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.BackendRef == "" || len(req.Cmd) == 0 {
		writeJSONError(w, http.StatusBadRequest, "backend_ref and cmd are required")
		return
	}

	out, exitCode, err := s.SandboxMgr.ExecEnvironment(r.Context(), req.BackendRef, req.Cmd)
	if err != nil {
		s.Log.Error("acpbridge: failed to exec in environment",
			"environment_id", r.PathValue("id"), "backend_ref", req.BackendRef, "output", out, "error", err)
		writeJSONError(w, http.StatusInternalServerError,
			fmt.Sprintf("exec failed: %s", firstNonEmpty(errString(err), out)))
		return
	}

	writeJSON(w, http.StatusOK, execEnvironmentResponse{Output: out, ExitCode: exitCode})
}

// -----------------------------------------------------------------------
// POST /internal/environments/{id}/files
// -----------------------------------------------------------------------

// environmentCopyMaxBytes caps one file-copy request body. It is the same ceiling
// services/api puts on the workspace archive it ships between two sites'
// environments, so a payload the caller is allowed to build is always allowed to
// arrive; anything larger is either a mistake or not something a person can
// review.
const environmentCopyMaxBytes = 64 << 20

// safeCopyDestination validates the directory a tar body is unpacked into.
//
// The path must be absolute and must not carry a ".." segment. The absolute-path
// rule is not decoration: on docker, CopyToEnvironment hands DestinationPath
// straight to the archive-copy API, and a relative one resolves against whatever
// the daemon considers the container's working directory — the caller would
// not know where its files landed. The ".." rule is checked on the raw segments
// rather than after path.Clean, because Clean *silently* rewrites "/tmp/../etc"
// to "/etc": a caller that mis-assembled a path would get its files written
// somewhere else instead of an error, which is the worse failure.
//
// Destination is a directory, not a file — tar carries its own member names.
func safeCopyDestination(destPath string) (string, error) {
	if destPath == "" {
		return "", errors.New("destination path is required")
	}
	if !strings.HasPrefix(destPath, "/") {
		return "", fmt.Errorf("destination path %q is not absolute", destPath)
	}
	for _, seg := range strings.Split(destPath, "/") {
		if seg == ".." {
			return "", fmt.Errorf("destination path %q escapes its root", destPath)
		}
	}
	resolved := path.Clean(destPath)
	if resolved == "/" {
		return "", errors.New("destination path must name a directory below the filesystem root")
	}
	return resolved, nil
}

// handleCopyEnvironmentFiles unpacks a tar body into backend_ref's running
// container/Pod — the write counterpart of handleExecEnvironment, and reached
// from exactly the same trust domain (requireInternalToken, docker-internal/
// cluster-internal network only).
//
// It exists because the alternative was how files used to travel: services/api
// base64-encoded a payload and appended it to a staging file through one exec per
// 64KB, because that was the only filesystem surface the runner exposed and the
// kernel caps one exec argument at 128KB. A 5MB picture therefore cost ~80
// sequential HTTP round trips before the script that uses it ever ran. The
// sandbox backends already have a real file-copy primitive —
// sandbox.EnvironmentBackend.CopyToEnvironment, which is how the SSH bootstrap
// pushes authorized_keys — so this endpoint is that primitive with an HTTP front,
// and a payload is one request.
//
// backend_ref and the destination travel as headers rather than a JSON envelope
// because the body is the archive itself: there is no second document to put them
// in, and a caller that had to buffer the tar to encode it would defeat the point.
//
// What is validated here is the destination, not the archive's member names. The
// callers in services/api build their tars with sitesvc.buildTar, which cleans every
// name into a plain relative member before packing, so no name a legitimate caller
// produces can point outside destPath; a hand-made request carrying one would be
// written relative to destPath by the backends' own extractors, which is the same
// outcome.
func (s *Server) handleCopyEnvironmentFiles(w http.ResponseWriter, r *http.Request) {
	if !s.requireSandboxMgr(w) {
		return
	}
	backendRef := r.Header.Get("X-Backend-Ref")
	if backendRef == "" {
		writeJSONError(w, http.StatusBadRequest, "X-Backend-Ref is required")
		return
	}
	destPath, err := safeCopyDestination(r.Header.Get("X-Destination-Path"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if r.ContentLength > environmentCopyMaxBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("payload is %d bytes, the limit is %d", r.ContentLength, environmentCopyMaxBytes))
		return
	}

	// MaxBytesReader fails the stream once the body passes the cap, which surfaces
	// as a copy error below: the backend is mid-extract and gets a short read. That
	// is the intended outcome — a rejected payload leaves a partial directory the
	// caller can clean up, never an unbounded amount of disk.
	body := http.MaxBytesReader(w, r.Body, environmentCopyMaxBytes)
	if err := s.SandboxMgr.CopyToEnvironment(r.Context(), backendRef, destPath, body); err != nil {
		s.Log.Error("acpbridge: failed to copy files into environment",
			"environment_id", r.PathValue("id"), "backend_ref", backendRef, "dest_path", destPath, "error", err)
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("copy to environment failed: %s", errString(err)))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{})
}

// -----------------------------------------------------------------------
// GET /internal/environments/{id}/browse
// -----------------------------------------------------------------------

type browseEnvironmentEntry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
}

// handleBrowseEnvironment lists the immediate children of ?path= (defaults
// to environmentHomeRoot) inside ?backend_ref='s running container/Pod —
// the folder-creation UI's "browse instead of typing blind" affordance
// (services/api's FolderService.Browse). Read-only, and deliberately
// scoped to environmentHomeRoot or below (the same root safeFolderTarget
// protects against mkdir'ing outside of) rather than the whole container
// filesystem, since this is reachable from any project member with read
// access, not just write.
//
// Listing goes through `find`, not `ls`, so the type/name pairs can be
// NUL-delimited (find's -printf supports \0 as a literal escape) — robust
// against filenames containing spaces or even newlines, with no shell
// quoting to get wrong since ExecEnvironment passes cmd as argv directly,
// never through a shell. A non-zero exit (most commonly: path doesn't
// exist yet, e.g. the user is browsing toward a folder they're about to
// create) is treated as an empty listing rather than an error — browsing
// is inherently a "let me peek" affordance, and a missing directory isn't
// a hard failure the way a failed mkdir/rm-rf would be.
func (s *Server) handleBrowseEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.requireSandboxMgr(w) {
		return
	}
	backendRef := r.URL.Query().Get("backend_ref")
	if backendRef == "" {
		writeJSONError(w, http.StatusBadRequest, "backend_ref is required")
		return
	}
	reqPath := r.URL.Query().Get("path")
	if reqPath == "" {
		reqPath = environmentHomeRoot
	}
	resolved := path.Clean("/" + reqPath)
	if resolved != environmentHomeRoot && !strings.HasPrefix(resolved, environmentHomeRoot+"/") {
		writeJSONError(w, http.StatusBadRequest,
			fmt.Sprintf("can only browse within %s", environmentHomeRoot))
		return
	}

	out, exitCode, err := s.SandboxMgr.ExecEnvironment(r.Context(), backendRef,
		[]string{"find", resolved, "-mindepth", "1", "-maxdepth", "1", "-printf", "%y\\0%f\\0"})
	entries := []browseEnvironmentEntry{}
	if err == nil && exitCode == 0 {
		parts := strings.Split(out, "\x00")
		for i := 0; i+1 < len(parts); i += 2 {
			if parts[i] == "" && parts[i+1] == "" {
				continue
			}
			entries = append(entries, browseEnvironmentEntry{
				Name:  parts[i+1],
				IsDir: parts[i] == "d",
			})
		}
		sort.Slice(entries, func(a, b int) bool {
			if entries[a].IsDir != entries[b].IsDir {
				return entries[a].IsDir
			}
			return strings.ToLower(entries[a].Name) < strings.ToLower(entries[b].Name)
		})
	}
	// A non-zero exit/exec error is intentionally swallowed into an empty
	// listing rather than surfaced — see doc comment above.

	writeJSON(w, http.StatusOK, map[string]any{
		"path":    resolved,
		"entries": entries,
	})
}

// handleVerifyCLIAuth backs the "Verify login" action
// (agentsvc.Service.VerifyCLILogin, via
// environmentdom.Service.VerifyCLIAuth) — runs ?cli_provider='s own
// providercli.Adapter.AuthStatusCommand (a real local status subcommand
// where one's confirmed to exist, e.g. `claude auth status`; a plain
// `test -f <credential-path>` guess otherwise) and interprets the result
// via that same adapter's ParseAuthStatus. Deliberately never a real
// prompt/print invocation of the CLI itself: that would burn API usage,
// could hang on an interactive permission prompt, and depends on protocol
// details that vary release to release — see providercli.Adapter's own
// doc comment for the live incident (a file-existence guess that was
// simply wrong) that this design replaced.
func (s *Server) handleVerifyCLIAuth(w http.ResponseWriter, r *http.Request) {
	if !s.requireSandboxMgr(w) {
		return
	}
	backendRef := r.URL.Query().Get("backend_ref")
	cliProvider := r.URL.Query().Get("cli_provider")
	if backendRef == "" || cliProvider == "" {
		writeJSONError(w, http.StatusBadRequest, "backend_ref and cli_provider are required")
		return
	}
	adapter, ok := providercli.Get(cliProvider)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unknown cli_provider %q", cliProvider))
		return
	}
	out, exitCode, err := s.SandboxMgr.ExecEnvironment(r.Context(), backendRef, adapter.AuthStatusCommand())
	// An exec failure (not "the command ran and reported not-authenticated"
	// — that's exitCode/out below) means "not authenticated" too, same
	// non-fatal treatment handleBrowseEnvironment gives a missing path
	// above: "can't confirm login" and "not logged in" both resolve to the
	// same false here, and neither is a server error.
	authenticated := err == nil && adapter.ParseAuthStatus(exitCode, out)
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": authenticated})
}

// -----------------------------------------------------------------------
// POST /internal/environments/{id}/ssh-keys/sync
// -----------------------------------------------------------------------

type syncEnvironmentSSHKeysRequest struct {
	BackendRef string `json:"backend_ref"`
}

// handleSyncEnvironmentSSHKeys re-renders and re-pushes a running
// environment's authorized_keys from environment_ssh_keys — called by
// services/api's AddSSHKey/DeleteSSHKey (environmentsvc.Service) right
// after each writes to that table, so a key registered/revoked on an
// already-running environment takes effect immediately rather than
// waiting for its next Start. Deliberately does not restart sshd — it
// re-reads AuthorizedKeysFile on every connection attempt, see
// sandbox.SyncEnvironmentAuthorizedKeys's own doc comment — and does
// nothing to a stopped/never-created environment (there's no container to
// push a file into yet; its next Start renders the current keys anyway
// via syncSSHRoute).
func (s *Server) handleSyncEnvironmentSSHKeys(w http.ResponseWriter, r *http.Request) {
	if !s.requireSandboxMgr(w) {
		return
	}
	if s.SSHKeyRepo == nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	id := r.PathValue("id")
	var req syncEnvironmentSSHKeysRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.BackendRef == "" {
		writeJSONError(w, http.StatusBadRequest, "backend_ref is required")
		return
	}

	environmentID, err := uuid.Parse(id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid environment id")
		return
	}
	keys, err := s.SSHKeyRepo.ListPublicKeys(r.Context(), environmentID)
	if err != nil {
		s.Log.Error("acpbridge: failed to list ssh keys for sync", "environment_id", id, "error", err)
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := sandbox.SyncEnvironmentAuthorizedKeys(r.Context(), s.SandboxMgr, req.BackendRef, keys); err != nil {
		s.Log.Error("acpbridge: failed to sync environment ssh keys", "environment_id", id, "error", err)
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// -----------------------------------------------------------------------
// POST /internal/environments/{id}/port-forwards/assign
// -----------------------------------------------------------------------

// handlePortForwardsAssign assigns a host port to every not-yet-assigned
// port-forward row belonging to id — called by services/api's
// AddPortForward right after it inserts a new row, so the frontend can
// show the assigned port immediately. This decides *which number* a
// forward will eventually publish on; it does not touch the backing
// container/Pod/Service at all — that only happens the next time the
// environment is (re)started, via ExecuteRestartEnvironmentPorts below (see
// this feature's "restart required" UX — docs/ai-agent/
// environment-management.md's "Port Forwarding" section).
func (s *Server) handlePortForwardsAssign(w http.ResponseWriter, r *http.Request) {
	if s.PortForwardRepo == nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	id := r.PathValue("id")
	environmentID, err := uuid.Parse(id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid environment id")
		return
	}
	if s.PortForwardRangeStart == 0 || s.PortForwardRangeEnd < s.PortForwardRangeStart {
		// Feature not configured on this deployment — see
		// config.Settings.PortForwardRangeStart's own doc comment. Never
		// assign a port.
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	forwards, err := s.PortForwardRepo.ListForEnvironment(r.Context(), environmentID)
	if err != nil {
		s.Log.Error("acpbridge: failed to list port forwards to assign", "environment_id", id, "error", err)
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	exclude := s.portExcludes(r.Context(), s.PortForwardRangeStart, s.PortForwardRangeEnd)
	for _, pf := range forwards {
		if pf.HostPort != nil {
			continue
		}
		port, err := s.PortForwardRepo.AssignHostPort(r.Context(), pf.ID, s.PortForwardRangeStart, s.PortForwardRangeEnd, exclude)
		if err != nil {
			s.Log.Warn("acpbridge: failed to assign port forward host port", "environment_id", id, "port_forward_id", pf.ID, "error", err)
			continue
		}
		exclude = append(exclude, port)
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// -----------------------------------------------------------------------
// restart-ports — dispatched from StreamAgentEnvironmentCommands, see
// ExecuteEnvironmentCommand
// -----------------------------------------------------------------------

type restartEnvironmentPortsRequest struct {
	EnvironmentID string `json:"environment_id"`
	BackendRef    string `json:"backend_ref"`
	VolumeRef     string `json:"volume_ref"`
	Image         string `json:"image"`
	CPULimit      string `json:"cpu_limit"`
	MemoryLimit   string `json:"memory_limit"`
	DiskLimitGB   int    `json:"disk_limit_gb"`
	DockerEnabled bool   `json:"docker_enabled"`
	SecretKey     string `json:"secret_key"`
}

type restartEnvironmentPortsResponse struct {
	BackendRef string `json:"backend_ref"`
	BaseURL    string `json:"base_url"`
	SSHPort    int    `json:"ssh_port"`
}

// ExecuteRestartEnvironmentPorts applies the environment's full current
// port-mapping set (its SSH port plus every environment_port_forwards
// row) to its backing container/Pod — called by services/api's
// StartEnvironment (when the environment's ports_pending_restart flag is
// set) and its explicit RestartEnvironment action (a user clicking
// "Restart" on a running environment to apply a just-added/removed
// forward). See EnvironmentBackend.RestartEnvironmentPorts's own doc
// comment for why a plain /start can't do this: on docker, req.BackendRef
// may not match the container ID this returns (bindings are fixed at
// create time, so applying a new set means recreating it); on kubernetes,
// BackendRef is unchanged (only a Service gets patched, the Pod is never
// touched).
//
// Called only from ExecuteEnvironmentCommand, dispatched from
// messaging.EnvironmentCommandConsumer — see that consumer's own doc
// comment for why this runs over a Valkey stream rather than as an HTTP
// handler like this file's other endpoints (this method's own
// waitForPodIP/sandbox.WaitForReady wait can take several minutes,
// notably including the ExecuteStartEnvironment-triggered case above,
// where a stopped environment's Pod/container is coming back up from
// scratch).
func (s *Server) ExecuteRestartEnvironmentPorts(ctx context.Context, req restartEnvironmentPortsRequest) (*restartEnvironmentPortsResponse, error) {
	if s.SandboxMgr == nil {
		return nil, errors.New("sandbox backend not configured")
	}
	if req.EnvironmentID == "" {
		return nil, errors.New("environment_id is required")
	}
	environmentID, err := uuid.Parse(req.EnvironmentID)
	if err != nil {
		return nil, errors.New("invalid environment id")
	}
	if req.BackendRef == "" || req.VolumeRef == "" {
		return nil, errors.New("backend_ref and volume_ref are required")
	}

	sshPort := s.assignSSHPort(ctx, environmentID)

	cfg := sandbox.EnvironmentConfig{
		EnvironmentID:   req.EnvironmentID,
		Image:           req.Image,
		CPULimit:        req.CPULimit,
		MemoryLimit:     req.MemoryLimit,
		DiskLimitGB:     req.DiskLimitGB,
		DockerEnabled:   req.DockerEnabled,
		SecretKey:       req.SecretKey,
		MCPDevSourceDir: s.MCPDevSourceDir,
	}
	cfg.PortMappings, _ = s.buildPortMappings(ctx, environmentID, sshPort)

	handle, err := s.SandboxMgr.RestartEnvironmentPorts(ctx, req.BackendRef, req.VolumeRef, cfg)
	if err != nil && portcheck.IsPortAllocationError(err) &&
		s.reassignConflictingHostPorts(ctx, environmentID) {
		// Same one-shot retry as ExecuteCreateEnvironment. This is the path a
		// user-added port forward takes, so it is also the one where a port a
		// foreign process grabbed in the meantime would otherwise just look
		// like a failed restart.
		s.Log.Warn("acpbridge: environment port collided with the host, reassigning and retrying restart",
			"environment_id", req.EnvironmentID, "error", err)
		if p := s.assignSSHPort(ctx, environmentID); p != 0 {
			sshPort = p
		}
		cfg.PortMappings, _ = s.buildPortMappings(ctx, environmentID, sshPort)
		handle, err = s.SandboxMgr.RestartEnvironmentPorts(ctx, req.BackendRef, req.VolumeRef, cfg)
	}
	if err != nil {
		s.Log.Error("acpbridge: failed to restart environment ports", "environment_id", req.EnvironmentID, "error", err)
		return nil, err
	}

	// Only the docker backend's container actually changed identity and
	// lost its authorized_keys — the kubernetes backend never touched the
	// Pod (see RestartEnvironmentPorts's own doc comment on both
	// backends), so re-bootstrapping there would be redundant work against
	// a Pod that already has everything it needs.
	if s.Backend != "kubernetes" {
		s.runPostStartBootstrap(ctx, environmentID, handle.BackendRef, sshPort)
	}

	return &restartEnvironmentPortsResponse{
		BackendRef: handle.BackendRef,
		BaseURL:    handle.BaseURL,
		SSHPort:    sshPort,
	}, nil
}

// ExecuteEnvironmentCommand dispatches one decoded
// messaging.StreamAgentEnvironmentCommands entry to the matching ExecuteX
// method above and marshals its response back into the raw JSON payload
// messaging.EnvironmentCommandConsumer RPushes as the reply. Called only
// from that consumer — see cmd/agent-runner/main.go's wiring. create,
// start, and restart_ports are the only 3 command types this consumer's
// stream ever carries (see messaging.EnvironmentCommand* and
// registerEnvironmentRoutes's own doc comment on why exactly these 3, and
// only these 3, are here instead of as HTTP handlers).
func (s *Server) ExecuteEnvironmentCommand(ctx context.Context, cmdType string, payload json.RawMessage) (json.RawMessage, error) {
	switch cmdType {
	case messaging.EnvironmentCommandCreate:
		var req createEnvironmentRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid create payload: %w", err)
		}
		resp, err := s.ExecuteCreateEnvironment(ctx, req)
		if err != nil {
			return nil, err
		}
		return json.Marshal(resp)
	case messaging.EnvironmentCommandStart:
		var req startEnvironmentRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid start payload: %w", err)
		}
		resp, err := s.ExecuteStartEnvironment(ctx, req)
		if err != nil {
			return nil, err
		}
		return json.Marshal(resp)
	case messaging.EnvironmentCommandRestartPorts:
		var req restartEnvironmentPortsRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid restart_ports payload: %w", err)
		}
		resp, err := s.ExecuteRestartEnvironmentPorts(ctx, req)
		if err != nil {
			return nil, err
		}
		return json.Marshal(resp)
	default:
		return nil, fmt.Errorf("unknown environment command type %q", cmdType)
	}
}
