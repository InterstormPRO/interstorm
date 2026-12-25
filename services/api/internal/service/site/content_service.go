package sitesvc

// The content half of the Site service (slice B of the Astro Sites plan):
// the CMS editor over the site's Astro content collections. Every step
// runs inside the site's environment through ExecInEnvironment — the API
// never touches the workspace filesystem directly, the same posture the
// provisioning worker takes. Schemas are dumped to JSON and cached per
// site (site_content_schemas, migration 000133); saves validate against
// the real Zod schema before writing and always land a commit in the
// workspace's own git (stage 2), which is the site's version store; a
// linked repository is mirrored on the way and never required.

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/gitprovider"
	gitsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/git"
)

// contentEntryExts is the set of content file extensions the editor reads
// and writes — mirrors ENTRY_EXTS in the dump/read/save scripts.
var contentEntryExts = map[string]bool{
	".json": true, ".md": true, ".mdx": true, ".yaml": true, ".yml": true,
}

// contentEnvWait bounds how long a content operation waits for the site's
// environment to reach running (a stopped environment is started once).
const (
	contentEnvWaitTimeout  = envWaitTimeout
	contentEnvPollInterval = envPollInterval
)

// contentSchemaTTL is how long a cached dump is allowed to answer a read
// before the read path re-dumps. A CMS save refreshes the cache inline, but
// content files also change without one: an agent editing the workspace
// through «Edit with AI», a git operation inside the environment, the import
// pass, a hand edit in the terminal. With no expiry the editor keeps showing
// the entry list from before those changes and the only escape is its
// refresh button. Five minutes is the compromise: long enough that opening a
// site repeatedly costs no extra exec, short enough that an out-of-band edit
// lands on the next visit rather than never.
const contentSchemaTTL = 5 * time.Minute

// WithContent wires the environment access, the Git credential minter and
// the Git repository store the content pipeline needs. Optional: without
// it the CRUD/list methods keep working from the cache and every exec-
// backed operation fails with ErrContentExecFailed rather than panicking.
func (s *Service) WithContent(envs siteEnvironmentAccess, git gitCredentialMinter, gitRepos gitRepositoryFinder) *Service {
	s.contentEnv = envs
	s.contentGit = git
	s.contentGitRepos = gitRepos
	return s
}

// readyWorkspace loads the site, refuses anything but StatusReady and
// waits for its environment to run. Every content operation starts here.
func (s *Service) readyWorkspace(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.Site, *environmentdom.Environment, string, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, nil, "", err
	}
	if site.Status != sitedom.StatusReady {
		return nil, nil, "", sitedom.ErrSiteNotReady
	}
	if s.contentEnv == nil || site.EnvironmentID == nil {
		return nil, nil, "", fmt.Errorf("%w: the content pipeline has no environment access", sitedom.ErrContentExecFailed)
	}
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return nil, nil, "", err
	}
	dir := siteProjectDirRoot + "/" + site.Slug
	// The workspace is the site's version store (stage 2): GitHub is optional,
	// so every read and write below assumes a repository exists and makes sure
	// it does — idempotently, and for a site whose environment was rebuilt or
	// restored from a snapshot too. Best effort by design: a workspace that
	// resists git today still serves its content, and the write paths that need
	// a commit report their own failure rather than this one guessing at it.
	s.ensureWorkspaceGitOnce(ctx, site, env, dir)
	return site, env, dir, nil
}

// execContentScript writes the pipeline scripts into the environment's
// scripts dir and runs one of them from the site's project directory.
// The scripts travel as gzip+base64 blobs — no shell quoting can corrupt them,
// and one blob stays inside the exec argument's size ceiling.
func (s *Service) execContentScript(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, script string, args ...string) (string, int, error) {
	out, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID,
		[]string{"bash", "-lc", contentScriptLaunch(dir, script, args...)})
	if err != nil {
		return out, exitCode, fmt.Errorf("%w: run %s: %v", sitedom.ErrContentExecFailed, script, err)
	}
	return out, exitCode, nil
}

// linuxMaxArgLength is Linux's MAX_ARG_STRLEN: the longest a SINGLE argv entry
// may be (32 pages), counted before the total argv+env budget is even looked
// at. The launch below is one argument, so this is the ceiling it must stay
// under — the test over it is what keeps a new embedded script from quietly
// breaking every content operation.
const linuxMaxArgLength = 32 * 4096

// contentScriptPayloads caches each script's gzip+base64 blob. The scripts are
// constants, so the compression runs once per process instead of once per exec.
var (
	contentPayloadOnce  sync.Once
	contentPayloadCache map[string]string
)

func contentScriptPayloads() map[string]string {
	contentPayloadOnce.Do(func() {
		files := contentScriptFiles()
		contentPayloadCache = make(map[string]string, len(files))
		for name, content := range files {
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			// gzip.Writer only fails when its underlying writer does, and a
			// bytes.Buffer never refuses a write.
			_, _ = zw.Write([]byte(content))
			_ = zw.Close()
			contentPayloadCache[name] = base64.StdEncoding.EncodeToString(buf.Bytes())
		}
	})
	return contentPayloadCache
}

// contentScriptLaunch builds the shell command that lays every pipeline
// script into the environment and runs one of them from dir — the half the
// Service's exec wrapper and the provisioning pass share, so a script written
// by the CMS pipeline is the same file provisioning runs (languages.mjs is
// applied from both).
//
// Every script travels gzipped inside one base64 blob. The whole launch is a
// SINGLE exec argument, and Linux caps one argument at 128 KiB
// (MAX_ARG_STRLEN, 32 pages) however large the process's total argv+env budget
// is: laid out as raw source, the pipeline's scripts grew past that ceiling and
// the environment refused the exec with "argument list too long" — which reads
// as every content operation failing at once. Compressed, the launch costs the
// container one gunzip per file and keeps a wide margin under the limit.
//
// gunzip is checked before anything is written: without it the pass must fail
// loudly rather than lay binary garbage where a .mjs is expected.
func contentScriptLaunch(dir, script string, args ...string) string {
	var b strings.Builder
	b.WriteString("set -e\ncommand -v gunzip >/dev/null 2>&1 || { echo PACA_GUNZIP_MISSING; exit 90; }\n")
	b.WriteString("mkdir -p " + contentScriptsDir + "\ncd " + shellQuote(dir) + "\n")
	for name, payload := range contentScriptPayloads() {
		b.WriteString("echo " + shellQuote(payload) +
			" | base64 -d | gunzip > " + contentScriptsDir + "/" + name + "\n")
	}
	b.WriteString("node " + contentScriptsDir + "/" + script)
	for _, a := range args {
		b.WriteString(" " + shellQuote(a))
	}
	return b.String()
}

// -------------------------------------------------------------------------
// Schema dump
// -------------------------------------------------------------------------

// RefreshContentSchemas runs the dump script in the site's environment and
// caches the result. The dump bootstraps a posts collection when the
// starter ships no content config (the plan's minimal-starter risk), so a
// fresh site always has something for the CMS to render.
func (s *Service) RefreshContentSchemas(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.ContentSchemaDump, error) {
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "dump.mjs")
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: dump failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var parsed struct {
		Collections []sitedom.ContentCollection `json:"collections"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		return nil, fmt.Errorf("%w: malformed dump output: %v", sitedom.ErrContentExecFailed, err)
	}
	dump := &sitedom.ContentSchemaDump{Collections: parsed.Collections, DumpedAt: s.now()}
	// The language picker is product state, not a file: a multilingual site's
	// schemas carry the locale field whether or not the workspace's config
	// declares it yet.
	injectLocaleSchemas(dump.Collections, site.Locales)
	if err := s.repo.PutContentSchema(ctx, siteID, dump); err != nil {
		return nil, err
	}
	return dump, nil
}

// ListContentCollections returns the cached dump's collections. A cache past
// contentSchemaTTL is served as it is and re-dumped behind the response
// (refreshContentSchemasAsync) — the user came for the entry list the dump
// already holds, and making them wait for an environment round trip to confirm it
// is what turned opening the CMS into a multi-second paint. Only a site with no
// cache at all waits for its first dump.
func (s *Service) ListContentCollections(ctx context.Context, projectID, siteID uuid.UUID) ([]sitedom.ContentCollection, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.Status != sitedom.StatusReady {
		return nil, sitedom.ErrSiteNotReady
	}
	dump, err := s.repo.GetContentSchema(ctx, siteID)
	if err == nil {
		// Past the TTL the cache is re-dumped in the background rather than
		// trusted forever: content files change outside the CMS too, and the next
		// read of a finished refresh sees them.
		if s.now().Sub(dump.DumpedAt) > contentSchemaTTL {
			s.refreshContentSchemasAsync(ctx, projectID, siteID)
		}
		// Injected on the read path too: a cache dumped before the site went
		// multilingual still shows the picker. Idempotent by construction, so
		// re-applying it over an already-injected schema changes nothing.
		injectLocaleSchemas(dump.Collections, site.Locales)
		return dump.Collections, nil
	}
	if !errors.Is(err, sitedom.ErrContentSchemaMissing) {
		return nil, err
	}
	dump, err = s.RefreshContentSchemas(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	return dump.Collections, nil
}

// The two caches a read path refreshes behind the response. Named because the
// guard is one map shared by both, and a refresh of one must not silence the
// other for the same site.
const (
	cacheRefreshSchemas = "schemas"
	cacheRefreshImages  = "images"
	// cacheRefreshTimeout bounds a background refresh. It is not the request's
	// budget — the request is already answered — but the environment's: a dump or
	// a listing that hangs must not hold a client, a database connection and an
	// exec slot open until the runner gives up.
	cacheRefreshTimeout = 2 * time.Minute
)

// refreshContentSchemasAsync re-dumps a site's schemas from a goroutine and
// forgets the result: the cache it writes is what the next read serves.
//
// The failure is deliberately silent. A background refresh has nobody to tell —
// the request it was started for already got its answer from the cache it could
// not refresh — and the retry is the next read, not a user action.
func (s *Service) refreshContentSchemasAsync(ctx context.Context, projectID, siteID uuid.UUID) {
	if !s.beginCacheRefresh(cacheRefreshSchemas, siteID) {
		return
	}
	go func() {
		defer s.endCacheRefresh(cacheRefreshSchemas, siteID)
		// Detached from the request's cancellation: the client navigating away is
		// not a reason to abandon a dump that is already running inside the
		// environment, and the result is for the next reader, not this one.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cacheRefreshTimeout)
		defer cancel()
		_, _ = s.RefreshContentSchemas(ctx, projectID, siteID)
	}()
}

// beginCacheRefresh takes the per-site, per-cache slot and reports whether the
// caller got it — a refresh already in flight is skipped rather than queued, which
// is what keeps a polling page from stacking identical environment execs.
func (s *Service) beginCacheRefresh(kind string, siteID uuid.UUID) bool {
	_, busy := s.refreshInFlight.LoadOrStore(cacheRefreshKey(kind, siteID), true)
	return !busy
}

// endCacheRefresh gives the slot back so the next stale read can refresh again.
func (s *Service) endCacheRefresh(kind string, siteID uuid.UUID) {
	s.refreshInFlight.Delete(cacheRefreshKey(kind, siteID))
}

func cacheRefreshKey(kind string, siteID uuid.UUID) string {
	return kind + ":" + siteID.String()
}

// contentCollections loads the collections for an entry operation,
// refreshing the cache when it is missing, and refuses unknown collection
// names — the dump is the only source of truth for what a site has.
func (s *Service) contentCollections(ctx context.Context, projectID, siteID uuid.UUID) ([]sitedom.ContentCollection, error) {
	collections, err := s.ListContentCollections(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if len(collections) == 0 {
		return nil, sitedom.ErrContentCollectionNotFound
	}
	return collections, nil
}

func findCollection(collections []sitedom.ContentCollection, name string) *sitedom.ContentCollection {
	for i := range collections {
		if collections[i].Name == name {
			return &collections[i]
		}
	}
	return nil
}

// contentCollection resolves one collection by name and refuses a name the site
// does not have — with one tolerance the entry routes need: the cached dump is a
// snapshot, and a collection that appeared after it was taken is real.
//
// That is exactly what the kit's 'pages' collection is (studio stage 3) for a
// site that was scaffolded before it: the kit re-apply wires the collection into
// the config, and the next inline save must find it rather than be told the site
// has no such collection. So an unknown name re-dumps once and is looked up
// again; a name still missing is the genuine refusal.
func (s *Service) contentCollection(ctx context.Context, projectID, siteID uuid.UUID, name string) (*sitedom.ContentCollection, error) {
	collections, err := s.contentCollections(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if found := findCollection(collections, name); found != nil {
		return found, nil
	}
	dump, err := s.RefreshContentSchemas(ctx, projectID, siteID)
	if err != nil {
		// The cache already says the site has no such collection, and a dump that
		// cannot run cannot prove otherwise. Refusing is what the caller can act
		// on; the exec's own trouble stays in the log.
		if s.log != nil {
			s.log.Warn("site content re-dump failed", "site_id", siteID, "collection", name, "error", err.Error())
		}
		return nil, sitedom.ErrContentCollectionNotFound
	}
	if found := findCollection(dump.Collections, name); found != nil {
		return found, nil
	}
	return nil, sitedom.ErrContentCollectionNotFound
}

// collectionRelPath normalises an entry path to the collection-relative shape
// the read/save scripts prepend themselves to. The dump reports entry_paths
// project-relative ("src/content/posts/intro.md") and an entry list hands that
// value straight back, so both shapes reach the API; without the trim the
// second prefix lands inside the collection and the write creates
// src/content/posts/src/content/posts/intro.md.
func collectionRelPath(collection, p string) string {
	return strings.TrimPrefix(p, "src/content/"+collection+"/")
}

// validateContentRelPath keeps an entry path inside its collection: no
// traversal, no absolute path, no backslashes, a known extension. The
// scripts repeat the check — the two layers never disagree because both
// reject the same shapes.
func validateContentRelPath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return sitedom.ErrContentPathInvalid
	}
	segments := strings.Split(p, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return sitedom.ErrContentPathInvalid
		}
	}
	last := segments[len(segments)-1]
	dot := strings.LastIndex(last, ".")
	if dot <= 0 || !contentEntryExts[last[dot:]] {
		return sitedom.ErrContentPathInvalid
	}
	return nil
}

// -------------------------------------------------------------------------
// Entry read / write
// -------------------------------------------------------------------------

// GetContentEntry reads one content file live from the environment. The path
// is collection-relative ("intro.md") and a project-relative entry_paths value
// is accepted too (see collectionRelPath); markdown returns its frontmatter as
// the entry data — the body is display-only and travels outside the data
// payload.
func (s *Service) GetContentEntry(ctx context.Context, projectID, siteID uuid.UUID, collection, relPath string) (json.RawMessage, error) {
	relPath = collectionRelPath(collection, relPath)
	if err := validateContentRelPath(relPath); err != nil {
		return nil, err
	}
	if _, err := s.contentCollection(ctx, projectID, siteID, collection); err != nil {
		return nil, err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	full := "src/content/" + collection + "/" + relPath
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "read.mjs", full)
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: read failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var parsed struct {
		Path string          `json:"path"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		return nil, fmt.Errorf("%w: malformed read output: %v", sitedom.ErrContentExecFailed, err)
	}
	return parsed.Data, nil
}

// SaveContentEntry validates the data against the collection's real Zod
// schema inside the environment, writes the file and — when the site has a
// Git repository linked — auto-commits and pushes. The cache refreshes
// best-effort afterwards so the entry list (and any schema change) is
// current for the next paint.
func (s *Service) SaveContentEntry(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SaveContentEntryInput) error {
	in.Path = collectionRelPath(in.Collection, in.Path)
	if err := validateContentRelPath(in.Path); err != nil {
		return err
	}
	if !json.Valid(in.Data) {
		return sitedom.ErrContentEntryInvalid
	}
	if _, err := s.contentCollection(ctx, projectID, siteID, in.Collection); err != nil {
		return err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return err
	}

	payload := base64.StdEncoding.EncodeToString(in.Data)
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "save.mjs", in.Collection, in.Path, payload)
	if err != nil {
		return err
	}
	switch exitCode {
	case 0:
		// Written.
	case 2:
		// The schema refused the entry — the script prints the zod error.
		return fmt.Errorf("%w: %s", sitedom.ErrContentEntryInvalid, tailOutput(out))
	default:
		return fmt.Errorf("%w: save failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}

	// The save is a version, whether or not the site has a repository (stage
	// 2): the workspace's own git holds it and the publish queue takes it from
	// there. A commit that cannot happen no longer refuses the save — the entry
	// is written, and the next one retries.
	if _, err := commitWorkspace(ctx, s.envExec(), site, env, dir, "content: update "+in.Path); err != nil {
		s.log.Warn("site content commit failed", "site_id", site.ID, "slug", site.Slug, "error", err)
	} else if site.RepositoryID != nil {
		// The linked repository is a mirror: its failure never travels back to
		// the editor.
		if err := s.pushWorkspace(ctx, site, env, dir); err != nil {
			s.log.Warn("site content push failed", "site_id", site.ID, "slug", site.Slug, "error", err)
		}
	}
	// Best effort: a failed refresh never rolls back a saved entry — the
	// next list/save refreshes again.
	_, _ = s.RefreshContentSchemas(ctx, projectID, siteID)
	s.record(ctx, site, events.TopicSiteUpdated)
	s.ScheduleAutoPublish(site.ID, "content: update "+in.Path)
	return nil
}

// CommitSiteWorkspace is the "Править с ИИ" landing half (slice K, reworked by
// stage 2): after an agent has edited files directly inside the site's
// environment, this commits the whole workspace. The commit is local — the
// workspace's own git is the site's version store now, so a site with no
// repository is commit-able and publish-able like any other. When a repository
// IS linked it is pushed to as a mirror, and a push that fails is reported in
// the result rather than turning a finished editing turn into an error.
func (s *Service) CommitSiteWorkspace(ctx context.Context, projectID, siteID uuid.UUID, message string) (*sitedom.WorkspaceCommit, error) {
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(message) == "" {
		message = "ai: update site"
	}
	head, err := commitWorkspace(ctx, s.envExec(), site, env, dir, message)
	if err != nil {
		return nil, err
	}
	result := &sitedom.WorkspaceCommit{Committed: head.Committed, SHA: head.SHA}
	if head.Committed && site.RepositoryID != nil {
		if err := s.pushWorkspace(ctx, site, env, dir); err != nil {
			s.log.Warn("site workspace push failed", "site_id", site.ID, "slug", site.Slug, "error", err)
		} else {
			result.Pushed = true
		}
	}
	// The agent wrote files behind the CMS's back, so the dump is refreshed
	// here rather than left to contentSchemaTTL: the user returns to the
	// editor from this very commit and expects the new entries in the list.
	// Best effort — the commit already landed, a failed dump must not undo it.
	_, _ = s.RefreshContentSchemas(ctx, projectID, siteID)
	s.record(ctx, site, events.TopicSiteUpdated)
	s.ScheduleAutoPublish(site.ID, message)
	return result, nil
}

// autoCommitContent is the one commit path the site's secondary writes share
// (stage 2 rewrote its body, the call sites stayed): make the workspace's state
// a local commit, push it to the linked repository as a mirror, and queue the
// publish. It used to refuse entirely when no repository was linked, which made
// GitHub a hard dependency for having versions at all.
//
// A commit failure is the caller's error — the write it follows is worth
// reporting as half-done. A push failure is only logged: the commit landed and
// the publish builds from it, so a dead mirror must never turn an edit into a
// failed request. It returns the new HEAD sha.
func (s *Service) autoCommitContent(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, message string) (string, error) {
	head, err := commitWorkspace(ctx, s.envExec(), site, env, dir, message)
	if err != nil {
		return "", err
	}
	if head.Committed && site.RepositoryID != nil {
		if err := s.pushWorkspace(ctx, site, env, dir); err != nil {
			s.log.Warn("site workspace push failed", "site_id", site.ID, "slug", site.Slug, "error", err)
		}
	}
	s.ScheduleAutoPublish(site.ID, message)
	return head.SHA, nil
}

// gitCredentialMintInput is the mint input the content auto-commit shares
// with the provisioner's commitAndPush — write access, project-scoped.
func gitCredentialMintInput(projectID, repositoryID uuid.UUID) gitsvc.MintInput {
	return gitsvc.MintInput{RepositoryID: repositoryID, Access: gitprovider.AccessWrite, ProjectID: &projectID}
}
