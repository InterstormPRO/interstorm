package handler

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
)

// formRequestBody writes a form create request whose template is a real file
// part and whose JSON payload is a plain field, or — with asFile — the part a
// browser produces for FormData.append("payload", new Blob([json],
// {type:"application/json"})): Go puts any part carrying a filename into the
// file set, where FormValue never looks.
func formRequestBody(t *testing.T, asFile bool) (string, []byte) {
	t.Helper()
	const payload = `{"name":"purchase order","output_format":"docx"}`
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if asFile {
		part, err := w.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="payload"; filename="blob"`},
			"Content-Type":        {"application/json"},
		})
		if err != nil {
			t.Fatalf("payload part: %v", err)
		}
		if _, err := io.WriteString(part, payload); err != nil {
			t.Fatalf("write payload: %v", err)
		}
	} else if err := w.WriteField("payload", payload); err != nil {
		t.Fatalf("payload field: %v", err)
	}
	file, err := w.CreateFormFile("template", "po.docx")
	if err != nil {
		t.Fatalf("template part: %v", err)
	}
	if _, err := io.WriteString(file, "template-bytes"); err != nil {
		t.Fatalf("write template: %v", err)
	}
	contentType := w.FormDataContentType()
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return contentType, buf.Bytes()
}

// Creating a form from the browser and from an API client have to reach the
// same request: the payload part is the same JSON either way.
func TestBindDocautoFormReadsThePayloadFromBothPartShapes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		asFile bool
	}{
		{"plain field", false},
		{"browser blob", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contentType, body := formRequestBody(t, tc.asFile)
			r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			r.Header.Set("Content-Type", contentType)
			rec := httptest.NewRecorder()

			var req dto.CreateDocautoFormRequest
			tpl, ok := bindDocautoForm(rec, r, &req)
			if !ok {
				t.Fatalf("bind refused: %s", rec.Body.String())
			}
			if req.Name != "purchase order" {
				t.Errorf("payload name = %q", req.Name)
			}
			if req.OutputFormat != "docx" {
				t.Errorf("output_format = %q", req.OutputFormat)
			}
			if tpl.FileName != "po.docx" || string(tpl.Data) != "template-bytes" {
				t.Errorf("template part = %+v", tpl)
			}
		})
	}
}

// With no payload in either shape the request is still the 400 the handler
// documents, not a form created from an empty body.
func TestBindDocautoFormRefusesWithoutAPayload(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	file, err := w.CreateFormFile("template", "po.docx")
	if err != nil {
		t.Fatalf("template part: %v", err)
	}
	if _, err := io.WriteString(file, "template-bytes"); err != nil {
		t.Fatalf("write template: %v", err)
	}
	contentType := w.FormDataContentType()
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(buf.Bytes()))
	r.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()

	var req dto.CreateDocautoFormRequest
	if _, ok := bindDocautoForm(rec, r, &req); ok {
		t.Fatal("a body without a payload part must be refused")
	}
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "payload part is empty") {
		t.Errorf("error body = %s", rec.Body.String())
	}
}
