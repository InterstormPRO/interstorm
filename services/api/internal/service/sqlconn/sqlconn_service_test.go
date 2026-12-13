package sqlconnsvc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	sqlconndom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sqlconn"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/sqlsource"
)

// testKey is 32 bytes of hex (64 characters), the format ENCRYPTION_KEY
// carries.
const testKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func newTestEncryptor(t *testing.T) *secret.Encryptor {
	t.Helper()
	key, err := secret.DecodeHexKey(testKey)
	if err != nil {
		t.Fatalf("decode test key: %v", err)
	}
	enc, err := secret.NewEncryptor(key)
	if err != nil {
		t.Fatalf("new encryptor: %v", err)
	}
	return enc
}

// fakeRepo is an in-memory sqlconndom.Repository. It stores exactly what the
// service hands it, so a test can assert on the sealed value.
type fakeRepo struct {
	connections  map[uuid.UUID]*sqlconndom.Connection
	bindings     map[uuid.UUID][]uuid.UUID
	lastWrite    sqlconndom.Write
	lastWriteID  uuid.UUID
	replaceCalls [][]uuid.UUID
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		connections: map[uuid.UUID]*sqlconndom.Connection{},
		bindings:    map[uuid.UUID][]uuid.UUID{},
	}
}

func (r *fakeRepo) ListConnections(context.Context) ([]*sqlconndom.Connection, error) {
	out := make([]*sqlconndom.Connection, 0, len(r.connections))
	for _, c := range r.connections {
		copied := *c
		copied.PasswordSecret = ""
		out = append(out, &copied)
	}
	return out, nil
}

func (r *fakeRepo) ListConnectionsForProject(_ context.Context, projectID uuid.UUID) ([]*sqlconndom.Connection, error) {
	out := make([]*sqlconndom.Connection, 0, len(r.connections))
	for _, c := range r.connections {
		if c.ProjectID != nil && *c.ProjectID != projectID {
			continue
		}
		copied := *c
		copied.PasswordSecret = ""
		out = append(out, &copied)
	}
	return out, nil
}

func (r *fakeRepo) GetConnection(_ context.Context, id uuid.UUID) (*sqlconndom.Connection, error) {
	c, ok := r.connections[id]
	if !ok {
		return nil, sqlconndom.ErrNotFound
	}
	copied := *c
	return &copied, nil
}

func (r *fakeRepo) CreateConnection(_ context.Context, w sqlconndom.Write, createdBy *uuid.UUID) (*sqlconndom.Connection, error) {
	r.lastWrite = w
	c := &sqlconndom.Connection{
		ID:          uuid.New(),
		Name:        w.Name,
		Engine:      w.Engine,
		Host:        w.Host,
		Port:        w.Port,
		Database:    w.Database,
		Username:    w.Username,
		HasPassword: w.PasswordSecret != nil && *w.PasswordSecret != "",
		TLSMode:     w.TLSMode,
		ReadOnly:    true,
		CreatedBy:   createdBy,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}
	if w.PasswordSecret != nil {
		c.PasswordSecret = *w.PasswordSecret
	}
	r.connections[c.ID] = c
	copied := *c
	return &copied, nil
}

func (r *fakeRepo) UpdateConnection(_ context.Context, id uuid.UUID, w sqlconndom.Write) (*sqlconndom.Connection, error) {
	c, ok := r.connections[id]
	if !ok {
		return nil, sqlconndom.ErrNotFound
	}
	r.lastWrite = w
	r.lastWriteID = id
	c.Name, c.Engine, c.Host, c.Port, c.Database, c.Username, c.TLSMode = w.Name, w.Engine, w.Host, w.Port, w.Database, w.Username, w.TLSMode
	if w.PasswordSecret != nil {
		c.PasswordSecret = *w.PasswordSecret
		c.HasPassword = *w.PasswordSecret != ""
	}
	copied := *c
	return &copied, nil
}

func (r *fakeRepo) DeleteConnection(_ context.Context, id uuid.UUID) error {
	if _, ok := r.connections[id]; !ok {
		return sqlconndom.ErrNotFound
	}
	delete(r.connections, id)
	return nil
}

func (r *fakeRepo) ListAgentBindings(_ context.Context, agentID uuid.UUID) ([]*sqlconndom.Binding, error) {
	out := []*sqlconndom.Binding{}
	for _, id := range r.bindings[agentID] {
		c := r.connections[id]
		out = append(out, &sqlconndom.Binding{
			AgentID:      agentID,
			ConnectionID: id,
			Name:         c.Name,
			Engine:       c.Engine,
			Enabled:      true,
			CreatedAt:    time.Now(),
		})
	}
	return out, nil
}

func (r *fakeRepo) ReplaceAgentBindings(_ context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) error {
	r.replaceCalls = append(r.replaceCalls, connectionIDs)
	r.bindings[agentID] = connectionIDs
	return nil
}

func (r *fakeRepo) BoundConnectionIDs(_ context.Context, agentID uuid.UUID) ([]uuid.UUID, error) {
	return r.bindings[agentID], nil
}

// GetBoundConnection mirrors the repository's EXISTS check: the connection is
// visible only to an agent it is bound to.
func (r *fakeRepo) GetBoundConnection(ctx context.Context, agentID, connectionID uuid.UUID) (*sqlconndom.Connection, error) {
	for _, id := range r.bindings[agentID] {
		if id == connectionID {
			return r.GetConnection(ctx, connectionID)
		}
	}
	return nil, sqlconndom.ErrNotBound
}

// fakeSource is the driver edge without a server. Each call is a function the
// test sets; an unset one answers an error, so a call nobody expected shows up
// as a failure instead of a panic.
type fakeSource struct {
	probe        func(context.Context, sqlsource.Config) (sqlsource.ServerInfo, error)
	query        func(context.Context, sqlsource.Config, string, int) (sqlsource.ResultSet, error)
	listTables   func(context.Context, sqlsource.Config, int) ([]sqlsource.Table, error)
	tableColumns func(context.Context, sqlsource.Config, string, string, int) ([]sqlsource.Column, error)
}

func (f *fakeSource) Probe(ctx context.Context, cfg sqlsource.Config) (sqlsource.ServerInfo, error) {
	if f.probe == nil {
		return sqlsource.ServerInfo{}, errors.New("fake source: unexpected Probe")
	}
	return f.probe(ctx, cfg)
}

func (f *fakeSource) Query(ctx context.Context, cfg sqlsource.Config, stmt string, limit int) (sqlsource.ResultSet, error) {
	if f.query == nil {
		return sqlsource.ResultSet{}, errors.New("fake source: unexpected Query")
	}
	return f.query(ctx, cfg, stmt, limit)
}

func (f *fakeSource) ListTables(ctx context.Context, cfg sqlsource.Config, limit int) ([]sqlsource.Table, error) {
	if f.listTables == nil {
		return nil, errors.New("fake source: unexpected ListTables")
	}
	return f.listTables(ctx, cfg, limit)
}

func (f *fakeSource) TableColumns(ctx context.Context, cfg sqlsource.Config, schema, table string, limit int) ([]sqlsource.Column, error) {
	if f.tableColumns == nil {
		return nil, errors.New("fake source: unexpected TableColumns")
	}
	return f.tableColumns(ctx, cfg, schema, table, limit)
}

func validCreateInput() sqlconndom.CreateInput {
	return sqlconndom.CreateInput{
		Name:     "Warehouse",
		Engine:   sqlconndom.EnginePostgreSQL,
		Host:     "db.internal",
		Port:     5432,
		Database: "analytics",
		Username: "readonly",
		Password: "s3cret",
		TLSMode:  sqlconndom.TLSDisable,
	}
}

func TestCreate_SealsPasswordAndHidesIt(t *testing.T) {
	repo := newFakeRepo()
	enc := newTestEncryptor(t)
	svc := New(repo, enc)

	got, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got.PasswordSecret != "" {
		t.Fatalf("response carries the sealed password: %q", got.PasswordSecret)
	}
	if !got.HasPassword {
		t.Fatal("HasPassword should be true when a password was stored")
	}

	stored := repo.connections[got.ID]
	if stored.PasswordSecret == "s3cret" || stored.PasswordSecret == "" {
		t.Fatalf("password stored unsealed: %q", stored.PasswordSecret)
	}
	plaintext, err := enc.Decrypt(stored.PasswordSecret)
	if err != nil {
		t.Fatalf("decrypt stored password: %v", err)
	}
	if plaintext != "s3cret" {
		t.Fatalf("round trip = %q, want %q", plaintext, "s3cret")
	}
}

func TestCreate_StoresPlaintextWithoutEncryptor(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, nil)

	got, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if stored := repo.connections[got.ID].PasswordSecret; stored != "s3cret" {
		t.Fatalf("stored %q, want the plaintext password when no key is configured", stored)
	}
}

func TestCreate_DefaultsPortAndTLS(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, nil)
	in := validCreateInput()
	in.Engine = sqlconndom.EngineMySQL
	in.Port = 0
	in.TLSMode = ""

	got, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got.Port != 3306 {
		t.Fatalf("port = %d, want the mysql default 3306", got.Port)
	}
	if got.TLSMode != sqlconndom.TLSDisable {
		t.Fatalf("tls mode = %q, want disable", got.TLSMode)
	}
}

func TestCreate_RejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*sqlconndom.CreateInput)
		want   error
	}{
		{"empty name", func(in *sqlconndom.CreateInput) { in.Name = "  " }, sqlconndom.ErrNameRequired},
		{"long name", func(in *sqlconndom.CreateInput) { in.Name = strings.Repeat("x", 101) }, sqlconndom.ErrNameRequired},
		{"unknown engine", func(in *sqlconndom.CreateInput) { in.Engine = "oracle" }, sqlconndom.ErrEngineInvalid},
		{"empty host", func(in *sqlconndom.CreateInput) { in.Host = "" }, sqlconndom.ErrHostRequired},
		{"port out of range", func(in *sqlconndom.CreateInput) { in.Port = 70000 }, sqlconndom.ErrPortInvalid},
		{"empty database", func(in *sqlconndom.CreateInput) { in.Database = "" }, sqlconndom.ErrDatabaseRequired},
		{"empty username", func(in *sqlconndom.CreateInput) { in.Username = "" }, sqlconndom.ErrUsernameRequired},
		{"unknown tls", func(in *sqlconndom.CreateInput) { in.TLSMode = "verify-full" }, sqlconndom.ErrTLSModeInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validCreateInput()
			tc.mutate(&in)
			svc := New(newFakeRepo(), nil)
			if _, err := svc.Create(context.Background(), in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestUpdate_KeepsPasswordWhenOmitted(t *testing.T) {
	repo := newFakeRepo()
	enc := newTestEncryptor(t)
	svc := New(repo, enc)

	created, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	name := "Warehouse (renamed)"
	got, err := svc.Update(context.Background(), created.ID, sqlconndom.UpdateInput{Name: &name})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got.Name != name {
		t.Fatalf("name = %q, want %q", got.Name, name)
	}
	if repo.lastWrite.PasswordSecret != nil {
		t.Fatal("a name-only update must leave the stored password alone")
	}
	if got.PasswordSecret != "" {
		t.Fatal("the update response must not carry the password")
	}
	if !got.HasPassword {
		t.Fatal("HasPassword should stay true after a name-only update")
	}
}

func TestUpdate_NewPasswordReplacesStoredOne(t *testing.T) {
	repo := newFakeRepo()
	enc := newTestEncryptor(t)
	svc := New(repo, enc)
	created, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	password := "rotated"
	if _, err := svc.Update(context.Background(), created.ID, sqlconndom.UpdateInput{Password: &password}); err != nil {
		t.Fatalf("update: %v", err)
	}
	plaintext, err := enc.Decrypt(repo.connections[created.ID].PasswordSecret)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if plaintext != password {
		t.Fatalf("stored %q, want %q", plaintext, password)
	}
}

func TestUpdate_EngineChangeMovesPortToNewDefault(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, nil)
	created, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	engine := sqlconndom.EngineSQLServer
	got, err := svc.Update(context.Background(), created.ID, sqlconndom.UpdateInput{Engine: &engine})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got.Port != 1433 {
		t.Fatalf("port = %d, want the sqlserver default 1433", got.Port)
	}
}

func TestTest_ReportsProbeFailureAsResult(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, nil)
	created, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	svc.src = &fakeSource{probe: func(context.Context, sqlsource.Config) (sqlsource.ServerInfo, error) {
		return sqlsource.ServerInfo{}, errors.New("dial tcp 10.0.0.5:5432: connection refused")
	}}

	res, err := svc.Test(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if res.OK {
		t.Fatal("OK should be false when the server refused")
	}
	if !strings.Contains(res.Error, "connection refused") {
		t.Fatalf("error = %q, want the driver's diagnostic", res.Error)
	}
}

func TestTest_PassesDecryptedPasswordToTheProbe(t *testing.T) {
	repo := newFakeRepo()
	enc := newTestEncryptor(t)
	svc := New(repo, enc)
	created, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	var seen sqlsource.Config
	svc.src = &fakeSource{probe: func(_ context.Context, cfg sqlsource.Config) (sqlsource.ServerInfo, error) {
		seen = cfg
		return sqlsource.ServerInfo{Version: "PostgreSQL 16.2"}, nil
	}}

	res, err := svc.Test(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if !res.OK || res.ServerVersion != "PostgreSQL 16.2" {
		t.Fatalf("result = %+v, want ok with the server version", res)
	}
	if seen.Password != "s3cret" {
		t.Fatalf("probe got password %q, want the decrypted one", seen.Password)
	}
	if seen.Engine != string(sqlconndom.EnginePostgreSQL) || seen.Database != "analytics" {
		t.Fatalf("probe got %+v, want the stored target", seen)
	}
}

func TestTest_UnreadablePasswordIsAnError(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, newTestEncryptor(t))
	// A ciphertext the current key cannot open — the shape a connection saved
	// before ENCRYPTION_KEY was set produces.
	id := uuid.New()
	repo.connections[id] = &sqlconndom.Connection{
		ID:             id,
		Name:           "Old",
		Engine:         sqlconndom.EnginePostgreSQL,
		Host:           "db",
		Port:           5432,
		Database:       "db",
		Username:       "u",
		PasswordSecret: "not-a-ciphertext",
		HasPassword:    true,
		TLSMode:        sqlconndom.TLSDisable,
	}

	if _, err := svc.Test(context.Background(), id); !errors.Is(err, sqlconndom.ErrPasswordUnreadable) {
		t.Fatalf("err = %v, want ErrPasswordUnreadable", err)
	}
}

func TestSetBindings_Deduplicates(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, nil)
	agentID := uuid.New()
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		repo.connections[id] = &sqlconndom.Connection{ID: id, Name: id.String(), Engine: sqlconndom.EnginePostgreSQL}
	}

	bindings, err := svc.SetBindings(context.Background(), agentID, []uuid.UUID{a, b, a})
	if err != nil {
		t.Fatalf("set bindings: %v", err)
	}
	if len(repo.replaceCalls) != 1 {
		t.Fatalf("replace called %d times, want 1", len(repo.replaceCalls))
	}
	if got := repo.replaceCalls[0]; len(got) != 2 {
		t.Fatalf("replace got %v, want the two distinct ids", got)
	}
	if len(bindings) != 2 {
		t.Fatalf("bindings = %d, want 2", len(bindings))
	}
}

func TestListAndGet_NeverCarryTheSecret(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, nil)
	created, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	list, err := svc.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].PasswordSecret != "" {
		t.Fatalf("list = %+v, want one connection without a secret", list)
	}
	got, err := svc.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.PasswordSecret != "" {
		t.Fatal("get must not return the sealed password")
	}
}

// boundAgent returns a service holding one connection bound to a fresh agent —
// the state every tool test starts from.
func boundAgent(t *testing.T) (*Service, uuid.UUID, uuid.UUID) {
	t.Helper()
	repo := newFakeRepo()
	svc := New(repo, nil)
	created, err := svc.Create(context.Background(), validCreateInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	agentID := uuid.New()
	repo.bindings[agentID] = []uuid.UUID{created.ID}
	return svc, agentID, created.ID
}

func TestQuery_CapsTheStatementAndKeepsNulls(t *testing.T) {
	svc, agentID, connectionID := boundAgent(t)
	var (
		seenStmt  string
		seenLimit int
	)
	label := "a"
	svc.src = &fakeSource{query: func(_ context.Context, _ sqlsource.Config, stmt string, limit int) (sqlsource.ResultSet, error) {
		seenStmt, seenLimit = stmt, limit
		return sqlsource.ResultSet{
			Columns: []string{"id", "label"},
			Rows:    [][]*string{{nil, &label}},
		}, nil
	}}

	res, err := svc.Query(context.Background(), agentID, connectionID, "SELECT id, label FROM t")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if !strings.Contains(seenStmt, "interstorm_query") || !strings.Contains(seenStmt, "LIMIT 201") {
		t.Fatalf("statement = %q, want the capped derived table", seenStmt)
	}
	if seenLimit != sqlconndom.MaxQueryRows {
		t.Fatalf("limit = %d, want %d", seenLimit, sqlconndom.MaxQueryRows)
	}
	if len(res.Rows) != 1 || res.Rows[0][0] != nil || *res.Rows[0][1] != "a" {
		t.Fatalf("rows = %v, want one row of NULL and a", res.Rows)
	}
}

func TestQuery_RefusesBeforeOpeningTheConnection(t *testing.T) {
	svc, agentID, connectionID := boundAgent(t)
	svc.src = &fakeSource{query: func(context.Context, sqlsource.Config, string, int) (sqlsource.ResultSet, error) {
		t.Fatal("the driver edge must not be reached for a refused statement")
		return sqlsource.ResultSet{}, nil
	}}

	_, err := svc.Query(context.Background(), agentID, connectionID, "DELETE FROM t")
	if !errors.Is(err, sqlconndom.ErrQueryRejected) {
		t.Fatalf("err = %v, want ErrQueryRejected", err)
	}
	if !strings.Contains(err.Error(), "DELETE") {
		t.Fatalf("message %q does not name the keyword", err.Error())
	}
}

func TestQuery_AnotherAgentsConnectionIsNotBound(t *testing.T) {
	svc, _, connectionID := boundAgent(t)
	svc.src = &fakeSource{}

	_, err := svc.Query(context.Background(), uuid.New(), connectionID, "SELECT 1")
	if !errors.Is(err, sqlconndom.ErrNotBound) {
		t.Fatalf("err = %v, want ErrNotBound for an agent that is not bound", err)
	}
}

func TestQuery_DatabaseFailureIsWrapped(t *testing.T) {
	svc, agentID, connectionID := boundAgent(t)
	svc.src = &fakeSource{query: func(context.Context, sqlsource.Config, string, int) (sqlsource.ResultSet, error) {
		return sqlsource.ResultSet{}, errors.New(`relation "nope" does not exist`)
	}}

	_, err := svc.Query(context.Background(), agentID, connectionID, "SELECT * FROM nope")
	if !errors.Is(err, sqlconndom.ErrQueryFailed) {
		t.Fatalf("err = %v, want ErrQueryFailed", err)
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("message %q does not carry the database's diagnostic", err.Error())
	}
}

func TestListTables_MapsTheCatalog(t *testing.T) {
	svc, agentID, connectionID := boundAgent(t)
	svc.src = &fakeSource{listTables: func(_ context.Context, _ sqlsource.Config, limit int) ([]sqlsource.Table, error) {
		if limit != sqlconndom.MaxTables {
			t.Fatalf("limit = %d, want %d", limit, sqlconndom.MaxTables)
		}
		return []sqlsource.Table{{Schema: "public", Name: "orders"}}, nil
	}}

	tables, err := svc.ListTables(context.Background(), agentID, connectionID)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	if len(tables) != 1 || tables[0].Schema != "public" || tables[0].Name != "orders" {
		t.Fatalf("tables = %+v, want public.orders", tables)
	}
}

func TestTableSchema_RequiresBothNamesAndMapsColumns(t *testing.T) {
	svc, agentID, connectionID := boundAgent(t)
	svc.src = &fakeSource{tableColumns: func(_ context.Context, _ sqlsource.Config, schema, table string, limit int) ([]sqlsource.Column, error) {
		if schema != "public" || table != "orders" {
			t.Fatalf("introspected %q.%q, want public.orders", schema, table)
		}
		if limit != sqlconndom.MaxColumns {
			t.Fatalf("limit = %d, want %d", limit, sqlconndom.MaxColumns)
		}
		return []sqlsource.Column{{Name: "id", DataType: "integer", Nullable: false}}, nil
	}}

	if _, err := svc.TableSchema(context.Background(), agentID, connectionID, " ", "orders"); !errors.Is(err, sqlconndom.ErrTableRequired) {
		t.Fatalf("err = %v, want ErrTableRequired without a schema", err)
	}

	columns, err := svc.TableSchema(context.Background(), agentID, connectionID, " public ", "orders")
	if err != nil {
		t.Fatalf("table schema: %v", err)
	}
	if len(columns) != 1 || columns[0].Name != "id" || columns[0].DataType != "integer" || columns[0].Nullable {
		t.Fatalf("columns = %+v, want id integer NOT NULL", columns)
	}
}
