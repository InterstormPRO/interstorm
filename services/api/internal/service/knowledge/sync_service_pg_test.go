package knowledgesvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// Task 4.6's acceptance path, run against a disposable kb-db with the real
// repository and the real ingestion pipeline: a project document becomes a
// searchable mirror within one pass, an edit re-queues it, a deleted document
// disappears, a page added by URL is ingested and later refreshed, and the
// reconcile pass removes what outlived its owner in the main database.

// fakeDocSource is the main database as the sync passes see it: a fixed set of
// projects, project documents and agents that a test can edit between passes.
type fakeDocSource struct {
	projects map[uuid.UUID]bool
	docs     map[uuid.UUID][]knowledgedom.ProjectDocument
	agents   map[uuid.UUID]bool

	projectErr error
	docsErr    error
}

func (f *fakeDocSource) ListProjectDocuments(_ context.Context, projectID uuid.UUID) ([]knowledgedom.ProjectDocument, error) {
	if f.docsErr != nil {
		return nil, f.docsErr
	}
	return f.docs[projectID], nil
}

func (f *fakeDocSource) ProjectExists(_ context.Context, id uuid.UUID) (bool, error) {
	if f.projectErr != nil {
		return false, f.projectErr
	}
	return f.projects[id], nil
}

func (f *fakeDocSource) ExistingAgentIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if f.agents[id] {
			out[id] = true
		}
	}
	return out, nil
}

// fakeFetcher answers the pages a test declared and records every address it
// was asked for, so a pass that should not fetch can prove it did not.
type fakeFetcher struct {
	pages map[string]knowledgedom.Page
	err   error
	calls []string
}

func (f *fakeFetcher) Fetch(_ context.Context, url string) (knowledgedom.Page, error) {
	f.calls = append(f.calls, url)
	if f.err != nil {
		return knowledgedom.Page{}, f.err
	}
	page, ok := f.pages[url]
	if !ok {
		return knowledgedom.Page{}, knowledgedom.ErrSourceUnreachable
	}
	return page, nil
}

// withSync attaches the mirror ports to the harness service. The refresh
// period is an hour so a test can step over it with its own clock.
func withSync(h *harness, source knowledgedom.DocumentSource, fetcher knowledgedom.PageFetcher) *Service {
	return h.svc.WithSync(source, fetcher, SyncOptions{RefreshInterval: time.Hour})
}

func TestSaveSyncSettings_ValidatesTheProjectAndTheSwitch(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	project := uuid.New()
	svc := withSync(h, &fakeDocSource{projects: map[uuid.UUID]bool{project: true}}, &fakeFetcher{})
	kbID := h.base(t, "Mirror")

	// The switch alone cannot be stored: the schema refuses a mirror without
	// a project, so the service answers with the reason instead.
	if _, err := svc.SaveSyncSettings(ctx, kbID, knowledgedom.SyncSettingsInput{SyncProjectDocs: true}); !errors.Is(err, knowledgedom.ErrSyncNeedsProject) {
		t.Fatalf("switch without a project = %v, want ErrSyncNeedsProject", err)
	}
	unknown := uuid.New()
	if _, err := svc.SaveSyncSettings(ctx, kbID, knowledgedom.SyncSettingsInput{ProjectID: &unknown, SyncProjectDocs: true}); !errors.Is(err, knowledgedom.ErrUnknownProject) {
		t.Fatalf("unknown project = %v, want ErrUnknownProject", err)
	}

	kb, err := svc.SaveSyncSettings(ctx, kbID, knowledgedom.SyncSettingsInput{ProjectID: &project, SyncProjectDocs: true})
	if err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if kb.ProjectID == nil || *kb.ProjectID != project || !kb.SyncProjectDocs {
		t.Fatalf("saved base = %+v, want project %s mirrored", kb, project)
	}

	// Turning the mirror off without naming the project keeps the link: the
	// UI edits the two halves separately and clearing the project is not what
	// "stop mirroring" means.
	kb, err = svc.SaveSyncSettings(ctx, kbID, knowledgedom.SyncSettingsInput{SyncProjectDocs: false})
	if err != nil {
		t.Fatalf("switch off: %v", err)
	}
	if kb.ProjectID == nil || *kb.ProjectID != project || kb.SyncProjectDocs {
		t.Fatalf("after switching off = %+v, want the project kept and the mirror off", kb)
	}

	// Without the main-database port there is nothing to validate against,
	// and the honest answer is "not configured".
	bare := New(h.repo)
	if _, err := bare.SaveSyncSettings(ctx, kbID, knowledgedom.SyncSettingsInput{ProjectID: &project, SyncProjectDocs: true}); !errors.Is(err, knowledgedom.ErrDisabled) {
		t.Fatalf("save without a document source = %v, want ErrDisabled", err)
	}
}

func TestSyncProjectDocuments_MirrorsEditsAndForgetsDeletedDocuments(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	project := uuid.New()
	kept := uuid.New()
	empty := uuid.New()
	source := &fakeDocSource{
		projects: map[uuid.UUID]bool{project: true},
		docs: map[uuid.UUID][]knowledgedom.ProjectDocument{project: {
			{ID: kept, Title: "Runbook", Text: "Deploy with make deploy."},
			// A page of images or a fresh stub: no text to chunk, so no
			// mirror that would fail ingestion and sit in error forever.
			{ID: empty, Title: "Shot list", Text: "   \n "},
		}},
	}
	svc := withSync(h, source, &fakeFetcher{})
	kbID := h.base(t, "Mirror")
	if _, err := svc.SaveSyncSettings(ctx, kbID, knowledgedom.SyncSettingsInput{ProjectID: &project, SyncProjectDocs: true}); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	// First pass: one mirror, queued, keyed by the project document's id.
	if err := svc.SyncProjectDocuments(ctx); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	docs, err := svc.ListDocuments(ctx, kbID)
	if err != nil || len(docs) != 1 {
		t.Fatalf("after the first pass = %d documents, %v; want the one non-empty document", len(docs), err)
	}
	mirror := docs[0]
	if mirror.SourceType != knowledgedom.SourceProjectDoc || mirror.SourceRef == nil || *mirror.SourceRef != kept.String() {
		t.Fatalf("mirror = %+v, want a project-doc mirror of %s", mirror, kept)
	}
	if mirror.Status != knowledgedom.DocumentPending {
		t.Fatalf("mirror status = %q, want pending", mirror.Status)
	}
	h.drain(t)
	docs, _ = svc.ListDocuments(ctx, kbID)
	if len(docs) != 1 || docs[0].Status != knowledgedom.DocumentReady || docs[0].ChunkCount == 0 {
		t.Fatalf("after ingest = %+v, want a ready mirror with chunks", docs)
	}

	// The second pass of an unchanged project is a no-op: the sha256 check
	// must not re-embed every document every half minute.
	if err := svc.SyncProjectDocuments(ctx); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	docs, _ = svc.ListDocuments(ctx, kbID)
	if len(docs) != 1 || docs[0].ID != mirror.ID || docs[0].Status != knowledgedom.DocumentReady {
		t.Fatalf("unchanged pass = %+v, want the same document left ready", docs)
	}

	// An edit re-queues the same row (not a second copy).
	source.docs[project][0].Text = "Deploy with make release."
	if err := svc.SyncProjectDocuments(ctx); err != nil {
		t.Fatalf("pass after edit: %v", err)
	}
	docs, _ = svc.ListDocuments(ctx, kbID)
	if len(docs) != 1 || docs[0].ID != mirror.ID || docs[0].Status != knowledgedom.DocumentPending {
		t.Fatalf("after edit = %+v, want the same row queued again", docs)
	}
	h.drain(t)
	docs, _ = svc.ListDocuments(ctx, kbID)
	if len(docs) != 1 || docs[0].Status != knowledgedom.DocumentReady || docs[0].ChunkCount == 0 {
		t.Fatalf("re-ingest after edit = %+v, want ready with chunks", docs)
	}

	// Deleting the document in Interstorm PRO removes its mirror and its stored text.
	source.docs[project] = nil
	if err := svc.SyncProjectDocuments(ctx); err != nil {
		t.Fatalf("pass after delete: %v", err)
	}
	docs, _ = svc.ListDocuments(ctx, kbID)
	if len(docs) != 0 {
		t.Fatalf("after the source was deleted = %+v, want no mirrors", docs)
	}
	if len(h.store.objects) != 0 {
		t.Fatalf("stored objects = %d, want the mirror's text removed with it", len(h.store.objects))
	}
}

func TestAddLink_IngestsThePageAndRefreshesItWhenDue(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	const pageURL = "https://example.com/guide"
	fetcher := &fakeFetcher{pages: map[string]knowledgedom.Page{
		pageURL: {URL: pageURL, Title: "Deployment guide", Text: "Step one.\nStep two."},
	}}
	svc := withSync(h, &fakeDocSource{}, fetcher)
	kbID := h.base(t, "Web")

	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	doc, queued, err := svc.AddLink(ctx, kbID, pageURL, nil)
	if err != nil {
		t.Fatalf("add link: %v", err)
	}
	if !queued || doc.SourceType != knowledgedom.SourceWeb {
		t.Fatalf("add link = %+v, queued %v; want a queued web source", doc, queued)
	}
	if doc.SourceRef == nil || *doc.SourceRef != pageURL {
		t.Fatalf("source ref = %v, want the fetched URL without its fragment", doc.SourceRef)
	}
	if doc.SourceName != "Deployment guide.md" {
		t.Fatalf("source name = %q, want the page title", doc.SourceName)
	}
	if doc.NextRefreshAt == nil || !doc.NextRefreshAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("next refresh = %v, want one period from now", doc.NextRefreshAt)
	}

	h.drain(t)
	docs, _ := svc.ListDocuments(ctx, kbID)
	if len(docs) != 1 || docs[0].Status != knowledgedom.DocumentReady || docs[0].ChunkCount == 0 {
		t.Fatalf("after ingest = %+v, want a ready page with chunks", docs)
	}

	// Not due yet: the scan asks kb-db and fetches nothing.
	calls := len(fetcher.calls)
	if err := svc.RefreshWebSources(ctx); err != nil {
		t.Fatalf("refresh before due: %v", err)
	}
	if len(fetcher.calls) != calls {
		t.Fatalf("fetches = %d, want none before the page is due", len(fetcher.calls)-calls)
	}

	// Due, and the page changed: re-ingest and a new period from now.
	due := now.Add(2 * time.Hour)
	svc.now = func() time.Time { return due }
	fetcher.pages[pageURL] = knowledgedom.Page{URL: pageURL, Title: "Deployment guide", Text: "Step one.\nStep two.\nStep three."}
	if err := svc.RefreshWebSources(ctx); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if len(fetcher.calls) != calls+1 {
		t.Fatalf("fetches = %d, want exactly one refresh", len(fetcher.calls)-calls)
	}
	h.drain(t)
	docs, _ = svc.ListDocuments(ctx, kbID)
	if len(docs) != 1 || docs[0].Status != knowledgedom.DocumentReady || docs[0].ChunkCount == 0 {
		t.Fatalf("after refresh = %+v, want the same document ready with new chunks", docs)
	}
	if docs[0].NextRefreshAt == nil || docs[0].NextRefreshAt.Sub(due.Add(time.Hour)).Abs() > time.Second {
		t.Fatalf("next refresh = %v, want one period after the refresh", docs[0].NextRefreshAt)
	}

	// A fetch failure must not empty the base: the chunks stay searchable and
	// the page is retried much sooner than a normal period.
	failed := due.Add(2 * time.Hour)
	svc.now = func() time.Time { return failed }
	fetcher.err = errors.New("connection refused")
	if err := svc.RefreshWebSources(ctx); err == nil {
		t.Fatal("a failed fetch was not reported")
	}
	docs, _ = svc.ListDocuments(ctx, kbID)
	if len(docs) != 1 || docs[0].Status != knowledgedom.DocumentReady || docs[0].ChunkCount == 0 {
		t.Fatalf("after a failed fetch = %+v, want the previous chunks kept", docs)
	}
	if docs[0].NextRefreshAt == nil || docs[0].NextRefreshAt.Sub(failed.Add(webRetryDelay)).Abs() > time.Second {
		t.Fatalf("retry scheduled at %v, want the short retry delay", docs[0].NextRefreshAt)
	}
}

func TestAddLink_DedupesAnUnchangedPage(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	const pageURL = "https://example.com/handbook"
	fetcher := &fakeFetcher{pages: map[string]knowledgedom.Page{
		pageURL: {URL: pageURL, Title: "Handbook", Text: "One page of text."},
	}}
	svc := withSync(h, &fakeDocSource{}, fetcher)
	kbID := h.base(t, "Web")

	first, queued, err := svc.AddLink(ctx, kbID, pageURL, nil)
	if err != nil || !queued {
		t.Fatalf("first add = queued %v, %v", queued, err)
	}
	second, queued, err := svc.AddLink(ctx, kbID, pageURL, nil)
	if err != nil {
		t.Fatalf("second add: %v", err)
	}
	if queued {
		t.Fatal("adding the same page again queued a second ingest")
	}
	if second.ID != first.ID {
		t.Fatalf("second add produced document %s, want the existing %s", second.ID, first.ID)
	}
	docs, _ := svc.ListDocuments(ctx, kbID)
	if len(docs) != 1 {
		t.Fatalf("base holds %d documents, want the one page", len(docs))
	}
}

func TestRunReconcile_RemovesOrphansAndReportsThem(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	liveAgent, deadAgent := uuid.New(), uuid.New()

	mirroredProject := uuid.New()
	mirroredDoc := uuid.New()
	goneProject := uuid.New()
	source := &fakeDocSource{
		projects: map[uuid.UUID]bool{mirroredProject: true, goneProject: true},
		docs: map[uuid.UUID][]knowledgedom.ProjectDocument{
			mirroredProject: {{ID: mirroredDoc, Title: "Runbook", Text: "Deploy with make deploy."}},
			goneProject:     {{ID: uuid.New(), Title: "Old plan", Text: "A plan for a project that is gone."}},
		},
		agents: map[uuid.UUID]bool{liveAgent: true},
	}
	svc := withSync(h, source, &fakeFetcher{})

	// Base A mirrors a project whose document is deleted in the main database
	// while the mirror is switched off — the case the mirror pass cannot see.
	mirrorBase := h.base(t, "Mirror")
	if _, err := svc.SaveSyncSettings(ctx, mirrorBase, knowledgedom.SyncSettingsInput{ProjectID: &mirroredProject, SyncProjectDocs: true}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if err := svc.SyncProjectDocuments(ctx); err != nil {
		t.Fatalf("mirror pass: %v", err)
	}
	h.drain(t)
	if _, err := svc.SaveSyncSettings(ctx, mirrorBase, knowledgedom.SyncSettingsInput{ProjectID: &mirroredProject, SyncProjectDocs: false}); err != nil {
		t.Fatalf("switch the mirror off: %v", err)
	}
	source.docs[mirroredProject] = nil

	// Base B still points at a project that no longer exists.
	staleBase := h.base(t, "Gone")
	if _, err := svc.SaveSyncSettings(ctx, staleBase, knowledgedom.SyncSettingsInput{ProjectID: &goneProject, SyncProjectDocs: true}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if err := svc.SyncProjectDocuments(ctx); err != nil {
		t.Fatalf("mirror pass: %v", err)
	}
	h.drain(t)
	source.projects[goneProject] = false

	// One binding belongs to an agent the main database no longer has.
	if _, err := svc.SetBindings(ctx, liveAgent, []uuid.UUID{mirrorBase}); err != nil {
		t.Fatalf("bind live agent: %v", err)
	}
	if _, err := svc.SetBindings(ctx, deadAgent, []uuid.UUID{mirrorBase}); err != nil {
		t.Fatalf("bind dead agent: %v", err)
	}

	run, err := svc.RunReconcile(ctx)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if run.Status != knowledgedom.ReconcileOK {
		t.Fatalf("run status = %q (%s), want ok", run.Status, run.Error)
	}
	if run.OrphanBindings != 1 || run.OrphanDocuments != 2 || run.StaleBaseLinks != 1 {
		t.Fatalf("report = %d bindings, %d documents, %d base links; want 1/2/1",
			run.OrphanBindings, run.OrphanDocuments, run.StaleBaseLinks)
	}

	// The dead agent holds nothing; the live one is untouched.
	if bindings, err := svc.Bindings(ctx, deadAgent); err != nil || len(bindings) != 0 {
		t.Fatalf("dead agent bindings = %d, %v; want none", len(bindings), err)
	}
	if bindings, err := svc.Bindings(ctx, liveAgent); err != nil || len(bindings) != 1 {
		t.Fatalf("live agent bindings = %d, %v; want the one binding kept", len(bindings), err)
	}

	// Base B lost its project link and its mirrors; base A kept the project
	// but lost the mirror whose document is gone.
	stale, err := svc.Get(ctx, staleBase)
	if err != nil {
		t.Fatalf("get stale base: %v", err)
	}
	if stale.ProjectID != nil || stale.SyncProjectDocs || stale.DocumentCount != 0 {
		t.Fatalf("stale base = %+v, want the project link cleared and no documents", stale)
	}
	mirrorKB, err := svc.Get(ctx, mirrorBase)
	if err != nil {
		t.Fatalf("get mirror base: %v", err)
	}
	if mirrorKB.ProjectID == nil || *mirrorKB.ProjectID != mirroredProject || mirrorKB.DocumentCount != 0 {
		t.Fatalf("mirror base = %+v, want the project kept and the orphan removed", mirrorKB)
	}

	// The report is stored, which is what the admin screen reads.
	report, err := svc.SyncReport(ctx)
	if err != nil {
		t.Fatalf("sync report: %v", err)
	}
	if report == nil || report.ID != run.ID || report.OrphanBindings != 1 {
		t.Fatalf("stored report = %+v, want the run that just finished", report)
	}
}

func TestRunReconcile_RecordsAFailedPass(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	project := uuid.New()
	source := &fakeDocSource{
		projects:   map[uuid.UUID]bool{project: true},
		docs:       map[uuid.UUID][]knowledgedom.ProjectDocument{project: nil},
		projectErr: errors.New("main database unreachable"),
	}
	svc := withSync(h, source, &fakeFetcher{})

	kbID := h.base(t, "Mirror")
	// The settings are stored while the source still answers, so the pass
	// below fails on the way through reconcileBases.
	source.projectErr = nil
	if _, err := svc.SaveSyncSettings(ctx, kbID, knowledgedom.SyncSettingsInput{ProjectID: &project, SyncProjectDocs: true}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	source.projectErr = errors.New("main database unreachable")

	run, err := svc.RunReconcile(ctx)
	if err == nil {
		t.Fatal("a failed pass was reported as success")
	}
	if run == nil || run.Status != knowledgedom.ReconcileFailed || run.Error == "" {
		t.Fatalf("run = %+v, want a failed run carrying the error", run)
	}
	report, reportErr := svc.SyncReport(ctx)
	if reportErr != nil || report == nil || report.Status != knowledgedom.ReconcileFailed {
		t.Fatalf("stored report = %+v, %v; want the failed run", report, reportErr)
	}
}

func TestSyncPasses_WithoutSyncPortsAreDisabled(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	bare := New(h.repo)
	if err := bare.SyncProjectDocuments(ctx); !errors.Is(err, knowledgedom.ErrDisabled) {
		t.Fatalf("SyncProjectDocuments without ports = %v, want ErrDisabled", err)
	}
	if err := bare.RefreshWebSources(ctx); !errors.Is(err, knowledgedom.ErrDisabled) {
		t.Fatalf("RefreshWebSources without ports = %v, want ErrDisabled", err)
	}
	if _, _, err := bare.AddLink(ctx, uuid.New(), "https://example.com/", nil); !errors.Is(err, knowledgedom.ErrDisabled) {
		t.Fatalf("AddLink without ports = %v, want ErrDisabled", err)
	}
	if _, err := bare.SyncReport(ctx); !errors.Is(err, knowledgedom.ErrDisabled) {
		t.Fatalf("SyncReport without ports = %v, want ErrDisabled", err)
	}
	if _, err := bare.RunReconcile(ctx); !errors.Is(err, knowledgedom.ErrDisabled) {
		t.Fatalf("RunReconcile without ports = %v, want ErrDisabled", err)
	}
}
