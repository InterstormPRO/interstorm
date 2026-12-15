package sitesvc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	gitdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/git"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/gitprovider"
	gitsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/git"
)

// testLogger discards everything — the provisioner logs, tests assert state.
func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func timeNow() time.Time { return time.Now() }

func millis(n int) time.Duration { return time.Duration(n) * time.Millisecond }

// -------------------------------------------------------------------------
// Fakes
// -------------------------------------------------------------------------

type fakeProvEnvs struct {
	env    *environmentdom.Environment
	execEr error
	// execs records every command the provisioner ran, in order.
	execs [][]string
}

func (f *fakeProvEnvs) GetEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	if f.env == nil {
		return nil, environmentdom.ErrEnvironmentNotFound
	}
	return f.env, nil
}

func (f *fakeProvEnvs) StartEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	return f.env, nil
}

func (f *fakeProvEnvs) ExecInEnvironment(_ context.Context, _ uuid.UUID, _ uuid.UUID, cmd []string) (string, int, error) {
	f.execs = append(f.execs, cmd)
	if f.execEr != nil {
		return "", 1, f.execEr
	}
	return "", 0, nil
}

type fakeMinter struct {
	mints  int
	lastIn gitsvc.MintInput
	err    error
}

func (f *fakeMinter) MintCredential(_ context.Context, in gitsvc.MintInput) (gitprovider.Credential, error) {
	f.mints++
	f.lastIn = in
	if f.err != nil {
		return gitprovider.Credential{}, f.err
	}
	return gitprovider.Credential{Username: "bot", Secret: "tok@/en", ExpiresAt: timeNow()}, nil
}

type fakeRepoFinder struct {
	repo *gitdom.Repository
	err  error
}

func (f *fakeRepoFinder) FindRepository(context.Context, uuid.UUID) (*gitdom.Repository, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.repo, nil
}

// -------------------------------------------------------------------------
// Tests
// -------------------------------------------------------------------------

func runningEnv() *environmentdom.Environment {
	ref := "container-1"
	return &environmentdom.Environment{ID: uuid.New(), Status: environmentdom.StatusRunning, BackendRef: &ref}
}

func TestProvision_ScaffoldsAndPushes(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Starter: "minimal", Status: sitedom.StatusProvisioning}
	repoID := uuid.New()
	site.RepositoryID = &repoID
	envID := uuid.New()
	site.EnvironmentID = &envID
	repo.sites[site.ID] = site

	envs := &fakeProvEnvs{env: runningEnv()}
	envs.env.ID = envID
	envs.env.ProjectID = site.ProjectID
	minter := &fakeMinter{}
	finder := &fakeRepoFinder{repo: &gitdom.Repository{
		ID: repoID, ProjectID: site.ProjectID, CloneURL: "https://git.example/acme/landing",
	}}
	p := NewProvisioner(repo, envs, minter, finder, testLogger())

	if err := p.Provision(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	if site.Status != sitedom.StatusReady {
		t.Fatalf("status = %q, want ready", site.Status)
	}
	if len(envs.execs) != 2 {
		t.Fatalf("expected scaffold + push execs, got %d", len(envs.execs))
	}
	if !strings.Contains(envs.execs[0][2], "npm create astro@latest") || !strings.Contains(envs.execs[0][2], "minimal") {
		t.Fatalf("scaffold command = %q", envs.execs[0][2])
	}
	if !strings.Contains(envs.execs[1][2], "git push") {
		t.Fatalf("push command = %q", envs.execs[1][2])
	}
	// The credential is minted with write access, scoped to the site's
	// project, and the authenticated URL is scrubbed from the remote after.
	if minter.mints != 1 || minter.lastIn.Access != gitprovider.AccessWrite || minter.lastIn.ProjectID == nil || *minter.lastIn.ProjectID != site.ProjectID {
		t.Fatalf("mint = %+v", minter.lastIn)
	}
	if !strings.Contains(envs.execs[1][2], "git remote set-url origin 'https://git.example/acme/landing'") {
		t.Fatalf("credential not scrubbed from the remote: %q", envs.execs[1][2])
	}
	// The secret travels percent-encoded inside the auth URL, never raw.
	if strings.Contains(envs.execs[1][2], "tok@/en") {
		t.Fatal("raw secret leaked into the command")
	}
}

func TestProvision_WithoutRepository_SkipsPush(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Starter: "blog", Status: sitedom.StatusProvisioning}
	envID := uuid.New()
	site.EnvironmentID = &envID
	repo.sites[site.ID] = site

	envs := &fakeProvEnvs{env: runningEnv()}
	envs.env.ID = envID
	envs.env.ProjectID = site.ProjectID
	minter := &fakeMinter{}
	p := NewProvisioner(repo, envs, minter, &fakeRepoFinder{}, testLogger())

	if err := p.Provision(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	if site.Status != sitedom.StatusReady {
		t.Fatalf("status = %q, want ready", site.Status)
	}
	if len(envs.execs) != 1 || minter.mints != 0 {
		t.Fatalf("execs = %d, mints = %d — a site without a repository must not push", len(envs.execs), minter.mints)
	}
}

func TestProvision_ScaffoldFailureParksSiteOnError(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Starter: "minimal", Status: sitedom.StatusProvisioning}
	envID := uuid.New()
	site.EnvironmentID = &envID
	repo.sites[site.ID] = site

	envs := &fakeProvEnvs{env: runningEnv(), execEr: errors.New("network unreachable")}
	envs.env.ID = envID
	envs.env.ProjectID = site.ProjectID
	p := NewProvisioner(repo, envs, &fakeMinter{}, &fakeRepoFinder{}, testLogger())

	if err := p.Provision(context.Background(), site); err == nil {
		t.Fatal("expected error")
	}
	stored := repo.sites[site.ID]
	if stored.Status != sitedom.StatusError || stored.ErrorMessage == nil {
		t.Fatalf("site parked in %q with error %v", stored.Status, stored.ErrorMessage)
	}
}

func TestProvision_EnvironmentErrorFailsFast(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Starter: "minimal", Status: sitedom.StatusProvisioning}
	envID := uuid.New()
	site.EnvironmentID = &envID
	repo.sites[site.ID] = site

	envMsg := "image pull failed"
	env := runningEnv()
	env.Status = environmentdom.StatusError
	env.ErrorMessage = &envMsg
	envs := &fakeProvEnvs{env: env}
	envs.env.ID = envID
	envs.env.ProjectID = site.ProjectID
	p := NewProvisioner(repo, envs, &fakeMinter{}, &fakeRepoFinder{}, testLogger()).WithEnvWait(millis(50), millis(10))

	if err := p.Provision(context.Background(), site); err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(*repo.sites[site.ID].ErrorMessage, "image pull failed") {
		t.Fatalf("error message = %v", repo.sites[site.ID].ErrorMessage)
	}
	if len(envs.execs) != 0 {
		t.Fatal("must not exec into an errored environment")
	}
}

func TestAuthenticatedCloneURL_EncodesSecret(t *testing.T) {
	got, err := authenticatedCloneURL("https://git.example/acme/web", gitprovider.Credential{Username: "bot", Secret: "tok@/en?"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "tok@/en?") {
		t.Fatalf("secret not percent-encoded: %s", got)
	}
	if !strings.HasPrefix(got, "https://bot:") {
		t.Fatalf("credential not embedded: %s", got)
	}
}

func TestAuthenticatedCloneURL_RefusesNonHTTPS(t *testing.T) {
	if _, err := authenticatedCloneURL("ssh://git@git.example/acme/web", gitprovider.Credential{}); err == nil {
		t.Fatal("expected refusal for a non-https clone URL")
	}
}
