package docauto

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// Word is one recognised token with its page geometry. Confidence is -1 when
// the provider does not report a per-word score (Yandex Vision OCR does not),
// which the review UI treats as "geometry known, confidence unknown".
//
// Page is one-based. Providers that read a whole document in one call (Yandex
// Vision) report page 1 for every word: their geometry arrives per document,
// not per page, and pretending otherwise would move a box onto the wrong
// sheet. Only recognisers that really iterate pages — the document worker —
// fill it per page, which is what anchors and highlighting need.
type Word struct {
	Text       string
	Confidence float64
	X, Y, W, H float64
	Page       int
}

// OCRResult is the provider-independent contract every recogniser returns.
type OCRResult struct {
	Text  string
	Words []Word
	// Pages is the number of pages the provider processed.
	Pages int
}

// AvgConfidence returns the mean word confidence, or -1 when the provider
// reports none.
func (r OCRResult) AvgConfidence() float64 {
	sum, n := 0.0, 0
	for _, w := range r.Words {
		if w.Confidence >= 0 {
			sum += w.Confidence
			n++
		}
	}
	if n == 0 {
		return -1
	}
	return sum / float64(n)
}

// --- Yandex Vision OCR ---------------------------------------------------------

// YandexConfig configures the first-class OCR provider. Empty APIKey means
// "not configured": the parse block then fails with ErrProviderNotConfigured
// instead of silently producing an empty document.
type YandexConfig struct {
	Endpoint string
	APIKey   string
	FolderID string
	Model    string
	Timeout  time.Duration
}

// DefaultYandexEndpoint is the public OCR endpoint.
const DefaultYandexEndpoint = "https://ocr.api.cloud.yandex.net/ocr/v1/recognizeText"

// maxOCRBytes caps what we are willing to upload to the OCR provider.
const maxOCRBytes = 40 << 20

// YandexRecognizer calls Yandex Vision OCR's synchronous recogniseText
// endpoint. It needs an API key (or IAM token) and, for service-account keys,
// the folder id header.
type YandexRecognizer struct {
	cfg  YandexConfig
	http *http.Client
}

// NewYandexRecognizer builds the recogniser. A nil client is fine; the
// provider is a fixed public endpoint, not user-supplied.
func NewYandexRecognizer(cfg YandexConfig) *YandexRecognizer {
	if cfg.Endpoint == "" {
		cfg.Endpoint = DefaultYandexEndpoint
	}
	if cfg.Model == "" {
		cfg.Model = "page"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 90 * time.Second
	}
	return &YandexRecognizer{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

// Configured reports whether the provider can be called at all.
func (r *YandexRecognizer) Configured() bool {
	return r != nil && r.cfg.APIKey != "" && r.cfg.Endpoint != ""
}

type yandexRequest struct {
	MimeType      string   `json:"mimeType"`
	LanguageCodes []string `json:"languageCodes"`
	Model         string   `json:"model"`
	Content       string   `json:"content"`
}

type yandexResponse struct {
	Result struct {
		TextAnnotation struct {
			FullText string `json:"fullText"`
			Blocks   []struct {
				Lines []struct {
					Text  string `json:"text"`
					Words []struct {
						Text        string   `json:"text"`
						Confidence  *float64 `json:"confidence"`
						BoundingBox struct {
							Vertices []struct {
								X string `json:"x"`
								Y string `json:"y"`
							} `json:"vertices"`
						} `json:"boundingBox"`
					} `json:"words"`
				} `json:"lines"`
			} `json:"blocks"`
		} `json:"textAnnotation"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"result"`
}

// Recognize sends one document to Yandex and flattens the response into the
// shared OCR contract.
func (r *YandexRecognizer) Recognize(ctx context.Context, data []byte, mimeType string) (OCRResult, error) {
	if !r.Configured() {
		return OCRResult{}, docautodom.ErrProviderNotConfigured
	}
	if len(data) == 0 {
		return OCRResult{}, fmt.Errorf("%w: empty document", docautodom.ErrInvalidInput)
	}
	if len(data) > maxOCRBytes {
		return OCRResult{}, fmt.Errorf("%w: document exceeds %d bytes", docautodom.ErrInvalidInput, maxOCRBytes)
	}
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	body, err := json.Marshal(yandexRequest{
		MimeType:      mimeType,
		LanguageCodes: []string{"ru", "en"},
		Model:         r.cfg.Model,
		Content:       base64.StdEncoding.EncodeToString(data),
	})
	if err != nil {
		return OCRResult{}, fmt.Errorf("ocr: encode request: %w", err)
	}
	endpoint, err := url.Parse(r.cfg.Endpoint)
	if err != nil || endpoint.Host == "" {
		return OCRResult{}, fmt.Errorf("%w: invalid OCR endpoint", docautodom.ErrProviderNotConfigured)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return OCRResult{}, fmt.Errorf("ocr: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Api-Key "+r.cfg.APIKey)
	if r.cfg.FolderID != "" {
		req.Header.Set("x-folder-id", r.cfg.FolderID)
	}
	resp, err := r.http.Do(req)
	if err != nil {
		return OCRResult{}, fmt.Errorf("%w: %v", docautodom.ErrProviderFailed, err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return OCRResult{}, fmt.Errorf("%w: read response: %v", docautodom.ErrProviderFailed, err)
	}
	if resp.StatusCode != http.StatusOK {
		return OCRResult{}, fmt.Errorf("%w: status %d: %s", docautodom.ErrProviderFailed, resp.StatusCode, truncate(string(payload), 400))
	}
	var parsed yandexResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return OCRResult{}, fmt.Errorf("%w: decode response: %v", docautodom.ErrProviderFailed, err)
	}
	if parsed.Result.Error.Message != "" {
		return OCRResult{}, fmt.Errorf("%w: %s", docautodom.ErrProviderFailed, parsed.Result.Error.Message)
	}
	res := OCRResult{Text: parsed.Result.TextAnnotation.FullText}
	var lines []string
	for _, block := range parsed.Result.TextAnnotation.Blocks {
		for _, line := range block.Lines {
			if line.Text != "" {
				lines = append(lines, line.Text)
			}
			for _, w := range line.Words {
				// One call reads the whole document, so every box belongs to
				// page 1 as far as this API can tell.
				word := Word{Text: w.Text, Confidence: -1, X: -1, Y: -1, W: -1, H: -1, Page: 1}
				if w.Confidence != nil {
					word.Confidence = *w.Confidence
				}
				box := w.BoundingBox.Vertices
				if len(box) == 4 {
					x0, _ := parseFloat(box[0].X)
					y0, _ := parseFloat(box[0].Y)
					x2, _ := parseFloat(box[2].X)
					y2, _ := parseFloat(box[2].Y)
					word.X, word.Y, word.W, word.H = x0, y0, x2-x0, y2-y0
				}
				res.Words = append(res.Words, word)
			}
		}
	}
	if strings.TrimSpace(res.Text) == "" {
		res.Text = strings.Join(lines, "\n")
	}
	res.Pages = 1
	if res.Text == "" && len(res.Words) == 0 {
		return res, fmt.Errorf("%w: no text recognised", docautodom.ErrProviderFailed)
	}
	return res, nil
}

func parseFloat(s string) (float64, bool) {
	var f float64
	_, err := fmt.Sscanf(s, "%f", &f)
	return f, err == nil
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n]) + "…"
}

// --- Vision fallback -----------------------------------------------------------

// VisionConfig points at an OpenAI-compatible chat endpoint that accepts image
// content parts. Empty BaseURL/Model means the fallback stays off.
type VisionConfig struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
}

// Configured reports whether the fallback can be used.
func (c VisionConfig) Configured() bool {
	return strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// VisionClient asks a multimodal model to transcribe one page image. It is the
// escalation path for pages the classic recogniser could not read; PDFs are
// not sent here because rendering them to images is out of this slice.
type VisionClient struct {
	cfg  VisionConfig
	http *http.Client
}

// NewVisionClient builds the fallback client.
func NewVisionClient(cfg VisionConfig) *VisionClient {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 120 * time.Second
	}
	return &VisionClient{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

// Available reports whether the client is configured.
func (c *VisionClient) Available() bool {
	return c != nil && c.cfg.Configured()
}

// Transcribe sends the image and returns the model's text.
func (c *VisionClient) Transcribe(ctx context.Context, data []byte, mimeType string) (string, error) {
	if !c.Available() {
		return "", docautodom.ErrProviderNotConfigured
	}
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(mimeType, "image/") {
		return "", fmt.Errorf("%w: vision fallback only accepts images, got %s", docautodom.ErrInvalidInput, mimeType)
	}
	payload := map[string]any{
		"model": c.cfg.Model,
		"messages": []map[string]any{{
			"role": "user",
			"content": []map[string]any{
				{"type": "text", "text": "Transcribe this scanned document page verbatim, preserving line order and table rows. Do not summarise, do not correct anything."},
				{"type": "image_url", "image_url": map[string]any{"url": "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)}},
			},
		}},
		"temperature": 0,
		"stream":      false,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("vision: encode request: %w", err)
	}
	endpoint := strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("vision: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", docautodom.ErrProviderFailed, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return "", fmt.Errorf("%w: read response: %v", docautodom.ErrProviderFailed, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: status %d: %s", docautodom.ErrProviderFailed, resp.StatusCode, truncate(string(raw), 400))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("%w: decode response: %v", docautodom.ErrProviderFailed, err)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("%w: empty response", docautodom.ErrProviderFailed)
	}
	return parsed.Choices[0].Message.Content, nil
}
