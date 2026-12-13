// Package odata1c is the HTTP edge of the 1C data connector (phase 5, tasks
// 5.4/5.5): it reads a publication's $metadata and one page of one entity set
// through the standard OData protocol 1C exposes, and nothing else.
//
// The package is read-only by construction: the only two methods issue GET
// requests, and there is no code path that could send POST, MERGE, PATCH or
// DELETE to the publication. That is stronger than validating verbs, because
// there is no verb to validate.
//
// Requests carry the connection's user and password as HTTP basic auth, which
// is how a 1C OData publication authenticates. Nothing here logs them.
//
// The URL is an administrator-supplied address, exactly like a SQL
// connection's host: creating or testing a connection takes settings:write, the
// same root-equivalent tier as the embedding provider, and an agent can only
// reach publications bound to it. This build deliberately does not block
// private address ranges — an on-premise 1C is usually on one — and that trust
// boundary is the reason the address is not something a member can set.
package odata1c

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	onecdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/onec"
)

// Config is one connection's request parameters with the password in clear.
type Config struct {
	// URL is the publication's OData base URL, already normalized (no
	// trailing slash).
	URL      string
	Username string
	Password string
}

// EntitySet is one entity set named by $metadata.
type EntitySet struct {
	Name string
}

// Page is one answered window of an entity set: the columns found across its
// rows and the rows stringified.
type Page struct {
	Columns []string
	Rows    [][]*string
}

// Client speaks OData to a 1C publication. It is safe for concurrent use; one
// instance serves every connection, and the caller passes the per-request
// context that carries the timeout.
type Client struct {
	http *http.Client
}

// NewClient returns a client. The http.Client's own timeout stays unset so the
// caller's context is the single time budget of a request.
func NewClient() *Client {
	return &Client{http: &http.Client{}}
}

// Metadata reads and parses {url}/$metadata, returning the entity sets that
// belong to the families an analyst asks about (see onecdom.KindOf). The
// answer is capped at MaxMetadataBytes so a hostile or broken publication
// cannot exhaust memory.
func (c *Client) Metadata(ctx context.Context, cfg Config) ([]EntitySet, error) {
	body, err := c.get(ctx, strings.TrimRight(cfg.URL, "/")+"/$metadata", cfg, onecdom.MaxMetadataBytes)
	if err != nil {
		return nil, err
	}
	sets, err := ParseMetadata(body)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", onecdom.ErrMetadataUnreadable, err)
	}
	return sets, nil
}

// Fetch reads one window of one entity set: {url}/{entitySet}?$format=json with
// an optional $filter and the $top/$skip window. The entity set name must have
// come from Metadata — the service checks that before calling — so it cannot
// carry a path segment of its own.
func (c *Client) Fetch(ctx context.Context, cfg Config, entitySet, filter string, top, skip int) (*Page, error) {
	values := url.Values{}
	values.Set("$format", "json")
	if top > 0 {
		values.Set("$top", strconv.Itoa(top))
	}
	if skip > 0 {
		values.Set("$skip", strconv.Itoa(skip))
	}
	if strings.TrimSpace(filter) != "" {
		values.Set("$filter", filter)
	}
	requestURL := strings.TrimRight(cfg.URL, "/") + "/" + url.PathEscape(entitySet) + "?" + values.Encode()

	body, err := c.get(ctx, requestURL, cfg, onecdom.MaxMetadataBytes)
	if err != nil {
		return nil, err
	}
	return ParsePage(body)
}

// get is the only place this package talks HTTP, and it only ever issues GET.
func (c *Client) get(ctx context.Context, requestURL string, cfg Config, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %w", onecdom.ErrRequestFailed, err)
	}
	req.Header.Set("Accept", "application/json, application/xml;q=0.9")
	if cfg.Username != "" {
		req.SetBasicAuth(cfg.Username, cfg.Password)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", onecdom.ErrRequestFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, fmt.Errorf("%w: read body: %w", onecdom.ErrRequestFailed, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%w: 1C answered %s: %s", onecdom.ErrRequestFailed, resp.Status, snippet(body))
	}
	return body, nil
}

// snippet keeps an error message readable: 1C's own fault pages are long HTML.
func snippet(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	return text
}

// edmx is the subset of an OData $metadata document this build reads: the
// entity sets of the first or any schema's entity container.
type edmx struct {
	DataServices struct {
		Schemas []struct {
			EntityContainers []struct {
				EntitySets []struct {
					Name string `xml:"Name,attr"`
				} `xml:"EntitySet"`
			} `xml:"EntityContainer"`
		} `xml:"Schema"`
	} `xml:"DataServices"`
}

// ParseMetadata extracts the entity sets of the analyst-relevant families from
// an EDMX document. Names keep their 1C prefix (Catalog_Номенклатура): that is
// what a request has to use.
func ParseMetadata(body []byte) ([]EntitySet, error) {
	var doc edmx
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("parse $metadata: %w", err)
	}
	seen := make(map[string]struct{})
	sets := make([]EntitySet, 0, 64)
	for _, schema := range doc.DataServices.Schemas {
		for _, container := range schema.EntityContainers {
			for _, set := range container.EntitySets {
				name := strings.TrimSpace(set.Name)
				if name == "" {
					continue
				}
				if _, ok := onecdom.KindOf(name); !ok {
					continue
				}
				if _, dup := seen[name]; dup {
					continue
				}
				seen[name] = struct{}{}
				sets = append(sets, EntitySet{Name: name})
			}
		}
	}
	sort.Slice(sets, func(i, j int) bool { return sets[i].Name < sets[j].Name })
	return sets, nil
}

// ParsePage turns one OData answer into columns and stringified rows. Both the
// old 1C envelope ("odata.metadata") and the standard one ("@odata.context")
// carry the rows in "value", so only that key is read.
func ParsePage(body []byte) (*Page, error) {
	var payload struct {
		Value []map[string]json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("%w: parse JSON: %w", onecdom.ErrRequestFailed, err)
	}
	return &Page{Columns: pageColumns(payload.Value), Rows: pageRows(payload.Value)}, nil
}

// pageColumns is the union of the rows' keys, with the two fields every 1C
// reference carries first (Ref_Key, then Description) and the rest sorted, so
// the same page always renders the same way.
func pageColumns(rows []map[string]json.RawMessage) []string {
	seen := make(map[string]struct{})
	for _, row := range rows {
		for key := range row {
			seen[key] = struct{}{}
		}
	}
	columns := make([]string, 0, len(seen))
	for key := range seen {
		columns = append(columns, key)
	}
	sort.Slice(columns, func(i, j int) bool {
		return columnRank(columns[i]) < columnRank(columns[j]) ||
			(columnRank(columns[i]) == columnRank(columns[j]) && columns[i] < columns[j])
	})
	return columns
}

// columnRank puts Ref_Key and Description ahead of the rest: they identify a
// reference and are what a reader looks at first.
func columnRank(column string) int {
	switch column {
	case "Ref_Key":
		return 0
	case "Description":
		return 1
	}
	return 2
}

// pageRows stringifies each cell. A nested object — a 1C reference with its
// Ref_Key and Description — becomes compact JSON so both fields stay visible to
// the agent instead of collapsing into one label.
func pageRows(rows []map[string]json.RawMessage) [][]*string {
	columns := pageColumns(rows)
	out := make([][]*string, 0, len(rows))
	for _, row := range rows {
		cells := make([]*string, len(columns))
		for i, column := range columns {
			raw, ok := row[column]
			if !ok {
				continue
			}
			cells[i] = cellText(raw)
		}
		out = append(out, cells)
	}
	return out
}

// cellText renders one JSON cell as a string, or nil for null.
func cellText(raw json.RawMessage) *string {
	trimmed := strings.TrimSpace(string(raw))
	switch {
	case trimmed == "" || trimmed == "null":
		return nil
	case strings.HasPrefix(trimmed, "{"):
		compact := compactJSON(raw)
		return &compact
	case strings.HasPrefix(trimmed, "["):
		compact := compactJSON(raw)
		return &compact
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return &text
	}
	// Numbers and booleans keep their JSON spelling, which is what a reader
	// expects ("1200.5", "true").
	return &trimmed
}

// compactJSON re-encodes a nested value without its insignificant whitespace.
func compactJSON(raw json.RawMessage) string {
	var buffer bytes.Buffer
	if err := json.Compact(&buffer, raw); err != nil {
		return string(raw)
	}
	return buffer.String()
}
