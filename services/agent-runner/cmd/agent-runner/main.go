// Command agent-runner consumes interstorm:agent:triggers for llm-type agents,
// runs each conversation in a dedicated Goose sandbox container over ACP,
// and publishes events back to interstorm:agent:events — the Go replacement for
// services/ai-agent's llm-type execution path.
//
// This file is deliberately thin — it only constructs dependencies and
// wires them into a handler.Handler. The actual per-message behavior lives
// in internal/handler so it can be driven directly by tests (including
// test/e2e's real-infra suite) without going through the full binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/acpbridge"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/artifactclient"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/bundledskills"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/chatloop"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/chatsandbox"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/config"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/executor"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/handler"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/messaging"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/portcheck"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/ragclient"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/registry"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
	dockersandbox "github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox/docker"
	k8ssandbox "github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox/k8s"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/secret"
)

// idleReaperInterval is how often the chat-sandbox idle reaper wakes up to
// check for conversations past ChatSandboxIdleTimeout — mirrors
// reap_idle_chat_sandboxes's asyncio.sleep(20).
const idleReaperInterval = 20 * time.Second

// environmentReaperInterval is how often the static-environment idle
// reaper wakes up to check for environments past their own per-row
// idle_timeout_minutes (see EnvironmentRepository.ListIdleRunningEnvironments).
// A static environment's idle timeout is measured in minutes (environments.
// idle_timeout_minutes, DB default 60) — much coarser than a chat
// sandbox's (idleReaperInterval above polls every 20s for a timeout
// usually measured in a few minutes), so polling once a minute is plenty
// responsive at that grain without adding meaningful extra DB load.
const environmentReaperInterval = 1 * time.Minute

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	if err := run(log); err != nil {
		log.Error("agent-runner: fatal", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	settings, err := config.Load()
	if err != nil {
		return err
	}

	db, err := postgres.Open(settings.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	redisOpts, err := redis.ParseURL(settings.ValkeyURL)
	if err != nil {
		return fmt.Errorf("main: parse VALKEY_URL: %w", err)
	}
	redisClient := redis.NewClient(redisOpts)
	defer func() { _ = redisClient.Close() }()

	keyBytes, err := secret.DecodeHexKey(settings.EncryptionKey)
	if err != nil {
		return fmt.Errorf("main: %w", err)
	}
	encryptor, err := secret.NewEncryptor(keyBytes)
	if err != nil {
		return fmt.Errorf("main: %w", err)
	}

	sandboxBackend, err := newSandboxBackend(settings)
	if err != nil {
		return fmt.Errorf("main: %w", err)
	}

	envRepo := postgres.NewEnvironmentRepository(db)
	sshKeyRepo := postgres.NewSSHKeyRepository(db)
	portForwardRepo := postgres.NewPortForwardRepository(db)
	convRepo := postgres.NewConversationRepository(db)
	// agentKeys issues each agent's own API key. One instance serves the
	// sandbox path, the chat loop's Interstorm PRO MCP server and the chat loop's
	// knowledge search, so all three act as the same identity.
	agentKeys := postgres.NewAgentKeyRepository(db, keyBytes)
	// One artifact client serves every half of a conversation: the executor reads a turn's
	// uploaded files and the agent's memory files through it, and the handler announces the
	// turn's artifacts with it. Same agent identity either way, and one key cache.
	artifacts := artifactclient.NewClient(settings.InterstormAPIURL, agentKeys)
	// One memory repository likewise: the chat loop recalls memories into a prompt, the
	// executor lists the files those memories hold into a working directory.
	memoryRepo := postgres.NewMemoryRepository(db)

	// The environment lifecycle server is built before the executor rather than
	// after it, because the executor needs one of its methods: an environment a
	// conversation turn brings back up has to get the same in-container
	// preparations an explicit start command gives it (see
	// executor.Options.PostStartBootstrap). Everything acpbridge.Server reads is
	// already constructed at this point, so nothing else about startup ordering
	// changes.
	publisher := messaging.NewPublisher(
		redisClient,
		messaging.WithEventStreamMaxLen(settings.EventStreamMaxLen),
		messaging.WithStatusStreamMaxLen(settings.StatusStreamMaxLen),
	)
	agentRepo := postgres.NewAgentRepository(db)
	acpRegistry := acpbridge.New(redisClient, publisher, log)

	acpServer := &acpbridge.Server{
		Registry:              acpRegistry,
		AgentRepo:             agentRepo,
		ConvRepo:              convRepo,
		Publisher:             publisher,
		InternalToken:         settings.InternalAPIKey,
		LLMModelsPath:         settings.LLMModelsPath,
		SandboxMgr:            sandboxBackend,
		EnvironmentRepo:       envRepo,
		SSHKeyRepo:            sshKeyRepo,
		SSHPortRangeStart:     settings.SSHBastionPortRangeStart,
		SSHPortRangeEnd:       settings.SSHBastionPortRangeEnd,
		PortForwardRepo:       portForwardRepo,
		PortForwardRangeStart: settings.PortForwardRangeStart,
		PortForwardRangeEnd:   settings.PortForwardRangeEnd,
		PortProbe:             newPortProbe(settings, sandboxBackend),
		Backend:               settings.SandboxBackend,
		MCPDevSourceDir:       settings.MCPDevSourceDir,
		Log:                   log,
	}

	exec := executor.New(sandboxBackend, envRepo, convRepo, portForwardRepo, encryptor, executor.Options{
		Image:                settings.AgentServerImage,
		AgentKeys:            agentKeys,
		InterstormAPIURL:     settings.InterstormAPIURL,
		InterstormGatewayURL: settings.InterstormGatewayURL,
		MCPDevSourceDir:      settings.MCPDevSourceDir,
		PortForwardHost:      settings.PortForwardHost,
		Attachments:          artifacts,
		MemoryFiles:          executor.NewMemoryFileSource(memoryRepo, artifacts),
		PostStartBootstrap:   acpServer.BootstrapEnvironment,
	}, log)

	chatSandboxes := chatsandbox.New()
	// chatLoop runs agent_type=chat turns in-process, with no sandbox at all
	// — see internal/chatloop's package doc comment. It shares Executor's
	// Options subset (the decryptor for the agent's own LLM key and the
	// Interstorm PRO MCP server's wiring), so both paths reach services/api as the
	// same agent identity.
	chatLoop := chatloop.New(convRepo, chatloop.Options{
		Encryptor:            encryptor,
		AgentKeys:            agentKeys,
		InterstormAPIURL:     settings.InterstormAPIURL,
		InterstormGatewayURL: settings.InterstormGatewayURL,
		MCPDevSourceDir:      settings.MCPDevSourceDir,
		Memories:             memoryRepo,
		// Retrieval backs the 'auto' RAG mode: it asks services/api, acting
		// with the agent's own key, for the passages the agent's bound
		// knowledge bases hold for the turn.
		Retrieval: ragclient.NewClient(settings.InterstormAPIURL, agentKeys),
	}, log)

	// providerCLIEnvClients is handler.Handler.ProviderCLIEnvClients — see
	// that field's own doc comment for why provider_cli environment
	// conversations need a persistent-client registry when ordinary llm/acp
	// ones don't. A second chatsandbox.Registry instance, deliberately kept
	// separate from chatSandboxes above: the two have different lifecycles
	// (this one only ever holds environment-attached conversations, whose
	// container the registry never owns/stops) and mixing them into one map
	// would make TeardownPausedChatSandbox's chat-specific status/StopSandbox
	// side effects fire for a provider_cli entry too.
	providerCLIEnvClients := chatsandbox.New()
	inFlight := registry.New()

	acpDispatcher := &acpbridge.Dispatcher{
		Registry:  acpRegistry,
		ConvRepo:  convRepo,
		Publisher: publisher,
		Log:       log,
	}

	h := &handler.Handler{
		Gate:                  config.NewGate(settings.AllowedAgentIDs),
		AgentRepo:             agentRepo,
		ConvRepo:              convRepo,
		BundledSkills:         bundledskills.NewClient(settings.InterstormAPIURL),
		Publisher:             publisher,
		Executor:              exec,
		ChatLoop:              chatLoop,
		InFlight:              inFlight,
		ChatSandboxes:         chatSandboxes,
		ProviderCLIEnvClients: providerCLIEnvClients,
		ACPDispatcher:         acpDispatcher,
		ACPRegistry:           acpRegistry,
		EnvironmentRepo:       envRepo,
		Artifacts:             artifacts,
		Log:                   log,
	}

	consumer := messaging.NewConsumer(redisClient, settings.WorkerConcurrency, h.Handle, h.HandleControl, log)

	envCommandConsumer := messaging.NewEnvironmentCommandConsumer(
		redisClient,
		settings.EnvironmentProvisionConcurrency,
		acpServer.ExecuteEnvironmentCommand,
		log,
	)

	httpServer := &http.Server{Addr: settings.HTTPAddr, Handler: acpServer.Routes()}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("agent-runner: starting",
		"image", settings.AgentServerImage,
		"sandbox_backend", settings.SandboxBackend,
		"allowed_agent_ids", settings.AllowedAgentIDs,
		"chat_sandbox_idle_timeout", settings.ChatSandboxIdleTimeout,
		"http_addr", settings.HTTPAddr,
		"mcp_dev_source_dir", settings.MCPDevSourceDir,
	)
	// Backgrounded, not awaited — see reconcileEnvironmentsOnStartup's own
	// doc comment for why blocking here used to be a crash-loop risk.
	go reconcileEnvironmentsOnStartup(ctx, envRepo, encryptor, acpServer, settings.MCPDevSourceDir, log)
	go reconcileRunningConversationsOnStartup(ctx, convRepo, sandboxBackend, publisher, log)
	go reapIdleChatSandboxes(ctx, h, chatSandboxes, inFlight, settings.ChatSandboxIdleTimeout, log)
	go reapIdleProviderCLIClients(ctx, h, providerCLIEnvClients, inFlight, settings.ChatSandboxIdleTimeout, log)
	go reapIdleEnvironments(ctx, envRepo, sandboxBackend, log)
	go runHTTPServer(ctx, httpServer, log)
	go envCommandConsumer.Run(ctx)
	consumer.Run(ctx)
	return nil
}

// newSandboxBackend builds the sandbox.FullBackend settings.SandboxBackend
// selects — dockersandbox.Manager (one Docker container per conversation,
// reached via a mounted /var/run/docker.sock) for "docker", or
// k8ssandbox.Manager (one Kubernetes Job per conversation) for
// "kubernetes". config.Load already rejects any other value, so the
// switch's default case here is unreachable in practice — kept as an
// explicit error rather than a silent fallback so a future third backend
// value can't slip through unwired.
//
// Returns sandbox.FullBackend, not sandbox.Backend — widened so the same
// value can drive both the disposable-per-conversation path (executor.
// Executor) and the static-environment path (internal/acpbridge's
// environment endpoints/terminal WS, and the idle reaper below).
// Backward compatible: FullBackend embeds Backend, so every existing call
// site that only needs Backend's four methods keeps compiling unchanged.
func newSandboxBackend(settings config.Settings) (sandbox.FullBackend, error) {
	switch settings.SandboxBackend {
	case "kubernetes":
		return k8ssandbox.NewManager(k8ssandbox.Options{
			Namespace:        settings.SandboxNamespace,
			CPULimit:         settings.SandboxCPULimit,
			MemoryLimit:      settings.SandboxMemoryLimit,
			PodReadyTimeout:  settings.SandboxPodReadyTimeout,
			ImagePullSecrets: settings.SandboxImagePullSecrets,
			// Read only by CreateEnvironment/StartEnvironment as the
			// fallback when sandbox.EnvironmentConfig.Image is empty — see
			// that field's own doc comment. Every ephemeral-sandbox call
			// still goes through executor.Options.Image (Start's cfg.Image
			// is always the caller-supplied one), unaffected by this.
			AgentServerImage: settings.AgentServerImage,
			// StorageClassName for every static environment's
			// PersistentVolumeClaim — see EnvironmentsStorageClassName's own
			// doc comment on why leaving this empty (the default) is
			// meaningfully different from hardcoding one.
			EnvironmentsStorageClassName: settings.SandboxEnvironmentsStorageClass,
			// Whether a docker_enabled sandbox may run at all on this
			// cluster — see SandboxDockerInSandbox's own doc comment.
			DockerInSandbox: settings.SandboxDockerInSandbox,
		})
	case "docker":
		mgr, err := dockersandbox.NewManager(settings.PortPoolStart, settings.PortPoolSize)
		if err != nil {
			return nil, err
		}
		// Same fallback role as k8ssandbox.Options.AgentServerImage above —
		// dockersandbox.NewManager takes no Options struct to set this at
		// construction time, so it's set directly on the returned *Manager
		// instead.
		mgr.AgentServerImage = settings.AgentServerImage
		return mgr, nil
	default:
		return nil, fmt.Errorf("main: unknown SANDBOX_BACKEND %q", settings.SandboxBackend)
	}
}

// newPortProbe builds the host-port probe acpbridge.Server consults before
// assigning an environment's published port (see portcheck.Probe and
// acpbridge.Server.PortProbe's own doc comments). Nil — "assign exactly as
// before, excluding nothing" — is returned whenever it couldn't possibly help:
// no range is configured on this deployment at all, or the sandbox backend
// doesn't implement the lister the kubernetes probe needs.
//
// Docker uses a bind attempt because that's the only view of the host's
// listeners that doesn't need extra privileges or a second socket call, and it
// naturally follows the daemon's own release of a binding when a container is
// removed. Kubernetes can't bind anything on behalf of the cluster, so it asks
// the API server which NodePorts the namespace has already given out.
func newPortProbe(settings config.Settings, backend sandbox.FullBackend) portcheck.Probe {
	forwardsConfigured := settings.PortForwardRangeStart != 0 && settings.PortForwardRangeEnd >= settings.PortForwardRangeStart
	sshConfigured := settings.SSHBastionPortRangeStart != 0 && settings.SSHBastionPortRangeEnd >= settings.SSHBastionPortRangeStart
	if !forwardsConfigured && !sshConfigured {
		return nil
	}
	switch settings.SandboxBackend {
	case "kubernetes":
		lister, ok := backend.(portcheck.NodePortLister)
		if !ok {
			return nil
		}
		return portcheck.NodePortProbe{Lister: lister}
	case "docker":
		return portcheck.HostBindProbe{}
	default:
		return nil
	}
}

// Compile-time guard for the assertion above: the kubernetes Manager is the
// lister, and a runtime type check alone would fail silently (no probe, so no
// exclusions and a slower path to the same collisions) if the method ever
// drifted from portcheck.NodePortLister.
var _ portcheck.NodePortLister = (*k8ssandbox.Manager)(nil)

// runHTTPServer serves internal/acpbridge.Server's routes until ctx is
// done, then shuts down gracefully. Mirrors services/ai-agent's uvicorn
// process — one Go binary now covers both the trigger-consuming role
// consumer.Run drives and the ACP bridge role this covers, the same way
// services/ai-agent's single asyncio event loop did.
func runHTTPServer(ctx context.Context, srv *http.Server, log *slog.Logger) {
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("agent-runner: acp bridge http server failed", "error", err)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Warn("agent-runner: acp bridge http server shutdown error", "error", err)
		}
	}
}

// reapIdleChatSandboxes periodically tears down chat sandboxes idle longer
// than idleTimeout — mirrors executor.py's reap_idle_chat_sandboxes: the
// disconnect-detection mechanism for a chat conversation whose frontend tab
// stopped sending "agent.heartbeat" control messages (closed, crashed, lost
// network), since nothing else would ever notice and stop that sandbox.
// Runs until ctx is done. Reuses h.TeardownPausedChatSandbox — the same
// stop/status-write/publish path HandleControl's stop case uses — rather
// than a second hand-copied version of that logic.
func reapIdleChatSandboxes(
	ctx context.Context,
	h *handler.Handler,
	chatSandboxes *chatsandbox.Registry,
	inFlight *registry.Conversations,
	idleTimeout time.Duration,
	log *slog.Logger,
) {
	ticker := time.NewTicker(idleReaperInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, convID := range chatSandboxes.FindIdle(time.Now(), idleTimeout, inFlight.IsRegistered) {
				log.Info("agent-runner: reaping idle chat sandbox", "conversation_id", convID)
				h.TeardownPausedChatSandbox(ctx, convID)
			}
		}
	}
}

// reapIdleProviderCLIClients periodically closes provider_cli environment
// conversations' cached ACP clients idle longer than idleTimeout — the
// handler.Handler.ProviderCLIEnvClients counterpart to reapIdleChatSandboxes
// above. Unlike that one, there's no user-visible "disconnected tab" this is
// detecting: it's purely bounding how long an unused connection (and the
// claude subprocess goose keeps alive behind it) sits around for a
// conversation nobody has replied to in a while. Reuses the same
// ChatSandboxIdleTimeout setting as chat sandboxes rather than adding a
// dedicated config knob — revisit with its own setting if that timeout ever
// needs to diverge from chat sandboxes' for a real reason.
func reapIdleProviderCLIClients(
	ctx context.Context,
	h *handler.Handler,
	providerCLIEnvClients *chatsandbox.Registry,
	inFlight *registry.Conversations,
	idleTimeout time.Duration,
	log *slog.Logger,
) {
	ticker := time.NewTicker(idleReaperInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, convID := range providerCLIEnvClients.FindIdle(time.Now(), idleTimeout, inFlight.IsRegistered) {
				log.Info("agent-runner: reaping idle provider_cli client", "conversation_id", convID)
				h.TeardownIdleProviderCLIClient(convID)
			}
		}
	}
}

// reapIdleEnvironments periodically stops static environments that have
// been "running" longer than their own idle_timeout_minutes with no
// activity — the DB-backed counterpart to reapIdleChatSandboxes above (see
// docs/ai-agent/environment-management.md's "Idle-suspend" section).
// DB-backed rather than in-memory specifically so this is safe if
// agent-runner ever runs more than one replica: ClaimEnvironmentStatus's
// atomic status-guarded UPDATE means at most one replica's reaper actually
// stops any given environment, even if more than one observes it as idle
// in the same tick. Runs until ctx is done.
func reapIdleEnvironments(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	sandboxMgr sandbox.FullBackend,
	log *slog.Logger,
) {
	ticker := time.NewTicker(environmentReaperInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			envs, err := envRepo.ListIdleRunningEnvironments(ctx)
			if err != nil {
				log.Warn("agent-runner: failed to list idle environments", "error", err)
				continue
			}
			for _, env := range envs {
				reapOneIdleEnvironment(ctx, envRepo, sandboxMgr, env, log)
			}
		}
	}
}

// reapOneIdleEnvironment claims env for stopping (skipping it if another
// replica already won the race), stops its backing container/Pod, and
// records the outcome — "stopped" on success, "error" (with the failure
// message, never left stuck in "stopping") otherwise. Nothing further to
// clean up: stopping the container/Pod already stops whatever was
// publishing its ports (see handleStopEnvironment's own doc comment in
// environment_handlers.go — this reaper stops environments directly via
// sandboxMgr, bypassing that HTTP handler entirely, but there's no
// handler-side cleanup step left to duplicate here anymore).
//
// Checks for a live SSH session before actually stopping anything — see
// sandbox.EnvironmentHasActiveSSHSession's own doc comment for why
// last_active_at alone can't be trusted here: real SSH access never
// touches it at all, so an environment can look idle by that column while
// a user is, at this exact moment, typing in a real terminal over it. If
// one is found, this un-claims back to "running" and touches
// last_active_at (so the next tick's ListIdleRunningEnvironments query
// won't immediately re-flag it) instead of stopping — the session itself
// is what keeps the environment alive for as long as it stays open, the
// same way a conversation turn or the browser terminal already do.
func reapOneIdleEnvironment(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	sandboxMgr sandbox.FullBackend,
	env *postgres.Environment,
	log *slog.Logger,
) {
	won, err := envRepo.ClaimEnvironmentStatus(ctx, env.ID, "running", "stopping")
	if err != nil {
		log.Warn("agent-runner: failed to claim idle environment for stop", "environment_id", env.ID, "error", err)
		return
	}
	if !won {
		// Another agent-runner replica's reaper claimed it first this tick
		// — nothing further to do here.
		return
	}
	if env.BackendRef == nil || *env.BackendRef == "" {
		log.Warn("agent-runner: idle environment claimed for stop has no backend_ref", "environment_id", env.ID)
		errMsg := "idle reaper: environment claimed for stop but has no backend_ref"
		if updErr := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "error", nil, &errMsg); updErr != nil {
			log.Warn("agent-runner: failed to record environment error status", "environment_id", env.ID, "error", updErr)
		}
		return
	}

	if active, err := sandbox.EnvironmentHasActiveSSHSession(ctx, sandboxMgr, *env.BackendRef); err != nil {
		// Best-effort: can't tell either way (e.g. the container briefly
		// unreachable) — fall through and reap as already decided, rather
		// than let a transient check failure pin an environment "running"
		// forever.
		log.Warn("agent-runner: failed to check for active ssh sessions before reaping", "environment_id", env.ID, "error", err)
	} else if active {
		log.Info("agent-runner: skipping idle reap — an ssh session is still open", "environment_id", env.ID)
		if err := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "running", nil, nil); err != nil {
			log.Warn("agent-runner: failed to un-claim environment kept alive by an ssh session", "environment_id", env.ID, "error", err)
		}
		if err := envRepo.TouchEnvironment(ctx, env.ID); err != nil {
			log.Warn("agent-runner: failed to touch environment kept alive by an ssh session", "environment_id", env.ID, "error", err)
		}
		return
	}

	log.Info("agent-runner: reaping idle environment", "environment_id", env.ID)
	if err := sandboxMgr.StopEnvironment(ctx, *env.BackendRef); err != nil {
		log.Warn("agent-runner: failed to stop idle environment", "environment_id", env.ID, "error", err)
		errMsg := err.Error()
		if updErr := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "error", nil, &errMsg); updErr != nil {
			log.Warn("agent-runner: failed to record environment stop error", "environment_id", env.ID, "error", updErr)
		}
		return
	}
	if err := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "stopped", nil, nil); err != nil {
		log.Warn("agent-runner: failed to record stopped status for idle environment", "environment_id", env.ID, "error", err)
	}
}

// reconcileConcurrency bounds how many environments
// reconcileEnvironmentsOnStartup verifies at once — high enough that a
// large fleet of running environments finishes in a handful of rounds
// instead of one-at-a-time, low enough that a boot-time reconcile pass
// doesn't itself hammer the Docker/Kubernetes API or the Postgres pool.
const reconcileConcurrency = 5

// reconcileItemTimeout bounds how long reconcileOneEnvironment is allowed
// to spend on a single environment. Set comfortably above readyTimeout
// (sandbox.go, 120s) — the longest a legitimate self-heal's own
// WaitForReady poll can take — so a real recreate-and-wait is never cut
// short, while still guaranteeing that one hung Docker/Kubernetes API call
// can only ever stall its own reconcileConcurrency slot, never the whole
// startup reconciliation pass or (since this now runs in the background —
// see this file's own call site) the rest of the process.
const reconcileItemTimeout = 150 * time.Second

// reconcileEnvironmentsOnStartup verifies every environment the database
// believes is "running" still actually has a live backing container/Pod —
// the fix for a gap only agent-runner's own downtime can create. It runs two
// passes over the fleet: that "running" verification
// (reconcileRunningEnvironments, described in full below) and the recovery of
// environments caught mid-provisioning by the same restart
// (reconcileUnsettledEnvironments). While
// it's up, Start/Stop/Delete are the only ways an environment's
// container/Pod goes away, and each already keeps status in sync (see
// docker.Manager.StopEnvironment/DeleteEnvironment's own not-found
// tolerance). But a user running `docker rm`/`kubectl delete` directly, a
// host reboot that clears containers, or `docker system prune` while
// agent-runner itself was stopped, leaves a "running" row with no way to
// notice until this runs — and until it does, the row's lie means
// services/api's own StartEnvironment short-circuits on "already running"
// without ever asking agent-runner, so the self-heal below never gets a
// chance to fire on its own.
//
// Launched via `go` from run(), deliberately NOT awaited before the HTTP
// server/consumer start accepting traffic: an earlier version of this ran
// synchronously and serially here, which meant the readinessProbe/
// livenessProbe endpoint (both hit /llm/models, served by the same HTTP
// server) and the Redis conversation-trigger consumer stayed down for the
// entire pass — a single slow or hung environment (a real possibility;
// see reconcileItemTimeout above) could run past the Helm chart's
// livenessProbe failure threshold and get this process killed and
// restarted mid-reconcile, indefinitely. Running it in the background
// instead means a slow reconcile only delays that one environment's own
// self-heal, never the rest of the fleet's conversation traffic — an
// acceptable trade because coldStartEnvironment's own attach path already
// calls StartEnvironment unconditionally on every turn regardless of
// whether this startup pass ever got to that environment; this function is
// a proactive optimization on top of that existing guarantee, not the only
// thing standing between a stale row and a working attach.
//
// Reuses acpbridge.Server.StartEnvironmentByID (the same method
// ExecuteStartEnvironment calls), so a self-heal here gets the
// exact same port-mapping/SSH-key re-bootstrap treatment a normal
// user-triggered Start does, and it's safe to call unconditionally for the
// same reason a plain StartEnvironment call always is (see that method's
// own doc comment on both backends): an environment that's still
// genuinely fine comes back with no meaningful change, just a slightly
// slower boot.
func reconcileEnvironmentsOnStartup(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	encryptor *secret.Encryptor,
	acpServer *acpbridge.Server,
	mcpDevSourceDir string,
	log *slog.Logger,
) {
	reconcileRunningEnvironments(ctx, envRepo, encryptor, acpServer, mcpDevSourceDir, log)
	reconcileUnsettledEnvironments(ctx, envRepo, encryptor, acpServer, mcpDevSourceDir, log)
}

// dispatchReconcileItems runs item over envs with at most
// reconcileConcurrency of them in flight, each under its own
// reconcileItemTimeout budget, and returns only once every started item
// finished (or ctx was cancelled, which stops dispatching further ones —
// already-running ones still get waited on). Shared by both startup
// reconciliation passes so the two can't drift apart on how the bounding
// works.
func dispatchReconcileItems(
	ctx context.Context,
	envs []*postgres.Environment,
	item func(ctx context.Context, env *postgres.Environment),
) {
	sem := make(chan struct{}, reconcileConcurrency)
	var wg sync.WaitGroup
	// Labeled so the <-ctx.Done() case below can actually stop the
	// dispatch loop: a bare `break` inside a select only exits that
	// select, falling straight through to launching the goroutine anyway
	// — this label is what makes shutdown during dispatch actually skip
	// every environment that hadn't started reconciling yet, rather than
	// racing to hand all of them a semaphore slot first.
dispatch:
	for _, env := range envs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break dispatch
		}
		wg.Add(1)
		go func(env *postgres.Environment) {
			defer wg.Done()
			defer func() { <-sem }()
			itemCtx, cancel := context.WithTimeout(ctx, reconcileItemTimeout)
			defer cancel()
			item(itemCtx, env)
		}(env)
	}
	wg.Wait()
}

// reconcileRunningEnvironments is the "running" half of
// reconcileEnvironmentsOnStartup — the pass its own doc comment above
// describes in full.
func reconcileRunningEnvironments(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	encryptor *secret.Encryptor,
	acpServer *acpbridge.Server,
	mcpDevSourceDir string,
	log *slog.Logger,
) {
	envs, err := envRepo.ListRunningEnvironments(ctx)
	if err != nil {
		log.Warn("agent-runner: failed to list running environments for startup reconciliation", "error", err)
		return
	}
	if len(envs) == 0 {
		return
	}
	log.Info("agent-runner: reconciling running environments against their backing containers/Pods",
		"count", len(envs), "concurrency", reconcileConcurrency)

	dispatchReconcileItems(ctx, envs, func(itemCtx context.Context, env *postgres.Environment) {
		reconcileOneEnvironment(itemCtx, envRepo, encryptor, acpServer, mcpDevSourceDir, env, log)
	})
	log.Info("agent-runner: finished startup reconciliation of running environments")
}

// reconcileOutcome is reconcileOneEnvironment's decision, as a pure
// function of the error StartEnvironmentByID returned — split out from
// reconcileOneEnvironment itself purely so that decision has direct unit
// test coverage (main_test.go) without needing a real database or a fake
// sandbox backend to exercise the surrounding DB/HTTP plumbing.
type reconcileOutcome int

const (
	// reconcileOutcomeClaimRunning: StartEnvironmentByID succeeded — the
	// environment is confirmed live (or was just self-healed); persist
	// that via ClaimEnvironmentRunning.
	reconcileOutcomeClaimRunning reconcileOutcome = iota
	// reconcileOutcomeMarkError: genuinely unrecoverable (container/Pod
	// AND its volume/PVC are both gone) — nothing left for a future
	// reconcile pass or conversation attach to self-heal from, so surface
	// it as an actionable "error" status.
	reconcileOutcomeMarkError
	// reconcileOutcomeLeaveUnchanged: some other failure (a transient
	// Docker/Kubernetes API hiccup, a slow image pull, a timeout) —
	// leave the row's status untouched for a future retry rather than
	// force it to a stuck "error" a human would have to manually clear.
	reconcileOutcomeLeaveUnchanged
)

// classifyReconcileResult decides reconcileOneEnvironment's outcome from
// err (nil on success) — see reconcileOutcome's own doc comments for what
// each case means and why they're treated differently. Kept to exactly
// this one decision (not, e.g., also deciding what to log or write) so it
// stays trivially testable with table-driven cases across a bare
// sandbox.ErrEnvironmentGone, a %w-wrapped one (every real call site wraps
// it — see e.g. k8s.Manager.recreateGoneEnvironmentDeployment), and an
// unrelated error.
func classifyReconcileResult(err error) reconcileOutcome {
	if err == nil {
		return reconcileOutcomeClaimRunning
	}
	if errors.Is(err, sandbox.ErrEnvironmentGone) {
		return reconcileOutcomeMarkError
	}
	return reconcileOutcomeLeaveUnchanged
}

// environmentConfigFromRow builds the "context-free caller"
// sandbox.EnvironmentConfig both startup reconciliation passes hand to
// StartEnvironmentByID: everything an environment's row says its container/Pod
// should be created/recreated with, and nothing else. No cfg.Env, deliberately —
// this process has no attaching conversation/agent to source one from, and both
// backends' ensureEnvironmentInfraEnv no-op on an empty cfg.Env rather than
// treating it as "clear every key". PortMappings are left out for the same reason
// they'd be pointless to compute here: StartEnvironmentByID rebuilds the full set
// from the row and the port-forward table regardless of what a caller passes.
func environmentConfigFromRow(env *postgres.Environment, secretKey, mcpDevSourceDir string) sandbox.EnvironmentConfig {
	var image string
	if env.Image != nil {
		image = *env.Image
	}
	return sandbox.EnvironmentConfig{
		EnvironmentID:   env.ID.String(),
		Image:           image,
		CPULimit:        env.CPULimit,
		MemoryLimit:     env.MemoryLimit,
		DiskLimitGB:     env.DiskLimitGB,
		DockerEnabled:   env.DockerEnabled,
		SecretKey:       secretKey,
		MCPDevSourceDir: mcpDevSourceDir,
	}
}

// reconcileOneEnvironment is reconcileEnvironmentsOnStartup's per-row
// worker — see that function's own doc comment for why this runs at all.
// Builds its EnvironmentConfig with environmentConfigFromRow, the same
// "context-free caller" shape ExecuteStartEnvironment's plain restart uses.
//
// Acquires envRepo.TryLockEnvironmentForStart before calling
// StartEnvironmentByID (not after) — see that method's own doc comment:
// this is what actually prevents two concurrently-restarting agent-runner
// replicas from both calling SandboxMgr.StartEnvironment against the same
// container/Pod at once, AND (since coldStartEnvironment and
// ExecuteStartEnvironment now contend for this exact same lock via
// LockEnvironmentForStart — see each of their own doc comments) what
// prevents this boot-time pass from racing a live conversation attach or
// an HTTP-triggered Start for the same environment. Skips outright, doing
// nothing at all, when the lock is already held elsewhere: something else
// reconciling, attaching to, or starting the same environment right now
// means there is nothing for this pass to do — a skip here just leaves the
// row for the next boot's pass, or lets whichever live path already holds
// the lock finish on its own.
func reconcileOneEnvironment(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	encryptor *secret.Encryptor,
	acpServer *acpbridge.Server,
	mcpDevSourceDir string,
	env *postgres.Environment,
	log *slog.Logger,
) {
	if env.BackendRef == nil || *env.BackendRef == "" {
		log.Warn("agent-runner: running environment has no backend_ref, skipping startup reconciliation", "environment_id", env.ID)
		return
	}

	acquired, release, err := envRepo.TryLockEnvironmentForStart(ctx, env.ID)
	if err != nil {
		log.Warn("agent-runner: failed to acquire start lock, skipping this environment for this pass", "environment_id", env.ID, "error", err)
		return
	}
	if !acquired {
		log.Info("agent-runner: environment is already being started, attached to, or reconciled elsewhere, skipping", "environment_id", env.ID)
		return
	}
	defer release()

	secretKey, err := encryptor.Decrypt(env.SecretKeyEncrypted)
	if err != nil {
		log.Warn("agent-runner: failed to decrypt secret key during startup reconciliation", "environment_id", env.ID, "error", err)
		return
	}

	// self-heals via StartEnvironmentByID -> SandboxMgr.StartEnvironment on
	// both backends when the container/Pod is gone but its volume/PVC
	// survives (docker.Manager.recreateGoneEnvironmentContainer,
	// k8s.Manager.recreateGoneEnvironmentDeployment) — only a genuinely
	// unrecoverable environment (volume/PVC gone too) or an unrelated
	// backend failure reaches the error branch below.
	_, _, recreatedBackendRef, err := acpServer.StartEnvironmentByID(ctx, env.ID, *env.BackendRef, environmentConfigFromRow(env, secretKey, mcpDevSourceDir))
	switch classifyReconcileResult(err) {
	case reconcileOutcomeClaimRunning:
		// Handled below, after the switch — kept out of this case body so
		// the success path (which needs recreatedBackendRef, only in
		// scope out here) doesn't have to live nested inside a case.
	case reconcileOutcomeMarkError:
		// Unlike the case below, surfacing this as an actionable "error"
		// (delete and recreate this environment) is the correct outcome
		// here, not an overreaction — see reconcileOutcomeMarkError's own
		// doc comment.
		log.Warn("agent-runner: environment is unrecoverable, marking it as errored", "environment_id", env.ID, "error", err)
		errMsg := err.Error()
		if updErr := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "error", nil, &errMsg); updErr != nil {
			log.Warn("agent-runner: failed to record environment error status", "environment_id", env.ID, "error", updErr)
		}
		return
	case reconcileOutcomeLeaveUnchanged:
		// Deliberately leaves the row's status untouched — still
		// "running", not force-flipped to a stuck "error" a human would
		// have to manually clear. This diverges from
		// reapOneIdleEnvironment's own "any failure -> error status"
		// convention above on purpose: that write only ever follows a
		// stop the reaper itself already decided to make, while this one
		// can fire against an environment that was perfectly healthy
		// moments before agent-runner happened to restart. Leaving it
		// "running" keeps it inside ListRunningEnvironments' scope for
		// the very next boot's reconcile pass, and coldStartEnvironment's
		// own unconditional StartEnvironment call on the next real
		// conversation attach gets a chance to self-heal it long before a
		// human would ever notice.
		log.Warn("agent-runner: environment failed startup reconciliation, leaving its status unchanged for a future retry", "environment_id", env.ID, "error", err)
		return
	}

	var backendRefPtr *string
	if recreatedBackendRef != "" {
		backendRefPtr = &recreatedBackendRef
		log.Info("agent-runner: environment container/Pod was recreated from its existing volume during startup reconciliation",
			"environment_id", env.ID, "backend_ref", recreatedBackendRef)
	}
	if won, err := envRepo.ClaimEnvironmentRunning(ctx, env.ID, backendRefPtr); err != nil {
		log.Warn("agent-runner: failed to persist environment status after startup reconciliation", "environment_id", env.ID, "error", err)
	} else if !won {
		log.Info("agent-runner: environment status changed concurrently during startup reconciliation, leaving it as-is", "environment_id", env.ID)
	}
}

// unsettledEnvironmentGrace is how long an environment's row must have sat in
// "creating"/"starting", untouched, before startup reconciliation treats it as
// abandoned rather than in flight. It has to clear every legitimate
// provisioning path's own worst case, or a boot that lands mid-create would
// fight the very command that's still working: the environment command consumer
// allows a single command 8 minutes (messaging.environmentCommandOpTimeout) and
// services/api waits 10 for its reply (environment.aiAgentProvisionHTTPTimeout),
// while the create call itself additionally waits behind the advisory start lock
// a concurrent attach can be holding. 12 minutes sits above all three, so a row
// this pass picks up has no live worker left that could still finish it — which,
// after a restart of the process that owned that work, is exactly the situation.
const unsettledEnvironmentGrace = 12 * time.Minute

// unsettledNoRefMessage and unsettledInterruptedPrefix are the two error_message
// values this recovery writes. Named because services/api's UI shows the column
// verbatim: a person reading "environment is in error" needs to know this was the
// platform losing its place, not something they did.
const (
	unsettledNoRefMessage      = "environment creation was interrupted by an agent-runner restart; delete and recreate it"
	unsettledInterruptedPrefix = "environment provisioning was interrupted by an agent-runner restart: "
)

// unsettledRecoveryAction is reconcileOneUnsettledEnvironment's decision, as a
// pure function of the row it was handed — split out the same way
// reconcileOutcome/classifyReconcileResult are, so the branch has direct unit
// coverage without a database.
type unsettledRecoveryAction int

const (
	// unsettledRecoveryStart: the row got far enough to have a container/Pod
	// recorded, so the interrupted step is finishable — starting it (which
	// self-heals a container that died in the restart) settles the status.
	unsettledRecoveryStart unsettledRecoveryAction = iota
	// unsettledRecoveryFailMissingRef: "creating" never reached the point of
	// persisting a backend_ref, so there is nothing here to start. Nothing this
	// process can do would recreate it correctly (the create command carried the
	// caller's own image/limits/env, never stored on the row beforehand), so the
	// honest move is to stop pretending it's in progress.
	unsettledRecoveryFailMissingRef
)

// unsettledRecoveryKind decides which of the two a row gets. Kept to that one
// decision so it stays trivially testable.
func unsettledRecoveryKind(env *postgres.Environment) unsettledRecoveryAction {
	if env.BackendRef != nil && *env.BackendRef != "" {
		return unsettledRecoveryStart
	}
	return unsettledRecoveryFailMissingRef
}

// reconcileUnsettledEnvironments is the second half of
// reconcileEnvironmentsOnStartup: it settles rows the process's own restart
// stranded in "creating"/"starting".
//
// This is the gap that turns one agent-runner restart into a permanently dead
// site: services/api marks an environment "creating"/"starting" before sending the
// command, and only the command's own completion — or its explicit failure — moves
// it out of that status. Kill the process mid-command and the stream entry is gone
// (the consumer's PEL recovery answers it with "agent-runner restarted before the
// command finished", P0.3, but nothing re-runs it), while the row keeps claiming a
// provisioning that no one is performing. The Sites provisioning/import waiters
// then poll a status that will never change, and every later user Start is
// rejected or short-circuited by that same stale status.
//
// Runs after reconcileRunningEnvironments, in the same backgrounded goroutine, so
// a stuck row is settled before the process starts serving traffic it could
// otherwise contradict — and so it inherits that pass's whole safety property of
// never blocking startup (see reconcileEnvironmentsOnStartup's own doc comment).
func reconcileUnsettledEnvironments(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	encryptor *secret.Encryptor,
	acpServer *acpbridge.Server,
	mcpDevSourceDir string,
	log *slog.Logger,
) {
	envs, err := envRepo.ListUnsettledEnvironments(ctx, time.Now().Add(-unsettledEnvironmentGrace))
	if err != nil {
		log.Warn("agent-runner: failed to list unsettled environments for startup reconciliation", "error", err)
		return
	}
	if len(envs) == 0 {
		return
	}
	log.Info("agent-runner: recovering environments left mid-provisioning by this restart",
		"count", len(envs), "concurrency", reconcileConcurrency, "grace", unsettledEnvironmentGrace.String())

	dispatchReconcileItems(ctx, envs, func(itemCtx context.Context, env *postgres.Environment) {
		reconcileOneUnsettledEnvironment(itemCtx, envRepo, encryptor, acpServer, mcpDevSourceDir, env, log)
	})
	log.Info("agent-runner: finished recovering environments left mid-provisioning")
}

// reconcileOneUnsettledEnvironment is reconcileUnsettledEnvironments' per-row
// worker — see that function's own doc comment for why the rows it handles exist.
// Same TryLockEnvironmentForStart discipline as reconcileOneEnvironment: a live
// start command or conversation attach that already holds this environment is
// further along than this pass can be, so it's left entirely alone.
func reconcileOneUnsettledEnvironment(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	encryptor *secret.Encryptor,
	acpServer *acpbridge.Server,
	mcpDevSourceDir string,
	env *postgres.Environment,
	log *slog.Logger,
) {
	if unsettledRecoveryKind(env) == unsettledRecoveryFailMissingRef {
		msg := unsettledNoRefMessage
		log.Warn("agent-runner: environment is stuck provisioning with no backend_ref, marking it errored",
			"environment_id", env.ID, "status", env.Status)
		if err := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "error", nil, &msg); err != nil {
			log.Warn("agent-runner: failed to record environment error status", "environment_id", env.ID, "error", err)
		}
		return
	}

	acquired, release, err := envRepo.TryLockEnvironmentForStart(ctx, env.ID)
	if err != nil {
		log.Warn("agent-runner: failed to acquire start lock, skipping this unsettled environment for this pass",
			"environment_id", env.ID, "error", err)
		return
	}
	if !acquired {
		log.Info("agent-runner: unsettled environment is already being started elsewhere, leaving it to that", "environment_id", env.ID)
		return
	}
	defer release()

	secretKey, err := encryptor.Decrypt(env.SecretKeyEncrypted)
	if err != nil {
		// Nothing can be started without the key, and "error" would be the
		// wrong thing to blame: the environment itself may be perfectly fine.
		// Stays unsettled, and the next boot (or the next attach, which
		// self-heals on its own) tries again.
		log.Warn("agent-runner: failed to decrypt secret key during unsettled environment recovery", "environment_id", env.ID, "error", err)
		return
	}

	_, _, recreatedBackendRef, err := acpServer.StartEnvironmentByID(ctx, env.ID, *env.BackendRef, environmentConfigFromRow(env, secretKey, mcpDevSourceDir))
	if err != nil {
		// Unlike reconcileOneEnvironment's "leave it untouched for a retry",
		// every failure here is reported: this row was already stuck before
		// this pass ran, so preserving that status preserves the bug. The
		// reason goes into error_message, which is what makes the difference
		// between an environment someone can act on and one they can only
		// delete.
		msg := unsettledInterruptedPrefix + err.Error()
		log.Warn("agent-runner: failed to recover an environment left mid-provisioning",
			"environment_id", env.ID, "status", env.Status, "error", err)
		if updErr := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "error", nil, &msg); updErr != nil {
			log.Warn("agent-runner: failed to record environment error status", "environment_id", env.ID, "error", updErr)
		}
		return
	}

	var backendRefPtr *string
	if recreatedBackendRef != "" {
		backendRefPtr = &recreatedBackendRef
	}
	// ClaimEnvironmentRunning rather than a plain status write, same reasoning as
	// coldStartEnvironment's: an idle-reaper stop or an explicit delete racing
	// this recovery must win, not be stomped back to "running".
	if won, err := envRepo.ClaimEnvironmentRunning(ctx, env.ID, backendRefPtr); err != nil {
		log.Warn("agent-runner: failed to persist recovered environment status", "environment_id", env.ID, "error", err)
	} else if !won {
		log.Info("agent-runner: environment status changed concurrently during recovery, leaving it as-is", "environment_id", env.ID)
		return
	}
	log.Info("agent-runner: recovered an environment left mid-provisioning", "environment_id", env.ID)
}

// reconcileConversationGrace is how long a "running" row must have gone
// untouched before startup reconciliation may treat it as orphaned. A
// dispatch marks the row "running" a moment before its sandbox exists
// (handler.Handle's UpdateStatus runs before Executor.Run creates the
// container/Job), so a sibling replica mid-dispatch during a rolling update
// must not be mistaken for a leftover. Seconds in practice, and far below
// the shortest agents.timeout_minutes (30) a real turn can run for.
const reconcileConversationGrace = 5 * time.Minute

// orphanedConversationMessage is what a reconciled row's error_message says.
// Named rather than inlined so the "why" stays legible in the UI, which shows
// this column verbatim.
const orphanedConversationMessage = "agent-runner restarted while this turn was running and no sandbox survived it; the turn was lost"

// reconcileRunningConversationsOnStartup is reconcileEnvironmentsOnStartup's
// counterpart for conversations, and closes the one gap that used to freeze
// an agent's whole queue: a conversation's row is written "running" by the
// process executing its turn, so a process that dies mid-turn (a node roll,
// an eviction, an OOM kill, a deploy) leaves the row saying "running" with
// nothing running. Nothing else could ever notice: services/api's
// checkParallelismCapacity counts exactly those rows, so three of them at
// agents.parallelism_limit=3 parked every later trigger in
// agent_pending_triggers, and that queue only advances on a *terminal* status
// event — which an orphaned row never publishes. The agent then looks
// permanently "queued" while a healthy runner sits idle.
//
// Only conversations this fleet has no live sandbox for are failed, decided
// in shouldReapRunningConversation; the fail itself is
// ConversationRepository.FailIfNotTerminal (already race-safe against a
// concurrent legitimate terminal status) followed by the same status
// publication handler.publishTerminalStatus does for a real failure, which is
// what lets services/api advance the paused parallelism queue.
//
// Backgrounded like its environment counterpart, and for the same reason: a
// slow DB/backend call here must never keep the HTTP server or the trigger
// consumer from starting.
func reconcileRunningConversationsOnStartup(
	ctx context.Context,
	convRepo *postgres.ConversationRepository,
	backend sandbox.Backend,
	publisher *messaging.Publisher,
	log *slog.Logger,
) {
	convs, err := convRepo.ListRunningConversations(ctx)
	if err != nil {
		log.Warn("agent-runner: failed to list running conversations for startup reconciliation", "error", err)
		return
	}
	if len(convs) == 0 {
		return
	}
	live, err := backend.LiveConversationIDs(ctx)
	if err != nil {
		// Nothing can be reaped on a view that failed: failing a row whose
		// sandbox merely could not be listed would kill a live turn owned by
		// a sibling replica during a rolling update. Leaving every row alone
		// is the safe half of this trade — the next restart retries.
		log.Warn("agent-runner: failed to list live sandboxes, skipping running-conversation reconciliation", "error", err)
		return
	}

	now := time.Now()
	reaped := 0
	for _, conv := range convs {
		if !shouldReapRunningConversation(conv, live, now) {
			continue
		}
		failed, err := convRepo.FailIfNotTerminal(ctx, conv.ID, orphanedConversationMessage)
		if err != nil {
			log.Warn("agent-runner: failed to mark orphaned conversation failed", "conversation_id", conv.ID, "error", err)
			continue
		}
		if !failed {
			continue // reached a real terminal status concurrently — leave it
		}
		reaped++
		projectID, ownerAccountID, err := convRepo.GetConversationRealtimeContext(ctx, conv.ID)
		if err != nil {
			log.Warn("agent-runner: failed to resolve realtime context for orphaned conversation", "conversation_id", conv.ID, "error", err)
		} else if err := publisher.PublishRealtime(ctx, projectID, conv.ID, "agent.conversation.failed", nil, ownerAccountID); err != nil {
			log.Warn("agent-runner: failed to publish realtime status for orphaned conversation", "conversation_id", conv.ID, "error", err)
		}
		if err := publisher.PublishConversationStatus(ctx, conv.ID, "failed"); err != nil {
			log.Warn("agent-runner: failed to publish conversation status for orphaned conversation", "conversation_id", conv.ID, "error", err)
		}
		log.Info("agent-runner: failed an orphaned running conversation left by a previous process",
			"conversation_id", conv.ID, "agent_id", conv.AgentID, "untouched_since", conv.UpdatedAt)
	}
	if reaped > 0 {
		log.Info("agent-runner: startup reconciliation cleared orphaned running conversations", "count", reaped)
	}
}

// shouldReapRunningConversation decides whether conv is a leftover rather than
// a turn someone is running right now — a pure function of the row, the
// backend's live set and the clock so every branch is unit-tested
// (main_test.go) without a database or a sandbox backend.
//
// Three reasons to leave a row alone, in the order they cost the least to
// check:
//   - not an llm-type agent: an acp turn runs in the operator's own daemon and
//     a provider_cli turn inside a static environment, so neither owns a
//     per-conversation sandbox this set could ever contain — reaping them on
//     "no sandbox listed" would kill live turns.
//   - environment-backed: the turn is running in that environment's Pod, whose
//     lifecycle reconcileEnvironmentsOnStartup owns, not this pass.
//   - within reconcileConversationGrace: a dispatch that has just marked the
//     row "running" may not have its sandbox visible yet.
//
// Everything else that is absent from live is an orphan, whatever killed the
// process that owned it.
func shouldReapRunningConversation(conv postgres.RunningConversation, live map[string]struct{}, now time.Time) bool {
	if conv.AgentType != agent.AgentTypeLLM {
		return false
	}
	if conv.Environment.Valid {
		return false
	}
	if _, ok := live[conv.ID.String()]; ok {
		return false
	}
	return now.Sub(conv.UpdatedAt) > reconcileConversationGrace
}
