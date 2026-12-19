package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
)

func TestShouldReapRunningConversation(t *testing.T) {
	now := time.Now()
	old := now.Add(-reconcileConversationGrace - time.Second)
	fresh := now.Add(-time.Second)
	id := uuid.New()
	base := postgres.RunningConversation{ID: id, AgentType: agent.AgentTypeLLM, UpdatedAt: old}

	for name, tc := range map[string]struct {
		conv postgres.RunningConversation
		live map[string]struct{}
		want bool
	}{
		"orphaned llm sandbox":  {conv: base, live: map[string]struct{}{}, want: true},
		"live sandbox":          {conv: base, live: map[string]struct{}{id.String(): {}}, want: false},
		"recent dispatch grace": {conv: postgres.RunningConversation{ID: id, AgentType: agent.AgentTypeLLM, UpdatedAt: fresh}, live: map[string]struct{}{}, want: false},
		"static environment":    {conv: postgres.RunningConversation{ID: id, AgentType: agent.AgentTypeLLM, Environment: uuid.NullUUID{UUID: uuid.New(), Valid: true}, UpdatedAt: old}, live: map[string]struct{}{}, want: false},
		"ACP agent":             {conv: postgres.RunningConversation{ID: id, AgentType: "acp", UpdatedAt: old}, live: map[string]struct{}{}, want: false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := shouldReapRunningConversation(tc.conv, tc.live, now); got != tc.want {
				t.Errorf("shouldReapRunningConversation() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestClassifyReconcileResult_NilErrorMeansClaimRunning covers
// reconcileOneEnvironment's success path: StartEnvironmentByID returning
// no error (the environment was already fine, or was just self-healed)
// must lead to persisting it as running.
func TestClassifyReconcileResult_NilErrorMeansClaimRunning(t *testing.T) {
	if got := classifyReconcileResult(nil); got != reconcileOutcomeClaimRunning {
		t.Errorf("classifyReconcileResult(nil) = %v, want reconcileOutcomeClaimRunning", got)
	}
}

// TestClassifyReconcileResult_BareErrEnvironmentGoneMeansMarkError covers
// the genuinely-unrecoverable case: a bare sandbox.ErrEnvironmentGone (the
// container/Pod and its volume/PVC are both gone) must be classified as an
// actionable error, not left for a silent retry that can never succeed.
func TestClassifyReconcileResult_BareErrEnvironmentGoneMeansMarkError(t *testing.T) {
	if got := classifyReconcileResult(sandbox.ErrEnvironmentGone); got != reconcileOutcomeMarkError {
		t.Errorf("classifyReconcileResult(ErrEnvironmentGone) = %v, want reconcileOutcomeMarkError", got)
	}
}

// TestClassifyReconcileResult_WrappedErrEnvironmentGoneMeansMarkError
// covers the shape every real call site actually returns: both backends'
// recreate paths wrap ErrEnvironmentGone with %w and extra context (see
// k8s.Manager.recreateGoneEnvironmentDeployment and
// docker.Manager.recreateGoneEnvironmentContainer), never return it bare.
// errors.Is must still see through that wrapping.
func TestClassifyReconcileResult_WrappedErrEnvironmentGoneMeansMarkError(t *testing.T) {
	wrapped := fmt.Errorf("sandbox/k8s: environment deployment %s no longer exists, and its volume %s is gone too: %w",
		"env-1", "env-1", sandbox.ErrEnvironmentGone)
	if got := classifyReconcileResult(wrapped); got != reconcileOutcomeMarkError {
		t.Errorf("classifyReconcileResult(wrapped ErrEnvironmentGone) = %v, want reconcileOutcomeMarkError", got)
	}
}

// TestClassifyReconcileResult_UnrelatedErrorMeansLeaveUnchanged covers the
// "leave it alone for a future retry" branch: a transient failure (a
// Docker/Kubernetes API hiccup, a slow image pull, the reconcileItemTimeout
// deadline itself) must never be misclassified as the unrecoverable case —
// doing so would flip a perfectly healthy environment to a stuck "error"
// status a human would have to manually clear, for a boot-time hiccup that
// coldStartEnvironment's own next attach would have self-healed anyway.
func TestClassifyReconcileResult_UnrelatedErrorMeansLeaveUnchanged(t *testing.T) {
	for name, err := range map[string]error{
		"plain error":             errors.New("connection reset"),
		"context deadline":        fmt.Errorf("sandbox/docker: start environment container env-1: %w", errors.New("context deadline exceeded")),
		"wrapped unrelated error": fmt.Errorf("sandbox/k8s: start environment: %w", errors.New("etcdserver: request timed out")),
	} {
		t.Run(name, func(t *testing.T) {
			if got := classifyReconcileResult(err); got != reconcileOutcomeLeaveUnchanged {
				t.Errorf("classifyReconcileResult(%v) = %v, want reconcileOutcomeLeaveUnchanged", err, got)
			}
		})
	}
}

// TestUnsettledRecoveryKind_SplitOnBackendRef pins the one decision
// reconcileOneUnsettledEnvironment makes from the row alone: a persisted
// backend_ref means there is something to start (and self-heal), and anything
// else — nil or an empty string, both of which the create path can leave
// behind — means there is nothing to start, so the row must be settled as an
// error instead of being retried forever.
func TestUnsettledRecoveryKind_SplitOnBackendRef(t *testing.T) {
	ref := "3f2a1c9d8b7e"
	empty := ""
	for name, tc := range map[string]struct {
		env  *postgres.Environment
		want unsettledRecoveryAction
	}{
		"backend ref -> start":        {env: &postgres.Environment{Status: "starting", BackendRef: &ref}, want: unsettledRecoveryStart},
		"nil backend ref -> fail":     {env: &postgres.Environment{Status: "creating"}, want: unsettledRecoveryFailMissingRef},
		"empty backend ref -> fail":   {env: &postgres.Environment{Status: "creating", BackendRef: &empty}, want: unsettledRecoveryFailMissingRef},
		"running with ref -> start":   {env: &postgres.Environment{Status: "running", BackendRef: &ref}, want: unsettledRecoveryStart},
		"running without ref -> fail": {env: &postgres.Environment{Status: "running"}, want: unsettledRecoveryFailMissingRef},
	} {
		t.Run(name, func(t *testing.T) {
			if got := unsettledRecoveryKind(tc.env); got != tc.want {
				t.Errorf("unsettledRecoveryKind(%+v) = %v, want %v", tc.env, got, tc.want)
			}
		})
	}
}

// TestEnvironmentConfigFromRow_SharedByBothReconcilePasses guards the config
// both startup passes hand to StartEnvironmentByID: a nil Image must resolve
// to "" (the platform default, per sandbox.EnvironmentConfig.Image), the row's
// own limits must carry through, and no PortMappings/Env may be invented here
// — StartEnvironmentByID rebuilds the mappings itself, and an empty Env is the
// documented "change nothing" signal on both backends.
func TestEnvironmentConfigFromRow_SharedByBothReconcilePasses(t *testing.T) {
	ref := "env-1"
	env := &postgres.Environment{ID: uuid.New(), Status: "starting", BackendRef: &ref,
		CPULimit: "500m", MemoryLimit: "512Mi", DiskLimitGB: 10, DockerEnabled: true}

	cfg := environmentConfigFromRow(env, "secret-key", "/src/apps/mcp")
	if cfg.EnvironmentID != env.ID.String() {
		t.Errorf("EnvironmentID = %q, want %q", cfg.EnvironmentID, env.ID.String())
	}
	if cfg.Image != "" {
		t.Errorf("a row with no custom image must resolve to the platform default \"\", got %q", cfg.Image)
	}
	if cfg.SecretKey != "secret-key" || cfg.MCPDevSourceDir != "/src/apps/mcp" {
		t.Errorf("secret key / mcp dev dir not passed through: %+v", cfg)
	}
	if cfg.CPULimit != "500m" || cfg.MemoryLimit != "512Mi" || cfg.DiskLimitGB != 10 || !cfg.DockerEnabled {
		t.Errorf("row limits not carried into the config: %+v", cfg)
	}
	if len(cfg.PortMappings) != 0 || len(cfg.Env) != 0 {
		t.Errorf("reconciler config must stay context-free, got PortMappings=%+v Env=%+v", cfg.PortMappings, cfg.Env)
	}

	custom := "registry.example.com/img@sha256:abcd"
	env.Image = &custom
	if got := environmentConfigFromRow(env, "secret-key", "").Image; got != custom {
		t.Errorf("Image = %q, want %q", got, custom)
	}
}
