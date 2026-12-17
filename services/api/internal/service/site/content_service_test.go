package sitesvc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	gitdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/git"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// -------------------------------------------------------------------------
// Fakes
// -------------------------------------------------------------------------

// fakeContentEnvs answers every exec with a response chosen by the script
// the service put on the command line (dump.mjs / read.mjs / save.mjs or
// the auto-commit git script).
type fakeContentEnvs struct {
	env       *environmentdom.Environment
	responses map[string]func(script string) (string, int, error)
	execs     []string
}

func (f *fakeContentEnvs) GetEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	if f.env == nil {
		return nil, environmentdom.ErrEnvironmentNotFound
	}
	return f.env, nil
}

func (f *fakeContentEnvs) StartEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	return f.env, nil
}

func (f *fakeContentEnvs) ExecInEnvironment(_ context.Context, _ uuid.UUID, _ uuid.UUID, cmd []string) (string, int, error) {
	script := ""
	if len(cmd) >= 3 {
		script = cmd[2]
	}
	f.execs = append(f.execs, script)
	for marker, respond := range f.responses {
		if strings.Contains(script, marker) {
			return respond(script)
		}
	}
	return "", 0, nil
}

func (f *fakeContentEnvs) ListFolders(context.Context, uuid.UUID, uuid.UUID, environmentdom.FolderFilter, *string, int) ([]*environmentdom.EnvironmentFolder, bool, int64, error) {
	return nil, false, 0, nil
}

func (f *fakeContentEnvs) AddFolder(context.Context, uuid.UUID, uuid.UUID, environmentdom.AddFolderInput) (*environmentdom.EnvironmentFolder, error) {
	return nil, nil
}

// contentReadySite puts a ready site with a running environment into the
// fake repo and returns the wired content service.
func contentReadySite(t *testing.T, envs siteEnvironmentAccess) (*Service, *fakeSiteRepo, *sitedom.Site) {
	t.Helper()
	repo := newFakeSiteRepo()
	site := &sitedom.Site{
		ID:        uuid.New(),
		ProjectID: uuid.New(),
		Name:      "Landing",
		Slug:      "landing",
		Status:    sitedom.StatusReady,
	}
	envID := uuid.New()
	site.EnvironmentID = &envID
	repo.sites[site.ID] = site
	svc := New(repo, nil).WithContent(envs, nil, nil)
	return svc, repo, site
}

func contentDumpJSON(names ...string) string {
	collections := make([]sitedom.ContentCollection, 0, len(names))
	for _, n := range names {
		collections = append(collections, sitedom.ContentCollection{
			Name:       n,
			Schema:     json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}},"required":["title"]}`),
			EntryPaths: []string{n + "/first.json"},
		})
	}
	out, _ := json.Marshal(map[string]any{"collections": collections})
	return string(out)
}

// -------------------------------------------------------------------------
// Path validation
// -------------------------------------------------------------------------

func TestValidateContentRelPath(t *testing.T) {
	valid := []string{
		"hello-world.json",
		"posts/2026/intro.md",
		"a/b/c/d.mdx",
		"note.yaml",
	}
	for _, p := range valid {
		if err := validateContentRelPath(p); err != nil {
			t.Errorf("validateContentRelPath(%q) = %v, want nil", p, err)
		}
	}
	invalid := []string{
		"",
		"/absolute.json",
		`back\slash.json`,
		"../escape.json",
		"a/./b.json",
		"a//b.json",
		"noext",
		".json",
		"file.exe",
		"trailing.",
	}
	for _, p := range invalid {
		if err := validateContentRelPath(p); !errors.Is(err, sitedom.ErrContentPathInvalid) {
			t.Errorf("validateContentRelPath(%q) = %v, want ErrContentPathInvalid", p, err)
		}
	}
}

// The dump reports entry_paths project-relative and the editor sends that
// value back; the scripts prepend src/content/<collection> themselves, so an
// untrimmed path would be written inside the collection twice.
func TestCollectionRelPathTrimsTheDumpPrefix(t *testing.T) {
	cases := map[string][2]string{
		"project-relative": {"src/content/posts/hello.json", "hello.json"},
		"nested":           {"src/content/posts/2026/intro.md", "2026/intro.md"},
		"already relative": {"hello.json", "hello.json"},
		"other collection": {"src/content/pages/about.json", "src/content/pages/about.json"},
		"lookalike stem":   {"src/content/postsx/posts/y.json", "src/content/postsx/posts/y.json"},
	}
	for name, tc := range cases {
		if got := collectionRelPath("posts", tc[0]); got != tc[1] {
			t.Errorf("%s: collectionRelPath(posts, %q) = %q, want %q", name, tc[0], got, tc[1])
		}
	}
}

// -------------------------------------------------------------------------
// Schema dump
// -------------------------------------------------------------------------

func TestRefreshContentSchemasCachesDump(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"dump.mjs": func(string) (string, int, error) {
				return contentDumpJSON("posts", "pages"), 0, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)

	dump, err := svc.RefreshContentSchemas(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("RefreshContentSchemas: %v", err)
	}
	if len(dump.Collections) != 2 || dump.Collections[0].Name != "posts" {
		t.Fatalf("dump collections = %+v", dump.Collections)
	}
	cached, err := repo.GetContentSchema(context.Background(), site.ID)
	if err != nil {
		t.Fatalf("cached dump: %v", err)
	}
	if len(cached.Collections) != 2 {
		t.Fatalf("cached collections = %+v", cached.Collections)
	}
}

func TestRefreshContentSchemasExecFailure(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"dump.mjs": func(string) (string, int, error) {
				return "boom: config not found", 1, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.RefreshContentSchemas(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrContentExecFailed) {
		t.Fatalf("RefreshContentSchemas err = %v, want ErrContentExecFailed", err)
	}
}

func TestListContentCollectionsAutoDumpsWhenCacheMissing(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"dump.mjs": func(string) (string, int, error) {
				return contentDumpJSON("posts"), 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)

	collections, err := svc.ListContentCollections(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListContentCollections: %v", err)
	}
	if len(collections) != 1 || collections[0].Name != "posts" {
		t.Fatalf("collections = %+v", collections)
	}
	if len(envs.execs) != 1 {
		t.Fatalf("expected exactly one exec (the dump), got %d", len(envs.execs))
	}
}

func TestListContentCollectionsCacheHitDoesNotExec(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	collections, err := svc.ListContentCollections(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListContentCollections: %v", err)
	}
	if len(collections) != 1 {
		t.Fatalf("collections = %+v", collections)
	}
	if len(envs.execs) != 0 {
		t.Fatalf("cache hit must not exec, got %d execs", len(envs.execs))
	}
}

// Content files change outside the CMS too — an agent's «Edit with AI» turn,
// a git operation in the environment, the import pass — so a cache past
// contentSchemaTTL is re-dumped instead of answering with the stale list.
func TestListContentCollectionsRedumpsStaleCache(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"dump.mjs": func(string) (string, int, error) {
				return contentDumpJSON("posts", "pages"), 0, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	// The clock ages the cache, not the row: the test wrote it "just now".
	svc.now = func() time.Time { return timeNow().Add(contentSchemaTTL + time.Minute) }

	collections, err := svc.ListContentCollections(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListContentCollections: %v", err)
	}
	if len(collections) != 2 {
		t.Fatalf("a stale cache must be re-dumped, got %+v", collections)
	}
	if len(envs.execs) != 1 {
		t.Fatalf("expected one dump exec, got %d", len(envs.execs))
	}
}

// A stale cache whose dump fails still answers from the cache: a stopped
// environment costs the editor its freshness, never its paint.
func TestListContentCollectionsStaleDumpFailureKeepsCache(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"dump.mjs": func(string) (string, int, error) { return "boom", 1, nil },
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{"posts/keep.json"}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	svc.now = func() time.Time { return timeNow().Add(contentSchemaTTL + time.Minute) }

	collections, err := svc.ListContentCollections(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListContentCollections: %v", err)
	}
	if len(collections) != 1 || len(collections[0].EntryPaths) != 1 || collections[0].EntryPaths[0] != "posts/keep.json" {
		t.Fatalf("a failed refresh must leave the cached dump in play, got %+v", collections)
	}
}

// -------------------------------------------------------------------------
// Entry read / write
// -------------------------------------------------------------------------

func TestGetContentEntryReadsData(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"read.mjs": func(string) (string, int, error) {
				return `{"path":"src/content/posts/first.json","data":{"title":"Hello"}}`, 0, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{"posts/first.json"}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}

	data, err := svc.GetContentEntry(context.Background(), site.ProjectID, site.ID, "posts", "first.json")
	if err != nil {
		t.Fatalf("GetContentEntry: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["title"] != "Hello" {
		t.Fatalf("data = %s", data)
	}
}

func TestGetContentEntryRefusesUnknownCollectionAndBadPath(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := svc.GetContentEntry(ctx, site.ProjectID, site.ID, "nope", "first.json"); !errors.Is(err, sitedom.ErrContentCollectionNotFound) {
		t.Fatalf("unknown collection err = %v, want ErrContentCollectionNotFound", err)
	}
	if _, err := svc.GetContentEntry(ctx, site.ProjectID, site.ID, "posts", "../etc/passwd"); !errors.Is(err, sitedom.ErrContentPathInvalid) {
		t.Fatalf("traversal err = %v, want ErrContentPathInvalid", err)
	}
}

// A client may send the entry path straight out of entry_paths. Both scripts
// must then receive the collection-relative shape: read.mjs the full file path
// once, save.mjs the stem once — a doubled prefix is the bug this guards.
func TestContentEntryNormalizesProjectRelativePath(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"read.mjs": func(string) (string, int, error) {
				return `{"path":"src/content/posts/first.json","data":{"title":"Hello"}}`, 0, nil
			},
			"save.mjs": func(string) (string, int, error) { return `{"path":"src/content/posts/first.json"}`, 0, nil },
			"dump.mjs": func(string) (string, int, error) { return contentDumpJSON("posts"), 0, nil },
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{"src/content/posts/first.json"}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := svc.GetContentEntry(ctx, site.ProjectID, site.ID, "posts", "src/content/posts/first.json"); err != nil {
		t.Fatalf("GetContentEntry: %v", err)
	}
	if err := svc.SaveContentEntry(ctx, site.ProjectID, site.ID, sitedom.SaveContentEntryInput{
		Collection: "posts",
		Path:       "src/content/posts/first.json",
		Data:       json.RawMessage(`{"title":"Hello"}`),
	}); err != nil {
		t.Fatalf("SaveContentEntry: %v", err)
	}

	wantRead := "read.mjs 'src/content/posts/first.json'"
	wantSave := "save.mjs 'posts' 'first.json' '"
	var sawRead, sawSave bool
	for _, exec := range envs.execs {
		if strings.Contains(exec, wantRead) {
			sawRead = true
		}
		if strings.Contains(exec, wantSave) {
			sawSave = true
		}
		if strings.Contains(exec, "src/content/posts/src/content/posts") {
			t.Fatalf("exec kept the doubled path: %s", exec)
		}
	}
	if !sawRead {
		t.Errorf("no read.mjs exec carried the single project path; execs = %d", len(envs.execs))
	}
	if !sawSave {
		t.Errorf("no save.mjs exec carried the collection-relative path; execs = %d", len(envs.execs))
	}
}

func TestSaveContentEntrySchemaRefusal(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"save.mjs": func(string) (string, int, error) {
				return `schema mismatch: title is required`, 2, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	err := svc.SaveContentEntry(context.Background(), site.ProjectID, site.ID, sitedom.SaveContentEntryInput{
		Collection: "posts",
		Path:       "first.json",
		Data:       json.RawMessage(`{}`),
	})
	if !errors.Is(err, sitedom.ErrContentEntryInvalid) {
		t.Fatalf("SaveContentEntry err = %v, want ErrContentEntryInvalid", err)
	}
}

func TestSaveContentEntryWritesWithoutRepository(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"save.mjs": func(string) (string, int, error) { return `{"path":"src/content/posts/first.json"}`, 0, nil },
			"dump.mjs": func(string) (string, int, error) { return contentDumpJSON("posts"), 0, nil },
			"read.mjs": func(string) (string, int, error) { return `{"path":"","data":{}}`, 0, nil },
			"git push": func(string) (string, int, error) {
				t.Fatal("no repository linked — push must not run")
				return "", 0, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	err := svc.SaveContentEntry(context.Background(), site.ProjectID, site.ID, sitedom.SaveContentEntryInput{
		Collection: "posts",
		Path:       "first.json",
		Data:       json.RawMessage(`{"title":"Hello"}`),
	})
	if err != nil {
		t.Fatalf("SaveContentEntry: %v", err)
	}
}

func TestSaveContentEntryAutoCommitsWhenRepositoryLinked(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"save.mjs": func(string) (string, int, error) { return `{"path":"src/content/posts/first.json"}`, 0, nil },
			"dump.mjs": func(string) (string, int, error) { return contentDumpJSON("posts"), 0, nil },
			"git push": func(string) (string, int, error) { return "everything up-to-date", 0, nil },
		},
	}
	repo := newFakeSiteRepo()
	site := &sitedom.Site{
		ID:        uuid.New(),
		ProjectID: uuid.New(),
		Slug:      "landing",
		Status:    sitedom.StatusReady,
	}
	repoID := uuid.New()
	site.RepositoryID = &repoID
	envID := uuid.New()
	site.EnvironmentID = &envID
	repo.sites[site.ID] = site
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	minter := &fakeMinter{}
	finder := &fakeRepoFinder{repo: &gitdom.Repository{
		ID:        repoID,
		ProjectID: site.ProjectID,
		CloneURL:  "https://git.example/acme/landing",
	}}
	svc := New(repo, nil).WithContent(envs, minter, finder)

	err := svc.SaveContentEntry(context.Background(), site.ProjectID, site.ID, sitedom.SaveContentEntryInput{
		Collection: "posts",
		Path:       "first.json",
		Data:       json.RawMessage(`{"title":"Hello"}`),
	})
	if err != nil {
		t.Fatalf("SaveContentEntry: %v", err)
	}
	if minter.mints != 1 {
		t.Fatalf("expected one credential mint, got %d", minter.mints)
	}
	if minter.lastIn.RepositoryID != repoID || minter.lastIn.ProjectID == nil || *minter.lastIn.ProjectID != site.ProjectID {
		t.Fatalf("mint input = %+v", minter.lastIn)
	}
	var pushed bool
	for _, script := range envs.execs {
		if strings.Contains(script, "git push origin HEAD") {
			pushed = true
		}
	}
	if !pushed {
		t.Fatal("expected a git push in the exec log")
	}
}

func TestSaveContentEntryRefusesBadPathBeforeExec(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	err := svc.SaveContentEntry(context.Background(), site.ProjectID, site.ID, sitedom.SaveContentEntryInput{
		Collection: "posts",
		Path:       "/etc/cron.d/evil",
		Data:       json.RawMessage(`{}`),
	})
	if !errors.Is(err, sitedom.ErrContentPathInvalid) {
		t.Fatalf("SaveContentEntry err = %v, want ErrContentPathInvalid", err)
	}
	if len(envs.execs) != 0 {
		t.Fatalf("bad path must not exec, got %d execs", len(envs.execs))
	}
}

// commitLinkedSite wires a ready site with a linked repository for the
// slice K workspace-commit tests (mirrors the save auto-commit setup).
func commitLinkedSite(t *testing.T, envs *fakeContentEnvs) (*Service, *fakeMinter, *sitedom.Site) {
	t.Helper()
	repo := newFakeSiteRepo()
	site := &sitedom.Site{
		ID:        uuid.New(),
		ProjectID: uuid.New(),
		Slug:      "landing",
		Status:    sitedom.StatusReady,
	}
	repoID := uuid.New()
	site.RepositoryID = &repoID
	envID := uuid.New()
	site.EnvironmentID = &envID
	repo.sites[site.ID] = site
	minter := &fakeMinter{}
	finder := &fakeRepoFinder{repo: &gitdom.Repository{
		ID:        repoID,
		ProjectID: site.ProjectID,
		CloneURL:  "https://git.example/acme/landing",
	}}
	svc := New(repo, nil).WithContent(envs, minter, finder)
	return svc, minter, site
}

func TestCommitSiteWorkspaceNeedsRepository(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.CommitSiteWorkspace(context.Background(), site.ProjectID, site.ID, "ai: hero copy")
	if !errors.Is(err, sitedom.ErrSiteRepositoryNotLinked) {
		t.Fatalf("expected ErrSiteRepositoryNotLinked, got %v", err)
	}
	if len(envs.execs) != 0 {
		t.Fatalf("expected no exec without a linked repository, got %v", envs.execs)
	}
}

func TestCommitSiteWorkspacePushes(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git push": func(script string) (string, int, error) {
				if !strings.Contains(script, "ai: hero copy") {
					t.Errorf("the commit message is missing from the script: %s", script)
				}
				return "main -> main", 0, nil
			},
		},
	}
	svc, minter, site := commitLinkedSite(t, envs)
	committed, err := svc.CommitSiteWorkspace(context.Background(), site.ProjectID, site.ID, "ai: hero copy")
	if err != nil {
		t.Fatalf("CommitSiteWorkspace: %v", err)
	}
	if !committed {
		t.Fatal("expected the commit to land")
	}
	if minter.mints != 1 {
		t.Fatalf("expected one credential mint, got %d", minter.mints)
	}
}

func TestCommitSiteWorkspaceCleanWorkspace(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git push": func(string) (string, int, error) { return "no changes to commit", 0, nil },
		},
	}
	svc, _, site := commitLinkedSite(t, envs)
	committed, err := svc.CommitSiteWorkspace(context.Background(), site.ProjectID, site.ID, "")
	if err != nil {
		t.Fatalf("CommitSiteWorkspace: %v", err)
	}
	if committed {
		t.Fatal("an empty workspace must report committed=false")
	}
}
