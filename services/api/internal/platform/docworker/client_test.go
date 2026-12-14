package docworker

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// readPart pulls the upload out of a multipart request so a test can assert
// what the worker actually receives: the bytes and their declared type.
func readPart(t *testing.T, r *http.Request) ([]byte, string) {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		t.Fatalf("content type = %q, %v", mediaType, err)
	}
	reader := multipart.NewReader(r.Body, params["boundary"])
	part, err := reader.NextPart()
	if err != nil {
		t.Fatalf("next part: %v", err)
	}
	data, err := io.ReadAll(part)
	if err != nil {
		t.Fatalf("read part: %v", err)
	}
	return data, part.Header.Get("Content-Type")
}

func TestRecognizeSendsFileAndMapsAnswer(t *testing.T) {
	var gotPath, gotAuth string
	var gotData []byte
	var gotType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotData, gotType = readPart(t, r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"engine":"tesseract","language":"rus+eng","pages":2,"text":"акт 12",
			"words":[{"text":"акт","confidence":0.93,"x":10,"y":20,"w":30,"h":12,"page":1},
			         {"text":"12","confidence":-1,"x":40,"y":20,"w":8,"h":12,"page":2}]}`))
	}))
	defer server.Close()

	client := New(Config{BaseURL: server.URL + "/", Token: "secret", Timeout: 5 * time.Second})
	res, err := client.Recognize(context.Background(), []byte("%PDF-1.4 scan"), "application/pdf")
	if err != nil {
		t.Fatalf("recognize: %v", err)
	}
	if gotPath != "/ocr" {
		t.Fatalf("path = %q, want /ocr", gotPath)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if string(gotData) != "%PDF-1.4 scan" {
		t.Fatalf("uploaded bytes = %q", gotData)
	}
	if gotType != "application/pdf" {
		t.Fatalf("uploaded type = %q, want the caller's type", gotType)
	}
	if res.Text != "акт 12" || res.Pages != 2 || len(res.Words) != 2 {
		t.Fatalf("result = %+v", res)
	}
	if res.Words[0].Page != 1 || res.Words[0].Confidence != 0.93 {
		t.Fatalf("first word = %+v", res.Words[0])
	}
	if res.Words[1].Page != 2 || res.Words[1].Confidence != -1 {
		t.Fatalf("second word = %+v, want the unknown-confidence marker kept", res.Words[1])
	}
}

func TestPDFWordsUsesTextLayerRoute(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"engine":"pdf-text","words":[{"text":"джойнт","x":1,"y":2,"w":3,"h":4,"page":1}]}`))
	}))
	defer server.Close()

	client := New(Config{BaseURL: server.URL})
	res, err := client.PDFWords(context.Background(), []byte("%PDF-1.4"))
	if err != nil {
		t.Fatalf("pdf words: %v", err)
	}
	if gotPath != "/pdf-text" {
		t.Fatalf("path = %q, want /pdf-text", gotPath)
	}
	if res.Pages != 1 || len(res.Words) != 1 || res.Words[0].Text != "джойнт" {
		t.Fatalf("result = %+v", res)
	}
}

func TestUnconfiguredClientReportsIt(t *testing.T) {
	client := New(Config{})
	if client.Configured() {
		t.Fatal("client without a URL reports configured")
	}
	_, err := client.Recognize(context.Background(), []byte("x"), "image/png")
	if !errors.Is(err, docautodom.ErrProviderNotConfigured) {
		t.Fatalf("err = %v, want ErrProviderNotConfigured", err)
	}
}

func TestWorkerFailureIsProviderFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "tesseract exploded", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := New(Config{BaseURL: server.URL})
	_, err := client.Recognize(context.Background(), []byte("%PDF-1.4"), "application/pdf")
	if !errors.Is(err, docautodom.ErrProviderFailed) {
		t.Fatalf("err = %v, want ErrProviderFailed", err)
	}
}
