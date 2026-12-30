package dto

import (
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// =========================================================================
// Site DTOs (the Sites section — Astro sites of a project)
// =========================================================================

// SiteResponse is the public view of a site. environment_id is nil until
// provisioning has created the site's static environment, repository_id
// stays nil while no Git repository is linked, and error_message carries
// the provisioning failure when status is "error".
type SiteResponse struct {
	ID            uuid.UUID  `json:"id"`
	ProjectID     uuid.UUID  `json:"project_id"`
	Name          string     `json:"name"`
	Slug          string     `json:"slug"`
	Starter       string     `json:"starter"`
	RepositoryID  *uuid.UUID `json:"repository_id"`
	EnvironmentID *uuid.UUID `json:"environment_id"`
	Status        string     `json:"status"`
	// HostingMode is where the built site is served from — 'interstorm' (the
	// instance host) or 'external' (a user-managed server through the publish
	// targets). Domain and PublicURL stay null until the site is given one.
	HostingMode string  `json:"hosting_mode"`
	Domain      *string `json:"domain"`
	PublicURL   *string `json:"public_url"`
	// AutoDeploy is the per-site auto-deploy switch (slice G): when true,
	// every push into the site's Git repository rebuilds and ships to the
	// last successful destination — after the first manual deploy.
	AutoDeploy bool `json:"auto_deploy"`
	// Locales is the site's language set (slice L, decision 15) — empty for a
	// single-language site. DefaultLocale is the one served without a URL
	// prefix and offered first to a new entry; '' until languages are chosen.
	Locales       []string `json:"locales"`
	DefaultLocale string   `json:"default_locale"`
	// Branding holds the site's brand colors (migration 000144) — the
	// branding panel's source of truth; the zero value is an empty set.
	// ThemesEnabled offers the auto/light/dark theme switch. FaviconURL is
	// the API path that serves the stored favicon's raw bytes, null until a
	// favicon is set — the storage key never travels here.
	Branding      sitedom.SiteBranding `json:"branding"`
	ThemesEnabled bool                 `json:"themes_enabled"`
	FaviconURL    *string              `json:"favicon_url"`
	// IngestNodeID names the automation webhook trigger node that receives
	// this site's form submissions (leads); nil until the leads slice wires
	// it at creation.
	IngestNodeID *uuid.UUID `json:"ingest_node_id"`
	ErrorMessage *string    `json:"error_message"`
	CreatedBy    *uuid.UUID `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// CreateSiteRequest is the body for POST /projects/:projectId/sites. Slug
// is required (the wizard collects it from the name, the agent API sends
// it explicitly); Starter is optional — the service defaults it to Astro's
// minimal; RepositoryID is optional, a site can be scaffolded before a
// repository is linked. Locales / DefaultLocale / ThemesEnabled (block 3)
// are the creation wizard's language and theme choices: the language set
// normalises through the same rules SetSiteLanguages applies and the
// provisioner applies the whole pass before the first commit.
type CreateSiteRequest struct {
	Name          string     `json:"name" binding:"required"`
	Slug          string     `json:"slug" binding:"required"`
	Starter       string     `json:"starter"`
	Locales       []string   `json:"locales"`
	DefaultLocale string     `json:"default_locale"`
	ThemesEnabled bool       `json:"themes_enabled"`
	RepositoryID  *uuid.UUID `json:"repository_id"`
}

// DuplicateSiteRequest is the body for
// POST /projects/:projectId/sites/:siteId/duplicate (slice L, decision 12).
// Name and Slug are the copy's own — it is a new site, not an alias. There is
// no starter field on purpose: the copy takes the source site's. RepositoryID
// is the empty repository the user pre-created for the copy (the provider SPI
// cannot create repositories); nil leaves the copy unlinked like a new site.
type DuplicateSiteRequest struct {
	Name         string     `json:"name" binding:"required"`
	Slug         string     `json:"slug" binding:"required"`
	RepositoryID *uuid.UUID `json:"repository_id"`
}

// UpdateSiteRequest is the body for PATCH /projects/:projectId/sites/:siteId.
// A nil Name leaves the name unchanged. RepositoryID is a double pointer so
// the three JSON shapes stay distinct: absent (key omitted — unchanged),
// null (explicitly unlink the repository) and a uuid (link it). AutoDeploy
// is the per-site auto-deploy switch (slice G) — nil leaves it unchanged.
type UpdateSiteRequest struct {
	Name         *string     `json:"name"`
	RepositoryID **uuid.UUID `json:"repository_id"`
	AutoDeploy   *bool       `json:"auto_deploy"`
}

// JsonField is a nullable field with the three JSON shapes encoding/json
// cannot tell apart on its own: absent (key omitted — Present stays false),
// null (Present with a zero value — an explicit clear) and a value
// (Present with the value). A plain **T collapses null and absent into the
// same nil (probe-verified), so the clear path needs its own decoder.
type JsonField[T any] struct {
	Present bool
	Value   T
}

// UnmarshalJSON records which of the three shapes arrived.
func (f *JsonField[T]) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		f.Present = true
		var zero T
		f.Value = zero
		return nil
	}
	f.Present = true
	return json.Unmarshal(data, &f.Value)
}

// UpdateSiteHostingRequest is the body for PATCH
// /projects/:projectId/sites/:siteId/hosting — the site's hosting
// configuration (slice F). The three fields are independent: absent (key
// omitted) leaves the field unchanged, null clears it (domain, public_url)
// and a value sets it. HostingMode must be 'interstorm' or 'external'. The
// JsonField values are non-pointer on purpose — a pointer field would have
// encoding/json nil it on null without ever calling UnmarshalJSON.
type UpdateSiteHostingRequest struct {
	HostingMode *string           `json:"hosting_mode"`
	Domain      JsonField[string] `json:"domain"`
	PublicURL   JsonField[string] `json:"public_url"`
}

// SiteDNSRecordResponse is one DNS instruction of the connect-domain
// wizard (slice F3) — the row the UI renders with a copy button.
type SiteDNSRecordResponse struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
	TTL   int    `json:"ttl"`
}

// SiteDomainStatusResponse is the connect-domain wizard's view of an
// Interstorm-hosted site: the platform address the site answers on out of the
// box, its own domain and whether that already reaches this instance, the DNS
// records that would point it here, the addresses it resolves to now, and the
// certificate state of the effective host (the custom domain when one is set).
type SiteDomainStatusResponse struct {
	SiteID             uuid.UUID               `json:"site_id"`
	HostingMode        string                  `json:"hosting_mode"`
	PlatformHost       string                  `json:"platform_host"`
	CustomDomain       string                  `json:"custom_domain"`
	DomainConnected    bool                    `json:"domain_connected"`
	InstanceIPs        []string                `json:"instance_ips"`
	Records            []SiteDNSRecordResponse `json:"records"`
	ResolvedIPs        []string                `json:"resolved_ips"`
	ResolvesToInstance bool                    `json:"resolves_to_instance"`
	AwaitsDNS          bool                    `json:"awaits_dns"`
	CertificateIssued  bool                    `json:"certificate_issued"`
}

// SiteDomainStatusFromEntity maps the domain status to its response shape —
// the slices never travel nil, so the UI always sees arrays.
func SiteDomainStatusFromEntity(st *sitedom.SiteDomainStatus) SiteDomainStatusResponse {
	resp := SiteDomainStatusResponse{
		SiteID:             st.SiteID,
		HostingMode:        st.HostingMode,
		PlatformHost:       st.PlatformHost,
		CustomDomain:       st.CustomDomain,
		DomainConnected:    st.DomainConnected,
		InstanceIPs:        st.InstanceIPs,
		ResolvedIPs:        st.ResolvedIPs,
		ResolvesToInstance: st.ResolvesToInstance,
		AwaitsDNS:          st.AwaitsDNS,
		CertificateIssued:  st.Certificate.Issued,
	}
	if st.InstanceIPs == nil {
		resp.InstanceIPs = []string{}
	}
	if st.ResolvedIPs == nil {
		resp.ResolvedIPs = []string{}
	}
	for _, rec := range st.Records {
		resp.Records = append(resp.Records, SiteDNSRecordResponse{
			Name:  rec.Name,
			Type:  rec.Type,
			Value: rec.Value,
			TTL:   rec.TTL,
		})
	}
	if resp.Records == nil {
		resp.Records = []SiteDNSRecordResponse{}
	}
	return resp
}

// SiteFromEntity maps a Site entity to SiteResponse.
func SiteFromEntity(s *sitedom.Site) SiteResponse {
	locales := s.Locales
	if locales == nil {
		locales = []string{}
	}
	var faviconURL *string
	if s.FaviconKey != nil && *s.FaviconKey != "" {
		// The raw-bytes preview route — the same path the panel fetches the
		// icon through; the storage key never leaves the service.
		u := fmt.Sprintf("/api/v1/projects/%s/sites/%s/favicon", s.ProjectID, s.ID)
		faviconURL = &u
	}
	return SiteResponse{
		ID:            s.ID,
		ProjectID:     s.ProjectID,
		Name:          s.Name,
		Slug:          s.Slug,
		Starter:       s.Starter,
		RepositoryID:  s.RepositoryID,
		EnvironmentID: s.EnvironmentID,
		Status:        s.Status,
		HostingMode:   s.HostingMode,
		Domain:        s.Domain,
		PublicURL:     s.PublicURL,
		AutoDeploy:    s.AutoDeploy,
		Locales:       locales,
		DefaultLocale: s.DefaultLocale,
		Branding:      brandingForView(s.Branding),
		ThemesEnabled: s.ThemesEnabled,
		FaviconURL:    faviconURL,
		IngestNodeID:  s.IngestNodeID,
		ErrorMessage:  s.ErrorMessage,
		CreatedBy:     s.CreatedBy,
		CreatedAt:     s.CreatedAt,
		UpdatedAt:     s.UpdatedAt,
	}
}

// -------------------------------------------------------------------------
// Content DTOs (the CMS editor over the site's Astro content collections)
// -------------------------------------------------------------------------

// ContentCollectionResponse is one content collection as the CMS editor
// sees it: the collection's Zod schema dumped into JSON-Schema form (the
// editor renders its forms from it) plus the entry file list — paths
// relative to the project root, sorted.
type ContentCollectionResponse struct {
	Name       string          `json:"name"`
	Schema     json.RawMessage `json:"schema"`
	EntryPaths []string        `json:"entry_paths"`
}

// ContentEntryResponse is one content entry read live from the site's
// environment — the file's JSON payload / markdown frontmatter.
type ContentEntryResponse struct {
	Collection string          `json:"collection"`
	Path       string          `json:"path"`
	Data       json.RawMessage `json:"data"`
}

// SaveContentEntryRequest is the body for PUT .../content/:collection/entry.
// Path is collection-relative ("hello-world.json", "posts/2026/intro.md"); a
// project-relative path taken from entry_paths is normalised to that shape by
// the service. Data is the entry payload — a JSON object for .json entries, the
// frontmatter fields for markdown — validated against the collection's
// real schema inside the environment before the file is written.
type SaveContentEntryRequest struct {
	Path string          `json:"path" binding:"required"`
	Data json.RawMessage `json:"data"`
}

// ContentCollectionFromEntity maps a ContentCollection to its response view.
func ContentCollectionFromEntity(c sitedom.ContentCollection) ContentCollectionResponse {
	paths := c.EntryPaths
	if paths == nil {
		paths = []string{}
	}
	return ContentCollectionResponse{Name: c.Name, Schema: c.Schema, EntryPaths: paths}
}

// -------------------------------------------------------------------------
// Image library DTOs (slice J)
// -------------------------------------------------------------------------

// UploadSiteImageRequest is the body for POST .../sites/:siteId/images: the
// filename (bare, whitelisted extension) and the file content as base64 —
// the service chunks it into the site's environment. page names the library
// folder the file lands in (public/images/pages/<page>); empty is the root.
type UploadSiteImageRequest struct {
	Name       string `json:"name" binding:"required"`
	ContentB64 string `json:"content_base64" binding:"required"`
	Page       string `json:"page"`
}

// GenerateSiteImageRequest is the body for POST
// .../sites/:siteId/images/generate (slice K): the prompt plus an optional
// exact library filename and WxH size — the provider default applies when
// the size is empty — and the optional page whose folder receives the
// picture.
type GenerateSiteImageRequest struct {
	Prompt string `json:"prompt" binding:"required"`
	Name   string `json:"name"`
	Size   string `json:"size"`
	Page   string `json:"page"`
}

// CommitSiteWorkspaceRequest is the body for POST
// .../sites/:siteId/commit (slice K): the commit message an agent turn
// leaves on the workspace. Empty falls back to a default.
type CommitSiteWorkspaceRequest struct {
	Message string `json:"message"`
}

// UpdateSiteImageMetadataRequest is the body for PUT
// .../sites/:siteId/images/:imageName/metadata. Each field is a raw JSON
// value so an absent key (nil) and an explicit null (clearing the detail)
// stay distinguishable.
type UpdateSiteImageMetadataRequest struct {
	Alt        *json.RawMessage `json:"alt"`
	FocalPoint *json.RawMessage `json:"focalPoint"`
	Crop       *json.RawMessage `json:"crop"`
}

// -------------------------------------------------------------------------
// Publish DTOs (publish targets and the deploy ledger)
// -------------------------------------------------------------------------

// PublishTargetResponse is the public view of a publish target. The sealed
// credential never travels here — secret_set only says whether one is
// stored, and the config carries the non-secret half (host/port/user/path
// for ssh, method/url for http).
type PublishTargetResponse struct {
	ID        uuid.UUID       `json:"id"`
	ProjectID *uuid.UUID      `json:"project_id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Config    json.RawMessage `json:"config"`
	SecretSet bool            `json:"secret_set"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// CreatePublishTargetRequest is the body for POST
// /projects/:projectId/publish-targets. Config is the non-secret half
// validated against Kind by the service; Secret is the raw credential —
// sealed before it reaches storage, never returned.
type CreatePublishTargetRequest struct {
	Name   string          `json:"name" binding:"required"`
	Kind   string          `json:"kind" binding:"required"`
	Config json.RawMessage `json:"config" binding:"required"`
	Secret string          `json:"secret"`
}

// UpdatePublishTargetRequest is the body for PATCH
// /projects/:projectId/publish-targets/:targetId. A nil Secret keeps the
// stored credential; Kind is immutable and absent from the body.
type UpdatePublishTargetRequest struct {
	Name   *string          `json:"name"`
	Config *json.RawMessage `json:"config"`
	Secret *string          `json:"secret"`
}

// PublishTargetFromEntity maps a SitePublishTarget to its response view —
// the service clears Secret before returning, so secret_set reads the
// entity's stored flag rather than the (cleared) credential.
func PublishTargetFromEntity(t *sitedom.SitePublishTarget, secretSet bool) PublishTargetResponse {
	return PublishTargetResponse{
		ID:        t.ID,
		ProjectID: t.ProjectID,
		Name:      t.Name,
		Kind:      t.Kind,
		Config:    t.Config,
		SecretSet: secretSet,
		CreatedAt: t.CreatedAt,
		UpdatedAt: t.UpdatedAt,
	}
}

// SetupTargetWebServerRequest is the body for POST
// /projects/:projectId/publish-targets/:targetId/webserver/setup — the SSH
// wizard (slice F, variant B). domain is the hostname the target's web
// server should answer on; the docroot comes from the target's own publish
// path.
type SetupTargetWebServerRequest struct {
	Domain string `json:"domain" binding:"required"`
}

// TargetWebServerSetupResponse is the wizard's result: which server was
// found on the target, what was configured and the certificate state.
type TargetWebServerSetupResponse struct {
	TargetID          uuid.UUID `json:"target_id"`
	Kind              string    `json:"kind"`
	Domain            string    `json:"domain"`
	Docroot           string    `json:"docroot"`
	Reloaded          bool      `json:"reloaded"`
	CertificateIssued bool      `json:"certificate_issued"`
	CertificateNote   string    `json:"certificate_note"`
}

// TargetWebServerSetupFromEntity maps the wizard's result to its response.
func TargetWebServerSetupFromEntity(r *sitedom.SSHWebServerSetup) TargetWebServerSetupResponse {
	return TargetWebServerSetupResponse{
		TargetID:          r.TargetID,
		Kind:              r.Kind,
		Domain:            r.Domain,
		Docroot:           r.Docroot,
		Reloaded:          r.Reloaded,
		CertificateIssued: r.CertificateIssued,
		CertificateNote:   r.CertificateNote,
	}
}

// PublishSiteRequest is the publish body for
// POST /projects/:projectId/sites/:siteId/publish — the destination of one
// publish pass. target_id is required for an 'external' site; a
// 'interstorm'-hosted site publishes without one — an empty body (or no body at
// all) is the normal shape of that publish.
type PublishSiteRequest struct {
	TargetID *uuid.UUID `json:"target_id"`
}

// DeployResponse is one deploy ledger row — the history of "what was
// published where, and how it ended". target_id goes null once the target
// row was deleted; commit_sha stays empty when the publish ran against
// uncommitted working-tree state; rollback_of links a rollback's row (slice
// G) to the successful deploy it rolled back to.
type DeployResponse struct {
	ID         uuid.UUID  `json:"id"`
	SiteID     uuid.UUID  `json:"site_id"`
	TargetID   *uuid.UUID `json:"target_id"`
	CommitSHA  string     `json:"commit_sha"`
	RollbackOf *uuid.UUID `json:"rollback_of"`
	// Trigger is what asked for this build — 'manual', 'auto', 'push' or
	// 'rollback' (migration 000153). The studio's ledger and its version-history
	// sheet label each row with it, so the column is part of the contract.
	Trigger      string     `json:"trigger"`
	Status       string     `json:"status"`
	ErrorMessage *string    `json:"error_message"`
	CreatedBy    *uuid.UUID `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// DeployFromEntity maps a SiteDeploy to its response view.
func DeployFromEntity(d *sitedom.SiteDeploy) DeployResponse {
	return DeployResponse{
		ID:           d.ID,
		SiteID:       d.SiteID,
		TargetID:     d.TargetID,
		CommitSHA:    d.CommitSHA,
		RollbackOf:   d.RollbackOf,
		Trigger:      d.Trigger,
		Status:       d.Status,
		ErrorMessage: d.ErrorMessage,
		CreatedBy:    d.CreatedBy,
		CreatedAt:    d.CreatedAt,
		UpdatedAt:    d.UpdatedAt,
	}
}

// PublishStatusResponse is the studio header's read (sites studio plan, stage
// 1): the site's live address, whether the workspace is ahead of what is
// published, and the deploy pass in flight — one small row instead of three
// endpoints the UI would have to join itself.
type PublishStatusResponse struct {
	HostingMode  string `json:"hosting_mode"`
	PublicURL    string `json:"public_url"`
	PlatformHost string `json:"platform_host"`
	CustomDomain string `json:"custom_domain"`
	HasDist      bool   `json:"has_dist"`
	Published    bool   `json:"published"`

	HeadSHA         string          `json:"head_sha"`
	HeadCommittedAt *time.Time      `json:"head_committed_at"`
	Dirty           bool            `json:"dirty"`
	PublishedSHA    string          `json:"published_sha"`
	NeedsPublish    bool            `json:"needs_publish"`
	ActiveDeploy    *DeployResponse `json:"active_deploy"`
	LastDeploy      *DeployResponse `json:"last_deploy"`
}

// PublishStatusFromEntity maps the service's join to its response view.
func PublishStatusFromEntity(st *sitedom.PublishStatus) PublishStatusResponse {
	resp := PublishStatusResponse{
		HostingMode:     st.HostingMode,
		PublicURL:       st.PublicURL,
		PlatformHost:    st.PlatformHost,
		CustomDomain:    st.CustomDomain,
		HasDist:         st.HasDist,
		Published:       st.Published,
		HeadSHA:         st.HeadSHA,
		HeadCommittedAt: st.HeadCommittedAt,
		Dirty:           st.Dirty,
		PublishedSHA:    st.PublishedSHA,
		NeedsPublish:    st.NeedsPublish,
	}
	if st.ActiveDeploy != nil {
		d := DeployFromEntity(st.ActiveDeploy)
		resp.ActiveDeploy = &d
	}
	if st.LastDeploy != nil {
		d := DeployFromEntity(st.LastDeploy)
		resp.LastDeploy = &d
	}
	return resp
}

// LeadIntakeResponse is the site's lead intake view (slice D — a lead is a
// task): the automation and webhook node behind the site form's POST, the
// path under /api/v1 the form posts to, whether a token exists (and the
// token itself when the caller may hold it unsealed) and the newest runs of
// the intake automation — the leads ledger. inbox_task_id is the task every
// lead becomes a child of; nil when the graph cannot be read back.
type LeadIntakeResponse struct {
	AutomationID uuid.UUID  `json:"automation_id"`
	NodeID       uuid.UUID  `json:"node_id"`
	WebhookPath  string     `json:"webhook_path"`
	HasToken     bool       `json:"has_token"`
	Token        string     `json:"token,omitempty"`
	InboxTaskID  *uuid.UUID `json:"inbox_task_id"`
	// Routing echo (slice H): the project the intake lives in — the site's
	// own unless routing points elsewhere — plus the extra lead tags and the
	// default assignee account.
	TargetProjectID uuid.UUID         `json:"target_project_id"`
	Tags            []string          `json:"tags"`
	AssigneeID      *uuid.UUID        `json:"assignee_id"`
	Runs            []LeadRunResponse `json:"runs"`
	PageSize        int               `json:"page_size"`
}

// UpdateLeadRoutingRequest is the body for PUT
// /projects/:projectId/sites/:siteId/leads/routing — the site's lead
// routing configuration (slice H, decision 8). Full replacement: project_id
// null (or the site's own project) routes leads to the site's project,
// tags replace the previous set wholesale and assignee_id null clears the
// default assignee.
type UpdateLeadRoutingRequest struct {
	ProjectID  *uuid.UUID `json:"project_id"`
	Tags       []string   `json:"tags"`
	AssigneeID *uuid.UUID `json:"assignee_id"`
}

// LeadRunResponse is one run of the intake automation — one form submission
// walking the graph. task_id is the run's fixed target (the inbox task),
// never the lead task the walk created.
type LeadRunResponse struct {
	ID         uuid.UUID  `json:"id"`
	Status     string     `json:"status"`
	TaskID     *uuid.UUID `json:"task_id"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// LeadRunFromEntity maps an automation Run to its response view.
func LeadRunFromEntity(run *automationdom.Run) LeadRunResponse {
	return LeadRunResponse{
		ID:         run.ID,
		Status:     string(run.Status),
		TaskID:     run.TaskID,
		StartedAt:  run.StartedAt,
		FinishedAt: run.FinishedAt,
	}
}

// LeadTokenResponse carries a freshly minted webhook token. The plaintext
// is shown once — the stored copy is sealed and only the service layer can
// unseal it for the intake view.
type LeadTokenResponse struct {
	Token string `json:"token"`
}

// =========================================================================
// Named lead forms (migration 000152)
// =========================================================================

// SiteFormFieldRequest is one input of a named form's payload. The json tags
// are the domain's own, so the panel, forms.json and the automation's
// {{event.<key>}} all read one vocabulary and nothing is translated here.
type SiteFormFieldRequest struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// SiteFormRequest is the body for POST and PATCH /projects/:projectId/sites/
// :siteId/forms[/{formId}] — the fields a form owns. The shape is the same for
// both because the slug is immutable: a PATCH carries it only to check it, and
// one that names a different slug is refused rather than silently ignored,
// since a page already renders the old one.
type SiteFormRequest struct {
	Slug        string                 `json:"slug"`
	Name        string                 `json:"name"`
	Fields      []SiteFormFieldRequest `json:"fields"`
	SubmitLabel string                 `json:"submit_label"`
	SuccessText string                 `json:"success_text"`
}

// ToDomain maps the payload onto the domain's create/update input.
func (req SiteFormRequest) ToDomain() sitedom.SiteFormInput {
	in := sitedom.SiteFormInput{
		Slug:        req.Slug,
		Name:        req.Name,
		SubmitLabel: req.SubmitLabel,
		SuccessText: req.SuccessText,
	}
	if len(req.Fields) > 0 {
		in.Fields = make([]sitedom.SiteFormField, 0, len(req.Fields))
		for _, f := range req.Fields {
			in.Fields = append(in.Fields, sitedom.SiteFormField{
				Key:         f.Key,
				Label:       f.Label,
				Type:        f.Type,
				Required:    f.Required,
				Placeholder: f.Placeholder,
				Options:     f.Options,
			})
		}
	}
	return in
}

// SiteFormDestinationRequest is the body for PUT
// /projects/:projectId/sites/:siteId/forms/{formId}/destination — where the
// form's submissions go. kind is 'lead_task' (the routing fields apply) or
// 'automation' (automation_id applies, and node_id names one of its existing
// webhook nodes — null lets the service create one).
type SiteFormDestinationRequest struct {
	Kind         string     `json:"kind"`
	ProjectID    *uuid.UUID `json:"project_id"`
	Tags         []string   `json:"tags"`
	AssigneeID   *uuid.UUID `json:"assignee_id"`
	TaskTypeID   *uuid.UUID `json:"task_type_id"`
	DueDays      *int       `json:"due_days"`
	NotifyEmails []string   `json:"notify_emails"`
	AutomationID *uuid.UUID `json:"automation_id"`
	NodeID       *uuid.UUID `json:"node_id"`
}

// ToDomain maps the payload onto the domain's destination input.
func (req SiteFormDestinationRequest) ToDomain() sitedom.SiteFormDestinationInput {
	return sitedom.SiteFormDestinationInput{
		Kind:         req.Kind,
		ProjectID:    req.ProjectID,
		Tags:         req.Tags,
		AssigneeID:   req.AssigneeID,
		TaskTypeID:   req.TaskTypeID,
		DueDays:      req.DueDays,
		NotifyEmails: req.NotifyEmails,
		AutomationID: req.AutomationID,
		NodeID:       req.NodeID,
	}
}

// SiteFormFieldResponse is one input as the panel reads it back.
type SiteFormFieldResponse struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// SiteFormResponse is one named form: the stored row plus the intake derived
// from it. token is the unsealed webhook credential, carried exactly as
// GET /leads has always carried the site's — the panel shows and copies it,
// and the agent-facing MCP formatter leaves it out. It is empty when the form
// has no destination yet or its sealed copy cannot be opened.
type SiteFormResponse struct {
	ID              uuid.UUID               `json:"id"`
	SiteID          uuid.UUID               `json:"site_id"`
	Slug            string                  `json:"slug"`
	Name            string                  `json:"name"`
	Fields          []SiteFormFieldResponse `json:"fields"`
	SubmitLabel     string                  `json:"submit_label"`
	SuccessText     string                  `json:"success_text"`
	DestinationKind string                  `json:"destination_kind"`
	// Lead routing (lead_task only): the project the task lands in — null is
	// the site's own — plus the extra tags, the default assignee, the task
	// type, the due offset and the e-mail notification recipients.
	LeadProjectID    *uuid.UUID `json:"lead_project_id"`
	LeadTags         []string   `json:"lead_tags"`
	LeadAssigneeID   *uuid.UUID `json:"lead_assignee_id"`
	LeadTaskTypeID   *uuid.UUID `json:"lead_task_type_id"`
	LeadDueDays      *int       `json:"lead_due_days"`
	LeadNotifyEmails []string   `json:"lead_notify_emails"`
	// The intake pointers, for either kind.
	AutomationID *uuid.UUID `json:"automation_id"`
	NodeID       *uuid.UUID `json:"node_id"`
	HasToken     bool       `json:"has_token"`
	Token        string     `json:"token,omitempty"`
	// WebhookPath is the public automation entry the form posts to
	// (/api/v1/webhooks/automations/<nodeId>), empty until a node exists.
	WebhookPath string `json:"webhook_path"`
	// InboxTaskID is the lead_task form's inbox task, best effort.
	InboxTaskID     *uuid.UUID `json:"inbox_task_id"`
	TargetProjectID uuid.UUID  `json:"target_project_id"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// SiteFormFromEntity maps one form read to its response view.
func SiteFormFromEntity(read *sitedom.SiteFormRead) SiteFormResponse {
	resp := SiteFormResponse{
		DestinationKind:  read.Form.DestinationKind,
		LeadProjectID:    read.Form.LeadProjectID,
		LeadTags:         read.Form.LeadTags,
		LeadAssigneeID:   read.Form.LeadAssigneeID,
		LeadTaskTypeID:   read.Form.LeadTaskTypeID,
		LeadDueDays:      read.Form.LeadDueDays,
		LeadNotifyEmails: read.Form.LeadNotifyEmails,
		AutomationID:     read.Form.AutomationID,
		NodeID:           read.Form.NodeID,
		HasToken:         read.HasToken,
		Token:            read.Token,
		WebhookPath:      read.WebhookPath,
		InboxTaskID:      read.InboxTaskID,
		TargetProjectID:  read.TargetProjectID,
		CreatedAt:        read.Form.CreatedAt,
		UpdatedAt:        read.Form.UpdatedAt,
	}
	f := read.Form
	resp.ID = f.ID
	resp.SiteID = f.SiteID
	resp.Slug = f.Slug
	resp.Name = f.Name
	resp.SubmitLabel = f.SubmitLabel
	resp.SuccessText = f.SuccessText
	if len(f.Fields) > 0 {
		resp.Fields = make([]SiteFormFieldResponse, 0, len(f.Fields))
		for _, field := range f.Fields {
			resp.Fields = append(resp.Fields, SiteFormFieldResponse{
				Key:         field.Key,
				Label:       field.Label,
				Type:        field.Type,
				Required:    field.Required,
				Placeholder: field.Placeholder,
				Options:     field.Options,
			})
		}
	}
	return resp
}

// SiteFormListResponse is what GET /forms answers with: the site's forms, the
// primary one first. There is no page — a site's forms are a curated set under
// a small cap.
type SiteFormListResponse struct {
	Items []SiteFormResponse `json:"items"`
}

// SiteFormRunsResponse is what GET /forms/{formId}/runs answers with: the
// newest page of the form's intake automation's runs, one submission per run.
type SiteFormRunsResponse struct {
	Items    []LeadRunResponse `json:"items"`
	PageSize int               `json:"page_size"`
}

// SiteFormWebhookNodeResponse is one entry point a form can be pointed at.
type SiteFormWebhookNodeResponse struct {
	NodeID uuid.UUID `json:"node_id"`
}

// SiteFormDestinationOptionResponse is one automation the destination picker
// offers, with the webhook nodes it already has. Nodes are read, never created
// here — a form's own node is made by the destination write.
type SiteFormDestinationOptionResponse struct {
	AutomationID uuid.UUID `json:"automation_id"`
	Name         string    `json:"name"`
	// Status is the automation's lifecycle state, so the picker can mark a
	// draft without importing the engine's type.
	Status       string                        `json:"status"`
	WebhookNodes []SiteFormWebhookNodeResponse `json:"webhook_nodes"`
}

// SiteFormDestinationsResponse is what GET /forms/destinations answers with.
type SiteFormDestinationsResponse struct {
	Items []SiteFormDestinationOptionResponse `json:"items"`
}

// =========================================================================
// Pages (slice 3)
// =========================================================================

// SitePageRequest is the body for POST /projects/:projectId/sites/:siteId/
// pages — one new page. route is the path under the site (a leading slash is
// optional), template decides which kit components the page starts with and
// add_to_menu appends it to the site settings' menu. source, when set, is an
// existing page's markup and creates a custom file under src/pages instead of
// a kit entry; source_ext picks its extension ('astro' when empty).
type SitePageRequest struct {
	Route       string `json:"route"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Template    string `json:"template"`
	AddToMenu   bool   `json:"add_to_menu"`
	Source      string `json:"source"`
	SourceExt   string `json:"source_ext"`
}

// ToDomain maps the payload onto the domain's create input.
func (req SitePageRequest) ToDomain() sitedom.SitePageInput {
	return sitedom.SitePageInput{
		Route:       req.Route,
		Title:       req.Title,
		Description: req.Description,
		Template:    req.Template,
		AddToMenu:   req.AddToMenu,
		Source:      req.Source,
		SourceExt:   req.SourceExt,
	}
}

// SitePageChromeRequest is the body for PATCH /projects/:projectId/sites/
// :siteId/pages/chrome — the header and footer toggles of one template page.
// entry names the 'pages' collection entry ('home' for the root, 'about',
// 'blog/intro'); a false flag removes it from the entry.
type SitePageChromeRequest struct {
	Entry      string `json:"entry"`
	HideHeader bool   `json:"hide_header"`
	HideFooter bool   `json:"hide_footer"`
}

// ToDomain maps the payload onto the domain's chrome input.
func (req SitePageChromeRequest) ToDomain() sitedom.SitePageChromeInput {
	return sitedom.SitePageChromeInput{
		Entry:      req.Entry,
		HideHeader: req.HideHeader,
		HideFooter: req.HideFooter,
	}
}

// SitePageResponse is one inventoried route: where it lives, what it is and
// what it says about itself. A template page names the 'pages' collection entry
// the studio's inline editor saves to; a custom one leaves entry empty and
// editable false, because its text lives in code.
type SitePageResponse struct {
	Route       string `json:"route"`
	File        string `json:"file"`
	Kind        string `json:"kind"`
	Entry       string `json:"entry"`
	Editable    bool   `json:"editable"`
	InMenu      bool   `json:"in_menu"`
	Locale      string `json:"locale"`
	Title       string `json:"title"`
	Description string `json:"description"`
	UpdatedAt   string `json:"updated_at"`
	Size        int64  `json:"size"`
	HideHeader  bool   `json:"hide_header"`
	HideFooter  bool   `json:"hide_footer"`
	Toggleable  bool   `json:"toggleable"`
}

// SitePageFromEntity maps one inventoried page to its response view.
func SitePageFromEntity(page sitedom.SitePage) SitePageResponse {
	return SitePageResponse{
		Route:       page.Route,
		File:        page.File,
		Kind:        page.Kind,
		Entry:       page.Entry,
		Editable:    page.Editable,
		InMenu:      page.InMenu,
		Locale:      page.Locale,
		Title:       page.Title,
		Description: page.Description,
		UpdatedAt:   page.UpdatedAt,
		Size:        page.Size,
		HideHeader:  page.HideHeader,
		HideFooter:  page.HideFooter,
		Toggleable:  page.Toggleable,
	}
}

// SitePageListResponse is what GET /pages answers with: the site's routes,
// sorted by route. There is no page — a site's routes are a curated set.
type SitePageListResponse struct {
	Items []SitePageResponse `json:"items"`
}

// SitePageSourceRequest is the body for PUT /projects/:projectId/sites/
// :siteId/pages/source — one page's whole new file text. file is the workspace
// path the inventory reported; content replaces the file.
type SitePageSourceRequest struct {
	File    string `json:"file"`
	Content string `json:"content"`
}

// ToDomain maps the payload onto the domain's source input.
func (req SitePageSourceRequest) ToDomain() sitedom.SitePageSourceInput {
	return sitedom.SitePageSourceInput{File: req.File, Content: req.Content}
}

// SitePageSourceResponse is what GET and PUT .../pages/source answer with:
// the page file's whole text, its kind and its fresh size and timestamp.
type SitePageSourceResponse struct {
	File      string `json:"file"`
	Content   string `json:"content"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updated_at"`
}

// SitePageSourceFromEntity maps one page source to its response view.
func SitePageSourceFromEntity(src *sitedom.SitePageSource) SitePageSourceResponse {
	return SitePageSourceResponse{
		File:      src.File,
		Content:   src.Content,
		Kind:      src.Kind,
		Size:      src.Size,
		UpdatedAt: src.UpdatedAt,
	}
}

// SitePageDeletionResponse is what DELETE .../pages answers with: the file the
// workspace lost, the kind of page it was and the route that stopped answering.
// The route is the script's own spelling rather than a re-derived one, because
// 'home' addresses the site root and an index collapses into its folder.
type SitePageDeletionResponse struct {
	File  string `json:"file"`
	Kind  string `json:"kind"`
	Route string `json:"route"`
}

// SitePageDeletionFromEntity maps one removal to its response view.
func SitePageDeletionFromEntity(gone *sitedom.SitePageDeletion) SitePageDeletionResponse {
	return SitePageDeletionResponse{
		File:  gone.File,
		Kind:  gone.Kind,
		Route: gone.Route,
	}
}

// KitManifestResponse is what GET .../kit/manifest answers with: the kit's
// editable-field contract, keyed by the same field path the preview marks with
// data-paca-field. version 0 with no fields is not an error — it is a site whose
// kit was never applied, and the studio falls back to the paths themselves.
type KitManifestResponse struct {
	Version int                     `json:"version"`
	Fields  map[string]KitFieldSpec `json:"fields"`
}

// KitFieldSpec is one field's editor contract: what to edit it with, how to
// name it per locale, and whether the page reads unfinished without it.
type KitFieldSpec struct {
	Kind     string            `json:"kind"`
	Label    map[string]string `json:"label"`
	Required bool              `json:"required,omitempty"`
}

// KitManifestFromDomain maps the decoded manifest, always answering a non-nil
// field map so the client never has to branch on null.
func KitManifestFromDomain(manifest *sitedom.KitManifest) KitManifestResponse {
	resp := KitManifestResponse{Fields: map[string]KitFieldSpec{}}
	if manifest == nil {
		return resp
	}
	resp.Version = manifest.Version
	for path, field := range manifest.Fields {
		resp.Fields[path] = KitFieldSpec{
			Kind:     field.Kind,
			Label:    field.Label,
			Required: field.Required,
		}
	}
	return resp
}

// =========================================================================
// Site import by URL (growth-plan slice L, decision 13)
// =========================================================================

// DiscoverImportRequest is the body for POST /projects/:projectId/sites/
// :siteId/imports/discover — the origin whose robots.txt and sitemaps the
// product reads to build the wizard's page tree.
type DiscoverImportRequest struct {
	SourceURL string `json:"source_url"`
}

// ImportSiteRequest is the body for POST /projects/:projectId/sites/:siteId/
// imports — the wizard's selection. source_url is the origin the pages come
// from (the same one discovery was run against), pages are the absolute URLs
// or site paths the user checked, and collection names the content collection
// to write into (empty — the service picks the site's first one). Mode selects
// the import kind (migration 000145): 'content' (default — entries of a
// collection, the starter's design stays) or 'html' (raw pages with their
// scripts, same routes).
type ImportSiteRequest struct {
	SourceURL  string   `json:"source_url"`
	Pages      []string `json:"pages"`
	Collection string   `json:"collection"`
	Mode       string   `json:"mode"`
}

// DiscoverImportResponse is what discovery answers with: the page tree the
// wizard renders checkboxes for, in shallow-first order. Pages carries the
// domain's own json shape — path, depth, parent and the page/catalog kind are
// what the tree needs, nothing here restates them.
type DiscoverImportResponse struct {
	SourceURL string                   `json:"source_url"`
	Pages     []sitedom.SiteImportPage `json:"pages"`
}

// SiteImportResponse is one import ledger row: the source, the destination
// collection as the pass resolved it, the counters the wizard polls and the
// per-page report. A row that ended in failure carries error_message; an
// individual skipped page carries its own error inside pages.
type SiteImportResponse struct {
	ID         uuid.UUID `json:"id"`
	SiteID     uuid.UUID `json:"site_id"`
	SourceURL  string    `json:"source_url"`
	Collection string    `json:"collection"`
	// Mode is the import kind the pass ran under (migration 000145):
	// 'content' or 'html'.
	Mode          string                         `json:"mode"`
	Status        string                         `json:"status"`
	TotalCount    int                            `json:"total_count"`
	ImportedCount int                            `json:"imported_count"`
	Pages         []sitedom.SiteImportPageResult `json:"pages"`
	ErrorMessage  *string                        `json:"error_message"`
	CreatedBy     *uuid.UUID                     `json:"created_by"`
	CreatedAt     time.Time                      `json:"created_at"`
	UpdatedAt     time.Time                      `json:"updated_at"`
}

// SiteImportFromEntity maps a SiteImport to its response view.
func SiteImportFromEntity(imp *sitedom.SiteImport) SiteImportResponse {
	return SiteImportResponse{
		ID:            imp.ID,
		SiteID:        imp.SiteID,
		SourceURL:     imp.SourceURL,
		Collection:    imp.Collection,
		Mode:          imp.Mode,
		Status:        imp.Status,
		TotalCount:    imp.TotalCount,
		ImportedCount: imp.ImportedCount,
		Pages:         imp.Pages,
		ErrorMessage:  imp.ErrorMessage,
		CreatedBy:     imp.CreatedBy,
		CreatedAt:     imp.CreatedAt,
		UpdatedAt:     imp.UpdatedAt,
	}
}

// =========================================================================
// Site languages (growth-plan slice L, decision 15)
// =========================================================================

// UpdateSiteLanguagesRequest is the body for PATCH /projects/:projectId/sites/
// :siteId/languages — the site's whole language set, not a delta: an empty or
// absent locales list clears the site back to a single language (the i18n
// config is removed from the workspace along with it). default_locale names
// the language served without a URL prefix; empty means the first one listed.
type UpdateSiteLanguagesRequest struct {
	Locales       []string `json:"locales"`
	DefaultLocale string   `json:"default_locale"`
}

// SiteLanguagesResponse is the languages panel's read: the site as it now is,
// plus whether the choice reached its workspace. applied false is never an
// error — the row always holds the set, and reason says whether the site is
// still provisioning ('not-ready'), has no workspace ('no-workspace'), or the
// workspace refused the write ('workspace-failed', with detail).
type SiteLanguagesResponse struct {
	Site    SiteResponse `json:"site"`
	Applied bool         `json:"applied"`
	Reason  string       `json:"reason"`
	Detail  string       `json:"detail"`
}

// SiteLanguagesFromResult maps a SetSiteLanguagesResult to its response view.
func SiteLanguagesFromResult(res *sitedom.SetSiteLanguagesResult) SiteLanguagesResponse {
	return SiteLanguagesResponse{
		Site:    SiteFromEntity(res.Site),
		Applied: res.Applied,
		Reason:  res.Reason,
		Detail:  res.Detail,
	}
}

// =========================================================================
// Site branding, themes and favicon (migration 000144)
// =========================================================================

// SetSiteBrandingRequest is the body for PUT /projects/:projectId/sites/
// :siteId/branding — the site's whole branding set, not a delta: the panel
// submits what it shows. branding carries the five "#rrggbb" colors (an
// empty string clears one), themes_enabled turns the auto/light/dark switch
// on or off.
type SetSiteBrandingRequest struct {
	Branding      sitedom.SiteBranding `json:"branding"`
	ThemesEnabled bool                 `json:"themes_enabled"`
}

// SiteBrandingResponse is the branding panel's write answer — the mirror of
// SiteLanguagesResponse: the site as it now is, plus whether the set reached
// its workspace. applied false is never an error — the row always holds the
// set, and reason says whether the site is still provisioning ('not-ready'),
// has no workspace ('no-workspace'), or the workspace refused the write
// ('workspace-failed', with detail).
type SiteBrandingResponse struct {
	Site    SiteResponse `json:"site"`
	Applied bool         `json:"applied"`
	Reason  string       `json:"reason"`
	Detail  string       `json:"detail"`
}

// SiteBrandingFromResult maps a SiteBrandingResult to its response view.
func SiteBrandingFromResult(res *sitedom.SiteBrandingResult) SiteBrandingResponse {
	return SiteBrandingResponse{
		Site:    SiteFromEntity(res.Site),
		Applied: res.Applied,
		Reason:  res.Reason,
		Detail:  res.Detail,
	}
}

// SiteFaviconResponse is the favicon write's answer (upload, from-url, clear)
// — the same shape SiteBrandingResponse uses: the site as it now is, plus
// whether the workspace copy followed in the same call. applied false is never
// an error — the row and object storage always carry the change, and reason
// says whether the site is still provisioning ('not-ready'), has no workspace
// ('no-workspace'), or the workspace refused the write ('workspace-failed',
// with detail).
type SiteFaviconResponse struct {
	Site    SiteResponse `json:"site"`
	Applied bool         `json:"applied"`
	Reason  string       `json:"reason"`
	Detail  string       `json:"detail"`
}

// SiteFaviconFromResult maps a SiteFaviconResult to its response view.
func SiteFaviconFromResult(res *sitedom.SiteFaviconResult) SiteFaviconResponse {
	return SiteFaviconResponse{
		Site:    SiteFromEntity(res.Site),
		Applied: res.Applied,
		Reason:  res.Reason,
		Detail:  res.Detail,
	}
}

// SiteKitResponse is POST .../kit/apply's answer: the site as it is, whether the
// kit reached its workspace, and the script's own report — how many component
// files were written, how many forms landed in forms.json, and what happened to
// the 'site' collection's wiring ('wired', 'already', 'skipped:no-export',
// 'skipped:no-config'). applied false is never an error, exactly as in the
// branding write.
type SiteKitResponse struct {
	Site           SiteResponse `json:"site"`
	Applied        bool         `json:"applied"`
	Installed      bool         `json:"installed"`
	Reason         string       `json:"reason"`
	Detail         string       `json:"detail"`
	Files          int          `json:"files"`
	Forms          int          `json:"forms"`
	SiteCollection string       `json:"site_collection"`
	// The stage-3 routing claim, in the same written/kept/skipped shape the
	// collection wiring uses, plus the routes an owner's file answers before
	// the kit's collection pages get a chance.
	RouteFile string   `json:"route_file"`
	IndexFile string   `json:"index_file"`
	Shadowed  []string `json:"shadowed"`
}

// SiteKitFromResult maps a SiteKitResult to its response view.
func SiteKitFromResult(res *sitedom.SiteKitResult) SiteKitResponse {
	return SiteKitResponse{
		Site:           SiteFromEntity(res.Site),
		Applied:        res.Applied,
		Installed:      res.Installed,
		Reason:         res.Reason,
		Detail:         res.Detail,
		Files:          res.Files,
		Forms:          res.Forms,
		SiteCollection: res.SiteCollection,
		RouteFile:      res.RouteFile,
		IndexFile:      res.IndexFile,
		Shadowed:       res.Shadowed,
	}
}

// ProposeBrandingRequest is the body for POST .../branding/propose — the URL
// the site's environment renders to suggest colors and favicon candidates
// from. Nothing is persisted; the save is the panel's PUT.
type ProposeBrandingRequest struct {
	URL string `json:"url" binding:"required"`
}

// BrandingProposalResponse is what the proposal answers with: the suggested
// colors (the embedded set flattens to background/surface/text/brand/
// brand_secondary), the favicon candidates found on the page and the URL it
// was read from.
type BrandingProposalResponse struct {
	sitedom.SiteBranding
	FaviconURLs []string `json:"favicon_urls"`
	SourceURL   string   `json:"source_url"`
}

// BrandingProposalFromEntity maps a BrandingProposal to its response view.
func BrandingProposalFromEntity(p *sitedom.BrandingProposal) BrandingProposalResponse {
	urls := p.FaviconURLs
	if urls == nil {
		urls = []string{}
	}
	return BrandingProposalResponse{
		SiteBranding: p.Colors,
		FaviconURLs:  urls,
		SourceURL:    p.SourceURL,
	}
}

// UploadSiteFaviconRequest is the body for POST .../favicon — the filename
// (png/ico/svg/webp, bare) and the icon's content as base64, the same shape
// UploadSiteImageRequest takes. content_type is best effort; the service
// derives the MIME from the bytes when it is empty.
type UploadSiteFaviconRequest struct {
	Name        string `json:"name" binding:"required"`
	ContentB64  string `json:"content_base64" binding:"required"`
	ContentType string `json:"content_type"`
}

// SiteFaviconFromURLRequest is the body for POST .../favicon/from-url — the
// absolute http(s) URL the icon is downloaded from.
type SiteFaviconFromURLRequest struct {
	URL string `json:"url" binding:"required"`
}

// =========================================================================
// Site fonts (the branding panel's typography section)
// =========================================================================

// brandingForView is the site response's branding half: a copy of the set
// with every stored font file's object-storage key cleared — the panel needs
// the family/face shapes to render selects and previews, never the storage
// layout behind them (the favicon's key is already absent from the row view).
func brandingForView(b sitedom.SiteBranding) sitedom.SiteBranding {
	if len(b.Fonts.Families) == 0 {
		return b
	}
	out := b
	out.Fonts.Families = make([]sitedom.FontFamily, len(b.Fonts.Families))
	for i, fam := range b.Fonts.Families {
		f := fam
		f.Files = make([]sitedom.FontFile, len(fam.Files))
		for j, file := range fam.Files {
			file.Key = ""
			f.Files[j] = file
		}
		out.Fonts.Families[i] = f
	}
	return out
}

// UploadSiteFontsRequest is the body for POST .../sites/:siteId/branding/fonts
// — one font package: every entry is a single font file or a .zip archive of
// them, base64-encoded. The service enforces the type, size and count policy.
type UploadSiteFontsRequest struct {
	Files []UploadSiteFontFile `json:"files" binding:"required,min=1,max=32"`
}

// UploadSiteFontFile is one uploaded payload inside the package.
type UploadSiteFontFile struct {
	Name       string `json:"name" binding:"required,max=255"`
	ContentB64 string `json:"content_base64" binding:"required"`
}

// AddGoogleFontRequest is the body for POST .../branding/fonts/google — the
// catalog family to import, which weights to keep and whether the italics
// come along.
type AddGoogleFontRequest struct {
	Family        string `json:"family" binding:"required,max=64"`
	Weights       []int  `json:"weights"`
	IncludeItalic bool   `json:"include_italic"`
}

// FontSearchResponse is the catalog answer for GET .../branding/fonts/search.
type FontSearchResponse struct {
	Results []sitedom.FontSearchItem `json:"results"`
}

// StdFontStacksResponse is GET .../branding/fonts/standard: the built-in
// typography choices the slot selects render from (id plus the CSS stack the
// panel previews with).
type StdFontStacksResponse struct {
	Stacks []sitedom.StdFontStack `json:"stacks"`
}

// =========================================================================
// Site AI documents (migration 000146 — the materials the site's AI editing
// receives as conversation attachments)
// =========================================================================

// maxSiteAIDocumentPreviewBytes caps the extracted text the metadata view
// carries — a preview, not the document; the full bytes live behind the
// content route.
const maxSiteAIDocumentPreviewBytes = 200 << 10

// SiteAIDocumentResponse is one uploaded material's metadata view. The
// storage key never travels here; extracted_text is capped (see
// maxSiteAIDocumentPreviewBytes) and extract_error says why an extraction
// failed.
type SiteAIDocumentResponse struct {
	ID            uuid.UUID  `json:"id"`
	SiteID        uuid.UUID  `json:"site_id"`
	Name          string     `json:"name"`
	ContentType   string     `json:"content_type"`
	SizeBytes     int64      `json:"size_bytes"`
	ExtractStatus string     `json:"extract_status"`
	ExtractError  *string    `json:"extract_error"`
	ExtractedText *string    `json:"extracted_text"`
	CreatedBy     *uuid.UUID `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// SiteAIDocumentFromEntity maps a SiteAIDocument to its response view —
// trimming the extracted text to the preview cap on a rune boundary.
func SiteAIDocumentFromEntity(d *sitedom.SiteAIDocument) SiteAIDocumentResponse {
	var text *string
	if d.ExtractedText != nil {
		t := *d.ExtractedText
		if len(t) > maxSiteAIDocumentPreviewBytes {
			cut := maxSiteAIDocumentPreviewBytes
			for cut > 0 && !utf8.RuneStart(t[cut]) {
				cut--
			}
			t = t[:cut]
		}
		text = &t
	}
	return SiteAIDocumentResponse{
		ID:            d.ID,
		SiteID:        d.SiteID,
		Name:          d.Name,
		ContentType:   d.ContentType,
		SizeBytes:     d.SizeBytes,
		ExtractStatus: d.ExtractStatus,
		ExtractError:  d.ExtractError,
		ExtractedText: text,
		CreatedBy:     d.CreatedBy,
		CreatedAt:     d.CreatedAt,
		UpdatedAt:     d.UpdatedAt,
	}
}

// AttachSiteDocumentRequest is the body for POST
// .../ai-documents/:docId/attach — the conversation the document's bytes are
// copied into as an attachment, the composer's first-message pattern for the
// site's AI panel.
type AttachSiteDocumentRequest struct {
	ConversationID uuid.UUID `json:"conversation_id" binding:"required"`
}
