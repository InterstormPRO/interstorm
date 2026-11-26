package stt

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTranscribeMultipartAndVerboseJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/audio/transcriptions" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		if err := r.ParseMultipartForm(1024 * 1024); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		if r.FormValue("model") != "whisper-test" || r.FormValue("response_format") != "verbose_json" || r.FormValue("language") != "ru" {
			t.Errorf("unexpected form: %v", r.Form)
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
		}
		defer file.Close()
		body, _ := io.ReadAll(file)
		if header.Filename != "chunk.wav" || string(body) != "audio-bytes" {
			t.Errorf("file = %s %q", header.Filename, body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"","language":"ru","duration":2.5,"segments":[{"start":0,"end":1,"text":"Привет"},{"start":1,"end":2.5,"text":"мир"}]}`)
	}))
	defer server.Close()

	result, err := New(Config{BaseURL: server.URL + "/v1", APIKey: "test-key", Model: "whisper-test", Language: "ru"}).Transcribe(context.Background(), "chunk.wav", "audio/wav", strings.NewReader("audio-bytes"))
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if result.Text != "Привет мир" || result.Language != "ru" || result.Duration != 2.5 || len(result.Segments) != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestTranscribeRejectsProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "quota exceeded", http.StatusTooManyRequests)
	}))
	defer server.Close()

	_, err := New(Config{BaseURL: server.URL, Model: "whisper-test"}).Transcribe(context.Background(), "chunk.wav", "audio/wav", strings.NewReader("audio"))
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("error = %v, want provider status", err)
	}
}

func TestTranscribeRejectsInvalidConfiguration(t *testing.T) {
	_, err := New(Config{}).Transcribe(context.Background(), "chunk.wav", "audio/wav", strings.NewReader("audio"))
	if err == nil {
		t.Fatal("expected configuration error")
	}
}

func TestTranscribeUsesMultipartContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
			t.Errorf("Content-Type = %q: %v", r.Header.Get("Content-Type"), err)
		}
		_, _ = io.WriteString(w, `{"text":"ok"}`)
	}))
	defer server.Close()
	_, err := New(Config{BaseURL: server.URL, Model: "test"}).Transcribe(context.Background(), "chunk.wav", "audio/wav", strings.NewReader("audio"))
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
}
