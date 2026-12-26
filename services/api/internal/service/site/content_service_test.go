package sitesvc

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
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
	// copies records every file upload: its destination directory and the archive
	// members' names and bytes, so a test can assert what landed where.
	copies []envFileCopy
	// mu guards execs and copies: the stale-while-revalidate refreshes exec from a
	// goroutine the test only watches, so the log needs locking to stay readable.
	mu sync.Mutex

	// The preview path's half (port-forward/TLS plan). Only EnsurePreview
	// touches forwards and restarts, so every other content test runs on the
	// zero value: an environment with no forwards and a range that publishes
	// nothing.
	//
	// forwards is the environment's current rows, hostPort is the free port the
	// deployment's range offers on the next restart (nil — "no free port"),
	// restarts counts the restart calls and restartErr makes one fail.
	forwards   []*environmentdom.EnvironmentPortForward
	hostPort   *int
	restarts   int
	restartErr error
	addForwErr error
}

// envFileCopy is one recorded CopyToEnvironment call.
type envFileCopy struct {
	dest  string
	files map[string][]byte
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

// ListPortForwards/AddPortForward/RestartEnvironment answer the preview's
// port-forward half. AddPortForward deliberately leaves HostPort nil and sets
// PortsPendingRestart, which is what services/api's own AddPortForward does when
// agent-runner's assign call fails — the exact state that left the production
// studio with a preview that could never be reached.
func (f *fakeContentEnvs) ListPortForwards(context.Context, uuid.UUID, uuid.UUID, *string, int) ([]*environmentdom.EnvironmentPortForward, bool, int64, error) {
	return f.forwards, false, int64(len(f.forwards)), nil
}

func (f *fakeContentEnvs) AddPortForward(_ context.Context, _, environmentID uuid.UUID, in environmentdom.AddPortForwardInput) (*environmentdom.EnvironmentPortForward, error) {
	if f.addForwErr != nil {
		return nil, f.addForwErr
	}
	pf := &environmentdom.EnvironmentPortForward{
		ID:            uuid.New(),
		EnvironmentID: environmentID,
		Label:         in.Label,
		ContainerPort: in.ContainerPort,
		CreatedBy:     in.CreatedBy,
	}
	f.forwards = append(f.forwards, pf)
	if f.env != nil {
		f.env.PortsPendingRestart = true
	}
	return pf, nil
}

func (f *fakeContentEnvs) RestartEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	f.restarts++
	if f.restartErr != nil {
		return nil, f.restartErr
	}
	if f.env != nil {
		f.env.PortsPendingRestart = false
		for _, pf := range f.forwards {
			if pf.HostPort == nil {
				pf.HostPort = f.hostPort
			}
		}
	}
	return f.env, nil
}

func (f *fakeContentEnvs) ExecInEnvironment(_ context.Context, _ uuid.UUID, _ uuid.UUID, cmd []string) (string, int, error) {
	script := ""
	if len(cmd) >= 3 {
		script = cmd[2]
	}
	f.mu.Lock()
	f.execs = append(f.execs, script)
	f.mu.Unlock()
	for marker, respond := range f.responses {
		if strings.Contains(script, marker) {
			return respond(script)
		}
	}
	return "", 0, nil
}

// snapshot copies the recorded command lines, so a test can count them while a
// background refresh keeps appending.
func (f *fakeContentEnvs) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.execs...)
}

// execTotal reports how many execs ran so far.
func (f *fakeContentEnvs) execTotal() int { return len(f.snapshot()) }

// workspaceGitMarker is what only ensureWorkspaceGit's script contains. Stage 2
// runs it once per site on the first workspace touch, so the pipeline tests
// below count execs with it filtered out — they are asserting about their own
// step, and the workspace-git half is workspace_git_test.go's subject.
const workspaceGitMarker = "git rev-parse --is-inside-work-tree"

// workspaceCommitMarker is what only commitWorkspace's script contains.
const workspaceCommitMarker = "WORKSPACE_SHA="

// pipelineExecs is the exec log minus both git halves — the workspace's
// bootstrap and the commit that follows a write. Those two are
// workspace_git_test.go's subject; the pipeline tests count their own steps.
func (f *fakeContentEnvs) pipelineExecs() []string {
	out := []string{}
	for _, script := range f.snapshot() {
		if strings.Contains(script, workspaceGitMarker) || strings.Contains(script, workspaceCommitMarker) {
			continue
		}
		out = append(out, script)
	}
	return out
}

// pipelineTotal is pipelineExecs' length.
func (f *fakeContentEnvs) pipelineTotal() int { return len(f.pipelineExecs()) }

// CopyToEnvironment unpacks the archive the service streamed and records what
// landed, which is how a test sees a payload that never went through exec.
func (f *fakeContentEnvs) CopyToEnvironment(_ context.Context, _ uuid.UUID, _ uuid.UUID, destPath string, tarStream io.Reader) error {
	files, err := readTarUpload(tarStream)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.copies = append(f.copies, envFileCopy{dest: destPath, files: files})
	f.mu.Unlock()
	return nil
}

// readTarUpload unpacks an upload the way the sandbox backend would, so a test
// asserts on the members that arrived instead of on a tar blob.
func readTarUpload(tarStream io.Reader) (map[string][]byte, error) {
	files := map[string][]byte{}
	tr := tar.NewReader(tarStream)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[hdr.Name] = body
	}
}

// copySnapshot copies the recorded uploads.
func (f *fakeContentEnvs) copySnapshot() []envFileCopy {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]envFileCopy, 0, len(f.copies))
	for _, c := range f.copies {
		d := make(map[string][]byte, len(c.files))
		for name, body := range c.files {
			d[name] = body
		}
		out = append(out, envFileCopy{dest: c.dest, files: d})
	}
	return out
}

// copyTotal reports how many uploads arrived.
func (f *fakeContentEnvs) copyTotal() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.copies)
}

// waitExecs blocks until the fake has seen want invocations carrying marker, or
// fails the test — how a test observes a background refresh it cannot join.
func (f *fakeContentEnvs) waitExecs(t *testing.T, marker string, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		n := 0
		for _, script := range f.snapshot() {
			if strings.Contains(script, marker) {
				n++
			}
		}
		if n >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited for %d exec(s) of %q, saw %d", want, marker, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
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
	if got := len(envs.pipelineExecs()); got != 1 {
		t.Fatalf("expected exactly one exec (the dump), got %d", got)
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
// contentSchemaTTL is re-dumped. Stale-while-revalidate decides how: the reader
// gets the answer it already has and the dump runs behind the response, because
// waiting for an exec is exactly what turned opening the CMS into a multi-second
// paint.
func TestListContentCollectionsServesStaleCacheAndRefreshesBehind(t *testing.T) {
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
	// The response carries the stale dump — one collection, not the fresh two.
	if len(collections) != 1 || collections[0].Name != "posts" {
		t.Fatalf("a stale cache must be served as it is, got %+v", collections)
	}
	// And the re-dump runs on its own: once it lands, the row describes the
	// workspace again.
	envs.waitExecs(t, "dump.mjs", 1)
	deadline := time.Now().Add(2 * time.Second)
	for {
		cached := repo.schemaSnapshot(site.ID)
		if cached != nil && len(cached.Collections) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the background refresh never rewrote the cache: %+v", cached)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := envs.pipelineTotal(); got != 1 {
		t.Fatalf("expected exactly one dump exec, got %d", got)
	}
}

// Several reads of one stale cache mean one re-dump, not one per reader: the
// refresh is a property of the cache, and N concurrent dumps of the same
// workspace cost N exec slots to produce the same row.
func TestListContentCollectionsRunsOneBackgroundRefresh(t *testing.T) {
	gated := &gatedEnvs{
		inner: &fakeContentEnvs{
			env: runningEnv(),
			responses: map[string]func(string) (string, int, error){
				"dump.mjs": func(string) (string, int, error) {
					return contentDumpJSON("posts", "pages"), 0, nil
				},
			},
		},
		enter:   make(chan struct{}),
		unblock: make(chan struct{}),
	}
	svc, repo, site := contentReadySite(t, gated)
	if err := repo.PutContentSchema(context.Background(), site.ID, &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{}`), EntryPaths: []string{}}},
		DumpedAt:    timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	svc.now = func() time.Time { return timeNow().Add(contentSchemaTTL + time.Minute) }

	for i := 0; i < 3; i++ {
		collections, err := svc.ListContentCollections(context.Background(), site.ProjectID, site.ID)
		if err != nil {
			t.Fatalf("ListContentCollections: %v", err)
		}
		if len(collections) != 1 {
			t.Fatalf("read %d: expected the stale dump, got %+v", i, collections)
		}
	}
	select {
	case <-gated.enter:
	case <-time.After(5 * time.Second):
		t.Fatal("the background refresh never reached the environment")
	}
	close(gated.unblock)

	// The single parked exec woke up and finished; no second dump joined it.
	deadline := time.Now().Add(2 * time.Second)
	for {
		cached := repo.schemaSnapshot(site.ID)
		if cached != nil && len(cached.Collections) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the refresh never landed: %+v", cached)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := gated.inner.pipelineTotal(); got != 1 {
		t.Fatalf("expected one dump for three stale reads, got %d", got)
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

// The kit's 'pages' collection (studio stage 3) is real the moment kit.mjs
// wires it, and a dump taken before that cannot know it. An entry write for a
// collection the cache misses therefore re-dumps once instead of refusing a
// collection the workspace has.
func TestSaveContentEntryRedumpsForACollectionTheCacheMisses(t *testing.T) {
	var dumps int
	// The write's own view of the counter: the save refreshes the cache after it
	// lands, and that second dump is not the retry this test is about.
	var dumpsAtSave int
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			// The whole launch script carries every script's name, so the fakes
			// answer the line that RUNS one rather than the line that writes it.
			"node " + contentScriptsDir + "/save.mjs": func(string) (string, int, error) {
				dumpsAtSave = dumps
				return `{"path":"src/content/pages/home.json"}`, 0, nil
			},
			"node " + contentScriptsDir + "/dump.mjs": func(string) (string, int, error) {
				dumps++
				// The workspace has the collection even though the cached dump
				// (seeded below with 'posts' alone) never heard of it.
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

	err := svc.SaveContentEntry(context.Background(), site.ProjectID, site.ID, sitedom.SaveContentEntryInput{
		Collection: "pages",
		Path:       "home.json",
		Data:       json.RawMessage(`{"title":"Home"}`),
	})
	if err != nil {
		t.Fatalf("SaveContentEntry: %v", err)
	}
	if dumpsAtSave != 1 {
		t.Errorf("dumps before the write = %d, want the cache re-read once", dumpsAtSave)
	}
}

// A name neither the cache nor a fresh dump knows stays a refusal — the
// re-dump is a tolerance, not a search.
func TestContentCollectionRefusesANameNoDumpKnows(t *testing.T) {
	var dumps int
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node " + contentScriptsDir + "/dump.mjs": func(string) (string, int, error) {
				dumps++
				return contentDumpJSON("posts"), 0, nil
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

	_, err := svc.GetContentEntry(context.Background(), site.ProjectID, site.ID, "nope", "x.json")
	if !errors.Is(err, sitedom.ErrContentCollectionNotFound) {
		t.Fatalf("err = %v, want ErrContentCollectionNotFound", err)
	}
	// The cache is young (timeNow), so only the miss-driven re-dump runs.
	if dumps != 1 {
		t.Errorf("dump execs = %d, want the one retry the miss earns", dumps)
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

// Stage 2 made GitHub optional: the commit is local and needs no repository, so
// the case that used to be the whole test ("refuse without a linked repo")
// became the ordinary one.
func TestCommitSiteWorkspaceNeedsNoRepository(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"WORKSPACE_SHA": func(string) (string, int, error) {
				return "WORKSPACE_COMMITTED\nWORKSPACE_SHA=abc123\nWORKSPACE_TS=" +
					strconv.FormatInt(time.Now().Unix(), 10), 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	site.RepositoryID = nil
	res, err := svc.CommitSiteWorkspace(context.Background(), site.ProjectID, site.ID, "ai: hero copy")
	if err != nil {
		t.Fatalf("CommitSiteWorkspace: %v", err)
	}
	if !res.Committed || res.SHA != "abc123" {
		t.Fatalf("result = %+v, want a local commit even with nothing to push to", res)
	}
	if res.Pushed {
		t.Fatalf("result = %+v, want no push without a repository", res)
	}
}

func TestCommitSiteWorkspacePushes(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"WORKSPACE_SHA": func(script string) (string, int, error) {
				if !strings.Contains(script, "ai: hero copy") {
					t.Errorf("the commit message is missing from the commit script: %s", script)
				}
				return "WORKSPACE_COMMITTED\nWORKSPACE_SHA=abc123\nWORKSPACE_TS=" +
					strconv.FormatInt(time.Now().Unix(), 10), 0, nil
			},
		},
	}
	svc, minter, site := commitLinkedSite(t, envs)
	res, err := svc.CommitSiteWorkspace(context.Background(), site.ProjectID, site.ID, "ai: hero copy")
	if err != nil {
		t.Fatalf("CommitSiteWorkspace: %v", err)
	}
	if !res.Committed || !res.Pushed {
		t.Fatalf("result = %+v, want a commit that reached the mirror", res)
	}
	if minter.mints != 1 {
		t.Fatalf("expected one credential mint, got %d", minter.mints)
	}
	if res.SHA != "abc123" {
		t.Fatalf("sha = %q, want the commit the pass just made", res.SHA)
	}
	// The mirror push is its own exec and carries the minted credential.
	var pushed bool
	for _, script := range envs.execs {
		if strings.Contains(script, "git push origin HEAD") {
			pushed = true
		}
	}
	if !pushed {
		t.Fatalf("no push among the execs: %v", envs.execs)
	}
}

func TestCommitSiteWorkspaceCleanWorkspace(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"WORKSPACE_SHA": func(string) (string, int, error) {
				return "WORKSPACE_CLEAN\nWORKSPACE_SHA=abc123\nWORKSPACE_TS=" + strconv.FormatInt(time.Now().Unix(), 10), 0, nil
			},
		},
	}
	svc, minter, site := commitLinkedSite(t, envs)
	res, err := svc.CommitSiteWorkspace(context.Background(), site.ProjectID, site.ID, "")
	if err != nil {
		t.Fatalf("CommitSiteWorkspace: %v", err)
	}
	if res.Committed {
		t.Fatal("an empty workspace must report committed=false")
	}
	if res.Pushed || minter.mints != 0 {
		t.Fatalf("result = %+v with %d mints, want nothing pushed for a clean tree", res, minter.mints)
	}
}
