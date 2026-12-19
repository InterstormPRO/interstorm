package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
)

// ---------------------------------------------------------------------------
// Site AI documents (migration 000146 — the materials the site's AI editing
// receives as conversation attachments)
// ---------------------------------------------------------------------------

// fakeSiteAIDocSvc implements the ai-documents routes' methods; embedding
// sitedom.Service keeps the rest of the interface satisfied.
type fakeSiteAIDocSvc struct {
	sitedom.Service
	list   func(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteAIDocument, error)
	store  func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.StoreSiteDocumentInput) (*sitedom.SiteAIDocument, error)
	get    func(ctx context.Context, projectID, siteID, documentID uuid.UUID) (*sitedom.SiteAIDocument, error)
	getAll func(ctx context.Context, projectID, siteID, documentID uuid.UUID) ([]byte, string, error)
	del    func(ctx context.Context, projectID, siteID, documentID uuid.UUID) error
	attach func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.AttachSiteDocumentInput) (uuid.UUID, error)

	lastStoreIn  sitedom.StoreSiteDocumentInput
	lastAttachIn sitedom.AttachSiteDocumentInput
	lastSite     uuid.UUID
	lastLimit    int
	lastOffset   int
}

func (f *fakeSiteAIDocSvc) ListSiteAIDocuments(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteAIDocument, error) {
	f.lastSite, f.lastLimit, f.lastOffset = siteID, limit, offset
	if f.list != nil {
		return f.list(ctx, projectID, siteID, limit, offset)
	}
	return nil, sitedom.ErrSiteNotFound
}

func (f *fakeSiteAIDocSvc) StoreSiteDocument(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.StoreSiteDocumentInput) (*sitedom.SiteAIDocument, error) {
	f.lastStoreIn = in
	if f.store != nil {
		return f.store(ctx, projectID, siteID, in)
	}
	return nil, sitedom.ErrSiteNotFound
}

func (f *fakeSiteAIDocSvc) GetSiteAIDocument(ctx context.Context, projectID, siteID, documentID uuid.UUID) (*sitedom.SiteAIDocument, error) {
	if f.get != nil {
		return f.get(ctx, projectID, siteID, documentID)
	}
	return nil, sitedom.ErrSiteAIDocumentNotFound
}

func (f *fakeSiteAIDocSvc) GetSiteAIDocumentContent(ctx context.Context, projectID, siteID, documentID uuid.UUID) ([]byte, string, error) {
	if f.getAll != nil {
		return f.getAll(ctx, projectID, siteID, documentID)
	}
	return nil, "", sitedom.ErrSiteAIDocumentNotFound
}

func (f *fakeSiteAIDocSvc) DeleteSiteAIDocument(ctx context.Context, projectID, siteID, documentID uuid.UUID) error {
	if f.del != nil {
		return f.del(ctx, projectID, siteID, documentID)
	}
	return sitedom.ErrSiteAIDocumentNotFound
}

func (f *fakeSiteAIDocSvc) AttachSiteDocument(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.AttachSiteDocumentInput) (uuid.UUID, error) {
	f.lastAttachIn = in
	if f.attach != nil {
		return f.attach(ctx, projectID, siteID, in)
	}
	return uuid.Nil, sitedom.ErrSiteAIDocumentNotFound
}

func newSiteAIDocRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Get("/projects/{projectId}/sites/{siteId}/ai-documents", h.ListSiteAIDocuments)
	r.Post("/projects/{projectId}/sites/{siteId}/ai-documents", h.UploadSiteAIDocument)
	r.Get("/projects/{projectId}/sites/{siteId}/ai-documents/{docId}", h.GetSiteAIDocument)
	r.Get("/projects/{projectId}/sites/{siteId}/ai-documents/{docId}/content", h.GetSiteAIDocumentContent)
	r.Delete("/projects/{projectId}/sites/{siteId}/ai-documents/{docId}", h.DeleteSiteAIDocument)
	r.Post("/projects/{projectId}/sites/{siteId}/ai-documents/{docId}/attach", h.AttachSiteDocument)
	return r
}

func aiDocRow(siteID uuid.UUID, status string) *sitedom.SiteAIDocument {
	text := "the contract's first clause"
	return &sitedom.SiteAIDocument{
		ID: uuid.New(), SiteID: siteID, Name: "guide.pdf", ContentType: "application/pdf",
		SizeBytes: 1234, StorageKey: "sites/" + siteID.String() + "/ai-documents/x/guide.pdf",
		ExtractStatus: status, ExtractedText: &text,
	}
}

// multipartBody builds a single-"file" multipart request the way the browser
// form sends it, returning the body and the content type the request must
// carry. The part carries its own Content-Type — CreateFormFile would mark
// it application/octet-stream and the handler would forward the wrong MIME.
func multipartBody(t *testing.T, fileName, contentType, content string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf("form-data; name=\"file\"; filename=%q", fileName))
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	part, err := mw.CreatePart(header)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return &buf, "multipart/form-data; boundary=" + mw.Boundary()
}

func doMultipart(t *testing.T, engine http.Handler, method, path string, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, body)
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func TestListSiteAIDocuments_Paginates(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteAIDocSvc{
		list: func(_ context.Context, _, _ uuid.UUID, _, _ int) ([]*sitedom.SiteAIDocument, error) {
			return []*sitedom.SiteAIDocument{aiDocRow(siteID, sitedom.ExtractStatusExtracted)}, nil
		},
	}
	r := newSiteAIDocRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/ai-documents?page_size=5&page=2", projectID, siteID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastSite != siteID || svc.lastLimit != 5 || svc.lastOffset != 5 {
		t.Fatalf("paging = site %s limit %d offset %d", svc.lastSite, svc.lastLimit, svc.lastOffset)
	}
	var env struct {
		Data struct {
			Items    []dto.SiteAIDocumentResponse `json:"items"`
			PageSize int                          `json:"page_size"`
			Page     int                          `json:"page"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if len(env.Data.Items) != 1 || env.Data.Items[0].Name != "guide.pdf" || env.Data.Items[0].ExtractStatus != sitedom.ExtractStatusExtracted {
		t.Fatalf("items = %+v", env.Data.Items)
	}
	// The storage key never travels to the panel.
	if _, ok := marshalKeys(t, env.Data.Items[0])["storage_key"]; ok {
		t.Fatal("the storage key leaked into the response")
	}
}

// marshalKeys returns the JSON keys an object carries — the leak guard above.
func marshalKeys(t *testing.T, v any) map[string]json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		t.Fatalf("unmarshal keys: %v", err)
	}
	return keys
}

func TestUploadSiteAIDocument_Multipart(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteAIDocSvc{
		store: func(_ context.Context, _, sid uuid.UUID, in sitedom.StoreSiteDocumentInput) (*sitedom.SiteAIDocument, error) {
			row := aiDocRow(sid, sitedom.ExtractStatusExtracted)
			row.Name = in.Name
			return row, nil
		},
	}
	r := newSiteAIDocRouter(svc)

	body, contentType := multipartBody(t, "guide.pdf", "application/pdf", "%PDF-1.4 fake")
	w := doMultipart(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/ai-documents", projectID, siteID),
		body, contentType)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastStoreIn.Name != "guide.pdf" || string(svc.lastStoreIn.Content) != "%PDF-1.4 fake" || svc.lastStoreIn.ContentType != "application/pdf" {
		t.Fatalf("input not forwarded: %+v", svc.lastStoreIn)
	}
	if svc.lastStoreIn.CreatedBy == nil {
		t.Fatal("the upload must record who made it")
	}
	var env struct {
		Data dto.SiteAIDocumentResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.Name != "guide.pdf" || env.Data.SiteID != siteID {
		t.Fatalf("payload = %+v", env.Data)
	}
}

func TestUploadSiteAIDocument_MissingField(t *testing.T) {
	svc := &fakeSiteAIDocSvc{}
	r := newSiteAIDocRouter(svc)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("note", "no file here"); err != nil {
		t.Fatalf("write field: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	w := doMultipart(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/ai-documents", uuid.New(), uuid.New()),
		&buf, "multipart/form-data; boundary="+mw.Boundary())
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestUploadSiteAIDocument_MapsPolicyErrors(t *testing.T) {
	cases := []struct {
		err  error
		want int
		code string
	}{
		{sitedom.ErrSiteAIDocumentInvalid, http.StatusBadRequest, "SITE_AI_DOCUMENT_INVALID"},
		{sitedom.ErrSiteAIDocumentTooLarge, http.StatusBadRequest, "SITE_AI_DOCUMENT_TOO_LARGE"},
		{sitedom.ErrSiteAIDocumentLimitReached, http.StatusConflict, "SITE_AI_DOCUMENT_LIMIT_REACHED"},
		{sitedom.ErrSiteAIDocumentStoreUnavailable, http.StatusServiceUnavailable, "SITE_AI_DOCUMENT_STORE_UNAVAILABLE"},
	}
	for _, c := range cases {
		svc := &fakeSiteAIDocSvc{store: func(context.Context, uuid.UUID, uuid.UUID, sitedom.StoreSiteDocumentInput) (*sitedom.SiteAIDocument, error) {
			return nil, c.err
		}}
		r := newSiteAIDocRouter(svc)

		body, contentType := multipartBody(t, "virus.exe", "application/octet-stream", "MZ")
		w := doMultipart(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/ai-documents", uuid.New(), uuid.New()),
			body, contentType)
		if w.Code != c.want {
			t.Errorf("%v: expected %d, got %d: %s", c.err, c.want, w.Code, w.Body.String())
			continue
		}
		if got := errorCode(t, w); got != c.code {
			t.Errorf("%v: unexpected error_code %s, want %s", c.err, got, c.code)
		}
	}
}

// The metadata view carries the extracted text, capped at 200 KB on a rune
// boundary — a preview, not the document.
func TestGetSiteAIDocument_TrimsPreview(t *testing.T) {
	projectID, siteID, docID := uuid.New(), uuid.New(), uuid.New()
	big := strings.Repeat("a", 250<<10)
	svc := &fakeSiteAIDocSvc{
		get: func(_ context.Context, _, _, id uuid.UUID) (*sitedom.SiteAIDocument, error) {
			if id != docID {
				return nil, sitedom.ErrSiteAIDocumentNotFound
			}
			row := aiDocRow(siteID, sitedom.ExtractStatusExtracted)
			row.ExtractedText = &big
			return row, nil
		},
	}
	r := newSiteAIDocRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/ai-documents/%s", projectID, siteID, docID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteAIDocumentResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.ExtractedText == nil || len(*env.Data.ExtractedText) != 200<<10 {
		t.Fatalf("extracted_text length = %d, want %d", len(*env.Data.ExtractedText), 200<<10)
	}
}

func TestGetSiteAIDocumentContent_RawBytes(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	docID := uuid.New()
	svc := &fakeSiteAIDocSvc{
		get: func(_ context.Context, _, _, id uuid.UUID) (*sitedom.SiteAIDocument, error) {
			if id != docID {
				return nil, sitedom.ErrSiteAIDocumentNotFound
			}
			return aiDocRow(siteID, sitedom.ExtractStatusExtracted), nil
		},
		getAll: func(_ context.Context, _, _, id uuid.UUID) ([]byte, string, error) {
			if id != docID {
				return nil, "", sitedom.ErrSiteAIDocumentNotFound
			}
			return []byte("%PDF-1.4 bytes"), "application/pdf", nil
		},
	}
	r := newSiteAIDocRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/ai-documents/%s/content", projectID, siteID, docID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("Content-Type = %q", got)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q, want a forced download", cd)
	}
	if w.Body.String() != "%PDF-1.4 bytes" {
		t.Fatalf("body = %q", w.Body.String())
	}
}

func TestDeleteSiteAIDocument_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	docID := uuid.New()
	deleted := false
	svc := &fakeSiteAIDocSvc{del: func(_ context.Context, _, _, id uuid.UUID) error {
		if id != docID {
			return sitedom.ErrSiteAIDocumentNotFound
		}
		deleted = true
		return nil
	}}
	r := newSiteAIDocRouter(svc)

	w := do(t, r, http.MethodDelete, fmt.Sprintf("/projects/%s/sites/%s/ai-documents/%s", projectID, siteID, docID), nil)
	if w.Code != http.StatusOK || !deleted {
		t.Fatalf("expected 200 + service call, got %d (deleted=%v): %s", w.Code, deleted, w.Body.String())
	}

	missing := do(t, r, http.MethodDelete, fmt.Sprintf("/projects/%s/sites/%s/ai-documents/%s", projectID, siteID, uuid.New()), nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", missing.Code)
	}
	if code := errorCode(t, missing); code != "SITE_AI_DOCUMENT_NOT_FOUND" {
		t.Fatalf("unexpected error_code %s", code)
	}
}

func TestAttachSiteDocument_Success(t *testing.T) {
	projectID, siteID, docID, convID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	attachmentID := uuid.New()
	svc := &fakeSiteAIDocSvc{
		attach: func(_ context.Context, _, sid uuid.UUID, in sitedom.AttachSiteDocumentInput) (uuid.UUID, error) {
			if in.DocumentID != docID || in.ConversationID != convID || sid != siteID {
				t.Errorf("input = %+v on site %s", in, sid)
			}
			return attachmentID, nil
		},
	}
	r := newSiteAIDocRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/ai-documents/%s/attach", projectID, siteID, docID),
		jsonBody(t, map[string]any{"conversation_id": convID}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if got := fmt.Sprint(env.Data["attachment_id"]); got != attachmentID.String() {
		t.Fatalf("attachment_id = %v, want %s", env.Data["attachment_id"], attachmentID)
	}
	if svc.lastAttachIn.CreatedBy == nil {
		t.Fatal("the attach must record who asked for it")
	}
}

func TestAttachSiteDocument_RejectsBadBody(t *testing.T) {
	svc := &fakeSiteAIDocSvc{}
	r := newSiteAIDocRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/ai-documents/%s/attach", uuid.New(), uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastAttachIn.ConversationID != uuid.Nil {
		t.Fatal("a body without a conversation must not reach the service")
	}
}
