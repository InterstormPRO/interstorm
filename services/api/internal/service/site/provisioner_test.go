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
	// folders records every AddFolder path the provisioner registered.
	folders []string
	// answer overrides the canned result per command — the duplication path
	// needs the archive payload back from the archiving exec.
	answer func(cmd []string) (string, int, error)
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
	if f.answer != nil {
		return f.answer(cmd)
	}
	if f.execEr != nil {
		return "", 1, f.execEr
	}
	return "", 0, nil
}

// folders records every AddFolder path the provisioner registered; the
// workspace-folder registration is asserted against it.
func (f *fakeProvEnvs) ListFolders(context.Context, uuid.UUID, uuid.UUID, environmentdom.FolderFilter, *string, int) ([]*environmentdom.EnvironmentFolder, bool, int64, error) {
	out := make([]*environmentdom.EnvironmentFolder, 0, len(f.folders))
	for _, p := range f.folders {
		out = append(out, &environmentdom.EnvironmentFolder{Path: p})
	}
	return out, false, int64(len(out)), nil
}

func (f *fakeProvEnvs) AddFolder(_ context.Context, _ uuid.UUID, _ uuid.UUID, in environmentdom.AddFolderInput) (*environmentdom.EnvironmentFolder, error) {
	f.folders = append(f.folders, in.Path)
	return &environmentdom.EnvironmentFolder{Path: in.Path}, nil
}

type fakeMinter struct {
	mints  int
	lastIn gitsvc.MintInput
	// ins records every mint, in order — a duplication mints twice (read on
	// the source, write on the copy).
	ins []gitsvc.MintInput
	err error
}

func (f *fakeMinter) MintCredential(_ context.Context, in gitsvc.MintInput) (gitprovider.Credential, error) {
	f.mints++
	f.lastIn = in
	f.ins = append(f.ins, in)
	if f.err != nil {
		return gitprovider.Credential{}, f.err
	}
	return gitprovider.Credential{Username: "bot", Secret: "tok@/en", ExpiresAt: timeNow()}, nil
}

type fakeRepoFinder struct {
	repo *gitdom.Repository
	// repos answers by id when the test needs two distinct repositories.
	repos map[uuid.UUID]*gitdom.Repository
	err   error
}

func (f *fakeRepoFinder) FindRepository(_ context.Context, id uuid.UUID) (*gitdom.Repository, error) {
	if f.err != nil {
		return nil, f.err
	}
	if r, ok := f.repos[id]; ok {
		return r, nil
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
	// The workspace is registered as the environment's folder so chat
	// sessions ("Edit with AI") can attach to it.
	if len(envs.folders) != 1 || envs.folders[0] != "/home/interstorm/workspaces/landing" {
		t.Fatalf("registered folders = %v", envs.folders)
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

func TestProvision_FolderRegistrationIsIdempotent(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Starter: "minimal", Status: sitedom.StatusProvisioning}
	envID := uuid.New()
	site.EnvironmentID = &envID
	repo.sites[site.ID] = site

	envs := &fakeProvEnvs{env: runningEnv()}
	envs.env.ID = envID
	envs.env.ProjectID = site.ProjectID
	p := NewProvisioner(repo, envs, &fakeMinter{}, &fakeRepoFinder{}, testLogger())

	// A lease reclaim re-enters Provision for the same site — the folder
	// row must not stack (auto-select refuses more than one folder).
	if err := p.Provision(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	if err := p.Provision(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	if len(envs.folders) != 1 {
		t.Fatalf("registered folders = %v, want exactly one", envs.folders)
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

// -------------------------------------------------------------------------
// Duplication (growth-plan slice L, decision 12)
// -------------------------------------------------------------------------

// duplicatedSite returns a claimed copy plus the ready source it copies from,
// both registered in repo. Each site carries its own environment id — a site's
// workspace lives in its own container, which is exactly why a copy has to
// travel through exec rather than a file move.
func duplicatedSite(repo *fakeSiteRepo, projectID uuid.UUID) (*sitedom.Site, *sitedom.Site) {
	srcEnvID, copyEnvID := uuid.New(), uuid.New()
	src := &sitedom.Site{
		ID: uuid.New(), ProjectID: projectID, Slug: "marketing", Starter: "blog",
		Status: sitedom.StatusReady, EnvironmentID: &srcEnvID,
	}
	repo.sites[src.ID] = src
	site := &sitedom.Site{
		ID: uuid.New(), ProjectID: projectID, Slug: "marketing-copy", Starter: "blog",
		Status: sitedom.StatusProvisioning, CloneFromSiteID: &src.ID, EnvironmentID: &copyEnvID,
	}
	repo.sites[site.ID] = site
	return site, src
}

// archiveAnswer answers the archiving exec with a base64 payload and every
// other exec with success.
func archiveAnswer(payload string) func(cmd []string) (string, int, error) {
	return func(cmd []string) (string, int, error) {
		if strings.Contains(strings.Join(cmd, " "), "tar -czf") {
			return payload, 0, nil
		}
		return "", 0, nil
	}
}

func TestProvision_Duplicate_CopiesWorkspaceInsteadOfScaffolding(t *testing.T) {
	repo := newFakeSiteRepo()
	site, src := duplicatedSite(repo, uuid.New())

	envs := &fakeProvEnvs{env: runningEnv(), answer: archiveAnswer("YWJjLXRhcg==")}
	envs.env.ID = *site.EnvironmentID
	envs.env.ProjectID = site.ProjectID
	p := NewProvisioner(repo, envs, &fakeMinter{}, &fakeRepoFinder{}, testLogger())

	if err := p.Provision(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	if site.Status != sitedom.StatusReady {
		t.Fatalf("status = %q, want ready", site.Status)
	}
	// archive + one staging chunk + unpack + npm install.
	if len(envs.execs) != 4 {
		t.Fatalf("expected 4 execs, got %d: %v", len(envs.execs), joinExecs(envs.execs))
	}
	// The starter is never scaffolded over a copy.
	for _, cmd := range envs.execs {
		if strings.Contains(strings.Join(cmd, " "), "npm create astro@latest") {
			t.Fatal("a duplicate must not run the starter scaffold")
		}
	}
	archive := envs.execs[0][2]
	if !strings.Contains(archive, siteProjectDirRoot+"/"+src.Slug) {
		t.Fatalf("archive does not read the source workspace: %q", archive)
	}
	// Dependencies, build output and the source's git metadata stay behind.
	for _, name := range siteCopyExcludes {
		if !strings.Contains(archive, "--exclude="+shellQuote(name)) {
			t.Fatalf("archive does not exclude %s: %q", name, archive)
		}
	}
	// The first chunk truncates the staging file, the unpack follows it.
	if !strings.Contains(envs.execs[1][2], "> "+siteCopyStaging) {
		t.Fatalf("first chunk must truncate the staging file: %q", envs.execs[1][2])
	}
	if !strings.Contains(envs.execs[1][2], "YWJjLXRhcg==") {
		t.Fatalf("chunk payload missing: %q", envs.execs[1][2])
	}
	unpack := envs.execs[2][2]
	if !strings.Contains(unpack, "base64 -d") || !strings.Contains(unpack, "tar -xzf") {
		t.Fatalf("unpack script = %q", unpack)
	}
	if !strings.Contains(envs.execs[3][2], "npm install") {
		t.Fatalf("dependencies not installed: %q", envs.execs[3][2])
	}
}

func TestProvision_Duplicate_PushesWithDuplicateSubject(t *testing.T) {
	repo := newFakeSiteRepo()
	site, src := duplicatedSite(repo, uuid.New())
	repoID := uuid.New()
	site.RepositoryID = &repoID

	envs := &fakeProvEnvs{env: runningEnv(), answer: archiveAnswer("YWJjLXRhcg==")}
	envs.env.ID = *site.EnvironmentID
	envs.env.ProjectID = site.ProjectID
	minter := &fakeMinter{}
	finder := &fakeRepoFinder{repo: &gitdom.Repository{
		ID: repoID, ProjectID: site.ProjectID, CloneURL: "https://git.example/acme/marketing-copy",
	}}
	p := NewProvisioner(repo, envs, minter, finder, testLogger())

	if err := p.Provision(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	push := envs.execs[len(envs.execs)-1][2]
	if !strings.Contains(push, "git push") {
		t.Fatalf("last exec is not the push: %q", push)
	}
	// The commit subject says where the site came from — the history of a
	// copy is readable without the database.
	if !strings.Contains(push, "-m "+shellQuote("Duplicate of the "+src.Slug+" site")) {
		t.Fatalf("commit subject wrong: %q", push)
	}
	if strings.Contains(push, "tok@/en") {
		t.Fatal("raw secret leaked into the push command")
	}
}

func TestProvision_Duplicate_FallsBackToSourceRepository(t *testing.T) {
	repo := newFakeSiteRepo()
	site, src := duplicatedSite(repo, uuid.New())
	srcRepoID, copyRepoID := uuid.New(), uuid.New()
	src.RepositoryID = &srcRepoID
	site.RepositoryID = &copyRepoID

	// Exit 42 is the archive script's own "no workspace here" — the host
	// migration case, where the source's repository is the source of truth.
	envs := &fakeProvEnvs{env: runningEnv(), answer: func(cmd []string) (string, int, error) {
		if strings.Contains(strings.Join(cmd, " "), "tar -czf") {
			return "no scaffolded workspace", copyExitNoWorkspace, nil
		}
		return "", 0, nil
	}}
	envs.env.ID = *site.EnvironmentID
	envs.env.ProjectID = site.ProjectID
	minter := &fakeMinter{}
	finder := &fakeRepoFinder{repos: map[uuid.UUID]*gitdom.Repository{
		srcRepoID:  {ID: srcRepoID, ProjectID: site.ProjectID, CloneURL: "https://git.example/acme/marketing"},
		copyRepoID: {ID: copyRepoID, ProjectID: site.ProjectID, CloneURL: "https://git.example/acme/marketing-copy"},
	}}
	p := NewProvisioner(repo, envs, minter, finder, testLogger())

	if err := p.Provision(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	if site.Status != sitedom.StatusReady {
		t.Fatalf("status = %q, want ready", site.Status)
	}
	// execs[0] is the archive attempt that failed; the clone is next.
	clone := execContaining(envs.execs, "git clone --depth 1")
	if clone == "" {
		t.Fatalf("fallback clone missing: %v", joinExecs(envs.execs))
	}
	// The copy is its own site: it must not inherit the source's origin.
	if !strings.Contains(clone, "remote remove origin") {
		t.Fatalf("cloned origin not dropped: %q", clone)
	}
	if strings.Contains(clone, "tok@/en") {
		t.Fatal("raw secret leaked into the clone command")
	}
	// Read on the source, write on the copy.
	if len(minter.ins) != 2 || minter.ins[0].Access != gitprovider.AccessRead || minter.ins[1].Access != gitprovider.AccessWrite {
		t.Fatalf("mint accesses = %+v", minter.ins)
	}
	if minter.ins[0].RepositoryID != srcRepoID {
		t.Fatalf("fallback cloned the wrong repository: %+v", minter.ins[0])
	}
}

func TestProvision_Duplicate_NoWorkspaceNoRepositoryFails(t *testing.T) {
	repo := newFakeSiteRepo()
	site, src := duplicatedSite(repo, uuid.New())
	src.RepositoryID = nil

	envs := &fakeProvEnvs{env: runningEnv(), answer: func(cmd []string) (string, int, error) {
		if strings.Contains(strings.Join(cmd, " "), "tar -czf") {
			return "no scaffolded workspace", copyExitNoWorkspace, nil
		}
		return "", 0, nil
	}}
	envs.env.ID = *site.EnvironmentID
	envs.env.ProjectID = site.ProjectID
	p := NewProvisioner(repo, envs, &fakeMinter{}, &fakeRepoFinder{}, testLogger())

	if err := p.Provision(context.Background(), site); err == nil {
		t.Fatal("expected error — an empty copy is worse than a failed one")
	}
	stored := repo.sites[site.ID]
	if stored.Status != sitedom.StatusError || stored.ErrorMessage == nil {
		t.Fatalf("site parked in %q with error %v", stored.Status, stored.ErrorMessage)
	}
	if !strings.Contains(*stored.ErrorMessage, "no Git repository") {
		t.Fatalf("error message must name the missing fallback: %q", *stored.ErrorMessage)
	}
}

// joinExecs renders recorded commands for a failure message.
func joinExecs(execs [][]string) string {
	out := make([]string, 0, len(execs))
	for _, cmd := range execs {
		out = append(out, strings.Join(cmd, " "))
	}
	return strings.Join(out, " | ")
}

// execContaining returns the script of the first exec whose command contains
// needle ("" when none does).
func execContaining(execs [][]string, needle string) string {
	for _, cmd := range execs {
		if strings.Contains(strings.Join(cmd, " "), needle) {
			return cmd[2]
		}
	}
	return ""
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
