// Package stt implements an OpenAI-compatible audio transcription client.
package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Config contains server-only transcription provider settings.
type Config struct {
	BaseURL  string
	APIKey   string
	Model    string
	Language string
}

// Segment is a provider transcript segment in seconds.
type Segment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// Result is the normalized verbose_json transcription response.
type Result struct {
	Text     string
	Language string
	Duration float64
	Segments []Segment
}

// Client submits bounded audio chunks to /audio/transcriptions.
type Client struct {
	cfg  Config
	http *http.Client
}

// New creates a transcription client. Configuration validation belongs to config.Load.
func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: 10 * time.Minute}}
}

// Transcribe sends one audio chunk and never buffers the supplied audio in memory.
func (c *Client) Transcribe(ctx context.Context, fileName, contentType string, audio io.Reader) (Result, error) {
	if strings.TrimSpace(c.cfg.BaseURL) == "" || strings.TrimSpace(c.cfg.Model) == "" {
		return Result{}, fmt.Errorf("stt: base URL and model are required")
	}
	endpoint, err := url.Parse(strings.TrimRight(c.cfg.BaseURL, "/") + "/audio/transcriptions")
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return Result{}, fmt.Errorf("stt: invalid base URL")
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		return Result{}, fmt.Errorf("stt: create file part: %w", err)
	}
	if _, err := io.Copy(part, audio); err != nil {
		return Result{}, fmt.Errorf("stt: write file part: %w", err)
	}
	for field, value := range map[string]string{
		"model":           c.cfg.Model,
		"response_format": "verbose_json",
	} {
		if err := writer.WriteField(field, value); err != nil {
			return Result{}, fmt.Errorf("stt: write %s: %w", field, err)
		}
	}
	if c.cfg.Language != "" {
		if err := writer.WriteField("language", c.cfg.Language); err != nil {
			return Result{}, fmt.Errorf("stt: write language: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return Result{}, fmt.Errorf("stt: close multipart body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), &body)
	if err != nil {
		return Result{}, fmt.Errorf("stt: create request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("stt: request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if err != nil {
		return Result{}, fmt.Errorf("stt: read response: %w", err)
	}
	if len(data) > 8*1024*1024 {
		return Result{}, fmt.Errorf("stt: provider response exceeds 8 MiB")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{}, fmt.Errorf("stt: provider returned %s", resp.Status)
	}
	var payload struct {
		Text     string    `json:"text"`
		Language string    `json:"language"`
		Duration float64   `json:"duration"`
		Segments []Segment `json:"segments"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return Result{}, fmt.Errorf("stt: decode response: %w", err)
	}
	payload.Text = strings.TrimSpace(payload.Text)
	if payload.Text == "" && len(payload.Segments) > 0 {
		texts := make([]string, 0, len(payload.Segments))
		for _, segment := range payload.Segments {
			if text := strings.TrimSpace(segment.Text); text != "" {
				texts = append(texts, text)
			}
		}
		payload.Text = strings.Join(texts, " ")
	}
	return Result{Text: payload.Text, Language: payload.Language, Duration: payload.Duration, Segments: payload.Segments}, nil
}
