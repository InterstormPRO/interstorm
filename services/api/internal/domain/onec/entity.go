// Package onec holds the read-only 1C data-connector domain (phase 5, tasks
// 5.4/5.5): a workspace's connections to a 1C OData publication and the
// per-agent bindings that let an agent read one with the onec_* tools.
//
// The shape is deliberately the same as sqlconn's: a connection is an
// administration entity shared by every agent bound to it, and the binding is
// the whole authorization story on the agent side — an agent reads exactly the
// connections bound to it and enabled, through its own API key, with no IAM
// action of its own. The 1C side is read-only by construction: this package's
// client only ever issues GET requests, so there is no write path to guard.
package onec

import (
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Limits shared by the service and the tools.
const (
	// MaxNameLength bounds a connection's name. Names are unique across the
	// workspace, case-insensitively.
	MaxNameLength = 100
	// MaxURLLength bounds the publication URL. A 1C OData base URL is short;
	// the limit exists so a pasted blob cannot become a column value.
	MaxURLLength = 2048
	// MaxDatabaseLength bounds the infobase/publication label. It may be
	// empty — the URL usually names the base already.
	MaxDatabaseLength = 128
	// MaxUsernameLength bounds the OData user.
	MaxUsernameLength = 128
	// MaxEntityNameLength bounds an OData entity-set name.
	MaxEntityNameLength = 200

	// DefaultTop is the page size when a caller does not ask for one.
	DefaultTop = 100
	// MaxTop is the ceiling of one request: a publication with a large
	// catalog cannot be dumped in one call.
	MaxTop = 1000
	// RequestTimeout bounds one OData request, including the server's own
	// work — 1C answers slowly, hence the wider budget than SQL's.
	RequestTimeout = 30 * time.Second
	// TestTimeout bounds the admin's "проверить" action. A publication that
	// has not answered in this budget is reported as unreachable.
	TestTimeout = 15 * time.Second

	// MetadataTTL is how long a parsed $metadata answer is reused. The 1C
	// entity list changes when the configuration does, which is rare.
	MetadataTTL = 24 * time.Hour
	// ResponseTTL is how long an identical onec_entity_data request
	// (connection, entity, filter, top, skip) is answered from memory, so a
	// model paging through a list does not re-answer the same page.
	ResponseTTL = 60 * time.Second
	// MaxMetadataBytes caps the $metadata document this build will parse.
	MaxMetadataBytes = 8 << 20
	// SampleEntities is how many entity names the connection test returns;
	// the UI shows them as proof that the publication answered.
	SampleEntities = 5
)

// Kind is the 1C configuration object family an entity set belongs to.
type Kind string

const (
	KindCatalog             Kind = "catalog"
	KindDocument            Kind = "document"
	KindInformationRegister Kind = "information_register"
	KindAccumulationReg     Kind = "accumulation_register"
	KindConstant            Kind = "constant"
)

// kindPrefixes maps the standard 1C OData entity-set prefixes to a kind. The
// prefixes are part of the platform's contract: a catalog "Номенклатура" is
// exposed as Catalog_Номенклатура. Anything outside this table (Enum_, Task_,
// BusinessProcess_, …) is left out of the listing on purpose — these are the
// families an analyst asks questions about.
var kindPrefixes = []struct {
	prefix string
	kind   Kind
}{
	{"Catalog_", KindCatalog},
	{"Document_", KindDocument},
	{"InformationRegister_", KindInformationRegister},
	{"AccumulationRegister_", KindAccumulationReg},
	{"Constant_", KindConstant},
}

// KindOf reports which kind an entity-set name belongs to.
func KindOf(entitySet string) (Kind, bool) {
	for _, p := range kindPrefixes {
		if strings.HasPrefix(entitySet, p.prefix) && len(entitySet) > len(p.prefix) {
			return p.kind, true
		}
	}
	return "", false
}

// Connection is one connection to a 1C OData publication: workspace-wide when
// ProjectID is nil, project-owned otherwise.
type Connection struct {
	ID uuid.UUID
	// ProjectID is the owning project; nil means every project sees it.
	ProjectID *uuid.UUID
	Name      string
	// URL is the publication's OData base URL without a trailing slash,
	// e.g. https://1c.example.com/buh/odata/standard.odata.
	URL string
	// Database is the infobase or publication label shown next to the URL;
	// empty when the URL says it all.
	Database string
	Username string
	// PasswordSecret is the sealed password. Only the repository reads that
	// make a request (Get, the agent tool's bound-connection load) fill it;
	// API responses carry HasPassword instead.
	PasswordSecret string
	// HasPassword reports whether a password is stored at all.
	HasPassword bool
	// ReadOnly is always true: this build only issues GET requests.
	ReadOnly  bool
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Target is one connection's request parameters with the password in clear. It
// exists only between the service and the client layer.
type Target struct {
	URL      string
	Username string
	Password string
}

// Binding is one agent → connection grant, with the connection's name so the
// agent settings tab can draw its list without a second call.
type Binding struct {
	AgentID      uuid.UUID
	ConnectionID uuid.UUID
	Name         string
	Database     string
	Enabled      bool
	CreatedAt    time.Time
}

// CreateInput is the write model for a new connection.
type CreateInput struct {
	// ProjectID makes the connection project-owned; nil keeps it
	// workspace-wide.
	ProjectID *uuid.UUID
	Name      string
	URL       string
	Database  string
	Username  string
	Password  string
	CreatedBy *uuid.UUID
}

// UpdateInput is a partial update: nil fields are left alone. A non-nil
// Password replaces the stored one; nil keeps whatever is stored.
type UpdateInput struct {
	Name     *string
	URL      *string
	Database *string
	Username *string
	Password *string
}

// TestResult is the answer to "проверить подключение". A publication that
// refuses the connection is not an error: the settings page renders OK=false
// with the diagnostic next to the form.
type TestResult struct {
	OK        bool
	LatencyMS int64
	// EntityCount is how many entity sets the publication exposed, and
	// Entities a short sample of their names.
	EntityCount int
	Entities    []string
	Error       string
}

// Entity is one OData entity set of a publication, as onec_list_entities
// reports it.
type Entity struct {
	// Name is the entity-set name to pass back, e.g. Catalog_Номенклатура.
	Name string
	Kind Kind
}

// Page is one answer of onec_entity_data: the rows of one $top/$skip window
// with its columns already stringified.
type Page struct {
	Columns []string
	// Rows hold one value per column; a nil cell is JSON null, so an agent
	// can tell "no value" from the empty string. A nested object (a 1C
	// reference with Ref_Key and Description) arrives as compact JSON.
	Rows [][]*string
	// Top and Skip echo the window that produced the page, and HasMore says
	// whether a next page is worth asking for.
	Top     int
	Skip    int
	HasMore bool
	// Cached reports that this answer was served from the 60-second cache.
	Cached bool
}

// NormalizeURL trims a pasted publication URL to the shape the client uses:
// no surrounding spaces, no trailing slash. It does not validate the scheme;
// the service does that with ErrURLInvalid.
func NormalizeURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

// ValidURL reports whether raw is an http(s) URL this build can call.
func ValidURL(raw string) bool {
	parsed, err := url.Parse(NormalizeURL(raw))
	if err != nil {
		return false
	}
	if parsed.Host == "" {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}
