// Package onecsvc implements onecdom.Service: validation, at-rest sealing of
// each connection's password, the connection test, the metadata and answer
// caches, and the read-only tool surface an agent reaches through its
// bindings. The OData protocol itself is internal/platform/odata1c's business,
// reached through the Source seam below.
package onecsvc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	onecdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/onec"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/odata1c"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// Source is what the service needs from a 1C publication: its metadata and one
// page of one entity set. It is an interface so the service can be tested
// without a publication; internal/platform/odata1c is the production
// implementation and only ever issues GET requests.
type Source interface {
	Metadata(ctx context.Context, cfg odata1c.Config) ([]odata1c.EntitySet, error)
	Fetch(ctx context.Context, cfg odata1c.Config, entitySet, filter string, top, skip int) (*odata1c.Page, error)
}

// client wires Source to internal/platform/odata1c. One client instance is
// reused for every call so its HTTP connection pool is kept.
type client struct {
	http *odata1c.Client
}

func (c client) Metadata(ctx context.Context, cfg odata1c.Config) ([]odata1c.EntitySet, error) {
	return c.http.Metadata(ctx, cfg)
}

func (c client) Fetch(ctx context.Context, cfg odata1c.Config, entitySet, filter string, top, skip int) (*odata1c.Page, error) {
	return c.http.Fetch(ctx, cfg, entitySet, filter, top, skip)
}

// Service is the concrete onecdom.Service.
type Service struct {
	repo onecdom.Repository
	// enc seals every stored password; nil (ENCRYPTION_KEY unset) means
	// plaintext, exactly like the SQL connectors' own fallback.
	enc *secret.Encryptor
	src Source
	// now is time.Now, replaced in tests so the two caches can be made to
	// expire without sleeping.
	now func() time.Time

	mu   sync.Mutex
	meta map[uuid.UUID]metadataEntry
	data map[string]dataEntry
}

// metadataEntry is one connection's parsed entity list and when it stops being
// reused. The 1C configuration changes rarely, hence the 24-hour TTL.
type metadataEntry struct {
	entities []*onecdom.Entity
	expires  time.Time
}

// dataEntry is one answered page and when it stops being reused. The
// 60-second TTL covers a model paging through a list in one turn.
type dataEntry struct {
	page    *onecdom.Page
	expires time.Time
}

// New returns a 1C data-connector service. enc may be nil.
func New(repo onecdom.Repository, enc *secret.Encryptor) *Service {
	return &Service{
		repo: repo,
		enc:  enc,
		src:  client{http: odata1c.NewClient()},
		now:  time.Now,
		meta: make(map[uuid.UUID]metadataEntry),
		data: make(map[string]dataEntry),
	}
}

// compile-time assertion that this type implements the domain port.
var _ onecdom.Service = (*Service)(nil)

// List returns every workspace-wide connection, without passwords.
func (s *Service) List(ctx context.Context) ([]*onecdom.Connection, error) {
	return s.repo.ListConnections(ctx)
}

// ListForProject returns the workspace-wide connections and those the project
// owns, without passwords.
func (s *Service) ListForProject(ctx context.Context, projectID uuid.UUID) ([]*onecdom.Connection, error) {
	return s.repo.ListConnectionsForProject(ctx, projectID)
}

// Get returns one connection, without its password.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*onecdom.Connection, error) {
	conn, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	return hide(conn), nil
}

// Create validates the input and stores the connection with its password
// sealed. Name uniqueness is left to the database's case-insensitive index.
func (s *Service) Create(ctx context.Context, in onecdom.CreateInput) (*onecdom.Connection, error) {
	w := onecdom.Write{
		ProjectID: in.ProjectID,
		Name:      in.Name,
		URL:       in.URL,
		Database:  in.Database,
		Username:  in.Username,
	}
	if err := normalize(&w); err != nil {
		return nil, err
	}
	sealed, err := s.seal(in.Password)
	if err != nil {
		return nil, err
	}
	w.PasswordSecret = &sealed

	conn, err := s.repo.CreateConnection(ctx, w, in.CreatedBy)
	if err != nil {
		return nil, err
	}
	return hide(conn), nil
}

// Update applies the non-nil fields of in. A nil Password keeps the stored
// one; a supplied one is sealed and replaces it. Both caches for the
// connection are dropped: a new URL or user means the old metadata and pages
// describe a publication this connection no longer points at.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in onecdom.UpdateInput) (*onecdom.Connection, error) {
	current, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}

	w := onecdom.Write{
		ProjectID: current.ProjectID,
		Name:      current.Name,
		URL:       current.URL,
		Database:  current.Database,
		Username:  current.Username,
	}
	if in.Name != nil {
		w.Name = *in.Name
	}
	if in.URL != nil {
		w.URL = *in.URL
	}
	if in.Database != nil {
		w.Database = *in.Database
	}
	if in.Username != nil {
		w.Username = *in.Username
	}
	if in.Password != nil {
		sealed, err := s.seal(*in.Password)
		if err != nil {
			return nil, err
		}
		w.PasswordSecret = &sealed
	}
	if err := normalize(&w); err != nil {
		return nil, err
	}

	conn, err := s.repo.UpdateConnection(ctx, id, w)
	if err != nil {
		return nil, err
	}
	s.forget(id)
	return hide(conn), nil
}

// Delete removes the connection and its bindings.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	if err := s.repo.DeleteConnection(ctx, id); err != nil {
		return err
	}
	s.forget(id)
	return nil
}

// Test reads the publication's $metadata and reports what answered. A
// publication that refuses is a result with OK=false and the diagnostic, not
// an error: the admin page renders that next to the form. A successful test
// also refills the metadata cache, so the first agent question does not pay
// for a second $metadata call.
func (s *Service) Test(ctx context.Context, id uuid.UUID) (*onecdom.TestResult, error) {
	conn, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	password, err := s.open(conn.PasswordSecret)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, onecdom.TestTimeout)
	defer cancel()
	start := s.now()
	sets, metaErr := s.src.Metadata(ctx, targetConfig(conn, password))
	latency := s.now().Sub(start).Milliseconds()
	if metaErr != nil {
		return &onecdom.TestResult{OK: false, LatencyMS: latency, Error: metaErr.Error()}, nil
	}

	entities := entitiesFromSets(sets)
	s.mu.Lock()
	s.meta[conn.ID] = metadataEntry{entities: entities, expires: s.now().Add(onecdom.MetadataTTL)}
	s.mu.Unlock()

	sample := entities
	if len(sample) > onecdom.SampleEntities {
		sample = sample[:onecdom.SampleEntities]
	}
	names := make([]string, 0, len(sample))
	for _, entity := range sample {
		names = append(names, entity.Name)
	}
	return &onecdom.TestResult{
		OK:          true,
		LatencyMS:   latency,
		EntityCount: len(entities),
		Entities:    names,
	}, nil
}

// Bindings returns every connection the agent is bound to.
func (s *Service) Bindings(ctx context.Context, agentID uuid.UUID) ([]*onecdom.Binding, error) {
	return s.repo.ListAgentBindings(ctx, agentID)
}

// SetBindings replaces the agent's binding set and returns it. Duplicate ids
// are collapsed: the UI cannot produce them, an API client can.
func (s *Service) SetBindings(ctx context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) ([]*onecdom.Binding, error) {
	unique := make([]uuid.UUID, 0, len(connectionIDs))
	seen := make(map[uuid.UUID]struct{}, len(connectionIDs))
	for _, id := range connectionIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if err := s.repo.ReplaceAgentBindings(ctx, agentID, unique); err != nil {
		return nil, err
	}
	return s.repo.ListAgentBindings(ctx, agentID)
}

// ListEntities returns the entity sets of a bound publication from the
// 24-hour cache, reading $metadata when the entry is missing or stale.
func (s *Service) ListEntities(ctx context.Context, agentID, connectionID uuid.UUID) ([]*onecdom.Entity, error) {
	cfg, conn, err := s.boundTarget(ctx, agentID, connectionID)
	if err != nil {
		return nil, err
	}
	return s.entities(ctx, conn.ID, cfg)
}

// EntityData reads one page of one entity set of a bound publication. The
// entity set must be one the publication's metadata names — that check is what
// keeps a caller-supplied string out of the request path — and the window is
// clamped to DefaultTop/MaxTop so a single call cannot dump a catalog.
func (s *Service) EntityData(ctx context.Context, agentID, connectionID uuid.UUID, entity, filter string, top, skip int) (*onecdom.Page, error) {
	entity = strings.TrimSpace(entity)
	if entity == "" {
		return nil, onecdom.ErrEntityUnknown
	}
	top, skip = clampWindow(top, skip)

	cfg, conn, err := s.boundTarget(ctx, agentID, connectionID)
	if err != nil {
		return nil, err
	}
	entities, err := s.entities(ctx, conn.ID, cfg)
	if err != nil {
		return nil, err
	}
	if !hasEntity(entities, entity) {
		return nil, onecdom.ErrEntityUnknown
	}

	key := dataKey(conn.ID, entity, filter, top, skip)
	if page := s.cachedPage(key); page != nil {
		cached := *page
		cached.Cached = true
		return &cached, nil
	}

	ctx, cancel := context.WithTimeout(ctx, onecdom.RequestTimeout)
	defer cancel()
	raw, err := s.src.Fetch(ctx, cfg, entity, filter, top, skip)
	if err != nil {
		return nil, wrapRequest(err)
	}

	columns := raw.Columns
	if columns == nil {
		columns = []string{}
	}
	rows := raw.Rows
	if rows == nil {
		rows = [][]*string{}
	}
	page := &onecdom.Page{
		Columns: columns,
		Rows:    rows,
		Top:     top,
		Skip:    skip,
		// A full page means another one probably exists: 1C answers at most
		// $top rows, so a short page is the end of the list.
		HasMore: len(rows) == top,
	}
	s.mu.Lock()
	s.data[key] = dataEntry{page: page, expires: s.now().Add(onecdom.ResponseTTL)}
	s.mu.Unlock()

	result := *page
	return &result, nil
}

// entities answers a connection's entity list from the cache, refreshing it
// with one $metadata read when the entry is missing or expired.
func (s *Service) entities(ctx context.Context, connectionID uuid.UUID, cfg odata1c.Config) ([]*onecdom.Entity, error) {
	s.mu.Lock()
	entry, ok := s.meta[connectionID]
	s.mu.Unlock()
	if ok && s.now().Before(entry.expires) {
		return entry.entities, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, onecdom.RequestTimeout)
	defer cancel()
	sets, err := s.src.Metadata(reqCtx, cfg)
	if err != nil {
		// A stale entry is better than no answer: the configuration is
		// unlikely to have shrunk just as the publication went quiet.
		if ok {
			return entry.entities, nil
		}
		return nil, wrapRequest(err)
	}

	entities := entitiesFromSets(sets)
	s.mu.Lock()
	s.meta[connectionID] = metadataEntry{entities: entities, expires: s.now().Add(onecdom.MetadataTTL)}
	s.mu.Unlock()
	return entities, nil
}

// cachedPage returns a live page entry, dropping it when it has expired.
func (s *Service) cachedPage(key string) *onecdom.Page {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.data[key]
	if !ok {
		return nil
	}
	if !s.now().Before(entry.expires) {
		delete(s.data, key)
		return nil
	}
	return entry.page
}

// forget drops everything cached for one connection — used when it is edited
// or deleted, because the cache describes a URL, not the row.
func (s *Service) forget(connectionID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.meta, connectionID)
	prefix := connectionID.String() + "\x00"
	for key := range s.data {
		if strings.HasPrefix(key, prefix) {
			delete(s.data, key)
		}
	}
}

// boundTarget resolves a connection the agent may use into the client
// parameters, with the stored password decrypted. Unbound, disabled and
// missing connections all come back as ErrNotBound from the repository.
func (s *Service) boundTarget(ctx context.Context, agentID, connectionID uuid.UUID) (odata1c.Config, *onecdom.Connection, error) {
	conn, err := s.repo.GetBoundConnection(ctx, agentID, connectionID)
	if err != nil {
		return odata1c.Config{}, nil, err
	}
	password, err := s.open(conn.PasswordSecret)
	if err != nil {
		return odata1c.Config{}, nil, err
	}
	return targetConfig(conn, password), conn, nil
}

// targetConfig converts a stored connection and its cleartext password into
// the client's request parameters.
func targetConfig(conn *onecdom.Connection, password string) odata1c.Config {
	return odata1c.Config{URL: conn.URL, Username: conn.Username, Password: password}
}

// entitiesFromSets maps the platform's entity sets into the domain's.
func entitiesFromSets(sets []odata1c.EntitySet) []*onecdom.Entity {
	out := make([]*onecdom.Entity, 0, len(sets))
	for _, set := range sets {
		kind, ok := onecdom.KindOf(set.Name)
		if !ok {
			continue
		}
		out = append(out, &onecdom.Entity{Name: set.Name, Kind: kind})
	}
	return out
}

// hasEntity reports whether name is one of the metadata's entity sets.
func hasEntity(entities []*onecdom.Entity, name string) bool {
	for _, entity := range entities {
		if entity.Name == name {
			return true
		}
	}
	return false
}

// clampWindow applies the default page size and the ceiling. A negative skip
// is a zero skip; the ceiling is what stops a single call from dumping a
// catalog.
func clampWindow(top, skip int) (int, int) {
	if top <= 0 {
		top = onecdom.DefaultTop
	}
	if top > onecdom.MaxTop {
		top = onecdom.MaxTop
	}
	if skip < 0 {
		skip = 0
	}
	return top, skip
}

// dataKey is the cache identity of one window: everything that changes the
// answer, and nothing else.
func dataKey(connectionID uuid.UUID, entity, filter string, top, skip int) string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d", connectionID, entity, filter, top, skip)
}

// wrapRequest keeps one ErrRequestFailed in the chain: the client already
// wraps it, a fake Source may not.
func wrapRequest(err error) error {
	if errors.Is(err, onecdom.ErrRequestFailed) || errors.Is(err, onecdom.ErrMetadataUnreadable) {
		return err
	}
	return fmt.Errorf("%w: %w", onecdom.ErrRequestFailed, err)
}

// hide drops the sealed password from a value that is about to become an API
// response.
func hide(c *onecdom.Connection) *onecdom.Connection {
	if c == nil {
		return nil
	}
	out := *c
	out.PasswordSecret = ""
	return &out
}

// normalize trims the free-text fields and rejects what the publication would
// reject later anyway — with a message the form can show against the field.
func normalize(w *onecdom.Write) error {
	w.Name = strings.TrimSpace(w.Name)
	w.URL = onecdom.NormalizeURL(w.URL)
	w.Database = strings.TrimSpace(w.Database)
	w.Username = strings.TrimSpace(w.Username)

	switch {
	case w.Name == "" || utf8.RuneCountInString(w.Name) > onecdom.MaxNameLength:
		return onecdom.ErrNameRequired
	case !onecdom.ValidURL(w.URL) || len(w.URL) > onecdom.MaxURLLength:
		return onecdom.ErrURLInvalid
	case utf8.RuneCountInString(w.Database) > onecdom.MaxDatabaseLength:
		return onecdom.ErrDatabaseRequired
	case w.Username == "" || utf8.RuneCountInString(w.Username) > onecdom.MaxUsernameLength:
		return onecdom.ErrUsernameRequired
	}
	return nil
}

// seal encrypts a password for storage. An empty password stays empty: a
// publication that accepts anonymous access needs the difference between "no
// password" and a ciphertext of "".
func (s *Service) seal(plaintext string) (string, error) {
	if s.enc == nil || plaintext == "" {
		return plaintext, nil
	}
	sealed, err := s.enc.Encrypt(plaintext)
	if err != nil {
		return "", fmt.Errorf("onec connection: seal password: %w", err)
	}
	return sealed, nil
}

// open decrypts a stored password. A ciphertext the current key cannot read is
// ErrPasswordUnreadable, which tells the admin to re-enter it.
func (s *Service) open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if s.enc == nil {
		return sealed, nil
	}
	plaintext, err := s.enc.Decrypt(sealed)
	if err != nil {
		return "", onecdom.ErrPasswordUnreadable
	}
	return plaintext, nil
}
