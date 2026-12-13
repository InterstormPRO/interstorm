package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// recordedRequest is the single outbound request a send test makes, captured
// the way the receiving system would see it.
type recordedRequest struct {
	method  string
	escaped string
	header  http.Header
	body    []byte
}

// recordServer answers every request with status/body and keeps the request for
// inspection. Its client skips the SSRF-safe guard so the test can reach
// 127.0.0.1.
func recordServer(t *testing.T, status int, respBody string) (*httptest.Server, *recordedRequest) {
	t.Helper()
	rec := &recordedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		rec.method = r.Method
		rec.escaped = r.URL.EscapedPath()
		rec.header = r.Header.Clone()
		rec.body = data
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respBody))
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

// runSend invokes the send block the way applyActionForTask does. The node is a
// fresh identity per call: without a ledger wired, its id only has to exist for
// the governed path to build the request.
func runSend(t *testing.T, srv *httptest.Server, stub *docautoVarsStub, task *taskdom.Task, cfg *automationdom.DocautoSendAction, vars map[string]string) (bool, error) {
	t.Helper()
	consumer := (&AutomationConsumer{docauto: stub}).WithHTTPClient(srv.Client())
	applied, _, err := consumer.applyDocautoSend(context.Background(), uuid.New(),
		&automationdom.Node{ID: uuid.New(), AutomationID: uuid.New()}, task, uuid.New(),
		automationdom.ActionDocautoSendDocument, cfg, "Отправить документ", vars)
	return applied, err
}

func TestApplyDocautoSendPostsTheDocumentAsJSON(t *testing.T) {
	srv, rec := recordServer(t, http.StatusOK, `{"accepted":true}`)
	docID, taskID, versionID := uuid.New(), uuid.New(), uuid.New()
	stub := &docautoVarsStub{doc: &docautodom.Document{
		ID:            docID,
		TaskID:        &taskID,
		FormVersionID: versionID,
		Status:        docautodom.DocumentFilled,
		Values:        map[string]string{"sum": "1000"},
		Issues:        []docautodom.Issue{{Field: "sum", Code: "regex", Message: "does not match the mask"}},
	}}
	task := &taskdom.Task{ID: taskID, CustomFields: map[string]any{"payment_id": "PAY/42"}}

	applied, err := runSend(t, srv, stub, task,
		&automationdom.DocautoSendAction{
			URL:     srv.URL + "/payments/{{task.custom_field.payment_id}}",
			Headers: map[string]string{"Authorization": "Bearer {{automation.run_id}}"},
		},
		map[string]string{"automation.run_id": "run-1", "task.custom_field.payment_id": "PAY/42"})
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if !applied {
		t.Fatalf("a 2xx answer must count as applied")
	}
	if rec.method != http.MethodPost {
		t.Errorf("method = %s, want POST", rec.method)
	}
	if rec.escaped != "/payments/PAY%2F42" {
		t.Errorf("path = %s, want the substituted value URL-escaped", rec.escaped)
	}
	if got := rec.header.Get("Authorization"); got != "Bearer run-1" {
		t.Errorf("Authorization = %q, want the rendered header", got)
	}
	if got := rec.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}

	var payload docautoSendPayload
	if err := json.Unmarshal(rec.body, &payload); err != nil {
		t.Fatalf("body is not JSON: %v (%s)", err, rec.body)
	}
	if payload.DocumentID != docID.String() || payload.TaskID != taskID.String() || payload.FormVersionID != versionID.String() {
		t.Errorf("identity fields = %+v", payload)
	}
	if payload.Status != string(docautodom.DocumentFilled) {
		t.Errorf("status = %q", payload.Status)
	}
	if payload.Values["sum"] != "1000" {
		t.Errorf("values = %v", payload.Values)
	}
	if len(payload.Issues) != 1 || payload.Issues[0].Code != "regex" {
		t.Errorf("issues = %+v", payload.Issues)
	}
	if strings.Contains(string(rec.body), `"disagreements":null`) {
		t.Errorf("an unchecked document must send disagreements as [], got %s", rec.body)
	}
}

func TestApplyDocautoSendPutTheFilledFileAsRawBody(t *testing.T) {
	srv, rec := recordServer(t, http.StatusOK, "ok")
	const fileType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	stub := &docautoVarsStub{
		doc:      &docautodom.Document{ID: uuid.New(), Status: docautodom.DocumentFilled},
		fileName: "document.xlsx",
		fileType: fileType,
		data:     []byte("PK\x03\x04sheet"),
	}

	applied, err := runSend(t, srv, stub, &taskdom.Task{ID: uuid.New()},
		&automationdom.DocautoSendAction{URL: srv.URL + "/files", Source: automationdom.DocautoSendFilled},
		nil)
	if err != nil || !applied {
		t.Fatalf("send failed: applied=%v err=%v", applied, err)
	}
	if rec.method != http.MethodPut {
		t.Errorf("method = %s, want PUT for a file", rec.method)
	}
	if got := rec.header.Get("Content-Type"); got != fileType {
		t.Errorf("Content-Type = %q, want the form's output type", got)
	}
	if string(rec.body) != "PK\x03\x04sheet" {
		t.Errorf("body = %q, want the file's own bytes", rec.body)
	}
}

func TestApplyDocautoSendUploadsTheFileAsMultipart(t *testing.T) {
	srv, rec := recordServer(t, http.StatusOK, "ok")
	stub := &docautoVarsStub{
		doc:      &docautodom.Document{ID: uuid.New(), Status: docautodom.DocumentFilled},
		fileName: "document.xlsx",
		fileType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		data:     []byte("PK\x03\x04sheet"),
	}

	applied, err := runSend(t, srv, stub, &taskdom.Task{ID: uuid.New()},
		&automationdom.DocautoSendAction{URL: srv.URL + "/upload", Source: automationdom.DocautoSendFilled, FieldName: "file"},
		nil)
	if err != nil || !applied {
		t.Fatalf("send failed: applied=%v err=%v", applied, err)
	}
	mediaType, params, err := mime.ParseMediaType(rec.header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		t.Fatalf("Content-Type = %q (%v)", rec.header.Get("Content-Type"), err)
	}
	reader := multipart.NewReader(bytes.NewReader(rec.body), params["boundary"])
	part, err := reader.NextPart()
	if err != nil {
		t.Fatalf("read part: %v", err)
	}
	if part.FormName() != "file" {
		t.Errorf("form name = %q, want the configured field", part.FormName())
	}
	if part.FileName() != "document.xlsx" {
		t.Errorf("file name = %q, want the document's own name", part.FileName())
	}
	data, _ := io.ReadAll(part)
	if string(data) != "PK\x03\x04sheet" {
		t.Errorf("part body = %q", data)
	}
}

func TestApplyDocautoSendEscapesBodyTemplateValues(t *testing.T) {
	srv, rec := recordServer(t, http.StatusOK, "ok")
	title := "Платёж \"№1\"\nвторая строка"
	stub := &docautoVarsStub{doc: &docautodom.Document{ID: uuid.New(), Status: docautodom.DocumentApproved}}

	applied, err := runSend(t, srv, stub, &taskdom.Task{ID: uuid.New()},
		&automationdom.DocautoSendAction{
			URL:  srv.URL + "/check",
			Body: `{"title":"{{task.title}}","ext_id":"{{task.custom_field.ext_id}}","ok":false}`,
		},
		map[string]string{"task.title": title, "task.custom_field.ext_id": `A"B`})
	if err != nil || !applied {
		t.Fatalf("send failed: applied=%v err=%v", applied, err)
	}

	var payload struct {
		Title string `json:"title"`
		ExtID string `json:"ext_id"`
		OK    bool   `json:"ok"`
	}
	if err := json.Unmarshal(rec.body, &payload); err != nil {
		t.Fatalf("a quoted value broke the payload: %v (%s)", err, rec.body)
	}
	if payload.Title != title || payload.ExtID != `A"B` || payload.OK {
		t.Errorf("payload = %+v", payload)
	}
}

// TestApplyDocautoSendFailsOnNon2xx is the leak check as much as the status
// check: the refusal has to reach the run step, the ЭДО gateway's own body does
// not — it belongs to the journal row, which only the connector permission can
// read.
func TestApplyDocautoSendFailsOnNon2xx(t *testing.T) {
	srv, _ := recordServer(t, http.StatusUnprocessableEntity, `{"error":"payment not found"}`)
	stub := &docautoVarsStub{doc: &docautodom.Document{ID: uuid.New(), Status: docautodom.DocumentFilled}}

	applied, err := runSend(t, srv, stub, &taskdom.Task{ID: uuid.New()},
		&automationdom.DocautoSendAction{URL: srv.URL + "/payments"}, nil)
	if applied {
		t.Fatalf("a refused delivery must not count as applied")
	}
	if err == nil || !strings.Contains(err.Error(), "422") {
		t.Fatalf("err = %v, want the status code", err)
	}
	if strings.Contains(err.Error(), "payment not found") {
		t.Fatalf("the callee's body must stay out of run history, got %v", err)
	}
}

func TestApplyDocautoSendWithoutADocumentFails(t *testing.T) {
	srv, rec := recordServer(t, http.StatusOK, "ok")
	stub := &docautoVarsStub{err: docautodom.ErrDocumentNotFound}

	applied, err := runSend(t, srv, stub, &taskdom.Task{ID: uuid.New()},
		&automationdom.DocautoSendAction{URL: srv.URL + "/payments"}, nil)
	if applied || err == nil {
		t.Fatalf("a missing document must fail the step, got applied=%v err=%v", applied, err)
	}
	if !strings.Contains(err.Error(), "document not found") {
		t.Errorf("err = %v", err)
	}
	if rec.method != "" {
		t.Errorf("no request may be made without a document")
	}
}

func TestApplyDocautoSendPinsTheConfiguredDocument(t *testing.T) {
	srv, _ := recordServer(t, http.StatusOK, "ok")
	pinned := uuid.New()
	stub := &docautoVarsStub{doc: &docautodom.Document{ID: pinned, Status: docautodom.DocumentFilled}}

	if _, err := runSend(t, srv, stub, &taskdom.Task{ID: uuid.New()},
		&automationdom.DocautoSendAction{URL: srv.URL + "/payments", DocumentID: &pinned}, nil); err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if stub.askedDocumentID == nil || *stub.askedDocumentID != pinned {
		t.Fatalf("the node's pinned document was not forwarded: %v", stub.askedDocumentID)
	}
}
