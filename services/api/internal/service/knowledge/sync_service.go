package knowledgesvc

// Task 4.6: the knowledge base mirrors things that live elsewhere.
//
// Two periodic passes do the mirroring, both driven by the worker package and
// both idempotent enough to run every half minute:
//
//   - SyncProjectDocuments walks the bases switched to "mirror this project"
//     and makes each base's set of project-document mirrors match the project:
//     new documents are queued, changed ones are re-queued (by sha256 — the
//     pipeline drops an unchanged source), and mirrors whose document was
//     deleted are removed.
//   - RefreshWebSources re-fetches the web sources whose refresh moment has
//     passed.
//
// What neither does is embed: both hand text to the ingestion pipeline, which
// stores it and marks the row pending, and the ingest worker does the rest.
// That keeps one chunker and one embedding path for all three source types.
//
// The third pass, RunReconcile, answers a question the schema cannot: kb-db has
// no foreign key to the main database, so a deleted agent leaves its bindings
// and a deleted project leaves its mirrors behind. The pass finds and removes
// them and records what it did.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	"github.com/InterstormPRO/interstorm/services/api/internal/ingest"
)

// Web refresh policy. A day is the shape of a wiki page or a public article:
// slow enough not to hammer a site, fast enough that a correction lands in a
// reasonable time. A failed fetch is retried much sooner, because the usual
// cause is a brief outage rather than the page having gone away for good.
const (
	DefaultWebRefreshInterval = 24 * time.Hour
	webRetryDelay             = 15 * time.Minute
	// webRefreshBatch bounds one pass. A large base of pages is drained over
	// several ticks instead of holding the leader lock for minutes.
	webRefreshBatch = 25
)

// SyncOptions tunes the periodic passes. The zero value is the production
// policy.
type SyncOptions struct {
	// RefreshInterval is how long a successfully refreshed page waits before
	// it is fetched again.
	RefreshInterval time.Duration
}

// WithSync attaches the two dependencies the mirror passes need: the
// main-database reader and the page fetcher. A deployment without them still
// serves every other knowledge-base endpoint; the mirror endpoints answer
// ErrDisabled, the honest answer for an API started without a web fetcher.
func (s *Service) WithSync(source knowledgedom.DocumentSource, fetcher knowledgedom.PageFetcher, opts SyncOptions) *Service {
	if opts.RefreshInterval <= 0 {
		opts.RefreshInterval = DefaultWebRefreshInterval
	}
	s.docSource, s.fetcher, s.refreshInterval = source, fetcher, opts.RefreshInterval
	return s
}

// SaveSyncSettings stores a base's project mirror switch.
//
// The project and its switch are validated together: the UI can send either
// half, and switching the mirror on without a project would violate the
// schema's check constraint with an opaque 500 instead of a message.
func (s *Service) SaveSyncSettings(ctx context.Context, id uuid.UUID, in knowledgedom.SyncSettingsInput) (*knowledgedom.KnowledgeBase, error) {
	current, err := s.repo.GetKnowledgeBase(ctx, id)
	if err != nil {
		return nil, err
	}
	// Switching the mirror off without naming a project keeps the existing
	// link: id and switch are edited separately in the dialog, and clearing
	// the project is not what "stop mirroring" means.
	projectID := in.ProjectID
	if projectID == nil && !in.SyncProjectDocs {
		projectID = current.ProjectID
	}
	if in.SyncProjectDocs && projectID == nil {
		return nil, knowledgedom.ErrSyncNeedsProject
	}
	if projectID != nil {
		if s.docSource == nil {
			return nil, knowledgedom.ErrDisabled
		}
		exists, err := s.docSource.ProjectExists(ctx, *projectID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, knowledgedom.ErrUnknownProject
		}
	}
	in.ProjectID = projectID
	return s.repo.SetSyncSettings(ctx, id, in)
}

// AddLink fetches a page and queues its text as a source of the base. The
// fetcher owns every safety rule; this method only decides where the text
// goes. The bool reports whether new work was queued — false when the page's
// text is already in the base unchanged.
func (s *Service) AddLink(ctx context.Context, kbID uuid.UUID, rawURL string, addedBy *uuid.UUID) (*knowledgedom.Document, bool, error) {
	if s.fetcher == nil || s.ingest == nil {
		return nil, false, knowledgedom.ErrDisabled
	}
	if _, err := s.repo.GetKnowledgeBase(ctx, kbID); err != nil {
		return nil, false, err
	}
	page, err := s.fetcher.Fetch(ctx, rawURL)
	if err != nil {
		return nil, false, err
	}
	doc, changed, err := s.ingest.AddSource(ctx, ingest.SourceInput{
		KBID:       kbID,
		SourceType: knowledgedom.SourceWeb,
		SourceRef:  page.URL,
		SourceName: page.Title,
		SourceURL:  page.URL,
		Text:       page.Text,
		AddedBy:    addedBy,
	})
	if err != nil {
		return nil, false, err
	}
	// The page was fetched just now, so it is scheduled from now rather than
	// from the periodic scan that would otherwise pick it up as overdue. The
	// row is returned with the schedule filled in: the caller's answer is what
	// the documents table shows, and a null "next refresh" there would be a
	// lie about a page that was just read.
	now := s.now()
	next := now.Add(s.refreshInterval)
	if err := s.repo.MarkWebRefreshed(ctx, doc.ID, next); err != nil {
		return doc, changed, err
	}
	doc.NextRefreshAt = &next
	doc.LastRefreshedAt = &now
	return doc, changed, nil
}

// SyncProjectDocuments makes every mirroring base match its project. It is
// safe to run concurrently with itself: the pipeline's sha256 check turns a
// duplicate pass into a no-op, and deleting a mirror twice is a no-op too.
//
// Errors are collected rather than returned early — one broken base must not
// stop the other bases from syncing — and joined into the result for the
// worker to log.
func (s *Service) SyncProjectDocuments(ctx context.Context) error {
	if s.docSource == nil || s.ingest == nil {
		return knowledgedom.ErrDisabled
	}
	bases, err := s.repo.ListSyncBases(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, kb := range bases {
		if err := s.syncBase(ctx, kb); err != nil {
			if ctx.Err() != nil {
				return err
			}
			errs = append(errs, fmt.Errorf("base %s: %w", kb.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) syncBase(ctx context.Context, kb *knowledgedom.KnowledgeBase) error {
	if kb.ProjectID == nil {
		// Only reachable if the check constraint was bypassed; the reconcile
		// pass clears it. Nothing to mirror.
		return nil
	}
	exists, err := s.docSource.ProjectExists(ctx, *kb.ProjectID)
	if err != nil {
		return err
	}
	if !exists {
		// The project is gone. Deleting its mirrors is the reconcile pass's
		// job (it also clears this base's settings), so this pass leaves the
		// base alone instead of emptying it on the way out.
		return nil
	}

	docs, err := s.docSource.ListProjectDocuments(ctx, *kb.ProjectID)
	if err != nil {
		return err
	}
	keep := make(map[uuid.UUID]struct{}, len(docs))
	var errs []error
	for _, doc := range docs {
		text := strings.TrimSpace(doc.Text)
		if text == "" {
			// An empty document — a page of images, a fresh stub. It has no
			// text to chunk, so it is not kept either: a mirror of it would
			// fail ingestion and show as an error in the table.
			continue
		}
		keep[doc.ID] = struct{}{}
		_, _, err := s.ingest.AddSource(ctx, ingest.SourceInput{
			KBID:       kb.ID,
			SourceType: knowledgedom.SourceProjectDoc,
			SourceRef:  doc.ID.String(),
			SourceName: doc.Title,
			Text:       text,
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("document %s: %w", doc.ID, err))
		}
	}

	if err := s.dropRemovedMirrors(ctx, kb.ID, keep); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// dropRemovedMirrors deletes the mirrors whose project document is no longer
// in the project — the retention half of the mirror. The stored text goes with
// them; chunks follow by ON DELETE CASCADE.
func (s *Service) dropRemovedMirrors(ctx context.Context, kbID uuid.UUID, keep map[uuid.UUID]struct{}) error {
	mirrors, err := s.repo.ListDocuments(ctx, kbID)
	if err != nil {
		return err
	}
	var errs []error
	for _, doc := range mirrors {
		if doc.SourceType != knowledgedom.SourceProjectDoc || doc.SourceRef == nil {
			continue
		}
		ref, err := uuid.Parse(*doc.SourceRef)
		if err != nil {
			// A ref that is not an id can never match a document; treat it as
			// removed so a bad row does not live forever.
			errs = append(errs, s.removeMirror(ctx, doc))
			continue
		}
		if _, ok := keep[ref]; ok {
			continue
		}
		if err := s.removeMirror(ctx, doc); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) removeMirror(ctx context.Context, doc *knowledgedom.Document) error {
	if doc.SourceRef == nil {
		return nil
	}
	err := s.repo.DeleteDocumentBySource(ctx, doc.KBID, knowledgedom.SourceProjectDoc, *doc.SourceRef)
	if err != nil && !errors.Is(err, knowledgedom.ErrNotFound) {
		return err
	}
	s.deleteStoredText(ctx, doc)
	return nil
}

// RefreshWebSources re-fetches the pages whose refresh moment has passed, up
// to one batch per call. A page that fails to fetch keeps its chunks and its
// ready status — an unreachable site must not silently empty a base — and is
// simply tried again sooner.
func (s *Service) RefreshWebSources(ctx context.Context) error {
	if s.fetcher == nil || s.ingest == nil {
		return knowledgedom.ErrDisabled
	}
	now := s.now()
	docs, err := s.repo.DueWebDocuments(ctx, now, webRefreshBatch)
	if err != nil {
		return err
	}
	var errs []error
	for _, doc := range docs {
		if err := s.refreshWebSource(ctx, doc, now); err != nil {
			if ctx.Err() != nil {
				return err
			}
			errs = append(errs, fmt.Errorf("source %s: %w", doc.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) refreshWebSource(ctx context.Context, doc *knowledgedom.Document, now time.Time) error {
	if doc.SourceRef == nil || *doc.SourceRef == "" {
		// Nothing to fetch; retiring the row is the reconcile pass's business.
		return nil
	}
	page, err := s.fetcher.Fetch(ctx, *doc.SourceRef)
	if err != nil {
		// The schedule moves on regardless: without this the row would stay
		// due and be retried on every tick, which a site that rate-limits
		// would read as an attack.
		if markErr := s.repo.MarkWebRefreshed(ctx, doc.ID, now.Add(webRetryDelay)); markErr != nil {
			return errors.Join(err, markErr)
		}
		return err
	}

	name := page.Title
	if strings.TrimSpace(name) == "" {
		name = doc.SourceName
	}
	if _, _, err := s.ingest.AddSource(ctx, ingest.SourceInput{
		KBID:       doc.KBID,
		SourceType: knowledgedom.SourceWeb,
		// The stored ref stays the identity the user created: a page that now
		// redirects elsewhere is the same source with new content, not a new
		// source, and rotating the ref would leave the old row behind.
		SourceRef:  *doc.SourceRef,
		SourceName: name,
		SourceURL:  page.URL,
		Text:       page.Text,
	}); err != nil {
		if markErr := s.repo.MarkWebRefreshed(ctx, doc.ID, now.Add(webRetryDelay)); markErr != nil {
			return errors.Join(err, markErr)
		}
		return err
	}
	return s.repo.MarkWebRefreshed(ctx, doc.ID, now.Add(s.refreshInterval))
}

// SyncReport returns the last reconcile pass, or nil when none ran yet.
func (s *Service) SyncReport(ctx context.Context) (*knowledgedom.ReconcileRun, error) {
	if s.docSource == nil {
		return nil, knowledgedom.ErrDisabled
	}
	return s.repo.LatestReconcileRun(ctx)
}

// RunReconcile runs one pass over the two databases and returns its report.
// The report is returned even when a step failed, so the admin screen can show
// what did happen next to what did not; the error says the pass is incomplete.
func (s *Service) RunReconcile(ctx context.Context) (*knowledgedom.ReconcileRun, error) {
	if s.docSource == nil {
		return nil, knowledgedom.ErrDisabled
	}
	run, err := s.repo.StartReconcileRun(ctx)
	if err != nil {
		return nil, err
	}
	passErr := s.reconcilePass(ctx, run)
	if passErr != nil {
		run.Error = passErr.Error()
		run.Status = knowledgedom.ReconcileFailed
	} else {
		run.Status = knowledgedom.ReconcileOK
	}
	if err := s.repo.FinishReconcileRun(ctx, run); err != nil {
		return run, errors.Join(passErr, err)
	}
	return run, passErr
}

func (s *Service) reconcilePass(ctx context.Context, run *knowledgedom.ReconcileRun) error {
	var errs []error
	if err := s.reconcileBindings(ctx, run); err != nil {
		errs = append(errs, err)
	}
	if err := s.reconcileBases(ctx, run); err != nil {
		errs = append(errs, err)
	}
	if err := s.reconcileProjectMirrors(ctx, run); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// reconcileBindings removes bindings whose agent no longer exists in the main
// database. This is the gap kb-db's missing foreign key leaves: deleting an
// agent cleans its bindings through the service, but a crash between the two
// writes, or a restore of one database only, leaves them behind.
func (s *Service) reconcileBindings(ctx context.Context, run *knowledgedom.ReconcileRun) error {
	ids, err := s.repo.ListBindingAgentIDs(ctx)
	if err != nil {
		return err
	}
	existing, err := s.docSource.ExistingAgentIDs(ctx, ids)
	if err != nil {
		return err
	}
	orphans := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !existing[id] {
			orphans = append(orphans, id)
		}
	}
	if len(orphans) == 0 {
		return nil
	}
	n, err := s.repo.DeleteBindingsOfAgents(ctx, orphans)
	if err != nil {
		return err
	}
	run.OrphanBindings = n
	run.Detail.AgentIDs = orphans
	return nil
}

// reconcileBases clears the project link of a base whose project was deleted,
// and removes that base's project mirrors — they describe documents of a
// project that is gone.
func (s *Service) reconcileBases(ctx context.Context, run *knowledgedom.ReconcileRun) error {
	bases, err := s.repo.ListSyncBases(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, kb := range bases {
		exists, err := s.docSource.ProjectExists(ctx, *kb.ProjectID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if exists {
			continue
		}
		removed, err := s.dropAllProjectMirrors(ctx, kb.ID)
		if err != nil {
			errs = append(errs, err)
		}
		run.OrphanDocuments += removed
		if _, err := s.repo.SetSyncSettings(ctx, kb.ID, knowledgedom.SyncSettingsInput{}); err != nil {
			errs = append(errs, err)
			continue
		}
		run.StaleBaseLinks++
		run.Detail.KnowledgeBaseIDs = append(run.Detail.KnowledgeBaseIDs, kb.ID)
	}
	return errors.Join(errs...)
}

func (s *Service) dropAllProjectMirrors(ctx context.Context, kbID uuid.UUID) (int, error) {
	docs, err := s.repo.ListDocuments(ctx, kbID)
	if err != nil {
		return 0, err
	}
	removed := 0
	var errs []error
	for _, doc := range docs {
		if doc.SourceType != knowledgedom.SourceProjectDoc || doc.SourceRef == nil {
			continue
		}
		err := s.repo.DeleteDocumentBySource(ctx, kbID, knowledgedom.SourceProjectDoc, *doc.SourceRef)
		if err != nil && !errors.Is(err, knowledgedom.ErrNotFound) {
			errs = append(errs, err)
			continue
		}
		s.deleteStoredText(ctx, doc)
		removed++
	}
	return removed, errors.Join(errs...)
}

// reconcileProjectMirrors removes mirrors whose project document no longer
// exists. It covers the case the periodic mirror pass cannot see: a document
// deleted while its base's mirror was switched off, or a mirror left by a base
// that no longer mirrors anything.
func (s *Service) reconcileProjectMirrors(ctx context.Context, run *knowledgedom.ReconcileRun) error {
	docs, err := s.repo.ListDocumentsByType(ctx, knowledgedom.SourceProjectDoc)
	if err != nil {
		return err
	}
	type baseMirrors struct {
		docs []*knowledgedom.Document
	}
	byBase := make(map[uuid.UUID]*baseMirrors)
	for _, doc := range docs {
		b, ok := byBase[doc.KBID]
		if !ok {
			b = &baseMirrors{}
			byBase[doc.KBID] = b
		}
		b.docs = append(b.docs, doc)
	}

	var errs []error
	for kbID, b := range byBase {
		kb, err := s.repo.GetKnowledgeBase(ctx, kbID)
		if err != nil {
			if errors.Is(err, knowledgedom.ErrNotFound) {
				continue // the base is gone; its documents went with it
			}
			errs = append(errs, err)
			continue
		}
		var live map[uuid.UUID]struct{}
		if kb.ProjectID != nil {
			projectDocs, err := s.docSource.ListProjectDocuments(ctx, *kb.ProjectID)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			live = make(map[uuid.UUID]struct{}, len(projectDocs))
			for _, pd := range projectDocs {
				live[pd.ID] = struct{}{}
			}
		}
		// A base with no project keeps no project mirrors: every one of them
		// is an orphan, which the loop below finds through the empty map.
		for _, doc := range b.docs {
			if doc.SourceRef == nil {
				continue
			}
			ref, err := uuid.Parse(*doc.SourceRef)
			if err == nil {
				if _, ok := live[ref]; ok {
					continue
				}
			}
			if err := s.repo.DeleteDocumentBySource(ctx, kbID, knowledgedom.SourceProjectDoc, *doc.SourceRef); err != nil {
				if !errors.Is(err, knowledgedom.ErrNotFound) {
					errs = append(errs, err)
				}
				continue
			}
			s.deleteStoredText(ctx, doc)
			run.OrphanDocuments++
			run.Detail.DocumentIDs = append(run.Detail.DocumentIDs, doc.ID)
		}
	}
	return errors.Join(errs...)
}

// deleteStoredText removes the stored copy of a mirrored source. It is best
// effort, like DeleteDocument's: an orphaned object is a harmless leak, while
// failing the pass over it would hide the rows the pass did remove.
func (s *Service) deleteStoredText(ctx context.Context, doc *knowledgedom.Document) {
	if doc.StorageKey == "" || s.store == nil {
		return
	}
	_ = s.store.DeleteObject(ctx, s.bucket, doc.StorageKey)
}
