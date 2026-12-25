package sitesvc

// The workspace's own git (stage 2) is what lets a site have versions without
// GitHub, so these tests pin the two properties that make that safe: a commit
// that never needs a remote, and a mirror push whose failure cannot reach the
// user's edit.

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// gitScript records the scripts a helper ran and answers from a marker table,
// the same shape fakeContentEnvs uses but without the environment surface the
// git helpers do not need.
type gitScript struct {
	execs []string
	// answers maps a substring of the script to the output it produces.
	answers map[string]string
	err     error
}

func (g *gitScript) exec(_ context.Context, _ uuid.UUID, _ uuid.UUID, cmd []string) (string, int, error) {
	script := ""
	if len(cmd) >= 3 {
		script = cmd[2]
	}
	g.execs = append(g.execs, script)
	if g.err != nil {
		return "", 1, g.err
	}
	for marker, out := range g.answers {
		if strings.Contains(script, marker) {
			return out, 0, nil
		}
	}
	return "", 0, nil
}

func gitScriptSite() (*sitedom.Site, *environmentdom.Environment) {
	envID := uuid.New()
	return &sitedom.Site{
		ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing",
		Status: sitedom.StatusReady, EnvironmentID: &envID,
	}, &environmentdom.Environment{ID: envID, Status: environmentdom.StatusRunning}
}

func TestEnsureWorkspaceGitInitializesAndCommitsLocally(t *testing.T) {
	rec := &gitScript{}
	site, env := gitScriptSite()
	if err := ensureWorkspaceGit(context.Background(), rec.exec, site, env, "/work/landing"); err != nil {
		t.Fatalf("ensureWorkspaceGit: %v", err)
	}
	if len(rec.execs) != 1 {
		t.Fatalf("execs = %d, want one guarded script", len(rec.execs))
	}
	script := rec.execs[0]
	for _, want := range []string{
		"git rev-parse --is-inside-work-tree", // idempotent: only inits when missing
		"git init -b main",
		"git config --local user.name", // a local identity, no global write
		"git commit --allow-empty",     // the initial commit
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script is missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "git push") || strings.Contains(script, "origin") {
		t.Fatalf("ensureWorkspaceGit must not touch a remote:\n%s", script)
	}
}

func TestCommitWorkspaceReportsTheNewCommit(t *testing.T) {
	at := time.Now().Add(-time.Minute).Unix()
	rec := &gitScript{answers: map[string]string{
		"WORKSPACE_SHA": "WORKSPACE_COMMITTED\nWORKSPACE_SHA=abc123\nWORKSPACE_TS=" + strconv.FormatInt(at, 10),
	}}
	site, env := gitScriptSite()
	head, err := commitWorkspace(context.Background(), rec.exec, site, env, "/work/landing", "content: update x")
	if err != nil {
		t.Fatalf("commitWorkspace: %v", err)
	}
	if !head.Committed || !head.Known {
		t.Fatalf("head = %+v, want a committed known state", head)
	}
	if head.SHA != "abc123" {
		t.Fatalf("sha = %q, want abc123", head.SHA)
	}
	if !head.CommittedAt.Equal(time.Unix(at, 0)) {
		t.Fatalf("committed at = %v, want %v", head.CommittedAt, time.Unix(at, 0))
	}
	if !strings.Contains(rec.execs[0], "content: update x") {
		t.Fatalf("the message is missing from the script:\n%s", rec.execs[0])
	}
	if !strings.Contains(rec.execs[0], "git diff --cached --quiet") {
		t.Fatalf("an empty diff must be checked before committing:\n%s", rec.execs[0])
	}
}

func TestCommitWorkspaceOnACleanTreeCommitsNothing(t *testing.T) {
	rec := &gitScript{answers: map[string]string{
		"WORKSPACE_SHA": "WORKSPACE_CLEAN\nWORKSPACE_SHA=abc123\nWORKSPACE_TS=" + strconv.FormatInt(time.Now().Unix(), 10),
	}}
	site, env := gitScriptSite()
	head, err := commitWorkspace(context.Background(), rec.exec, site, env, "/work/landing", "")
	if err != nil {
		t.Fatalf("commitWorkspace: %v", err)
	}
	if head.Committed {
		t.Fatal("a clean tree must report committed=false — that is what the queue dedupes on")
	}
	if head.SHA != "abc123" {
		t.Fatalf("sha = %q, want the commit that was already there", head.SHA)
	}
}

func TestCommitWorkspaceFailureReachesTheCaller(t *testing.T) {
	rec := &gitScript{err: errors.New("environment is stopping")}
	site, env := gitScriptSite()
	if _, err := commitWorkspace(context.Background(), rec.exec, site, env, "/work/landing", "x"); err == nil {
		t.Fatal("expected the exec failure to surface")
	}
}

func TestPushWorkspaceWithoutRepositoryIsNoop(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, minter, site := commitLinkedSite(t, envs)
	site.RepositoryID = nil // the stage-2 default: a site with no mirror
	if err := svc.pushWorkspace(context.Background(), site, runningEnv(), "/work/landing"); err != nil {
		t.Fatalf("pushWorkspace without a repository: %v", err)
	}
	if len(envs.execs) != 0 || minter.mints != 0 {
		t.Fatalf("a site with no mirror must not exec or mint: %d execs, %d mints", len(envs.execs), minter.mints)
	}
}

func TestPushWorkspaceScrubsTheCredentialRemote(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, minter, site := commitLinkedSite(t, envs)
	if err := svc.pushWorkspace(context.Background(), site, runningEnv(), "/work/landing"); err != nil {
		t.Fatalf("pushWorkspace: %v", err)
	}
	if minter.mints != 1 {
		t.Fatalf("mints = %d, want one credential per pass", minter.mints)
	}
	var script string
	for _, s := range envs.execs {
		if strings.Contains(s, "git push origin HEAD") {
			script = s
		}
	}
	if script == "" {
		t.Fatalf("no push in the exec log: %v", envs.execs)
	}
	// The token travels only in the push's remote URL; the last thing the
	// script does is put the credential-free URL back.
	if !strings.Contains(script, "bot:tok%40%2Fen@") {
		t.Fatalf("the minted credential is missing from the push remote:\n%s", script)
	}
	if !strings.HasSuffix(strings.TrimSpace(script), "git remote set-url origin 'https://git.example/acme/landing'") {
		t.Fatalf("the remote is not scrubbed after the push:\n%s", script)
	}
}

func TestPushWorkspaceErrorIsReturnedForTheCallerToDowngrade(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git push origin HEAD": func(string) (string, int, error) {
				return "remote: Permission denied", 1, nil
			},
		},
	}
	svc, _, site := commitLinkedSite(t, envs)
	err := svc.pushWorkspace(context.Background(), site, runningEnv(), "/work/landing")
	if err == nil {
		t.Fatal("a refused push must be reported to the caller")
	}
	if !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("err = %v, want the push output in it", err)
	}
}
