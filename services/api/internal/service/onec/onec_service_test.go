package onecsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	onecdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/onec"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/odata1c"
)

// fakeRepo is an in-memory onecdom.Repository. It stores exactly what the
// service hands it, so a test can assert on the sealed value.
type fakeRepo struct {
	connections map[uuid.UUID]*onecdom.Connection
	bindings    map[uuid.UUID][]uuid.UUID
	lastWrite   onecdom.Write
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		connections: map[uuid.UUID]*onecdom.Connection{},
		bindings:    map[uuid.UUID][]uuid.UUID{},
	}
}

func (r *fakeRepo) ListConnections(context.Context) ([]*onecdom.Connection, error) {
	out := make([]*onecdom.Connection, 0, len(r.connections))
	for _, c := range r.connections {
		copied := *c
		copied.PasswordSecret = ""
		out = append(out, &copied)
	}
	return out, nil
}

func (r *fakeRepo) ListConnectionsForProject(_ context.Context, projectID uuid.UUID) ([]*onecdom.Connection, error) {
	out := make([]*onecdom.Connection, 0, len(r.connections))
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

func (r *fakeRepo) GetConnection(_ context.Context, id uuid.UUID) (*onecdom.Connection, error) {
	c, ok := r.connections[id]
	if !ok {
		return nil, onecdom.ErrNotFound
	}
	copied := *c
	return &copied, nil
}

func (r *fakeRepo) CreateConnection(_ context.Context, w onecdom.Write, createdBy *uuid.UUID) (*onecdom.Connection, error) {
	r.lastWrite = w
	c := &onecdom.Connection{
		ID:          uuid.New(),
		Name:        w.Name,
		URL:         w.URL,
		Database:    w.Database,
		Username:    w.Username,
		HasPassword: w.PasswordSecret != nil && *w.PasswordSecret != "",
		ReadOnly:    true,
		CreatedBy:   createdBy,
	}
	if w.PasswordSecret != nil {
		c.PasswordSecret = *w.PasswordSecret
	}
	r.connections[c.ID] = c
	return c, nil
}

func (r *fakeRepo) UpdateConnection(_ context.Context, id uuid.UUID, w onecdom.Write) (*onecdom.Connection, error) {
	c, ok := r.connections[id]
	if !ok {
		return nil, onecdom.ErrNotFound
	}
	r.lastWrite = w
	c.Name = w.Name
	c.URL = w.URL
	c.Database = w.Database
	c.Username = w.Username
	if w.PasswordSecret != nil {
		c.PasswordSecret = *w.PasswordSecret
		c.HasPassword = *w.PasswordSecret != ""
	}
	return c, nil
}

func (r *fakeRepo) DeleteConnection(_ context.Context, id uuid.UUID) error {
	if _, ok := r.connections[id]; !ok {
		return onecdom.ErrNotFound
	}
	delete(r.connections, id)
	return nil
}

func (r *fakeRepo) ListAgentBindings(_ context.Context, agentID uuid.UUID) ([]*onecdom.Binding, error) {
	out := []*onecdom.Binding{}
	for _, id := range r.bindings[agentID] {
		c, ok := r.connections[id]
		if !ok {
			continue
		}
		out = append(out, &onecdom.Binding{
			AgentID:      agentID,
			ConnectionID: id,
			Name:         c.Name,
			Database:     c.Database,
			Enabled:      true,
		})
	}
	return out, nil
}

func (r *fakeRepo) ReplaceAgentBindings(_ context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) error {
	for _, id := range connectionIDs {
		if _, ok := r.connections[id]; !ok {
			return onecdom.ErrUnknownConnection
		}
	}
	r.bindings[agentID] = connectionIDs
	return nil
}

func (r *fakeRepo) GetBoundConnection(_ context.Context, agentID, connectionID uuid.UUID) (*onecdom.Connection, error) {
	c, ok := r.connections[connectionID]
	if !ok {
		return nil, onecdom.ErrNotBound
	}
	for _, id := range r.bindings[agentID] {
		if id == connectionID {
			copied := *c
			return &copied, nil
		}
	}
	return nil, onecdom.ErrNotBound
}

// fakeSource is a onecdom.Source double: it records every call and answers
// from the test's script.
type fakeSource struct {
	sets      []odata1c.EntitySet
	page      *odata1c.Page
	metaCalls int
	fetchArgs []fetchCall
	err       error
}

type fetchCall struct {
	entitySet string
	filter    string
	top       int
	skip      int
}

func (f *fakeSource) Metadata(context.Context, odata1c.Config) ([]odata1c.EntitySet, error) {
	f.metaCalls++
	if f.err != nil {
		return nil, f.err
	}
	return f.sets, nil
}

func (f *fakeSource) Fetch(_ context.Context, _ odata1c.Config, entitySet, filter string, top, skip int) (*odata1c.Page, error) {
	f.fetchArgs = append(f.fetchArgs, fetchCall{entitySet: entitySet, filter: filter, top: top, skip: skip})
	if f.err != nil {
		return nil, f.err
	}
	return f.page, nil
}

// clock is the service's now func during a test.
type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func newTestService(t *testing.T) (*Service, *fakeRepo, *fakeSource, *clock) {
	t.Helper()
	repo := newFakeRepo()
	src := &fakeSource{
		sets: []odata1c.EntitySet{
			{Name: "Catalog_Номенклатура"},
			{Name: "Document_ЗаказКлиента"},
			{Name: "InformationRegister_Цены"},
		},
		page: &odata1c.Page{
			Columns: []string{"Ref_Key", "Description"},
			Rows:    [][]*string{{str("r-1"), str("Кофе")}},
		},
	}
	svc := New(repo, nil)
	svc.src = src
	clk := &clock{at: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)}
	svc.now = clk.now
	return svc, repo, src, clk
}

func str(v string) *string { return &v }

func TestCreateNormalizesAndStoresPassword(t *testing.T) {
	svc, repo, _, _ := newTestService(t)

	created, err := svc.Create(context.Background(), onecdom.CreateInput{
		Name:     "  Бухгалтерия  ",
		URL:      "https://1c.example.com/buh/odata/standard.odata/ ",
		Database: " Бухгалтерия ",
		Username: " robot ",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.PasswordSecret != "" {
		t.Error("the returned connection still carries the password")
	}
	if !created.HasPassword {
		t.Error("has_password is false although a password was stored")
	}
	if created.URL != "https://1c.example.com/buh/odata/standard.odata" {
		t.Errorf("url = %q, want the trailing slash trimmed", created.URL)
	}
	if repo.lastWrite.Name != "Бухгалтерия" || repo.lastWrite.Username != "robot" {
		t.Errorf("write = %+v, want trimmed fields", repo.lastWrite)
	}
}

func TestCreateValidates(t *testing.T) {
	svc, _, _, _ := newTestService(t)

	cases := []struct {
		name string
		in   onecdom.CreateInput
		want error
	}{
		{"empty name", onecdom.CreateInput{URL: "https://1c.example.com", Username: "u"}, onecdom.ErrNameRequired},
		{"no scheme", onecdom.CreateInput{Name: "base", URL: "1c.example.com", Username: "u"}, onecdom.ErrURLInvalid},
		{"no host", onecdom.CreateInput{Name: "base", URL: "https://", Username: "u"}, onecdom.ErrURLInvalid},
		{"empty user", onecdom.CreateInput{Name: "base", URL: "https://1c.example.com"}, onecdom.ErrUsernameRequired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.Create(context.Background(), tc.in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestListEntitiesCachesMetadataForADay(t *testing.T) {
	svc, repo, src, clk := newTestService(t)
	agentID, connID := bindAgent(t, svc, repo)

	for i := 0; i < 3; i++ {
		entities, err := svc.ListEntities(context.Background(), agentID, connID)
		if err != nil {
			t.Fatalf("list entities: %v", err)
		}
		if len(entities) != 3 {
			t.Fatalf("entities = %d, want 3", len(entities))
		}
	}
	if src.metaCalls != 1 {
		t.Fatalf("metadata calls = %d, want 1 (cached)", src.metaCalls)
	}
	if entities, _ := svc.ListEntities(context.Background(), agentID, connID); entities[0].Kind != onecdom.KindCatalog {
		t.Errorf("first entity kind = %q, want catalog", entities[0].Kind)
	}

	clk.at = clk.at.Add(onecdom.MetadataTTL + time.Minute)
	if _, err := svc.ListEntities(context.Background(), agentID, connID); err != nil {
		t.Fatalf("list entities after ttl: %v", err)
	}
	if src.metaCalls != 2 {
		t.Fatalf("metadata calls after ttl = %d, want 2", src.metaCalls)
	}
}

func TestEntityDataRequiresBinding(t *testing.T) {
	svc, repo, src, _ := newTestService(t)
	conn, err := svc.Create(context.Background(), onecdom.CreateInput{
		Name: "base", URL: "https://1c.example.com/odata", Username: "u",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_ = repo

	_, err = svc.EntityData(context.Background(), uuid.New(), conn.ID, "Catalog_Номенклатура", "", 0, 0)
	if !errors.Is(err, onecdom.ErrNotBound) {
		t.Fatalf("err = %v, want ErrNotBound", err)
	}
	if len(src.fetchArgs) != 0 {
		t.Error("an unbound agent reached the publication")
	}
}

func TestEntityDataRejectsUnknownEntity(t *testing.T) {
	svc, repo, src, _ := newTestService(t)
	agentID, connID := bindAgent(t, svc, repo)

	_, err := svc.EntityData(context.Background(), agentID, connID, "Catalog_УдалённыйВПрошломГоду", "", 0, 0)
	if !errors.Is(err, onecdom.ErrEntityUnknown) {
		t.Fatalf("err = %v, want ErrEntityUnknown", err)
	}
	if len(src.fetchArgs) != 0 {
		t.Error("a name outside the metadata reached the publication")
	}
}

func TestEntityDataClampsWindowAndCaches(t *testing.T) {
	svc, repo, src, clk := newTestService(t)
	agentID, connID := bindAgent(t, svc, repo)

	page, err := svc.EntityData(context.Background(), agentID, connID, "Catalog_Номенклатура", "Description eq 'x'", 5000, 10)
	if err != nil {
		t.Fatalf("entity data: %v", err)
	}
	if len(src.fetchArgs) != 1 {
		t.Fatalf("fetch calls = %d, want 1", len(src.fetchArgs))
	}
	call := src.fetchArgs[0]
	if call.top != onecdom.MaxTop {
		t.Errorf("top = %d, want the %d cap", call.top, onecdom.MaxTop)
	}
	if call.skip != 10 || call.filter != "Description eq 'x'" {
		t.Errorf("call = %+v, want skip 10 and the filter passed through", call)
	}
	if page.Cached {
		t.Error("the first answer is marked cached")
	}
	if page.HasMore {
		t.Error("has_more is true although the page is shorter than top")
	}

	// The same window within 60 seconds comes from the cache.
	again, err := svc.EntityData(context.Background(), agentID, connID, "Catalog_Номенклатура", "Description eq 'x'", 5000, 10)
	if err != nil {
		t.Fatalf("cached entity data: %v", err)
	}
	if !again.Cached {
		t.Error("the second answer is not marked cached")
	}
	if len(src.fetchArgs) != 1 {
		t.Fatalf("fetch calls = %d, want 1 (cached)", len(src.fetchArgs))
	}

	// A different window is a different question.
	if _, err := svc.EntityData(context.Background(), agentID, connID, "Catalog_Номенклатура", "Description eq 'x'", 5000, 20); err != nil {
		t.Fatalf("next page: %v", err)
	}
	if len(src.fetchArgs) != 2 {
		t.Fatalf("fetch calls = %d, want 2", len(src.fetchArgs))
	}

	// Past the TTL the same window is fetched again.
	clk.at = clk.at.Add(onecdom.ResponseTTL + time.Second)
	if _, err := svc.EntityData(context.Background(), agentID, connID, "Catalog_Номенклатура", "Description eq 'x'", 5000, 10); err != nil {
		t.Fatalf("expired cache: %v", err)
	}
	if len(src.fetchArgs) != 3 {
		t.Fatalf("fetch calls after ttl = %d, want 3", len(src.fetchArgs))
	}
}

func TestEntityDataDefaultsTheWindow(t *testing.T) {
	svc, repo, src, _ := newTestService(t)
	agentID, connID := bindAgent(t, svc, repo)

	if _, err := svc.EntityData(context.Background(), agentID, connID, "Catalog_Номенклатура", "", 0, -5); err != nil {
		t.Fatalf("entity data: %v", err)
	}
	if src.fetchArgs[0].top != onecdom.DefaultTop {
		t.Errorf("top = %d, want the default %d", src.fetchArgs[0].top, onecdom.DefaultTop)
	}
	if src.fetchArgs[0].skip != 0 {
		t.Errorf("skip = %d, want 0", src.fetchArgs[0].skip)
	}
}

func TestUpdateForgetsTheCache(t *testing.T) {
	svc, repo, src, _ := newTestService(t)
	agentID, connID := bindAgent(t, svc, repo)

	if _, err := svc.ListEntities(context.Background(), agentID, connID); err != nil {
		t.Fatalf("list entities: %v", err)
	}
	if _, err := svc.EntityData(context.Background(), agentID, connID, "Catalog_Номенклатура", "", 10, 0); err != nil {
		t.Fatalf("entity data: %v", err)
	}

	newURL := "https://other.example.com/odata"
	if _, err := svc.Update(context.Background(), connID, onecdom.UpdateInput{URL: &newURL}); err != nil {
		t.Fatalf("update: %v", err)
	}

	if _, err := svc.ListEntities(context.Background(), agentID, connID); err != nil {
		t.Fatalf("list entities after update: %v", err)
	}
	if src.metaCalls != 2 {
		t.Fatalf("metadata calls = %d, want 2 (cache dropped)", src.metaCalls)
	}
	if _, err := svc.EntityData(context.Background(), agentID, connID, "Catalog_Номенклатура", "", 10, 0); err != nil {
		t.Fatalf("entity data after update: %v", err)
	}
	if len(src.fetchArgs) != 2 {
		t.Fatalf("fetch calls = %d, want 2 (cache dropped)", len(src.fetchArgs))
	}
}

func TestTestReportsEntitiesAndRefusals(t *testing.T) {
	svc, _, src, _ := newTestService(t)
	conn, err := svc.Create(context.Background(), onecdom.CreateInput{
		Name: "base", URL: "https://1c.example.com/odata", Username: "u", Password: "p",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	result, err := svc.Test(context.Background(), conn.ID)
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if !result.OK || result.EntityCount != 3 {
		t.Fatalf("result = %+v, want ok with 3 entities", result)
	}
	if len(result.Entities) != 3 || result.Entities[0] != "Catalog_Номенклатура" {
		t.Errorf("sample = %v", result.Entities)
	}
	// A successful test fills the metadata cache.
	if src.metaCalls != 1 {
		t.Fatalf("metadata calls = %d, want 1", src.metaCalls)
	}

	src.err = errors.New("dial tcp: connection refused")
	result, err = svc.Test(context.Background(), conn.ID)
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if result.OK || result.Error == "" {
		t.Fatalf("result = %+v, want a refusal with its diagnosis", result)
	}
}

func TestSetBindingsDeduplicates(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	agentID := uuid.New()
	a, _ := svc.Create(context.Background(), onecdom.CreateInput{Name: "A", URL: "https://a.example.com/odata", Username: "u"})
	b, _ := svc.Create(context.Background(), onecdom.CreateInput{Name: "B", URL: "https://b.example.com/odata", Username: "u"})

	bindings, err := svc.SetBindings(context.Background(), agentID, []uuid.UUID{a.ID, b.ID, a.ID})
	if err != nil {
		t.Fatalf("set bindings: %v", err)
	}
	if len(bindings) != 2 {
		t.Fatalf("bindings = %d, want 2", len(bindings))
	}
	if len(repo.bindings[agentID]) != 2 {
		t.Fatalf("stored bindings = %d, want 2", len(repo.bindings[agentID]))
	}

	if _, err := svc.SetBindings(context.Background(), agentID, []uuid.UUID{uuid.New()}); !errors.Is(err, onecdom.ErrUnknownConnection) {
		t.Fatalf("err = %v, want ErrUnknownConnection", err)
	}
}

// bindAgent creates one connection and binds a fresh agent to it.
func bindAgent(t *testing.T, svc *Service, repo *fakeRepo) (uuid.UUID, uuid.UUID) {
	t.Helper()
	conn, err := svc.Create(context.Background(), onecdom.CreateInput{
		Name: "Бухгалтерия", URL: "https://1c.example.com/odata", Username: "robot", Password: "secret",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	agentID := uuid.New()
	repo.bindings[agentID] = []uuid.UUID{conn.ID}
	return agentID, conn.ID
}
