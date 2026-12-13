// Package sqlconnsvc implements sqlconndom.Service: validation, at-rest
// sealing of each connection's password, the connection test, and the
// read-only tool surface an agent reaches through its bindings. The SQL itself
// is internal/platform/sqlsource's business, reached through the Source seam
// below; statement policing is internal/platform/sqlguard's.
package sqlconnsvc

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	sqlconndom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sqlconn"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/sqlguard"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/sqlsource"
)

// Service is the concrete sqlconndom.Service.
type Service struct {
	repo sqlconndom.Repository
	// enc seals every stored password; nil (ENCRYPTION_KEY unset) means
	// plaintext, exactly like the agent service's own encryptKey fallback.
	enc *secret.Encryptor
	// src is the driver edge: opening a server, querying it and reading its
	// catalog. Production uses drivers{}; tests substitute a fake so no
	// server is needed.
	src Source
}

// Source is what the service needs from a real database — enough to test a
// connection and enough for the three agent tools. It is an interface so the
// service can be tested without a server; internal/platform/sqlsource is the
// production implementation.
type Source interface {
	Probe(ctx context.Context, cfg sqlsource.Config) (sqlsource.ServerInfo, error)
	Query(ctx context.Context, cfg sqlsource.Config, stmt string, limit int) (sqlsource.ResultSet, error)
	ListTables(ctx context.Context, cfg sqlsource.Config, limit int) ([]sqlsource.Table, error)
	TableColumns(ctx context.Context, cfg sqlsource.Config, schema, table string, limit int) ([]sqlsource.Column, error)
}

// drivers wires Source to internal/platform/sqlsource. Four one-line methods
// on purpose: this is where a future pool or metadata cache would live.
type drivers struct{}

func (drivers) Probe(ctx context.Context, cfg sqlsource.Config) (sqlsource.ServerInfo, error) {
	return sqlsource.Probe(ctx, cfg)
}

func (drivers) Query(ctx context.Context, cfg sqlsource.Config, stmt string, limit int) (sqlsource.ResultSet, error) {
	return sqlsource.Query(ctx, cfg, stmt, limit)
}

func (drivers) ListTables(ctx context.Context, cfg sqlsource.Config, limit int) ([]sqlsource.Table, error) {
	return sqlsource.ListTables(ctx, cfg, limit)
}

func (drivers) TableColumns(ctx context.Context, cfg sqlsource.Config, schema, table string, limit int) ([]sqlsource.Column, error) {
	return sqlsource.TableColumns(ctx, cfg, schema, table, limit)
}

// New returns a data-connector service. enc may be nil.
func New(repo sqlconndom.Repository, enc *secret.Encryptor) *Service {
	return &Service{repo: repo, enc: enc, src: drivers{}}
}

// compile-time assertion that this type implements the domain port.
var _ sqlconndom.Service = (*Service)(nil)

// List returns every workspace-wide connection, without passwords.
func (s *Service) List(ctx context.Context) ([]*sqlconndom.Connection, error) {
	return s.repo.ListConnections(ctx)
}

// ListForProject returns the workspace connections plus the project's own,
// without passwords. The project's members manage only their own rows; the
// handler checks ownership before a write.
func (s *Service) ListForProject(ctx context.Context, projectID uuid.UUID) ([]*sqlconndom.Connection, error) {
	return s.repo.ListConnectionsForProject(ctx, projectID)
}

// Get returns one connection, without its password.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*sqlconndom.Connection, error) {
	conn, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	return hide(conn), nil
}

// Create validates the input and stores the connection with its password
// sealed. Name uniqueness is left to the database's case-insensitive index,
// so two concurrent creates cannot both succeed.
func (s *Service) Create(ctx context.Context, in sqlconndom.CreateInput) (*sqlconndom.Connection, error) {
	w := sqlconndom.Write{
		ProjectID: in.ProjectID,
		Name:      in.Name,
		Engine:    in.Engine,
		Host:      in.Host,
		Port:      in.Port,
		Database:  in.Database,
		Username:  in.Username,
		TLSMode:   in.TLSMode,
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
// one; a supplied one is sealed and replaces it. Changing the engine without
// naming a port moves the port to the new engine's default instead of keeping
// a PostgreSQL port on a MySQL connection.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in sqlconndom.UpdateInput) (*sqlconndom.Connection, error) {
	current, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}

	w := sqlconndom.Write{
		ProjectID: current.ProjectID,
		Name:      current.Name,
		Engine:    current.Engine,
		Host:      current.Host,
		Port:      current.Port,
		Database:  current.Database,
		Username:  current.Username,
		TLSMode:   current.TLSMode,
	}
	if in.Name != nil {
		w.Name = *in.Name
	}
	if in.Engine != nil {
		if *in.Engine != current.Engine && in.Port == nil {
			w.Port = 0 // re-defaulted for the new engine below
		}
		w.Engine = *in.Engine
	}
	if in.Host != nil {
		w.Host = *in.Host
	}
	if in.Port != nil {
		w.Port = *in.Port
	}
	if in.Database != nil {
		w.Database = *in.Database
	}
	if in.Username != nil {
		w.Username = *in.Username
	}
	if in.TLSMode != nil {
		w.TLSMode = *in.TLSMode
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
	return hide(conn), nil
}

// Delete removes the connection and its bindings.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.repo.DeleteConnection(ctx, id)
}

// Test opens the stored connection and reports what answered. A server that
// refuses is a result with OK=false and the driver's message, not an error:
// the admin page renders that next to the form.
func (s *Service) Test(ctx context.Context, id uuid.UUID) (*sqlconndom.TestResult, error) {
	conn, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	password, err := s.open(conn.PasswordSecret)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, sqlconndom.TestTimeout)
	defer cancel()
	start := time.Now()
	info, probeErr := s.src.Probe(ctx, sourceConfig(conn, password))
	latency := time.Since(start).Milliseconds()
	if probeErr != nil {
		return &sqlconndom.TestResult{OK: false, LatencyMS: latency, Error: probeErr.Error()}, nil
	}
	return &sqlconndom.TestResult{OK: true, LatencyMS: latency, ServerVersion: info.Version}, nil
}

// Bindings returns every connection the agent is bound to.
func (s *Service) Bindings(ctx context.Context, agentID uuid.UUID) ([]*sqlconndom.Binding, error) {
	return s.repo.ListAgentBindings(ctx, agentID)
}

// SetBindings replaces the agent's binding set and returns it. Duplicate ids
// are collapsed: the UI cannot produce them, an API client can.
func (s *Service) SetBindings(ctx context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) ([]*sqlconndom.Binding, error) {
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

// BoundConnectionIDs returns the agent's enabled connections.
func (s *Service) BoundConnectionIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error) {
	return s.repo.BoundConnectionIDs(ctx, agentID)
}

// ListTables returns the tables and views of a bound connection. The names
// are the connection's own catalog, so the agent navigates a database it was
// deliberately given instead of guessing table names.
func (s *Service) ListTables(ctx context.Context, agentID, connectionID uuid.UUID) ([]*sqlconndom.TableInfo, error) {
	cfg, err := s.boundTarget(ctx, agentID, connectionID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, sqlconndom.QueryTimeout)
	defer cancel()

	tables, err := s.src.ListTables(ctx, cfg, sqlconndom.MaxTables)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", sqlconndom.ErrQueryFailed, err)
	}
	out := make([]*sqlconndom.TableInfo, 0, len(tables))
	for _, t := range tables {
		out = append(out, &sqlconndom.TableInfo{Schema: t.Schema, Name: t.Name})
	}
	return out, nil
}

// TableSchema returns the columns of one table of a bound connection.
func (s *Service) TableSchema(ctx context.Context, agentID, connectionID uuid.UUID, schema, table string) ([]*sqlconndom.ColumnInfo, error) {
	schema = strings.TrimSpace(schema)
	table = strings.TrimSpace(table)
	if schema == "" || table == "" {
		return nil, sqlconndom.ErrTableRequired
	}
	cfg, err := s.boundTarget(ctx, agentID, connectionID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, sqlconndom.QueryTimeout)
	defer cancel()

	columns, err := s.src.TableColumns(ctx, cfg, schema, table, sqlconndom.MaxColumns)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", sqlconndom.ErrQueryFailed, err)
	}
	out := make([]*sqlconndom.ColumnInfo, 0, len(columns))
	for _, c := range columns {
		out = append(out, &sqlconndom.ColumnInfo{Name: c.Name, DataType: c.DataType, Nullable: c.Nullable})
	}
	return out, nil
}

// Query validates one statement and runs it against a bound connection. The
// statement is validated before the server is opened, so a write attempt never
// costs a connection; the row cap goes to the server where the dialect allows
// it and is enforced by the reader either way.
func (s *Service) Query(ctx context.Context, agentID, connectionID uuid.UUID, query string) (*sqlconndom.QueryResult, error) {
	stmt, err := sqlguard.Validate(query)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", sqlconndom.ErrQueryRejected, err)
	}
	cfg, err := s.boundTarget(ctx, agentID, connectionID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, sqlconndom.QueryTimeout)
	defer cancel()

	capped := sqlsource.CapStatement(cfg.Engine, stmt.SQL, stmt.Wrappable, sqlconndom.MaxQueryRows)
	res, err := s.src.Query(ctx, cfg, capped, sqlconndom.MaxQueryRows)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", sqlconndom.ErrQueryFailed, err)
	}
	return &sqlconndom.QueryResult{Columns: res.Columns, Rows: res.Rows, Truncated: res.Truncated}, nil
}

// boundTarget resolves a connection the agent may use into the driver layer's
// open parameters, with the stored password decrypted. Unbound, disabled and
// missing connections all come back as ErrNotBound from the repository.
func (s *Service) boundTarget(ctx context.Context, agentID, connectionID uuid.UUID) (sqlsource.Config, error) {
	conn, err := s.repo.GetBoundConnection(ctx, agentID, connectionID)
	if err != nil {
		return sqlsource.Config{}, err
	}
	password, err := s.open(conn.PasswordSecret)
	if err != nil {
		return sqlsource.Config{}, err
	}
	return sourceConfig(conn, password), nil
}

// sourceConfig converts a stored connection and its cleartext password into
// the driver layer's open parameters.
func sourceConfig(conn *sqlconndom.Connection, password string) sqlsource.Config {
	return sqlsource.Config{
		Engine:   string(conn.Engine),
		Host:     conn.Host,
		Port:     conn.Port,
		Database: conn.Database,
		Username: conn.Username,
		Password: password,
		TLSMode:  string(conn.TLSMode),
	}
}

// hide drops the sealed password from a value that is about to become an API
// response. Everything else on the entity is safe to expose.
func hide(c *sqlconndom.Connection) *sqlconndom.Connection {
	if c == nil {
		return nil
	}
	out := *c
	out.PasswordSecret = ""
	return &out
}

// normalize trims the free-text fields, defaults the port and TLS mode, and
// rejects what the server would reject later anyway — with a message the form
// can show against the right field.
func normalize(w *sqlconndom.Write) error {
	w.Name = strings.TrimSpace(w.Name)
	w.Host = strings.TrimSpace(w.Host)
	w.Database = strings.TrimSpace(w.Database)
	w.Username = strings.TrimSpace(w.Username)

	if !w.Engine.Valid() {
		return sqlconndom.ErrEngineInvalid
	}
	if w.Port == 0 {
		w.Port = w.Engine.DefaultPort()
	}
	if w.TLSMode == "" {
		w.TLSMode = sqlconndom.TLSDisable
	}

	switch {
	case w.Name == "" || utf8.RuneCountInString(w.Name) > sqlconndom.MaxNameLength:
		return sqlconndom.ErrNameRequired
	case w.Host == "" || len(w.Host) > sqlconndom.MaxHostLength:
		return sqlconndom.ErrHostRequired
	case w.Port < 1 || w.Port > 65535:
		return sqlconndom.ErrPortInvalid
	case w.Database == "" || utf8.RuneCountInString(w.Database) > sqlconndom.MaxDatabaseLength:
		return sqlconndom.ErrDatabaseRequired
	case w.Username == "" || utf8.RuneCountInString(w.Username) > sqlconndom.MaxDatabaseLength:
		return sqlconndom.ErrUsernameRequired
	case !w.TLSMode.Valid():
		return sqlconndom.ErrTLSModeInvalid
	}
	return nil
}

// seal encrypts a password for storage. An empty password stays empty: a
// server that accepts password-less access needs the difference between "no
// password" and a ciphertext of "".
func (s *Service) seal(plaintext string) (string, error) {
	if s.enc == nil || plaintext == "" {
		return plaintext, nil
	}
	sealed, err := s.enc.Encrypt(plaintext)
	if err != nil {
		return "", fmt.Errorf("sql connection: seal password: %w", err)
	}
	return sealed, nil
}

// open decrypts a stored password. A ciphertext the current key cannot read
// (a deployment that added ENCRYPTION_KEY after the connection was saved) is
// ErrPasswordUnreadable, which tells the admin to re-enter it instead of
// presenting the authentication failure the server would report.
func (s *Service) open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if s.enc == nil {
		return sealed, nil
	}
	plaintext, err := s.enc.Decrypt(sealed)
	if err != nil {
		return "", sqlconndom.ErrPasswordUnreadable
	}
	return plaintext, nil
}
