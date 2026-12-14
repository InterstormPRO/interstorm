package handler_test

// Tests for the human upload/delete routes in conversation_attachment_handler.go.
// What is worth pinning here is not the multipart plumbing but the three things
// the browser depends on: the service is told the caller is a person (which is
// what switches the workspace policy and the text extraction on), the author id
// travels with the request, and a refused upload arrives as a code the UI can
// branch on rather than a 500.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
	httpmw "github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// uploadConversationSvc records what the handler handed the attachment service
// and can be told to refuse, so the error mapping is testable end to end.
type uploadConversationSvc struct {
	*fakeAttachmentSvc

	attachIn   attachmentdom.AttachConversationFileInput
	attachRuns int
	attachErr  error

	deleteConvID, deleteAttID, deleteActor uuid.UUID
	deleteRuns                             int
	deleteErr                              error

	initiateIn   attachmentdom.InitiateConversationUploadInput
	initiateRuns int
	initiateErr  error

	completeIn   attachmentdom.CompleteConversationUploadInput
	completeRuns int
	completeErr  error

	readForAgent []uuid.UUID
	readErr      error

	openRuns int
	openFor  []uuid.UUID
	openData []byte
	openErr  error
}

func (s *uploadConversationSvc) AttachConversationFile(_ context.Context, in attachmentdom.AttachConversationFileInput) (*attachmentdom.ConversationAttachment, error) {
	s.attachRuns++
	s.attachIn = in
	if s.attachErr != nil {
		return nil, s.attachErr
	}
	fileID := uuid.New()
	attID := uuid.New()
	return &attachmentdom.ConversationAttachment{
		ID:             attID,
		ConversationID: in.ConversationID,
		FileID:         fileID,
		CreatedBy:      in.CreatedBy,
		File: &attachmentdom.File{
			ID:          fileID,
			FileName:    in.FileName,
			ContentType: in.ContentType,
			FileSize:    int64(len(in.Data)),
		},
		ExtractStatus: attachmentdom.ExtractReady,
		ExtractText:   "extracted",
	}, nil
}

func (s *uploadConversationSvc) DeleteConversationAttachment(_ context.Context, conversationID, attachmentID, actorID uuid.UUID) error {
	s.deleteRuns++
	s.deleteConvID, s.deleteAttID, s.deleteActor = conversationID, attachmentID, actorID
	return s.deleteErr
}

// The direct path's two calls, recorded the same way: what the handler passes is
// the account, and the session/attachment it returns is what the browser gets.
func (s *uploadConversationSvc) InitiateConversationUpload(_ context.Context, in attachmentdom.InitiateConversationUploadInput) (*attachmentdom.UploadSession, error) {
	s.initiateRuns++
	s.initiateIn = in
	if s.initiateErr != nil {
		return nil, s.initiateErr
	}
	return &attachmentdom.UploadSession{
		FileID:      uuid.New(),
		IsMultipart: in.FileSize >= 5*1024*1024,
		UploadURL:   "https://storage.example/single",
	}, nil
}

func (s *uploadConversationSvc) CompleteConversationUpload(_ context.Context, in attachmentdom.CompleteConversationUploadInput) (*attachmentdom.ConversationAttachment, error) {
	s.completeRuns++
	s.completeIn = in
	if s.completeErr != nil {
		return nil, s.completeErr
	}
	fileID := in.FileID
	attID := uuid.New()
	return &attachmentdom.ConversationAttachment{
		ID:             attID,
		ConversationID: in.ConversationID,
		FileID:         fileID,
		CreatedBy:      &in.CreatedBy,
		File:           &attachmentdom.File{ID: fileID, FileName: "big.pdf", FileSize: 12 * 1024 * 1024},
		ExtractStatus:  attachmentdom.ExtractTooLarge,
	}, nil
}

// ReadConversationAttachment answers with a fixed body so the runner's byte read
// can be asserted on. readErr stands in for a file above the inline ceiling —
// the service refuses to buffer it and the handler is expected to stream.
func (s *uploadConversationSvc) ReadConversationAttachment(_ context.Context, conversationID, attachmentID uuid.UUID) ([]byte, string, string, error) {
	s.readForAgent = append(s.readForAgent, attachmentID)
	if s.readErr != nil {
		return nil, "", "", s.readErr
	}
	return []byte("sandbox bytes"), "notes.txt", "text/plain", nil
}

// OpenConversationAttachment is the streaming fallback's double: the body it
// returns must arrive whole, with the stored size as Content-Length.
func (s *uploadConversationSvc) OpenConversationAttachment(_ context.Context, conversationID, attachmentID uuid.UUID) (io.ReadCloser, string, string, int64, error) {
	s.openRuns++
	s.openFor = append(s.openFor, attachmentID)
	if s.openErr != nil {
		return nil, "", "", 0, s.openErr
	}
	body := s.openData
	if body == nil {
		body = []byte("sandbox bytes")
	}
	return io.NopCloser(bytes.NewReader(body)), "big.pdf", "application/pdf", int64(len(body)), nil
}

var _ attachmentdom.Service = (*uploadConversationSvc)(nil)

// newUploadAttachmentRouter serves the four human routes over one handler: the
// project pair (member identity) and the workspace-dialog pair (account
// identity), plus the agent's byte read.
func newUploadAttachmentRouter(svc agentdom.Service, attSvc attachmentdom.Service, accountID, memberID uuid.UUID, agentID uuid.UUID) chi.Router {
	h := handler.NewConversationHandler(svc).
		WithAttachmentService(attSvc).
		WithMemberRepo(&fakeMemberRepo{
			findMember: func(_ context.Context, _, _ uuid.UUID) (*projectdom.ProjectMember, error) {
				return &projectdom.ProjectMember{ID: memberID}, nil
			},
		})
	r := chi.NewRouter()
	r.Use(claimsMiddleware(accountID.String()))
	r.Route("/projects/{projectId}/conversations/{conversationId}/attachments", func(r chi.Router) {
		r.Post("/", h.UploadConversationAttachment)
		r.Post("/initiate-upload", h.InitiateConversationAttachmentUpload)
		r.Post("/complete-upload", h.CompleteConversationAttachmentUpload)
		r.Delete("/{attachmentId}", h.DeleteConversationAttachment)
	})
	r.Route("/agents/conversations/{conversationId}/attachments", func(r chi.Router) {
		r.Post("/", h.UploadGlobalConversationAttachment)
		r.Post("/initiate-upload", h.InitiateGlobalConversationAttachmentUpload)
		r.Post("/complete-upload", h.CompleteGlobalConversationAttachmentUpload)
		r.Delete("/{attachmentId}", h.DeleteGlobalConversationAttachment)
	})
	r.With(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(httpmw.WithAgentID(r.Context(), agentID)))
		})
	}).Get("/agents/me/conversations/{conversationId}/attachments/{attachmentId}/content", h.GetConversationAttachmentContentForAgent)
	return r
}

// postAttachment uploads one multipart "file" part to an arbitrary URL, the way
// apps/web's uploadConversationAttachment does.
func postAttachment(t *testing.T, r chi.Router, url, fileName string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, url, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// attachmentError reads the presenter's error envelope.
func attachmentError(t *testing.T, w *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var body struct {
		Error     string `json:"error"`
		ErrorCode string `json:"error_code"`
		Message   string `json:"message"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", w.Body, err)
	}
	return body.ErrorCode, body.Message
}

// postJSON sends the direct path's bodies, which are JSON rather than multipart.
func postJSON(t *testing.T, r chi.Router, url, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, url,
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestUploadConversationAttachmentMarksTheCallerHuman(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	accountID, memberID := uuid.New(), uuid.New()
	att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newUploadAttachmentRouter(&mockAgentSvc{}, att, accountID, memberID, uuid.New())

	w := postAttachment(t, r,
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/attachments",
		"quarterly report.csv", []byte("a,b\n1,2\n"))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body)
	}
	if att.attachRuns != 1 {
		t.Fatalf("service called %d times, want 1", att.attachRuns)
	}
	in := att.attachIn
	// The two facts the whole feature rests on: whose file it is, and that a
	// person (not an agent) sent it.
	if !in.ActorIsHuman {
		t.Fatal("a browser upload must be marked human, or no policy applies to it")
	}
	if in.ConversationID != convID {
		t.Fatalf("ConversationID = %s, want %s", in.ConversationID, convID)
	}
	// created_by references accounts(id), so the author must be the account and
	// never the project_members row the dialog was authorized through — the
	// membership id would be an FK violation on the first real upload.
	if in.CreatedBy == nil || *in.CreatedBy != accountID {
		t.Fatalf("CreatedBy = %v, want the caller's account id %s (not the membership %s)", in.CreatedBy, accountID, memberID)
	}
	if in.FileName != "quarterly report.csv" {
		t.Fatalf("FileName = %q", in.FileName)
	}
	if len(in.Data) != len("a,b\n1,2\n") {
		t.Fatalf("Data = %q", in.Data)
	}

	var created struct {
		Data struct {
			ID            string `json:"id"`
			FileID        string `json:"file_id"`
			ExtractStatus string `json:"extract_status"`
			File          *struct {
				FileName string `json:"file_name"`
				FileSize int64  `json:"file_size"`
			} `json:"file"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created envelope: %v", err)
	}
	// The same shape the conversation's attachment list already returns, so the
	// staged chip can turn into a stored card without a second request.
	if created.Data.ID == "" || created.Data.FileID == "" || created.Data.File == nil {
		t.Fatalf("created payload = %+v", created)
	}
	if created.Data.File.FileName != "quarterly report.csv" {
		t.Fatalf("file_name = %q", created.Data.File.FileName)
	}
	if created.Data.File.FileSize != int64(len("a,b\n1,2\n")) {
		t.Fatalf("file_size = %d", created.Data.File.FileSize)
	}
	// The composer needs the extraction verdict to know whether the agent can
	// read the file at all.
	if created.Data.ExtractStatus != "ready" {
		t.Fatalf("extract_status = %q, want %q", created.Data.ExtractStatus, "ready")
	}
}

func TestUploadConversationAttachmentRejectsAnIncompleteRequest(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newUploadAttachmentRouter(&mockAgentSvc{}, att, uuid.New(), uuid.New(), uuid.New())

	// A body that is not multipart at all: the request is a client mistake, and
	// nothing may reach storage.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/attachments",
		bytes.NewReader([]byte("not multipart")))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body)
	}
	if att.attachRuns != 0 {
		t.Fatalf("the service ran %d times for a body with no file", att.attachRuns)
	}
}

// The UI branches on these three codes: it offers a smaller file for a size
// refusal, a different explanation for a blocked type, and never suggests the
// user retry a quota refusal. A 500 would hide all of that.
func TestUploadConversationAttachmentMapsRefusals(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()

	cases := []struct {
		name     string
		svcErr   error
		wantCode string
		wantHTTP int
	}{
		{name: "blocked extension", svcErr: attachmentdom.ErrAttachmentTypeBlocked, wantCode: "ATTACHMENT_TYPE_BLOCKED", wantHTTP: http.StatusUnsupportedMediaType},
		{name: "per-file ceiling", svcErr: attachmentdom.ErrAttachmentTooLarge, wantCode: "ATTACHMENT_TOO_LARGE", wantHTTP: http.StatusRequestEntityTooLarge},
		{name: "inline read ceiling", svcErr: attachmentdom.ErrAttachmentContentTooLarge, wantCode: "ATTACHMENT_TOO_LARGE", wantHTTP: http.StatusRequestEntityTooLarge},
		{name: "per-turn quota", svcErr: attachmentdom.ErrAttachmentQuotaExceeded, wantCode: "ATTACHMENT_QUOTA_EXCEEDED", wantHTTP: http.StatusRequestEntityTooLarge},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}, attachErr: tc.svcErr}
			r := newUploadAttachmentRouter(&mockAgentSvc{}, att, uuid.New(), uuid.New(), uuid.New())

			w := postAttachment(t, r,
				"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/attachments",
				"payload.exe", []byte("MZ"))
			if w.Code != tc.wantHTTP {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.wantHTTP, w.Body)
			}
			if code, _ := attachmentError(t, w); code != tc.wantCode {
				t.Fatalf("error_code = %q, want %q", code, tc.wantCode)
			}
		})
	}
}

func TestDeleteConversationAttachmentPassesTheActor(t *testing.T) {
	projectID, convID, attID := uuid.New(), uuid.New(), uuid.New()
	accountID, memberID := uuid.New(), uuid.New()
	att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newUploadAttachmentRouter(&mockAgentSvc{}, att, accountID, memberID, uuid.New())

	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete,
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/attachments/"+attID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body)
	}
	// The same account id the upload stored, or nobody would ever match their own
	// file as the author.
	if att.deleteRuns != 1 || att.deleteConvID != convID || att.deleteAttID != attID || att.deleteActor != accountID {
		t.Fatalf("delete call = (%d, %s, %s, %s)", att.deleteRuns, att.deleteConvID, att.deleteAttID, att.deleteActor)
	}

	// A colleague deleting someone else's file is forbidden, not impossible:
	// the code has to be distinguishable from a plain not-found.
	other := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}, deleteErr: attachmentdom.ErrAttachmentNotAuthor}
	r2 := newUploadAttachmentRouter(&mockAgentSvc{}, other, uuid.New(), memberID, uuid.New())
	w2 := httptest.NewRecorder()
	r2.ServeHTTP(w2, req)
	if w2.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w2.Code, w2.Body)
	}
	if code, _ := attachmentError(t, w2); code != "ATTACHMENT_NOT_AUTHOR" {
		t.Fatalf("error_code = %q, want ATTACHMENT_NOT_AUTHOR", code)
	}
}

func TestUploadGlobalConversationAttachmentStaysWithTheOwner(t *testing.T) {
	convID, accountID := uuid.New(), uuid.New()
	att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	calls := 0
	svc := &mockAgentSvc{
		getGlobalConversation: func(_ context.Context, id, actorAccountID uuid.UUID) (*agentdom.AgentConversation, error) {
			calls++
			if id != convID || actorAccountID != accountID {
				t.Fatalf("ownership check used (%s, %s)", id, actorAccountID)
			}
			return &agentdom.AgentConversation{ID: id, ActorAccountID: &actorAccountID}, nil
		},
	}
	r := newUploadAttachmentRouter(svc, att, accountID, uuid.New(), uuid.New())

	w := postAttachment(t, r, "/agents/conversations/"+convID.String()+"/attachments", "notes.md", []byte("# hi"))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body)
	}
	if calls != 1 {
		t.Fatalf("ownership checked %d times, want 1", calls)
	}
	// There is no member id in a workspace dialog: the account itself owns the
	// file, which is what the author check on delete compares against.
	if att.attachIn.CreatedBy == nil || *att.attachIn.CreatedBy != accountID {
		t.Fatalf("CreatedBy = %v, want the account id %s", att.attachIn.CreatedBy, accountID)
	}
	if !att.attachIn.ActorIsHuman {
		t.Fatal("a browser upload must be marked human here too")
	}
}

func TestGlobalConversationUploadNeverRunsWithoutOwnership(t *testing.T) {
	convID := uuid.New()
	att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	svc := &mockAgentSvc{
		getGlobalConversation: func(_ context.Context, _, _ uuid.UUID) (*agentdom.AgentConversation, error) {
			return nil, agentdom.ErrConversationNotFound
		},
	}
	r := newUploadAttachmentRouter(svc, att, uuid.New(), uuid.New(), uuid.New())

	w := postAttachment(t, r, "/agents/conversations/"+convID.String()+"/attachments", "notes.md", []byte("# hi"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body)
	}
	if att.attachRuns != 0 {
		t.Fatal("a dialog the caller does not own must not gain a file")
	}
}

// A file that arrived through the presigned path is deliberately bigger than the
// inline ceiling, and the promise is that it still reaches the person's disk and
// the sandbox working directory. Answering 413 here is the quiet version of the
// bug: the thread shows the card, the agent never gets the bytes.
func TestConversationAttachmentContentStreamsABigFile(t *testing.T) {
	convID, attID, agentID := uuid.New(), uuid.New(), uuid.New()
	payload := bytes.Repeat([]byte("p"), 11<<20)
	att := &uploadConversationSvc{
		fakeAttachmentSvc: &fakeAttachmentSvc{},
		readErr:           attachmentdom.ErrAttachmentContentTooLarge,
		openData:          payload,
	}
	r := newUploadAttachmentRouter(&mockAgentSvc{}, att, uuid.New(), uuid.New(), agentID)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/agents/me/conversations/"+convID.String()+"/attachments/"+attID.String()+"/content?download=1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body)
	}
	if !bytes.Equal(w.Body.Bytes(), payload) {
		t.Fatalf("body = %d bytes, want the whole %d", w.Body.Len(), len(payload))
	}
	if cl := w.Header().Get("Content-Length"); cl != strconv.Itoa(len(payload)) {
		t.Fatalf("Content-Length = %q, want %d", cl, len(payload))
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q, want a forced download", cd)
	}
	if att.openRuns != 1 || len(att.openFor) != 1 || att.openFor[0] != attID {
		t.Fatalf("opened %d times for %v, want the one named attachment", att.openRuns, att.openFor)
	}
}

// A store that cannot hand the object over must fail as an error, not as an
// empty 200: the runner writes whatever it gets and would leave a zero-byte
// file in .attachments for the agent to trip over.
func TestConversationAttachmentContentReportsAFailedStream(t *testing.T) {
	convID, attID := uuid.New(), uuid.New()
	att := &uploadConversationSvc{
		fakeAttachmentSvc: &fakeAttachmentSvc{},
		readErr:           attachmentdom.ErrAttachmentContentTooLarge,
		openErr:           attachmentdom.ErrFileNotFound,
	}
	r := newUploadAttachmentRouter(&mockAgentSvc{}, att, uuid.New(), uuid.New(), uuid.New())

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/agents/me/conversations/"+convID.String()+"/attachments/"+attID.String()+"/content", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body)
	}
	if w.Body.Len() > 512 {
		t.Fatalf("an error response must not carry the file, got %d bytes", w.Body.Len())
	}
	if !strings.Contains(w.Body.String(), "error") {
		t.Fatalf("body = %s, want an error envelope", w.Body)
	}
}

// The runner reads bytes through this route rather than through the trigger
// payload, so the fail-closed agent binding is the only thing keeping one
// agent out of another conversation's files.
func TestAgentAttachmentContentReadRequiresTheBinding(t *testing.T) {
	convID, attID, agentID := uuid.New(), uuid.New(), uuid.New()
	url := "/agents/me/conversations/" + convID.String() + "/attachments/" + attID.String() + "/content"

	t.Run("bound agent reads the bytes", func(t *testing.T) {
		att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
		r := newUploadAttachmentRouter(&mockAgentSvc{}, att, uuid.New(), uuid.New(), agentID)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK || w.Body.String() != "sandbox bytes" {
			t.Fatalf("status = %d body = %q", w.Code, w.Body)
		}
		if len(att.readForAgent) != 1 || att.readForAgent[0] != attID {
			t.Fatalf("service read %v, want the one named attachment", att.readForAgent)
		}
		if cd := w.Header().Get("Content-Disposition"); cd == "" {
			t.Fatal("the download name must travel with the bytes")
		}
	})

	t.Run("no agent identity", func(t *testing.T) {
		att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
		h := handler.NewConversationHandler(&mockAgentSvc{}).WithAttachmentService(att)
		r := chi.NewRouter()
		r.Get("/agents/me/conversations/{conversationId}/attachments/{attachmentId}/content", h.GetConversationAttachmentContentForAgent)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, url, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		if len(att.readForAgent) != 0 {
			t.Fatal("an unauthenticated caller must not reach the file")
		}
	})

	t.Run("the wrong agent", func(t *testing.T) {
		att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
		svc := &mockAgentSvc{
			authorizeArtifacts: func(_ context.Context, id, callerAgentID uuid.UUID) error {
				if id != convID || callerAgentID != agentID {
					t.Fatalf("authorization used (%s, %s)", id, callerAgentID)
				}
				return agentdom.ErrConversationNotFound
			},
		}
		r := newUploadAttachmentRouter(svc, att, uuid.New(), uuid.New(), agentID)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, url, nil))
		if w.Code == http.StatusOK {
			t.Fatalf("an unbound agent read the file: %s", w.Body)
		}
		if len(att.readForAgent) != 0 {
			t.Fatal("a failed binding must not reach the object store")
		}
	})
}

// ---------------------------------------------------------------------------
// The direct path: two JSON endpoints, and the bytes never come through here
// ---------------------------------------------------------------------------

// What the browser needs back is the session, and what the service needs is the
// account: the files row's uploaded_by is compared to the completing caller, so
// handing it a membership id would lock every project uploader out of their own
// file.
func TestInitiateConversationAttachmentUploadPassesTheAccount(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	accountID, memberID := uuid.New(), uuid.New()
	att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newUploadAttachmentRouter(&mockAgentSvc{}, att, accountID, memberID, uuid.New())

	w := postJSON(t, r,
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/attachments/initiate-upload",
		`{"file_name":"dataset.csv","content_type":"text/csv","file_size":20971520}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body)
	}
	if att.initiateRuns != 1 {
		t.Fatalf("service called %d times, want 1", att.initiateRuns)
	}
	in := att.initiateIn
	if in.ConversationID != convID || in.FileName != "dataset.csv" ||
		in.ContentType != "text/csv" || in.FileSize != 20971520 {
		t.Fatalf("initiate input = %+v", in)
	}
	if in.UploadedBy != accountID {
		t.Fatalf("UploadedBy = %s, want the account %s (not the membership %s)", in.UploadedBy, accountID, memberID)
	}

	var created struct {
		Data struct {
			FileID      string `json:"file_id"`
			IsMultipart bool   `json:"is_multipart"`
			UploadURL   string `json:"upload_url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created envelope: %v", err)
	}
	// 20 MiB is above the 5 MiB threshold, and the client has to be told so: it
	// decides whether to PUT once or slice the file into parts.
	if created.Data.FileID == "" || !created.Data.IsMultipart {
		t.Fatalf("session = %+v", created.Data)
	}
	if created.Data.UploadURL != "https://storage.example/single" {
		t.Fatalf("upload_url = %q", created.Data.UploadURL)
	}
}

func TestCompleteConversationAttachmentUploadReturnsTheAttachment(t *testing.T) {
	projectID, convID, fileID := uuid.New(), uuid.New(), uuid.New()
	accountID := uuid.New()
	att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newUploadAttachmentRouter(&mockAgentSvc{}, att, accountID, uuid.New(), uuid.New())

	w := postJSON(t, r,
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/attachments/complete-upload",
		`{"file_id":"`+fileID.String()+`","upload_id":"up-1","parts":[{"part_number":1,"etag":"\"a\""},{"part_number":2,"etag":"\"b\""}]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body)
	}
	if att.completeRuns != 1 {
		t.Fatalf("service called %d times, want 1", att.completeRuns)
	}
	in := att.completeIn
	if in.ConversationID != convID || in.FileID != fileID || in.CreatedBy != accountID {
		t.Fatalf("complete input = %+v", in)
	}
	// The multipart bookkeeping stays the client's; the handler only forwards it.
	if in.UploadID == nil || *in.UploadID != "up-1" || len(in.Parts) != 2 || in.Parts[1].ETag != `"b"` {
		t.Fatalf("upload id/parts = %v %+v", in.UploadID, in.Parts)
	}

	var created struct {
		Data struct {
			ID            string `json:"id"`
			FileID        string `json:"file_id"`
			ExtractStatus string `json:"extract_status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created envelope: %v", err)
	}
	// too_large is the phase-2 answer for a file past the inline ceiling, and the
	// card in the thread branches on it.
	if created.Data.ID == "" || created.Data.FileID != fileID.String() || created.Data.ExtractStatus != "too_large" {
		t.Fatalf("attachment = %+v", created.Data)
	}
}

// The composer distinguishes "switch the direct path on" from "your file is
// blocked" from "not yours", so each has to keep its own code.
func TestDirectUploadRoutesMapRefusals(t *testing.T) {
	projectID, convID, fileID := uuid.New(), uuid.New(), uuid.New()
	prefix := "/projects/" + projectID.String() + "/conversations/" + convID.String() + "/attachments/"

	cases := []struct {
		name     string
		route    string
		body     string
		svcErr   error
		wantCode string
		wantHTTP int
	}{
		{
			name: "direct path off", route: "initiate-upload",
			body:     `{"file_name":"a.csv","content_type":"text/csv","file_size":20971520}`,
			svcErr:   attachmentdom.ErrAttachmentTooLarge,
			wantCode: "ATTACHMENT_TOO_LARGE", wantHTTP: http.StatusRequestEntityTooLarge,
		},
		{
			name: "blocked extension", route: "initiate-upload",
			body:     `{"file_name":"setup.exe","content_type":"application/octet-stream","file_size":20971520}`,
			svcErr:   attachmentdom.ErrAttachmentTypeBlocked,
			wantCode: "ATTACHMENT_TYPE_BLOCKED", wantHTTP: http.StatusUnsupportedMediaType,
		},
		{
			name: "somebody else's session", route: "complete-upload",
			body:     `{"file_id":"` + fileID.String() + `"}`,
			svcErr:   attachmentdom.ErrAttachmentNotAuthor,
			wantCode: "ATTACHMENT_NOT_AUTHOR", wantHTTP: http.StatusForbidden,
		},
		{
			// A resent completion (the browser retried after a lost response) is a
			// conflict, not a server fault: the composer marks the chip done and
			// refetches the list instead of showing an error.
			name: "already completed", route: "complete-upload",
			body:     `{"file_id":"` + fileID.String() + `"}`,
			svcErr:   attachmentdom.ErrUploadNotPending,
			wantCode: "ATTACHMENT_UPLOAD_NOT_PENDING", wantHTTP: http.StatusConflict,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
			if tc.route == "initiate-upload" {
				att.initiateErr = tc.svcErr
			} else {
				att.completeErr = tc.svcErr
			}
			r := newUploadAttachmentRouter(&mockAgentSvc{}, att, uuid.New(), uuid.New(), uuid.New())

			w := postJSON(t, r, prefix+tc.route, tc.body)
			if w.Code != tc.wantHTTP {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.wantHTTP, w.Body)
			}
			if code, _ := attachmentError(t, w); code != tc.wantCode {
				t.Fatalf("error_code = %q, want %q", code, tc.wantCode)
			}
		})
	}
}

// A body that is not JSON is a client bug, not a policy refusal: it must not
// reach the service, which would otherwise register a pending file row.
func TestDirectUploadRejectsUnusableBodies(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	prefix := "/projects/" + projectID.String() + "/conversations/" + convID.String() + "/attachments/"

	for _, route := range []string{"initiate-upload", "complete-upload"} {
		att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
		r := newUploadAttachmentRouter(&mockAgentSvc{}, att, uuid.New(), uuid.New(), uuid.New())

		w := postJSON(t, r, prefix+route, `{"file_name":`)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (body %s)", route, w.Code, w.Body)
		}
		if att.initiateRuns+att.completeRuns != 0 {
			t.Fatalf("%s: the service ran on an unparsable body", route)
		}
	}
}

// Workspace dialogs have no project permission to check, so ownership is the
// only gate — and it has to run before a session is issued.
func TestGlobalDirectUploadStaysWithTheOwner(t *testing.T) {
	convID, accountID := uuid.New(), uuid.New()
	att := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	checks := 0
	svc := &mockAgentSvc{
		getGlobalConversation: func(_ context.Context, id, actor uuid.UUID) (*agentdom.AgentConversation, error) {
			checks++
			if id != convID || actor != accountID {
				t.Fatalf("ownership check used (%s, %s)", id, actor)
			}
			return &agentdom.AgentConversation{ID: id, ActorAccountID: &actor}, nil
		},
	}
	r := newUploadAttachmentRouter(svc, att, accountID, uuid.New(), uuid.New())
	body := `{"file_name":"report.xlsx","content_type":"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet","file_size":31457280}`

	w := postJSON(t, r, "/agents/conversations/"+convID.String()+"/attachments/initiate-upload", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body)
	}
	if checks != 1 || att.initiateIn.ConversationID != convID || att.initiateIn.UploadedBy != accountID {
		t.Fatalf("checks = %d, input = %+v", checks, att.initiateIn)
	}

	fileID := uuid.New()
	w = postJSON(t, r, "/agents/conversations/"+convID.String()+"/attachments/complete-upload",
		`{"file_id":"`+fileID.String()+`"}`)
	if w.Code != http.StatusCreated || att.completeIn.CreatedBy != accountID || att.completeIn.FileID != fileID {
		t.Fatalf("status = %d, input = %+v (body %s)", w.Code, att.completeIn, w.Body)
	}

	// Somebody else's dialog: 404, and no session handed out.
	stranger := &uploadConversationSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	denied := &mockAgentSvc{
		getGlobalConversation: func(_ context.Context, _, _ uuid.UUID) (*agentdom.AgentConversation, error) {
			return nil, agentdom.ErrConversationNotFound
		},
	}
	r2 := newUploadAttachmentRouter(denied, stranger, uuid.New(), uuid.New(), uuid.New())
	w = postJSON(t, r2, "/agents/conversations/"+convID.String()+"/attachments/initiate-upload", body)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body)
	}
	if stranger.initiateRuns != 0 || stranger.completeRuns != 0 {
		t.Fatal("a dialog the caller does not own must not gain an upload session")
	}
}
