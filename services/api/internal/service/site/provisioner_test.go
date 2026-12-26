package sitesvc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sort"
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
	// copyEr makes every file upload fail, the way execEr makes every exec fail.
	copyEr error
	// execs records every command the provisioner ran, in order.
	execs [][]string
	// copies records every file upload, the same way the content fake does: the
	// duplication path ships its archive through one.
	copies []envFileCopy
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

// The port-forward methods exist only to satisfy siteEnvironmentAccess:
// provisioning never publishes a port, that is the preview's job.
func (f *fakeProvEnvs) ListPortForwards(context.Context, uuid.UUID, uuid.UUID, *string, int) ([]*environmentdom.EnvironmentPortForward, bool, int64, error) {
	return nil, false, 0, nil
}

func (f *fakeProvEnvs) AddPortForward(context.Context, uuid.UUID, uuid.UUID, environmentdom.AddPortForwardInput) (*environmentdom.EnvironmentPortForward, error) {
	return nil, nil
}

func (f *fakeProvEnvs) RestartEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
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

func (f *fakeProvEnvs) CopyToEnvironment(_ context.Context, _ uuid.UUID, _ uuid.UUID, destPath string, tarStream io.Reader) error {
	if f.copyEr != nil {
		return f.copyEr
	}
	files, err := readTarUpload(tarStream)
	if err != nil {
		return err
	}
	f.copies = append(f.copies, envFileCopy{dest: destPath, files: files})
	return nil
}

// uploadNames lists the members of upload number idx.
func (f *fakeProvEnvs) uploadNames(t *testing.T, idx int) []string {
	t.Helper()
	if idx >= len(f.copies) {
		t.Fatalf("expected at least %d uploads, got %d", idx+1, len(f.copies))
	}
	names := make([]string, 0, len(f.copies[idx].files))
	for name := range f.copies[idx].files {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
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
	if len(envs.execs) != 5 {
		t.Fatalf("expected scaffold + install + kit + workspace git + push execs, got %d", len(envs.execs))
	}
	if !strings.Contains(envs.execs[0][2], "npm create astro@latest") || !strings.Contains(envs.execs[0][2], "minimal") {
		t.Fatalf("scaffold command = %q", envs.execs[0][2])
	}
	// create-astro's --install only warns when npm fails, so the workspace is
	// installed again here — without node_modules neither the preview nor a
	// publish build can run.
	if !strings.Contains(envs.execs[1][2], "npm install") {
		t.Fatalf("install command = %q", envs.execs[1][2])
	}
	// The site kit is written between the scaffold and the initial commit, so
	// the workspace's first history entry already carries the shared layout.
	if !strings.Contains(envs.execs[2][2], "node "+contentScriptsDir+"/kit.mjs") {
		t.Fatalf("kit command = %q", envs.execs[2][2])
	}
	// Stage 2 makes the workspace its own repository before it looks at a
	// remote, so the mirror push is the last exec and the site keeps its
	// history even if the push never succeeds.
	if !strings.Contains(envs.execs[3][2], "git init -b main") {
		t.Fatalf("workspace git command = %q", envs.execs[3][2])
	}
	if !strings.Contains(envs.execs[4][2], "git push") {
		t.Fatalf("push command = %q", envs.execs[4][2])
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
	pushExec := envs.execs[4][2]
	if !strings.Contains(pushExec, "git remote set-url origin 'https://git.example/acme/landing'") {
		t.Fatalf("credential not scrubbed from the remote: %q", pushExec)
	}
	// The secret travels percent-encoded inside the auth URL, never raw.
	if strings.Contains(pushExec, "tok@/en") {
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
	// Scaffold + install + kit + the workspace's own git: a site with no
	// repository is still versioned (stage 2), it just never travels anywhere.
	if len(envs.execs) != 4 || minter.mints != 0 {
		t.Fatalf("execs = %d, mints = %d — a site without a repository must not push", len(envs.execs), minter.mints)
	}
	if !strings.Contains(envs.execs[3][2], "git init -b main") {
		t.Fatalf("the workspace never became a repository: %q", envs.execs[3][2])
	}
	for _, cmd := range envs.execs {
		if strings.Contains(cmd[2], "git push") {
			t.Fatalf("a site with no repository pushed anyway: %q", cmd[2])
		}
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
	// archive + unpack + npm install + kit + the workspace's own git: the bytes
	// themselves travel as one upload. A duplicate carries the source's kit
	// files, then gets the kit pass again so a source scaffolded before the kit
	// existed is brought up to date.
	if len(envs.execs) != 5 {
		t.Fatalf("expected 5 execs, got %d: %v", len(envs.execs), joinExecs(envs.execs))
	}
	if len(envs.copies) != 1 {
		t.Fatalf("uploads = %d, want 1", len(envs.copies))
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
	// The archive lands in the scratch directory as raw bytes — the base64 it
	// travelled as over exec's stdout is decoded before the upload.
	if got := envs.copies[0]; got.dest != envScratchDir {
		t.Fatalf("upload destination = %q, want %q", got.dest, envScratchDir)
	} else if body, ok := got.files[siteCopyArchiveName]; !ok {
		t.Fatalf("upload members = %v, want %s", envs.uploadNames(t, 0), siteCopyArchiveName)
	} else if string(body) != "abc-tar" {
		t.Fatalf("uploaded archive = %q, want the decoded payload", body)
	}
	unpack := envs.execs[1][2]
	if !strings.Contains(unpack, "tar -xzf "+siteCopyArchive) {
		t.Fatalf("unpack script = %q", unpack)
	}
	if strings.Contains(unpack, "base64") {
		t.Fatalf("unpack still decodes a staging file by hand: %q", unpack)
	}
	if !strings.Contains(envs.execs[2][2], "npm install") {
		t.Fatalf("dependencies not installed: %q", envs.execs[2][2])
	}
}

// TestProvision_Duplicate_UploadFailureFailsTheSite: the archive can no longer be
// split across execs, so a rejected upload has to end the duplicate visibly rather
// than leaving a site "ready" on an empty workspace.
func TestProvision_Duplicate_UploadFailureFailsTheSite(t *testing.T) {
	repo := newFakeSiteRepo()
	site, _ := duplicatedSite(repo, uuid.New())

	envs := &fakeProvEnvs{
		env:    runningEnv(),
		answer: archiveAnswer("YWJjLXRhcg=="),
		copyEr: errors.New("no such container"),
	}
	envs.env.ID = *site.EnvironmentID
	envs.env.ProjectID = site.ProjectID
	p := NewProvisioner(repo, envs, &fakeMinter{}, &fakeRepoFinder{}, testLogger())

	err := p.Provision(context.Background(), site)
	if err == nil {
		t.Fatal("expected the upload failure to fail the duplicate")
	}
	if !strings.Contains(err.Error(), "stage files in the environment") {
		t.Fatalf("error must name the staging step: %v", err)
	}
	stored := repo.sites[site.ID]
	if stored.Status != sitedom.StatusError || stored.ErrorMessage == nil {
		t.Fatalf("site parked in %q with error %v", stored.Status, stored.ErrorMessage)
	}
	if len(envs.execs) != 1 {
		t.Fatalf("execs = %d, want only the archive: %v", len(envs.execs), joinExecs(envs.execs))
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

// -------------------------------------------------------------------------
// waitEnvironmentRunning
// -------------------------------------------------------------------------

// waitEnvs is the environment accessor waitEnvironmentRunning polls: script
// answers each read in order (the last entry repeats once the script runs out),
// and startErr answers each start by its 1-based call index.
type waitEnvs struct {
	script   []*environmentdom.Environment
	reads    int
	starts   int
	startErr func(call int) error
}

func (w *waitEnvs) GetEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	env := w.script[min(w.reads, len(w.script)-1)]
	w.reads++
	return env, nil
}

func (w *waitEnvs) StartEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	w.starts++
	if w.startErr != nil {
		if err := w.startErr(w.starts); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func (w *waitEnvs) ExecInEnvironment(context.Context, uuid.UUID, uuid.UUID, []string) (string, int, error) {
	return "", 0, nil
}

func (w *waitEnvs) CopyToEnvironment(context.Context, uuid.UUID, uuid.UUID, string, io.Reader) error {
	return nil
}

// The folder methods exist only to satisfy siteEnvironmentAccess; the wait loop
// never touches the workspace.
func (w *waitEnvs) ListFolders(context.Context, uuid.UUID, uuid.UUID, environmentdom.FolderFilter, *string, int) ([]*environmentdom.EnvironmentFolder, bool, int64, error) {
	return nil, false, 0, nil
}

func (w *waitEnvs) AddFolder(context.Context, uuid.UUID, uuid.UUID, environmentdom.AddFolderInput) (*environmentdom.EnvironmentFolder, error) {
	return nil, nil
}

func (w *waitEnvs) ListPortForwards(context.Context, uuid.UUID, uuid.UUID, *string, int) ([]*environmentdom.EnvironmentPortForward, bool, int64, error) {
	return nil, false, 0, nil
}

func (w *waitEnvs) AddPortForward(context.Context, uuid.UUID, uuid.UUID, environmentdom.AddPortForwardInput) (*environmentdom.EnvironmentPortForward, error) {
	return nil, nil
}

func (w *waitEnvs) RestartEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	return nil, nil
}

func waitRunningEnv() *environmentdom.Environment {
	ref := "container-1"
	return &environmentdom.Environment{
		ID: uuid.New(), Status: environmentdom.StatusRunning, BackendRef: &ref,
	}
}

func waitStatusEnv(status, errMsg string) *environmentdom.Environment {
	env := &environmentdom.Environment{ID: uuid.New(), Status: status}
	if errMsg != "" {
		env.ErrorMessage = &errMsg
	}
	return env
}

func waitSite(envID uuid.UUID) *sitedom.Site {
	return &sitedom.Site{ProjectID: uuid.New(), EnvironmentID: &envID, Slug: "demo"}
}

// TestWaitEnvironmentRunning_HealsErrorStatusWithOneStart is the whole point of
// the retry: an environment parked on "error" — the leftover of an interrupted
// provisioning — is started once and the site proceeds when it comes up,
// instead of failing until a person presses Start by hand.
func TestWaitEnvironmentRunning_HealsErrorStatusWithOneStart(t *testing.T) {
	up := waitRunningEnv()
	envs := &waitEnvs{script: []*environmentdom.Environment{
		waitStatusEnv(environmentdom.StatusError, "agent-runner did not reply to start within 10m0s"),
		waitStatusEnv(environmentdom.StatusStarting, ""),
		up,
	}}
	site := waitSite(up.ID)

	got, err := waitEnvironmentRunning(context.Background(), envs, site, 2*time.Second, time.Millisecond)
	if err != nil {
		t.Fatalf("waitEnvironmentRunning: %v", err)
	}
	if got != up {
		t.Fatalf("returned environment %+v, want the running one", got)
	}
	if envs.starts != 1 {
		t.Errorf("start calls = %d, want exactly 1", envs.starts)
	}
}

// TestWaitEnvironmentRunning_ErrorSurvivingStartReportsStoredReason covers the
// other half of the contract: one retry, and if the environment is still
// errored, the reason it carries — not the generic wording and not another
// start every poll interval.
func TestWaitEnvironmentRunning_ErrorSurvivingStartReportsStoredReason(t *testing.T) {
	broken := waitStatusEnv(environmentdom.StatusError, "sandbox/docker: container no longer exists")
	envs := &waitEnvs{script: []*environmentdom.Environment{broken}}
	site := waitSite(broken.ID)

	_, err := waitEnvironmentRunning(context.Background(), envs, site, 5*time.Second, time.Millisecond)
	if err == nil {
		t.Fatal("expected the wait to give up on an environment that stays errored")
	}
	if !strings.Contains(err.Error(), "container no longer exists") {
		t.Errorf("stored reason missing from the error: %v", err)
	}
	if envs.starts != 0 {
		t.Errorf("start calls = %d, want 0: a gone container is not revived by asking again", envs.starts)
	}

	// Same shape for a reason that says nothing about the environment being
	// gone: one start is spent, then the stored text is reported.
	still := waitStatusEnv(environmentdom.StatusError, "docker daemon refused the start")
	envs = &waitEnvs{script: []*environmentdom.Environment{still}}
	if _, err := waitEnvironmentRunning(context.Background(), envs, site, 3*time.Second, time.Millisecond); err == nil {
		t.Fatal("expected an error")
	} else if !strings.Contains(err.Error(), "docker daemon refused the start") {
		t.Errorf("stored reason missing: %v", err)
	}
	if envs.starts != 1 {
		t.Errorf("start calls = %d, want 1", envs.starts)
	}
}

// TestWaitEnvironmentRunning_StartFailureIsReturned checks the refusal a person
// needs to see: when the start itself is rejected, its text is more specific
// than the environment's stored error, so it surfaces instead.
func TestWaitEnvironmentRunning_StartFailureIsReturned(t *testing.T) {
	broken := waitStatusEnv(environmentdom.StatusError, "provisioning failed")
	envs := &waitEnvs{
		script:   []*environmentdom.Environment{broken},
		startErr: func(int) error { return errors.New("environment has never been provisioned (no backend_ref)") },
	}
	site := waitSite(broken.ID)

	_, err := waitEnvironmentRunning(context.Background(), envs, site, 3*time.Second, time.Millisecond)
	if err == nil {
		t.Fatal("expected the start failure to surface")
	}
	if !strings.Contains(err.Error(), "start environment") || !strings.Contains(err.Error(), "no backend_ref") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestWaitEnvironmentRunning_StoppedStartsOnce is the pre-existing guarantee the
// retry had to keep: a stopped environment is started once and then waited on,
// never re-started on every poll tick.
func TestWaitEnvironmentRunning_StoppedStartsOnce(t *testing.T) {
	up := waitRunningEnv()
	envs := &waitEnvs{script: []*environmentdom.Environment{
		waitStatusEnv(environmentdom.StatusStopped, ""),
		waitStatusEnv(environmentdom.StatusStarting, ""),
		waitStatusEnv(environmentdom.StatusStarting, ""),
		waitStatusEnv(environmentdom.StatusStarting, ""),
		up,
	}}
	site := waitSite(up.ID)

	if _, err := waitEnvironmentRunning(context.Background(), envs, site, 2*time.Second, time.Millisecond); err != nil {
		t.Fatalf("waitEnvironmentRunning: %v", err)
	}
	if envs.starts != 1 {
		t.Errorf("start calls = %d, want exactly 1", envs.starts)
	}
}

// TestWaitEnvironmentRunning_BusyStartKeepsWaiting: a start refused as busy
// means another actor already has this environment in flight, which is a reason
// to keep polling, not to fail the site — and it must not spend the single
// attempt on a call that never happened.
func TestWaitEnvironmentRunning_BusyStartKeepsWaiting(t *testing.T) {
	up := waitRunningEnv()
	envs := &waitEnvs{
		script: []*environmentdom.Environment{
			waitStatusEnv(environmentdom.StatusStopped, ""),
			waitStatusEnv(environmentdom.StatusStopped, ""),
			up,
		},
		startErr: func(call int) error {
			if call == 1 {
				return environmentdom.ErrEnvironmentBusy
			}
			return nil
		},
	}
	site := waitSite(up.ID)

	if _, err := waitEnvironmentRunning(context.Background(), envs, site, 2*time.Second, time.Millisecond); err != nil {
		t.Fatalf("a busy answer must not fail the wait: %v", err)
	}
	if envs.starts != 2 {
		t.Errorf("start calls = %d, want 2: the rejected one doesn't count as the attempt", envs.starts)
	}
}

// TestEnvironmentErrorSaysGone_SplitOnWording pins which stored reasons are
// treated as "there is nothing left to start" — a retry there can only replace
// the honest message with a downstream not-found failure.
func TestEnvironmentErrorSaysGone_SplitOnWording(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  string
		want bool
	}{
		{"no message", "", false},
		{"lost reply", "agent-runner did not reply to start within 10m0s", false},
		{"daemon refused", "docker daemon refused the start", false},
		{"k8s gone", "sandbox/k8s: environment deployment env-1 no longer exists", true},
		{"deleted", "environment was deleted before the site was provisioned", true},
		{"docker no such object", "Error: No such object: 3f2a1c9d", true},
		{"volume gone", "its volume env-1 is gone too", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := environmentErrorSaysGone(tc.msg); got != tc.want {
				t.Errorf("environmentErrorSaysGone(%q) = %v, want %v", tc.msg, got, tc.want)
			}
		})
	}
}
