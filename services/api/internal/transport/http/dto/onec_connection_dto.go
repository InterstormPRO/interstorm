package dto

import (
	"time"

	"github.com/google/uuid"

	onecdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/onec"
)

// OnecConnectionResponse is one connection in the admin "Подключения" screen.
// The password is never part of it: HasPassword tells the form whether a
// stored one exists.
type OnecConnectionResponse struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// ProjectID is the owning project; nil means workspace-wide, which a
	// project-scoped screen shows read-only.
	ProjectID *uuid.UUID `json:"project_id"`
	// URL is the publication's OData base URL.
	URL string `json:"url"`
	// Database is the infobase/publication label; may be empty.
	Database string `json:"database"`
	Username string `json:"username"`
	// HasPassword reports whether a password is stored.
	HasPassword bool `json:"has_password"`
	// ReadOnly is always true: this connector only issues GET requests.
	ReadOnly  bool      `json:"read_only"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// OnecConnectionsResponse is the connection list.
type OnecConnectionsResponse struct {
	Items []OnecConnectionResponse `json:"items"`
}

// CreateOnecConnectionRequest is the body of POST /onec-connections.
type CreateOnecConnectionRequest struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// UpdateOnecConnectionRequest is a partial update: nil fields are left alone.
// A nil password keeps the stored one; an empty string clears it.
type UpdateOnecConnectionRequest struct {
	Name     *string `json:"name"`
	URL      *string `json:"url"`
	Database *string `json:"database"`
	Username *string `json:"username"`
	Password *string `json:"password"`
}

// OnecConnectionTestResponse is the answer to "проверить подключение": the
// entity count the publication's $metadata listed and a short sample of their
// names, so the admin sees that 1C actually answered.
type OnecConnectionTestResponse struct {
	OK          bool     `json:"ok"`
	LatencyMS   int64    `json:"latency_ms"`
	EntityCount int      `json:"entity_count"`
	Entities    []string `json:"entities"`
	Error       string   `json:"error,omitempty"`
}

// OnecBindingResponse is one agent → connection grant.
type OnecBindingResponse struct {
	AgentID      uuid.UUID `json:"agent_id"`
	ConnectionID uuid.UUID `json:"connection_id"`
	Name         string    `json:"name"`
	Database     string    `json:"database"`
	Enabled      bool      `json:"enabled"`
	CreatedAt    time.Time `json:"created_at"`
}

// OnecBindingsResponse is an agent's binding set.
type OnecBindingsResponse struct {
	Items []OnecBindingResponse `json:"items"`
}

// SetOnecBindingsRequest replaces an agent's binding set: every listed
// connection is bound, everything else is unbound. Duplicates are ignored.
type SetOnecBindingsRequest struct {
	ConnectionIDs []uuid.UUID `json:"connection_ids"`
}

// OnecConnectionFromEntity maps one connection to its response.
func OnecConnectionFromEntity(c *onecdom.Connection) OnecConnectionResponse {
	return OnecConnectionResponse{
		ID:          c.ID,
		Name:        c.Name,
		ProjectID:   c.ProjectID,
		URL:         c.URL,
		Database:    c.Database,
		Username:    c.Username,
		HasPassword: c.HasPassword,
		ReadOnly:    c.ReadOnly,
		CreatedAt:   c.CreatedAt,
		UpdatedAt:   c.UpdatedAt,
	}
}

// OnecConnectionsFromEntities maps a list of connections.
func OnecConnectionsFromEntities(connections []*onecdom.Connection) []OnecConnectionResponse {
	out := make([]OnecConnectionResponse, 0, len(connections))
	for _, c := range connections {
		out = append(out, OnecConnectionFromEntity(c))
	}
	return out
}

// OnecBindingsFromEntities maps a list of bindings.
func OnecBindingsFromEntities(bindings []*onecdom.Binding) []OnecBindingResponse {
	out := make([]OnecBindingResponse, 0, len(bindings))
	for _, b := range bindings {
		out = append(out, OnecBindingResponse{
			AgentID:      b.AgentID,
			ConnectionID: b.ConnectionID,
			Name:         b.Name,
			Database:     b.Database,
			Enabled:      b.Enabled,
			CreatedAt:    b.CreatedAt,
		})
	}
	return out
}

// OnecConnectionTestFromDomain maps a test result.
func OnecConnectionTestFromDomain(res *onecdom.TestResult) OnecConnectionTestResponse {
	if res == nil {
		return OnecConnectionTestResponse{Entities: []string{}}
	}
	entities := res.Entities
	if entities == nil {
		entities = []string{}
	}
	return OnecConnectionTestResponse{
		OK:          res.OK,
		LatencyMS:   res.LatencyMS,
		EntityCount: res.EntityCount,
		Entities:    entities,
		Error:       res.Error,
	}
}

// --- Agent tools (phase 5, task 5.4) ---------------------------------------

// OnecToolConnectionResponse is one connection as an agent sees it: the id to
// pass back, the name to show itself, and the base label — no URL, user or
// password.
type OnecToolConnectionResponse struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Database string    `json:"database"`
}

// OnecToolConnectionsResponse is the agent's readable connection list.
type OnecToolConnectionsResponse struct {
	Items []OnecToolConnectionResponse `json:"items"`
}

// OnecEntityResponse is one entity set of a publication.
type OnecEntityResponse struct {
	// Name is the entity-set name to pass back, e.g. Catalog_Номенклатура.
	Name string `json:"name"`
	// Kind is catalog, document, information_register,
	// accumulation_register or constant.
	Kind string `json:"kind"`
}

// OnecEntitiesResponse is one publication's entity list.
type OnecEntitiesResponse struct {
	Items []OnecEntityResponse `json:"items"`
}

// OnecDataResponse is one page of one entity set. A cell is null for JSON null;
// a nested 1C reference arrives as compact JSON with Ref_Key and Description.
type OnecDataResponse struct {
	Columns []string    `json:"columns"`
	Rows    [][]*string `json:"rows"`
	Top     int         `json:"top"`
	Skip    int         `json:"skip"`
	HasMore bool        `json:"has_more"`
	// Cached reports that this answer came from the 60-second cache.
	Cached bool `json:"cached"`
}

// OnecToolConnectionsFromBindings maps the agent's bindings to the tool list,
// skipping disabled ones.
func OnecToolConnectionsFromBindings(bindings []*onecdom.Binding) []OnecToolConnectionResponse {
	out := make([]OnecToolConnectionResponse, 0, len(bindings))
	for _, b := range bindings {
		if !b.Enabled {
			continue
		}
		out = append(out, OnecToolConnectionResponse{
			ID:       b.ConnectionID,
			Name:     b.Name,
			Database: b.Database,
		})
	}
	return out
}

// OnecEntitiesFromEntities maps a metadata listing.
func OnecEntitiesFromEntities(entities []*onecdom.Entity) []OnecEntityResponse {
	out := make([]OnecEntityResponse, 0, len(entities))
	for _, e := range entities {
		out = append(out, OnecEntityResponse{Name: e.Name, Kind: string(e.Kind)})
	}
	return out
}

// OnecDataFromDomain maps one page, stating the window it covers.
func OnecDataFromDomain(page *onecdom.Page) OnecDataResponse {
	if page == nil {
		return OnecDataResponse{Columns: []string{}, Rows: [][]*string{}, Top: onecdom.DefaultTop}
	}
	columns := page.Columns
	if columns == nil {
		columns = []string{}
	}
	rows := page.Rows
	if rows == nil {
		rows = [][]*string{}
	}
	return OnecDataResponse{
		Columns: columns,
		Rows:    rows,
		Top:     page.Top,
		Skip:    page.Skip,
		HasMore: page.HasMore,
		Cached:  page.Cached,
	}
}
