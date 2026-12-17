// Package artifactclient uploads and lists the files an agent produced for a
// chat conversation, through services/api's agent self-service attachment
// endpoints (POST/GET /api/v1/agents/me/conversations/{id}/attachments).
//
// The bytes themselves live in services/api's object storage and its shared
// files registry, the same one task attachments use; agent-runner holds
// nothing but an agent's own API key, exactly like ragclient, so the API
// stays the single place that decides which agent may touch which
// conversation (agentdom.Service.AuthorizeConversationArtifacts).
package artifactclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// KeyIssuer provides the API key an agent acts with — the same contract as
// chatloop.AgentKeyIssuer/executor.AgentKeyIssuer, so *postgres.AgentKeyRepository
// satisfies it.
type KeyIssuer interface {
	APIKeyFor(ctx context.Context, agentID uuid.UUID) (string, error)
}

// Attachment is one file attached to a conversation, as the API returns it.
type Attachment struct {
	ID             uuid.UUID `json:"id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	FileID         uuid.UUID `json:"file_id"`
	CreatedAt      time.Time `json:"created_at"`
	File           *File     `json:"file"`
	// ExtractStatus is "none" | "ready" | "failed" | "skipped" | "too_large"
	// (services/api migration 000119). Only a human upload gets extracted, so an
	// agent's own artifact reports "none".
	ExtractStatus string `json:"extract_status,omitempty"`
	// ExtractText is the text the API pulled out of the file at upload time.
	// The agent-facing list carries it and the browser's does not, which is why
	// this client is the only reader that can build a prompt from a file without
	// a filesystem.
	ExtractText string `json:"extract_text,omitempty"`
}

// File is the attachment's file metadata.
type File struct {
	ID          uuid.UUID `json:"id"`
	FileName    string    `json:"file_name"`
	ContentType string    `json:"content_type"`
	FileSize    int64     `json:"file_size"`
}

// Client calls the API as one agent at a time.
type Client struct {
	baseURL    string
	keys       KeyIssuer
	httpClient *http.Client
}

// NewClient returns a Client that calls services/api at baseURL — the value of
// INTERSTORM_API_URL (e.g. "http://api:8080", no trailing /api/v1) — acting with
// each agent's own key from keys.
func NewClient(baseURL string, keys KeyIssuer) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		keys:    keys,
		// Uploads can carry a multi-megabyte file, so the generous timeout
		// is deliberate — same order as the API's own 10 MiB inline cap.
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
}

// Enabled reports whether the client was configured. A runner deployment with
// no INTERSTORM_API_URL simply never produces artifact events rather than failing
// every turn.
func (c *Client) Enabled() bool {
	return c != nil && c.baseURL != "" && c.keys != nil
}

// Attach uploads data as one file of the conversation. fileName keeps its
// original name (that is what the reader sees); the API derives the content
// type from it when nil is passed for contentType.
func (c *Client) Attach(ctx context.Context, agentID, conversationID uuid.UUID, fileName string, data []byte) (*Attachment, error) {
	if !c.Enabled() {
		return nil, errors.New("artifactclient: not configured (InterstormAPIURL and an agent key issuer are required)")
	}
	key, err := c.keys.APIKeyFor(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: agent %s api key: %w", agentID, err)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := createFilePart(mw, fileName)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: build multipart part: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return nil, fmt.Errorf("artifactclient: write multipart part: %w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("artifactclient: close multipart body: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/agents/me/conversations/%s/attachments", c.baseURL, conversationID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: build upload request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-API-Key", key)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: upload attachment: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("artifactclient: upload failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	var out struct {
		Data Attachment `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("artifactclient: decode upload response: %w", err)
	}
	return &out.Data, nil
}

// List returns every attachment of the conversation, oldest first. Used to
// pick up the files the model attached itself through the MCP tool during a
// turn: those never pass through this process, so they are only visible here.
func (c *Client) List(ctx context.Context, agentID, conversationID uuid.UUID) ([]Attachment, error) {
	if !c.Enabled() {
		return nil, errors.New("artifactclient: not configured (InterstormAPIURL and an agent key issuer are required)")
	}
	key, err := c.keys.APIKeyFor(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: agent %s api key: %w", agentID, err)
	}
	url := fmt.Sprintf("%s/api/v1/agents/me/conversations/%s/attachments", c.baseURL, conversationID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: build list request: %w", err)
	}
	req.Header.Set("X-API-Key", key)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: list attachments: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("artifactclient: list failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	var out struct {
		Data []Attachment `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("artifactclient: decode list response: %w", err)
	}
	return out.Data, nil
}

// maxDownloadBytes bounds what one read will buffer. The API already refuses to
// inline a file past its own content cap, so hitting this means a newer server
// allowed more than this runner can hold; failing loudly beats growing without
// limit on a turn that has several files.
const maxDownloadBytes = 64 << 20

// Download reads one attachment's bytes back through the agent content route.
//
// Bytes deliberately do not travel in the trigger payload: a turn can name
// several files and a queue message is the wrong place for megabytes. The
// payload carries ids, and the runner fetches what it is about to deliver —
// same endpoint the agent's own MCP tool uses, so the same per-conversation
// binding authorizes it.
func (c *Client) Download(ctx context.Context, agentID, conversationID, attachmentID uuid.UUID) ([]byte, error) {
	if !c.Enabled() {
		return nil, errors.New("artifactclient: not configured (InterstormAPIURL and an agent key issuer are required)")
	}
	key, err := c.keys.APIKeyFor(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: agent %s api key: %w", agentID, err)
	}
	url := fmt.Sprintf("%s/api/v1/agents/me/conversations/%s/attachments/%s/content", c.baseURL, conversationID, attachmentID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: build download request: %w", err)
	}
	req.Header.Set("X-API-Key", key)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: download attachment %s: %w", attachmentID, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("artifactclient: download failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadBytes+1))
	if err != nil {
		return nil, fmt.Errorf("artifactclient: read attachment %s: %w", attachmentID, err)
	}
	if len(data) > maxDownloadBytes {
		return nil, fmt.Errorf("artifactclient: attachment %s exceeds the %d byte download cap", attachmentID, maxDownloadBytes)
	}
	return data, nil
}

// DownloadMemoryFile reads one of the agent's memory files' bytes through the
// agent's own memory content route.
//
// The id is the memory file link row, not the shared files registry row: that
// is what the route takes, and what the runner learns straight from the
// database when it reads the memory files table. Authorization is again the
// agent's own API key, so it can only reach files its own memories hold.
func (c *Client) DownloadMemoryFile(ctx context.Context, agentID, memoryFileID uuid.UUID) ([]byte, error) {
	if !c.Enabled() {
		return nil, errors.New("artifactclient: not configured (InterstormAPIURL and an agent key issuer are required)")
	}
	key, err := c.keys.APIKeyFor(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: agent %s api key: %w", agentID, err)
	}
	url := fmt.Sprintf("%s/api/v1/agents/me/memories/files/%s/content", c.baseURL, memoryFileID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: build memory file request: %w", err)
	}
	req.Header.Set("X-API-Key", key)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("artifactclient: download memory file %s: %w", memoryFileID, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("artifactclient: memory file download failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadBytes+1))
	if err != nil {
		return nil, fmt.Errorf("artifactclient: read memory file %s: %w", memoryFileID, err)
	}
	if len(data) > maxDownloadBytes {
		return nil, fmt.Errorf("artifactclient: memory file %s exceeds the %d byte download cap", memoryFileID, maxDownloadBytes)
	}
	return data, nil
}

// createFilePart adds the "file" form part with the name's own media type,
// which multipart.Writer.CreateFormFile cannot do: it hard-codes
// application/octet-stream, and the API would then have to guess from the
// extension instead of trusting what was actually sent.
func createFilePart(mw *multipart.Writer, fileName string) (io.Writer, error) {
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, escapeQuotes(fileName)))
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(fileName))); ct != "" {
		h.Set("Content-Type", ct)
	}
	return mw.CreatePart(h)
}

// escapeQuotes quotes a file name for a Content-Disposition header value,
// mirroring what mime/multipart does internally for CreateFormFile.
func escapeQuotes(s string) string {
	return strings.NewReplacer("\\", "\\\\", `"`, `\"`).Replace(s)
}
