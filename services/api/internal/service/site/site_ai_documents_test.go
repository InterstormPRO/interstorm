package sitesvc

// The AI-materials ledger's service half (migration 000146): the upload
// policy (whitelist, size, per-site cap), the object store under the site's
// own prefix, the synchronous extraction whose failure is a status rather than
// a rejected upload, and the conversation attach that copies the bytes through
// the attachment service.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// -------------------------------------------------------------------------
// Fakes
// -------------------------------------------------------------------------

// fakeDocRepo is the documents ledger: fakeSiteRepo plus the map the AI
// methods read and write — the base fake's inert stubs would never show a
// stored document.
type fakeDocRepo struct {
	*fakeSiteRepo
	docs map[uuid.UUID]*sitedom.SiteAIDocument
}

func newFakeDocRepo() *fakeDocRepo {
	return &fakeDocRepo{fakeSiteRepo: newFakeSiteRepo(), docs: map[uuid.UUID]*sitedom.SiteAIDocument{}}
}

func (f *fakeDocRepo) ListSiteAIDocuments(_ context.Context, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteAIDocument, error) {
	var out []*sitedom.SiteAIDocument
	for _, d := range f.docs {
		if d.SiteID == siteID {
			out = append(out, d)
		}
	}
	if offset >= len(out) {
		return nil, nil
	}
	out = out[offset:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeDocRepo) CountSiteAIDocuments(_ context.Context, siteID uuid.UUID) (int64, error) {
	var n int64
	for _, d := range f.docs {
		if d.SiteID == siteID {
			n++
		}
	}
	return n, nil
}

func (f *fakeDocRepo) FindSiteAIDocumentByID(_ context.Context, siteID, id uuid.UUID) (*sitedom.SiteAIDocument, error) {
	d, ok := f.docs[id]
	if !ok || d.SiteID != siteID {
		return nil, sitedom.ErrSiteAIDocumentNotFound
	}
	return d, nil
}

func (f *fakeDocRepo) CreateSiteAIDocument(_ context.Context, d *sitedom.SiteAIDocument) error {
	f.docs[d.ID] = d
	return nil
}

func (f *fakeDocRepo) UpdateSiteAIDocument(_ context.Context, d *sitedom.SiteAIDocument) error {
	f.docs[d.ID] = d
	return nil
}

func (f *fakeDocRepo) DeleteSiteAIDocument(_ context.Context, _, id uuid.UUID) error {
	delete(f.docs, id)
	return nil
}

// fakeDocExtractor answers whatever status the test wants the extractor to
// report.
type fakeDocExtractor struct {
	text   string
	status attachmentdom.ExtractStatus
}

func (f *fakeDocExtractor) Extract(context.Context, string, string, []byte) (string, attachmentdom.ExtractStatus) {
	return f.text, f.status
}

// fakeDocAttacher records the attach request and mints an attachment id.
type fakeDocAttacher struct {
	last attachmentdom.AttachConversationFileInput
	id   uuid.UUID
}

func (f *fakeDocAttacher) AttachConversationFile(_ context.Context, in attachmentdom.AttachConversationFileInput) (*attachmentdom.ConversationAttachment, error) {
	f.last = in
	return &attachmentdom.ConversationAttachment{ID: f.id}, nil
}

// docService wires a ready site, the documents ledger, the object store and
// the extractor together.
func docService(t *testing.T, extractor siteDocumentExtractor) (*Service, *fakeDocRepo, *fakeSiteStore, *sitedom.Site) {
	t.Helper()
	repo := newFakeDocRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Status: sitedom.StatusReady}
	repo.sites[site.ID] = site
	store := newFakeSiteStore()
	svc := New(repo, nil).WithSiteFiles(store, "site-files")
	if extractor != nil {
		svc = svc.WithSiteDocuments(extractor, nil)
	}
	return svc, repo, store, site
}

// -------------------------------------------------------------------------
// StoreSiteDocument
// -------------------------------------------------------------------------

func TestStoreSiteDocumentTextFile(t *testing.T) {
	svc, repo, store, site := docService(t, &fakeDocExtractor{text: "brief text", status: attachmentdom.ExtractReady})
	creator := uuid.New()

	doc, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
		Name: "brief.txt", ContentType: "text/plain", Content: []byte("hello"), CreatedBy: &creator,
	})
	if err != nil {
		t.Fatalf("StoreSiteDocument: %v", err)
	}
	if doc.ExtractStatus != sitedom.ExtractStatusExtracted || doc.ExtractedText == nil || *doc.ExtractedText != "brief text" {
		t.Errorf("extraction = %q / %v, want extracted with the text", doc.ExtractStatus, doc.ExtractedText)
	}
	wantKey := "sites/" + site.ID.String() + "/ai-documents/" + doc.ID.String() + "/brief.txt"
	if doc.StorageKey != wantKey {
		t.Errorf("key = %q, want %q", doc.StorageKey, wantKey)
	}
	obj, ok := store.objs[wantKey]
	if !ok || string(obj.data) != "hello" || obj.contentType != "text/plain" {
		t.Fatalf("stored object = %+v, want hello / text/plain", obj)
	}
	if repo.docs[doc.ID] == nil {
		t.Fatal("the row never landed in the ledger")
	}
	if doc.CreatedBy == nil || *doc.CreatedBy != creator {
		t.Errorf("creator = %v, want %v", doc.CreatedBy, creator)
	}
}

func TestStoreSiteDocumentExtractionStates(t *testing.T) {
	cases := []struct {
		name      string
		ext       string
		status    attachmentdom.ExtractStatus
		wantState string
	}{
		{"image is skipped", ".png", attachmentdom.ExtractSkipped, sitedom.ExtractStatusSkipped},
		{"a refusal is a status, not a rejected upload", ".pdf", attachmentdom.ExtractFailed, sitedom.ExtractStatusFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, store, site := docService(t, &fakeDocExtractor{text: "ignored", status: tc.status})
			doc, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
				Name: "file" + tc.ext, Content: []byte("bytes"),
			})
			if err != nil {
				t.Fatalf("StoreSiteDocument: %v", err)
			}
			if doc.ExtractStatus != tc.wantState {
				t.Errorf("status = %q, want %q", doc.ExtractStatus, tc.wantState)
			}
			if len(store.objs) != 1 {
				t.Errorf("%d object(s) stored, want the bytes kept regardless", len(store.objs))
			}
			if tc.wantState == sitedom.ExtractStatusFailed && (doc.ExtractError == nil || !strings.Contains(*doc.ExtractError, "failed")) {
				t.Errorf("extract error = %v, want the extractor's report", doc.ExtractError)
			}
		})
	}

	// No extractor wired at all: every document lands 'skipped'.
	svc, _, _, site := docService(t, nil)
	doc, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
		Name: "notes.md", Content: []byte("# hi"),
	})
	if err != nil {
		t.Fatalf("StoreSiteDocument: %v", err)
	}
	if doc.ExtractStatus != sitedom.ExtractStatusSkipped || doc.ExtractedText != nil {
		t.Errorf("unwired = %q / %v, want skipped", doc.ExtractStatus, doc.ExtractedText)
	}
}

func TestStoreSiteDocumentRejectsPolicy(t *testing.T) {
	svc, _, store, site := docService(t, nil)
	cases := []struct {
		name string
		in   sitedom.StoreSiteDocumentInput
		want error
	}{
		{"not a material", sitedom.StoreSiteDocumentInput{Name: "app.exe", Content: []byte("x")}, sitedom.ErrSiteAIDocumentInvalid},
		{"empty content", sitedom.StoreSiteDocumentInput{Name: "brief.txt", Content: nil}, sitedom.ErrSiteAIDocumentInvalid},
		{"traversal", sitedom.StoreSiteDocumentInput{Name: "../brief.txt", Content: []byte("x")}, sitedom.ErrSiteAIDocumentInvalid},
		{"oversized", sitedom.StoreSiteDocumentInput{Name: "big.pdf", Content: make([]byte, maxSiteDocumentBytes+1)}, sitedom.ErrSiteAIDocumentTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, tc.in)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if len(store.objs) != 0 || len(svc.repo.(*fakeDocRepo).docs) != 0 {
		t.Error("a rejected upload left state behind")
	}
}

func TestStoreSiteDocumentWithoutStore(t *testing.T) {
	repo := newFakeDocRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Status: sitedom.StatusReady}
	repo.sites[site.ID] = site
	svc := New(repo, nil)

	_, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
		Name: "brief.txt", Content: []byte("hi"),
	})
	if !errors.Is(err, sitedom.ErrSiteAIDocumentStoreUnavailable) {
		t.Fatalf("err = %v, want ErrSiteAIDocumentStoreUnavailable", err)
	}
}

func TestStoreSiteDocumentEnforcesThePerSiteCap(t *testing.T) {
	svc, _, _, site := docService(t, nil)
	for i := 0; i < maxSiteAIDocuments; i++ {
		if _, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
			Name: "doc" + uuid.NewString()[:8] + ".txt", Content: []byte("x"),
		}); err != nil {
			t.Fatalf("document %d: %v", i, err)
		}
	}
	_, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
		Name: "one-too-many.txt", Content: []byte("x"),
	})
	if !errors.Is(err, sitedom.ErrSiteAIDocumentLimitReached) {
		t.Fatalf("err = %v, want ErrSiteAIDocumentLimitReached", err)
	}
}

// -------------------------------------------------------------------------
// Read, delete, list
// -------------------------------------------------------------------------

func TestSiteAIDocumentContentRoundtrip(t *testing.T) {
	svc, _, _, site := docService(t, nil)
	doc, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
		Name: "spec.pdf", ContentType: "application/pdf", Content: []byte("%PDF-1.4"),
	})
	if err != nil {
		t.Fatalf("StoreSiteDocument: %v", err)
	}
	data, contentType, err := svc.GetSiteAIDocumentContent(context.Background(), site.ProjectID, site.ID, doc.ID)
	if err != nil {
		t.Fatalf("GetSiteAIDocumentContent: %v", err)
	}
	if string(data) != "%PDF-1.4" || contentType != "application/pdf" {
		t.Errorf("content = %q / %q, want the stored bytes and mime", data, contentType)
	}
	meta, err := svc.GetSiteAIDocument(context.Background(), site.ProjectID, site.ID, doc.ID)
	if err != nil || meta.ID != doc.ID {
		t.Fatalf("GetSiteAIDocument = %v / %v", meta, err)
	}
}

func TestDeleteSiteAIDocumentDropsRowAndObject(t *testing.T) {
	svc, repo, store, site := docService(t, nil)
	doc, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
		Name: "old.txt", Content: []byte("x"),
	})
	if err != nil {
		t.Fatalf("StoreSiteDocument: %v", err)
	}
	if err := svc.DeleteSiteAIDocument(context.Background(), site.ProjectID, site.ID, doc.ID); err != nil {
		t.Fatalf("DeleteSiteAIDocument: %v", err)
	}
	if _, ok := repo.docs[doc.ID]; ok {
		t.Error("the row survived the delete")
	}
	if len(store.objs) != 0 {
		t.Errorf("%d object(s) survived the delete", len(store.objs))
	}
	if err := svc.DeleteSiteAIDocument(context.Background(), site.ProjectID, site.ID, doc.ID); !errors.Is(err, sitedom.ErrSiteAIDocumentNotFound) {
		t.Errorf("second delete err = %v, want ErrSiteAIDocumentNotFound", err)
	}
}

func TestListSiteAIDocumentsPages(t *testing.T) {
	svc, _, _, site := docService(t, nil)
	for i := 0; i < 5; i++ {
		if _, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
			Name: "doc" + uuid.NewString()[:8] + ".txt", Content: []byte("x"),
		}); err != nil {
			t.Fatalf("document %d: %v", i, err)
		}
	}
	page, err := svc.ListSiteAIDocuments(context.Background(), site.ProjectID, site.ID, 2, 0)
	if err != nil {
		t.Fatalf("ListSiteAIDocuments: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("page = %d documents, want 2", len(page))
	}
	if _, err := svc.ListSiteAIDocuments(context.Background(), site.ProjectID, uuid.New(), 2, 0); !errors.Is(err, sitedom.ErrSiteNotFound) {
		t.Errorf("other project err = %v, want ErrSiteNotFound", err)
	}
}

// -------------------------------------------------------------------------
// The conversation attach
// -------------------------------------------------------------------------

func TestAttachSiteDocumentCopiesThroughTheAttacher(t *testing.T) {
	svc, _, _, site := docService(t, nil)
	doc, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
		Name: "brief.pdf", ContentType: "application/pdf", Content: []byte("%PDF-1.4"),
	})
	if err != nil {
		t.Fatalf("StoreSiteDocument: %v", err)
	}
	attacher := &fakeDocAttacher{id: uuid.New()}
	svc = svc.WithSiteDocuments(nil, attacher)
	creator := uuid.New()

	attID, err := svc.AttachSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.AttachSiteDocumentInput{
		DocumentID: doc.ID, ConversationID: uuid.New(), CreatedBy: &creator,
	})
	if err != nil {
		t.Fatalf("AttachSiteDocument: %v", err)
	}
	if attID != attacher.id {
		t.Errorf("attachment id = %v, want %v", attID, attacher.id)
	}
	if attacher.last.FileName != "brief.pdf" || attacher.last.ContentType != "application/pdf" || string(attacher.last.Data) != "%PDF-1.4" {
		t.Errorf("attach = %q / %q / %q, want the document's own shape", attacher.last.FileName, attacher.last.ContentType, attacher.last.Data)
	}
	if !attacher.last.ActorIsHuman {
		t.Error("a browser upload must be marked human")
	}
	if attacher.last.CreatedBy == nil || *attacher.last.CreatedBy != creator {
		t.Errorf("creator = %v, want %v", attacher.last.CreatedBy, creator)
	}
}

func TestAttachSiteDocumentWithoutAttacher(t *testing.T) {
	svc, _, _, site := docService(t, nil)
	doc, err := svc.StoreSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.StoreSiteDocumentInput{
		Name: "brief.txt", Content: []byte("x"),
	})
	if err != nil {
		t.Fatalf("StoreSiteDocument: %v", err)
	}
	_, err = svc.AttachSiteDocument(context.Background(), site.ProjectID, site.ID, sitedom.AttachSiteDocumentInput{
		DocumentID: doc.ID, ConversationID: uuid.New(),
	})
	if !errors.Is(err, sitedom.ErrSiteAIDocumentStoreUnavailable) {
		t.Fatalf("err = %v, want ErrSiteAIDocumentStoreUnavailable", err)
	}
}
