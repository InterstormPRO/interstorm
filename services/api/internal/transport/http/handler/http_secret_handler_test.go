package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// stubSecretSvc is the secret service as the HTTP edge sees it. It stores rows in
// a map so the scope rules the handler enforces can be observed rather than
// trusted, and it hands out values on read the way the real repository does —
// which is what makes the "no response carries a value" assertions meaningful.
type stubSecretSvc struct {
	rows    map[uuid.UUID]*httpsecretdom.Value
	created []httpsecretdom.CreateInput
	updated []httpsecretdom.UpdateInput
	deleted []uuid.UUID

	getErr    error
	createErr error
}

func newStubSecretSvc() *stubSecretSvc {
	return &stubSecretSvc{rows: map[uuid.UUID]*httpsecretdom.Value{}}
}

func (s *stubSecretSvc) List(context.Context) ([]*httpsecretdom.Value, error) {
	var out []*httpsecretdom.Value
	for _, v := range s.rows {
		if v.ProjectID == nil {
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *stubSecretSvc) ListForProject(_ context.Context, projectID uuid.UUID) ([]*httpsecretdom.Value, error) {
	var out []*httpsecretdom.Value
	for _, v := range s.rows {
		if v.ProjectID == nil || *v.ProjectID == projectID {
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *stubSecretSvc) Get(_ context.Context, id uuid.UUID) (*httpsecretdom.Value, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	v, ok := s.rows[id]
	if !ok {
		return nil, httpsecretdom.ErrNotFound
	}
	return v, nil
}

func (s *stubSecretSvc) Create(_ context.Context, in httpsecretdom.CreateInput) (*httpsecretdom.Value, error) {
	s.created = append(s.created, in)
	if s.createErr != nil {
		return nil, s.createErr
	}
	v := &httpsecretdom.Value{
		ID: uuid.New(), ProjectID: in.ProjectID, Name: in.Name,
		SecretValue: in.Value, CreatedBy: in.CreatedBy, CreatedAt: time.Now().UTC(),
	}
	s.rows[v.ID] = v
	return v, nil
}

func (s *stubSecretSvc) Update(_ context.Context, id uuid.UUID, in httpsecretdom.UpdateInput) (*httpsecretdom.Value, error) {
	s.updated = append(s.updated, in)
	v, ok := s.rows[id]
	if !ok {
		return nil, httpsecretdom.ErrNotFound
	}
	if in.Name != nil {
		v.Name = *in.Name
	}
	if in.Value != nil {
		v.SecretValue = *in.Value
	}
	return v, nil
}

func (s *stubSecretSvc) Delete(_ context.Context, id uuid.UUID) error {
	s.deleted = append(s.deleted, id)
	if _, ok := s.rows[id]; !ok {
		return httpsecretdom.ErrNotFound
	}
	delete(s.rows, id)
	return nil
}

// Resolve exists so the stub satisfies the domain port; no route reaches it,
// which is itself the point the leak tests below make.
func (s *stubSecretSvc) Resolve(context.Context, uuid.UUID, uuid.UUID) (string, error) {
	return "", httpsecretdom.ErrNotFound
}

func (s *stubSecretSvc) Available(_ context.Context, projectID, id uuid.UUID) error {
	v, ok := s.rows[id]
	if !ok || (v.ProjectID != nil && *v.ProjectID != projectID) {
		return httpsecretdom.ErrNotFound
	}
	return nil
}

func newSecretRouter(svc *stubSecretSvc) chi.Router {
	h := NewHttpSecretHandler(svc)
	r := chi.NewRouter()
	r.Route("/http-secrets", func(r chi.Router) {
		r.Get("/", h.List)
		r.Post("/", h.Create)
		r.Get("/{secretId}", h.Get)
		r.Patch("/{secretId}", h.Update)
		r.Delete("/{secretId}", h.Delete)
	})
	r.Route("/projects/{projectId}/http-secrets", func(r chi.Router) {
		r.Get("/", h.ProjectList)
		r.Post("/", h.ProjectCreate)
		r.Get("/{secretId}", h.ProjectGet)
		r.Patch("/{secretId}", h.ProjectUpdate)
		r.Delete("/{secretId}", h.ProjectDelete)
	})
	return r
}

func secretRequest(t *testing.T, r chi.Router, method, path string, body any, actor uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	var buf *bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewBuffer(b)
	} else {
		buf = bytes.NewBuffer(nil)
	}
	ctx := context.Background()
	if actor != uuid.Nil {
		ctx = middleware.WithActorID(ctx, actor)
	}
	req := httptest.NewRequestWithContext(ctx, method, path, buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// putSecret seeds a row the way the service would write one: sealed-looking
// value, label, scope.
func putSecret(t *testing.T, svc *stubSecretSvc, projectID *uuid.UUID, name, value string) uuid.UUID {
	t.Helper()
	_, err := svc.Create(context.Background(), httpsecretdom.CreateInput{ProjectID: projectID, Name: name, Value: value})
	if err != nil {
		t.Fatalf("seed %q: %v", name, err)
	}
	for id, v := range svc.rows {
		if v.Name == name {
			return id
		}
	}
	t.Fatalf("seed %q not found", name)
	return uuid.Nil
}

// secretEnvelopeData unwraps {"success":…,"data":…} into a generic map, so a test
// can assert on the keys that are present rather than the ones the DTO happens to
// declare.
func secretEnvelopeData(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var env struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope %s: %v", w.Body.String(), err)
	}
	if !env.Success {
		t.Fatalf("expected a success envelope, got %s", w.Body.String())
	}
	return env.Data
}

// TestHttpSecretHandler_NoRouteReturnsAValue is the reason the table exists. The
// DTO has no field for the secret, so this asserts it on the wire: after every
// read and every write, the plaintext that went in must not come back out.
func TestHttpSecretHandler_NoRouteReturnsAValue(t *testing.T) {
	const plaintext = "tok_live_9f3a_do_not_echo"
	projectID := uuid.New()
	svc := newStubSecretSvc()
	r := newSecretRouter(svc)
	actor := uuid.New()

	w := secretRequest(t, r, http.MethodPost, "/http-secrets", map[string]string{
		"name": "ЭДО", "value": plaintext,
	}, actor)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: status = %d: %s", w.Code, w.Body.String())
	}
	created := secretEnvelopeData(t, w)
	id, err := uuid.Parse(created["id"].(string))
	if err != nil {
		t.Fatalf("created id = %v", created["id"])
	}
	// The reference is handed back ready to paste, which is the whole
	// replacement for reading the value.
	if created["reference"] != httpsecretdom.Ref(id) {
		t.Fatalf("reference = %v, want %q", created["reference"], httpsecretdom.Ref(id))
	}
	for _, route := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/http-secrets", nil},
		{http.MethodGet, "/http-secrets/" + id.String(), nil},
		{http.MethodGet, "/projects/" + projectID.String() + "/http-secrets", nil},
		{http.MethodPatch, "/http-secrets/" + id.String(), map[string]string{"name": "ЭДО прод"}},
	} {
		got := secretRequest(t, r, route.method, route.path, route.body, actor)
		if got.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d: %s", route.method, route.path, got.Code, got.Body.String())
		}
		if strings.Contains(got.Body.String(), plaintext) || strings.Contains(got.Body.String(), "secret_value") {
			t.Fatalf("%s %s echoed the value: %s", route.method, route.path, got.Body.String())
		}
	}
	// The stub holds the plaintext because this is the HTTP edge, not the
	// service; the create input is what the service was asked to seal.
	if len(svc.created) != 1 || svc.created[0].Value != plaintext {
		t.Fatalf("create inputs = %+v", svc.created)
	}
}

// TestHttpSecretHandler_CreateAttributesTheCallerAndTheScope: the workspace route
// and the project route differ only in the row's owner, and both must record who
// typed the secret.
func TestHttpSecretHandler_CreateAttributesTheCallerAndTheScope(t *testing.T) {
	projectID := uuid.New()
	svc := newStubSecretSvc()
	r := newSecretRouter(svc)
	actor := uuid.New()

	w := secretRequest(t, r, http.MethodPost, "/projects/"+projectID.String()+"/http-secrets",
		map[string]string{"name": "ЭДО", "value": "v"}, actor)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if len(svc.created) != 1 {
		t.Fatalf("creates = %d", len(svc.created))
	}
	in := svc.created[0]
	if in.ProjectID == nil || *in.ProjectID != projectID {
		t.Fatalf("project scope = %v, want the one from the path", in.ProjectID)
	}
	if in.CreatedBy == nil || *in.CreatedBy != actor {
		t.Fatalf("created_by = %v, want the caller", in.CreatedBy)
	}

	// The workspace route leaves the owner nil, which is what makes the row
	// usable from every project.
	if w := secretRequest(t, r, http.MethodPost, "/http-secrets", map[string]string{"name": "общий", "value": "v"}, actor); w.Code != http.StatusCreated {
		t.Fatalf("workspace create: status = %d: %s", w.Code, w.Body.String())
	}
	if svc.created[1].ProjectID != nil {
		t.Fatalf("workspace create scoped to %v", svc.created[1].ProjectID)
	}

	// No actor, no write: the route's middleware is the gate, and the handler
	// refuses anyway rather than storing an ownerless row.
	anonymous := secretRequest(t, r, http.MethodPost, "/http-secrets", map[string]string{"name": "n", "value": "v"}, uuid.Nil)
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous create: status = %d, want 401", anonymous.Code)
	}
	if len(svc.created) != 2 {
		t.Fatalf("an unauthenticated request reached the service: %+v", svc.created)
	}
}

// TestHttpSecretHandler_ProjectScope decides what a project may do with a
// workspace row and with another project's. Reads across the workspace are fine;
// a write is not, and another project's row must not be distinguishable from one
// that does not exist.
func TestHttpSecretHandler_ProjectScope(t *testing.T) {
	owner, stranger := uuid.New(), uuid.New()
	svc := newStubSecretSvc()
	r := newSecretRouter(svc)
	actor := uuid.New()

	workspaceID := putSecret(t, svc, nil, "общий", "ws")
	ownID := putSecret(t, svc, &owner, "свой", "own")
	foreignID := putSecret(t, svc, &stranger, "чужой", "other")

	// A workspace row reads through the project path and shows up in its list.
	if w := secretRequest(t, r, http.MethodGet, "/projects/"+owner.String()+"/http-secrets/"+workspaceID.String(), nil, actor); w.Code != http.StatusOK {
		t.Fatalf("workspace read: status = %d: %s", w.Code, w.Body.String())
	}
	if w := secretRequest(t, r, http.MethodGet, "/projects/"+owner.String()+"/http-secrets", nil, actor); w.Code != http.StatusOK {
		t.Fatalf("list: status = %d", w.Code)
	} else if body := w.Body.String(); !strings.Contains(body, "свой") || !strings.Contains(body, "общий") || strings.Contains(body, "чужой") {
		t.Fatalf("the project list should hold its own rows plus the workspace's: %s", body)
	}

	// It cannot be renamed or deleted from a project: that is a workspace
	// decision, and the 404 keeps the route from confirming the row exists.
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		svc.updated = nil
		svc.deleted = nil
		w := secretRequest(t, r, method, "/projects/"+owner.String()+"/http-secrets/"+workspaceID.String(), map[string]string{"name": "переименован"}, actor)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s a workspace row: status = %d, want 404 (%s)", method, w.Code, w.Body.String())
		}
		if envelopeCode(t, w) != string(apierr.CodeHTTPSecretNotFound) {
			t.Fatalf("%s: error code = %q", method, envelopeCode(t, w))
		}
		if len(svc.updated) != 0 || len(svc.deleted) != 0 {
			t.Fatalf("%s reached the service anyway: updates=%d deletes=%d", method, len(svc.updated), len(svc.deleted))
		}
	}

	// Another project's row answers exactly like one that does not exist.
	for _, id := range []uuid.UUID{foreignID, uuid.New()} {
		w := secretRequest(t, r, http.MethodGet, "/projects/"+owner.String()+"/http-secrets/"+id.String(), nil, actor)
		if w.Code != http.StatusNotFound {
			t.Fatalf("foreign read of %v: status = %d, want 404", id, w.Code)
		}
		if w := secretRequest(t, r, http.MethodPatch, "/projects/"+owner.String()+"/http-secrets/"+id.String(), map[string]string{"name": "x"}, actor); w.Code != http.StatusNotFound {
			t.Fatalf("foreign write of %v: status = %d, want 404", id, w.Code)
		}
	}

	// The owner may do both.
	if w := secretRequest(t, r, http.MethodPatch, "/projects/"+owner.String()+"/http-secrets/"+ownID.String(), map[string]string{"name": "переименован"}, actor); w.Code != http.StatusOK {
		t.Fatalf("owner rename: status = %d: %s", w.Code, w.Body.String())
	}
	if len(svc.updated) != 1 || svc.updated[0].Value != nil {
		t.Fatalf("updates = %+v, want one rename and no value write", svc.updated)
	}
	if w := secretRequest(t, r, http.MethodDelete, "/projects/"+owner.String()+"/http-secrets/"+ownID.String(), nil, actor); w.Code != http.StatusNoContent {
		t.Fatalf("owner delete: status = %d, want 204", w.Code)
	}
	if len(svc.deleted) == 0 {
		t.Fatal("the owner's delete did not reach the service")
	}
}

// TestHttpSecretHandler_BadInputStaysACallerError keeps a malformed id or body
// from being reported as a missing secret or a server fault.
func TestHttpSecretHandler_BadInputStaysACallerError(t *testing.T) {
	svc := newStubSecretSvc()
	r := newSecretRouter(svc)
	actor := uuid.New()

	if w := secretRequest(t, r, http.MethodGet, "/http-secrets/not-a-uuid", nil, actor); w.Code != http.StatusBadRequest {
		t.Fatalf("bad id: status = %d: %s", w.Code, w.Body.String())
	}
	// BindJSON rejects a body that is not JSON at all, which the create route is
	// wrapped in RequireJSONContentType for at the router level.
	req := httptest.NewRequestWithContext(middleware.WithActorID(context.Background(), actor), http.MethodPost, "/http-secrets",
		bytes.NewBufferString("{name"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("malformed body: status = %d: %s", w.Code, w.Body.String())
	}
	if len(svc.created) != 0 {
		t.Fatal("a malformed body must not create a row")
	}

	// A validation failure from the service keeps its own code rather than
	// collapsing into a 500.
	taken := newStubSecretSvc()
	taken.createErr = httpsecretdom.ErrNameTaken
	w = secretRequest(t, newSecretRouter(taken), http.MethodPost, "/http-secrets", map[string]string{"name": "двойник", "value": "v"}, actor)
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate name: status = %d, want 409", w.Code)
	}
	if envelopeCode(t, w) != string(apierr.CodeHTTPSecretNameTaken) {
		t.Fatalf("error code = %q", envelopeCode(t, w))
	}
}
