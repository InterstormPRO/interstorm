// Package imagegen talks to an OpenAI-compatible image generation endpoint
// (POST {base_url}/images/generations). It deliberately accepts both answer
// shapes the protocol allows — an inline base64 payload (gpt-image-1 and
// compatible servers) and a URL to fetch (dall-e-3 and compatible servers) —
// because the admin only enters a base URL, model and key.
package imagegen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

const (
	// maxImageBytes caps a single image, whichever way it arrives: a provider
	// URL is streamed through io.LimitReader, and an inline payload is
	// rejected before it is decoded into memory.
	maxImageBytes = 24 << 20
	// maxResponseBytes bounds the JSON envelope itself; a base64 image is
	// ~4/3 of the image size, so this leaves headroom over maxImageBytes.
	maxResponseBytes = 40 << 20
	// maxErrorSnippetBytes bounds the provider's error text echoed back to
	// the settings form.
	maxErrorSnippetBytes = 512
)

// Config is one resolved provider: the effective settings row merged over the
// environment fallback.
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Size    string
	Timeout time.Duration
}

// Client is a thin wrapper over net/http; it holds no state worth caching, so
// the service builds one per call from the current effective settings.
//
// Two HTTP clients on purpose: the generation call goes to a base URL an
// administrator typed in (legitimately loopback or a private host — a
// self-hosted server), while the download of a provider-returned image URL is
// an external input and therefore goes through netguard's SSRF-safe dialer.
type Client struct {
	cfg   Config
	http  *http.Client
	fetch *http.Client
}

// New returns a client for cfg. A zero timeout falls back to two minutes: a
// hosted image model routinely needs tens of seconds, and the turn itself has
// its own, larger, budget.
func New(cfg Config) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &Client{
		cfg:   cfg,
		http:  &http.Client{Timeout: timeout},
		fetch: netguard.NewSafeHTTPClient(timeout),
	}
}

type generationResponse struct {
	Data  []generationDatum `json:"data"`
	Error *struct {
		Message string `json:"message"`
		Code    any    `json:"code"`
	} `json:"error"`
}

type generationDatum struct {
	B64JSON string `json:"b64_json"`
	URL     string `json:"url"`
}

// Generate asks the provider for one image and returns its decoded bytes.
//
// response_format is intentionally not sent: gpt-image-1 rejects it outright,
// while accepting either b64_json or url back means the same request works
// against both families of compatible servers.
func (c *Client) Generate(ctx context.Context, prompt, size string) (*imagegendom.GeneratedImage, error) {
	payload := map[string]any{
		"model":  c.cfg.Model,
		"prompt": prompt,
		"n":      1,
	}
	resolvedSize := strings.TrimSpace(size)
	if resolvedSize != "" {
		payload["size"] = resolvedSize
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: encode request: %v", imagegendom.ErrGenerationFailed, err)
	}
	url := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/") + "/images/generations"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", imagegendom.ErrGenerationFailed, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", imagegendom.ErrGenerationFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%w: provider returned %s%s", imagegendom.ErrGenerationFailed, resp.Status, errorSnippet(resp.Body))
	}

	var parsed generationResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode provider answer: %v", imagegendom.ErrGenerationFailed, err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, fmt.Errorf("%w: %s", imagegendom.ErrGenerationFailed, truncate(parsed.Error.Message, maxErrorSnippetBytes))
	}
	if len(parsed.Data) == 0 {
		return nil, fmt.Errorf("%w: the provider returned no image", imagegendom.ErrGenerationFailed)
	}

	datum := parsed.Data[0]
	var data []byte
	switch {
	case strings.TrimSpace(datum.B64JSON) != "":
		data, err = decodeBase64Image(datum.B64JSON)
	case strings.TrimSpace(datum.URL) != "":
		data, err = c.download(ctx, strings.TrimSpace(datum.URL))
	default:
		return nil, fmt.Errorf("%w: the provider returned neither b64_json nor url", imagegendom.ErrGenerationFailed)
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: the provider returned an empty image", imagegendom.ErrGenerationFailed)
	}

	contentType, extension := sniffImage(data)
	return &imagegendom.GeneratedImage{
		Data:        data,
		ContentType: contentType,
		Extension:   extension,
		Model:       c.cfg.Model,
		Size:        resolvedSize,
	}, nil
}

// decodeBase64Image decodes an inline payload. A handful of compatible servers
// answer with a data: URL instead of bare base64, so the prefix is tolerated.
func decodeBase64Image(encoded string) ([]byte, error) {
	value := strings.TrimSpace(encoded)
	if idx := strings.Index(value, ","); idx >= 0 && strings.HasPrefix(value, "data:") {
		value = value[idx+1:]
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("%w: decode inline image: %v", imagegendom.ErrGenerationFailed, err)
	}
	if len(decoded) > maxImageBytes {
		return nil, fmt.Errorf("%w: the generated image exceeds %d MiB", imagegendom.ErrGenerationFailed, maxImageBytes>>20)
	}
	return decoded, nil
}

// download fetches an image the provider hosts itself. The key is forwarded
// when one is configured, because some compatible gateways serve the result
// through an authenticated URL of their own.
func (c *Client) download(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build download request: %v", imagegendom.ErrGenerationFailed, err)
	}
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	resp, err := c.fetch.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: download generated image: %v", imagegendom.ErrGenerationFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < http.StatusOK || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%w: downloading the generated image returned %s", imagegendom.ErrGenerationFailed, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read generated image: %v", imagegendom.ErrGenerationFailed, err)
	}
	if len(data) > maxImageBytes {
		return nil, fmt.Errorf("%w: the generated image exceeds %d MiB", imagegendom.ErrGenerationFailed, maxImageBytes>>20)
	}
	return data, nil
}

// sniffImage derives the stored content type and file extension from the bytes
// rather than trusting a provider header, which is often absent or generic.
func sniffImage(data []byte) (contentType, extension string) {
	sample := data
	if len(sample) > 512 {
		sample = sample[:512]
	}
	switch http.DetectContentType(sample) {
	case "image/jpeg":
		return "image/jpeg", "jpg"
	case "image/gif":
		return "image/gif", "gif"
	case "image/webp":
		return "image/webp", "webp"
	default:
		return "image/png", "png"
	}
}

// errorSnippet turns a provider's error body into one short line. OpenAI's own
// envelope nests the useful text under error.message, so that is preferred
// over the raw JSON.
func errorSnippet(body io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(body, maxErrorSnippetBytes*4))
	if len(raw) == 0 {
		return ""
	}
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil && envelope.Error.Message != "" {
		return ": " + truncate(envelope.Error.Message, maxErrorSnippetBytes)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ""
	}
	return ": " + truncate(text, maxErrorSnippetBytes)
}

func truncate(s string, limit int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
