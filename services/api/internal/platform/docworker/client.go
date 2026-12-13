// Package docworker talks to the document worker — the cheap first OCR tier
// of document automation.
//
// The worker renders and levels a scan locally and reads it with Tesseract, so
// the paid providers are only asked about documents this tier could not read.
// It answers the same contract as those providers (platform/docauto.OCRResult),
// which is what lets the parse pipeline put it first in the chain without a
// special case.
package docworker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// maxResponseBytes bounds a worker answer. Words with boxes for a twenty-page
// scan stay far below this.
const maxResponseBytes = 32 << 20

// Config points the client at one worker. An empty BaseURL disables it, which
// is how an installation without the worker keeps working: the parse pipeline
// then starts at the paid tier.
type Config struct {
	BaseURL string
	Token   string
	Timeout time.Duration
}

// Client is the worker's HTTP client. It satisfies the service's Recognizer
// interface, so the pipeline holds it exactly like the Yandex engine.
type Client struct {
	cfg  Config
	http *http.Client
}

// New builds a client. A zero Timeout falls back to the OCR default.
func New(cfg Config) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	return &Client{
		cfg:  cfg,
		http: &http.Client{Timeout: timeout},
	}
}

// Configured reports whether a worker URL is set.
func (c *Client) Configured() bool {
	return c != nil && strings.TrimSpace(c.cfg.BaseURL) != ""
}

// Health asks the worker whether it is up and which engine it reads with. The
// endpoint carries no document and no user data, which is what makes it safe as the
// settings page's probe: pressing "test" cannot send anything to anything.
//
// The token is still sent when one is configured. /health itself does not require it,
// but a worker reached through an authenticating proxy has to answer the probe the
// same way it will answer /ocr, or the green badge means nothing.
func (c *Client) Health(ctx context.Context) (string, error) {
	if !c.Configured() {
		return "", docautodom.ErrProviderNotConfigured
	}
	endpoint, err := url.JoinPath(strings.TrimRight(c.cfg.BaseURL, "/"), "/health")
	if err != nil {
		return "", fmt.Errorf("%w: invalid worker URL", docautodom.ErrProviderNotConfigured)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("docworker: create request: %w", err)
	}
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: worker unreachable: %v", docautodom.ErrProviderFailed, err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("%w: read worker health: %v", docautodom.ErrProviderFailed, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: worker status %d: %s", docautodom.ErrProviderFailed, resp.StatusCode, snippet(payload, 200))
	}
	var parsed struct {
		Status  string `json:"status"`
		Engine  string `json:"engine"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return "", fmt.Errorf("%w: decode worker health: %v", docautodom.ErrProviderFailed, err)
	}
	if !strings.EqualFold(strings.TrimSpace(parsed.Status), "ok") {
		return "", fmt.Errorf("%w: worker reported status %q", docautodom.ErrProviderFailed, snippet(payload, 200))
	}
	// The answer is one line for the settings page: what reads the scan, and which
	// build of it the image carries.
	if version := strings.TrimSpace(parsed.Version); version != "" {
		if engine := strings.TrimSpace(parsed.Engine); engine != "" && !strings.Contains(version, engine) {
			return engine + " " + version, nil
		}
		return version, nil
	}
	return strings.TrimSpace(parsed.Engine), nil
}

// Recognize reads a document with the worker's Tesseract.
func (c *Client) Recognize(ctx context.Context, data []byte, mimeType string) (platformdocauto.OCRResult, error) {
	if !c.Configured() {
		return platformdocauto.OCRResult{}, docautodom.ErrProviderNotConfigured
	}
	if len(data) == 0 {
		return platformdocauto.OCRResult{}, fmt.Errorf("%w: empty document", docautodom.ErrInvalidInput)
	}
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}

	answer, err := c.post(ctx, "/ocr", data, mimeType)
	if err != nil {
		return platformdocauto.OCRResult{}, err
	}
	var parsed workerResponse
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return platformdocauto.OCRResult{}, fmt.Errorf("%w: decode worker answer: %v", docautodom.ErrProviderFailed, err)
	}
	return parsed.result(), nil
}

// PDFWords returns the words of a PDF's own text layer. A scan answers empty;
// that is a normal answer, not a failure, so the caller decides whether to
// fall back to OCR.
func (c *Client) PDFWords(ctx context.Context, data []byte) (platformdocauto.OCRResult, error) {
	if !c.Configured() {
		return platformdocauto.OCRResult{}, docautodom.ErrProviderNotConfigured
	}
	answer, err := c.post(ctx, "/pdf-text", data, "application/pdf")
	if err != nil {
		return platformdocauto.OCRResult{}, err
	}
	var parsed workerResponse
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return platformdocauto.OCRResult{}, fmt.Errorf("%w: decode worker answer: %v", docautodom.ErrProviderFailed, err)
	}
	return parsed.result(), nil
}

func (c *Client) post(ctx context.Context, path string, data []byte, mimeType string) ([]byte, error) {
	// The endpoint comes from deployment configuration (DOC_WORKER_URL), never
	// from a request body: a user cannot point the API's OCR at another host.
	endpoint, err := url.JoinPath(strings.TrimRight(c.cfg.BaseURL, "/"), path)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid worker URL", docautodom.ErrProviderNotConfigured)
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	// The part carries the real content type: the worker decides from it
	// whether the bytes are a PDF to rasterise or an image to read directly.
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="file"; filename="document"`)
	header.Set("Content-Type", mimeType)
	part, err := form.CreatePart(header)
	if err != nil {
		return nil, fmt.Errorf("docworker: build request: %w", err)
	}
	if _, writeErr := part.Write(data); writeErr != nil {
		return nil, fmt.Errorf("docworker: build request: %w", writeErr)
	}
	if closeErr := form.Close(); closeErr != nil {
		return nil, fmt.Errorf("docworker: build request: %w", closeErr)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return nil, fmt.Errorf("docworker: create request: %w", err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: worker unreachable: %v", docautodom.ErrProviderFailed, err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read worker answer: %v", docautodom.ErrProviderFailed, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: worker status %d: %s", docautodom.ErrProviderFailed, resp.StatusCode, snippet(payload, 400))
	}
	return payload, nil
}

// workerResponse is the worker's JSON contract. It mirrors the Go contract
// field by field; keeping it separate means the wire format is explicit and a
// worker upgrade cannot silently rename a struct tag the API relies on.
type workerResponse struct {
	Pages int    `json:"pages"`
	Text  string `json:"text"`
	Words []struct {
		Text       string  `json:"text"`
		Confidence float64 `json:"confidence"`
		X          float64 `json:"x"`
		Y          float64 `json:"y"`
		W          float64 `json:"w"`
		H          float64 `json:"h"`
		Page       int     `json:"page"`
	} `json:"words"`
}

func (r workerResponse) result() platformdocauto.OCRResult {
	out := platformdocauto.OCRResult{
		Text:  r.Text,
		Pages: r.Pages,
		Words: make([]platformdocauto.Word, 0, len(r.Words)),
	}
	for _, w := range r.Words {
		out.Words = append(out.Words, platformdocauto.Word{
			Text:       w.Text,
			Confidence: w.Confidence,
			X:          w.X,
			Y:          w.Y,
			W:          w.W,
			H:          w.H,
			Page:       w.Page,
		})
	}
	if out.Pages == 0 {
		out.Pages = 1
	}
	return out
}

func snippet(payload []byte, limit int) string {
	text := strings.TrimSpace(string(payload))
	if len(text) <= limit {
		return text
	}
	return text[:limit]
}
