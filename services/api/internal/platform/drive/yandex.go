package drive

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// yandexItem is one entry of a listing answer. Only the fields the ledger and
// the panel need are requested through the "fields" parameter.
type yandexItem struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Type       string `json:"type"`
	Size       int64  `json:"size"`
	MD5        string `json:"md5"`
	Modified   string `json:"modified"`
	ResourceID string `json:"resource_id"`
}

// yandexListing is the envelope of both the disk and the public listing calls.
type yandexListing struct {
	Embedded struct {
		Items  []yandexItem `json:"items"`
		Total  int          `json:"total"`
		Limit  int          `json:"limit"`
		Offset int          `json:"offset"`
	} `json:"_embedded"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Error string `json:"error"`
}

// yandexDownload is the answer to a download call: a pre-signed href that needs
// no authorization header.
type yandexDownload struct {
	Href string `json:"href"`
}

// yandexAccount is the answer to GET /v1/disk.
type yandexAccount struct {
	User struct {
		Login   string `json:"login"`
		Display string `json:"display_name"`
	} `json:"user"`
}

// Account reports whose token this is.
func (c *Client) Account(ctx context.Context, token string) (AccountInfo, error) {
	data, err := c.do(ctx, http.MethodGet, c.cfg.APIBaseURL+"/v1/disk", token, nil, "")
	if err != nil {
		return AccountInfo{}, err
	}
	var answer yandexAccount
	if err := json.Unmarshal(data, &answer); err != nil {
		return AccountInfo{}, fmt.Errorf("%w: account answer: %v", ErrUnsupported, err)
	}
	if answer.User.Login == "" {
		return AccountInfo{}, fmt.Errorf("%w: account answer carries no login", ErrUnsupported)
	}
	return AccountInfo{Login: answer.User.Login, Display: answer.User.Display}, nil
}

// ListPage lists one folder page. A public source addresses the folder by its
// path relative to the published resource ("" is the resource itself); a token
// source uses the disk path, "disk:/" for the root.
func (c *Client) ListPage(ctx context.Context, src Source, path string, offset, limit int) (Page, error) {
	if limit <= 0 {
		limit = 100
	}
	var url string
	if src.Public() {
		url = c.cfg.APIBaseURL + "/v1/disk/public/resources?public_key=" + queryEscape(src.PublicKey) +
			"&limit=" + itoa(limit) + "&offset=" + itoa(offset) + "&sort=name&fields=" + listingFields
		if sub := strings.TrimPrefix(strings.TrimSpace(path), "/"); sub != "" {
			url += "&path=" + queryEscape("/"+sub)
		}
	} else {
		url = c.cfg.APIBaseURL + "/v1/disk/resources?path=" + queryEscape(normalizeDiskPath(path)) +
			"&limit=" + itoa(limit) + "&offset=" + itoa(offset) + "&sort=name&fields=" + listingFields
	}
	data, err := c.do(ctx, http.MethodGet, url, src.Token, nil, "")
	if err != nil {
		return Page{}, err
	}
	var answer yandexListing
	if err := json.Unmarshal(data, &answer); err != nil {
		return Page{}, fmt.Errorf("%w: listing answer: %v", ErrUnsupported, err)
	}
	items := make([]Item, 0, len(answer.Embedded.Items))
	for _, raw := range answer.Embedded.Items {
		item := Item{
			Path:     raw.Path,
			Name:     raw.Name,
			IsDir:    raw.Type == "dir",
			Checksum: raw.MD5,
			Size:     raw.Size,
		}
		if raw.Modified != "" {
			if modified, err := time.Parse(time.RFC3339, raw.Modified); err == nil {
				item.Modified = modified
			}
		}
		// A file whose path the provider left out is addressed by the folder
		// it was listed in plus its name — the ledger's identity must never
		// be empty.
		if item.Path == "" {
			item.Path = strings.TrimRight(normalizeDiskPath(path), "/") + "/" + raw.Name
		}
		items = append(items, item)
	}
	return Page{Items: items, Total: answer.Embedded.Total, Offset: answer.Embedded.Offset, Limit: answer.Embedded.Limit}, nil
}

// Download fetches one file. The provider's answer is a pre-signed href, so the
// bytes themselves come from a second, unauthenticated request.
func (c *Client) Download(ctx context.Context, src Source, item Item, maxBytes int64) ([]byte, string, error) {
	if item.Size > 0 && maxBytes > 0 && item.Size > maxBytes {
		return nil, "", fmt.Errorf("%w: %d bytes", ErrTooLarge, item.Size)
	}
	var url string
	if src.Public() {
		// The public download addresses the file by its path inside the
		// published folder; the item's own path already has that shape.
		url = c.cfg.APIBaseURL + "/v1/disk/public/resources/download?public_key=" + queryEscape(src.PublicKey) +
			"&path=" + queryEscape(item.Path)
	} else {
		url = c.cfg.APIBaseURL + "/v1/disk/resources/download?path=" + queryEscape(item.Path)
	}
	data, err := c.do(ctx, http.MethodGet, url, src.Token, nil, "")
	if err != nil {
		return nil, "", err
	}
	var answer yandexDownload
	if err := json.Unmarshal(data, &answer); err != nil || answer.Href == "" {
		return nil, "", fmt.Errorf("%w: download answer carries no href", ErrUnsupported)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, answer.Href, nil)
	if err != nil {
		return nil, "", fmt.Errorf("drive provider: build download request: %w", err)
	}
	resp, err := c.downloadHTTP.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("drive provider: download: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, "", fmt.Errorf("%w: download href refused", ErrAccessRevoked)
		case http.StatusNotFound:
			return nil, "", fmt.Errorf("%w: download href", ErrNotFound)
		}
		return nil, "", fmt.Errorf("drive provider: download answered %d", resp.StatusCode)
	}
	// Read one byte past the cap so an under-reported size is still caught.
	limit := maxBytes
	if limit <= 0 {
		limit = 1 << 40
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", fmt.Errorf("drive provider: read download: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, "", fmt.Errorf("%w: more than %d bytes", ErrTooLarge, limit)
	}
	contentType := resp.Header.Get("Content-Type")
	return body, contentType, nil
}

// listingFields keeps the listing answer small: exactly what Item fills.
const listingFields = "name,path,type,size,md5,modified"

// normalizeDiskPath turns a hand-typed folder path into the provider's own
// form: "disk:/" for the root, "disk:/a/b" for the rest.
func normalizeDiskPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "disk:/"
	}
	if strings.HasPrefix(path, "disk:") {
		return path
	}
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return "disk:/"
	}
	return "disk:/" + trimmed
}

// itoa renders an int for a query string.
func itoa(value int) string { return strconv.Itoa(value) }
