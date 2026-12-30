package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// SiteHandler handles the Sites section endpoints — a project's Astro
// sites: listing, the creation wizard's POST (the same endpoint the agent
// API and MCP tools funnel through), reading, patching, soft-deleting and
// the provisioning retry (see the Astro Sites architecture plan).
type SiteHandler struct {
	svc sitedom.Service
}

// NewSiteHandler returns a SiteHandler wired to the site service.
func NewSiteHandler(svc sitedom.Service) *SiteHandler {
	return &SiteHandler{svc: svc}
}

// parseSite resolves projectId/siteId from the URL, the same shape as
// EnvironmentHandler.parseEnvironment.
func (h *SiteHandler) parseSite(r *http.Request) (projectID, siteID uuid.UUID, err error) {
	projectID, err = parseProjectID(r)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	siteID, err = parseParamUUID(r, "siteId")
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return projectID, siteID, nil
}

// ListSites handles GET /projects/:projectId/sites — one page of the
// project's sites, newest first:
//   - page_size=<1-100>  (default 30)
//   - page=<n>           1-indexed page (default 1)
//   - search=<text>      every word must appear in the name or slug
//   - statuses=<a,b>     only sites in these statuses (creating,
//     provisioning, ready, error)
//
// Responds with {"items": [...], "page_size": n, "page": n, "total_count": n}.
func (h *SiteHandler) ListSites(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 30, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	page, err := parsePage(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	filter := sitedom.SiteFilter{
		Search:   strings.TrimSpace(r.URL.Query().Get("search")),
		Statuses: splitCommaList(r.URL.Query().Get("statuses")),
	}
	sites, total, err := h.svc.ListSites(r.Context(), projectID, filter, pageSize, pageOffset(page, pageSize))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.SiteResponse, 0, len(sites))
	for _, s := range sites {
		resp = append(resp, dto.SiteFromEntity(s))
	}
	presenter.OK(w, r, map[string]any{
		"items":       resp,
		"page_size":   pageSize,
		"page":        page,
		"total_count": total,
	})
}

// CreateSite handles POST /projects/:projectId/sites. Both creation entries
// (the UI wizard and the agent API / MCP tools) land here: the row is
// written in StatusCreating and the site-provisioning worker scaffolds the
// starter off the request path, so the response is a site that is not ready
// yet — clients poll GET on it (or the list) until status "ready"/"error".
func (h *SiteHandler) CreateSite(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.CreateSiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Name == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "name is required"))
		return
	}
	if req.Slug == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "slug is required"))
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())

	site, err := h.svc.CreateSite(r.Context(), projectID, sitedom.CreateSiteInput{
		Name:          req.Name,
		Slug:          req.Slug,
		Starter:       req.Starter,
		Locales:       req.Locales,
		DefaultLocale: req.DefaultLocale,
		ThemesEnabled: req.ThemesEnabled,
		RepositoryID:  req.RepositoryID,
		CreatedBy:     &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SiteFromEntity(site))
}

// DuplicateSite handles POST /projects/:projectId/sites/:siteId/duplicate —
// the "Duplicate" action (growth-plan slice L, decision 12). It creates a new
// site whose workspace is copied from this one, with its own environment, its
// own domain and its own lead intake, and queues it like any other creation:
// the response is a site that is not ready yet, so the client polls it (the
// list refreshes on the same event).
func (h *SiteHandler) DuplicateSite(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.DuplicateSiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Name == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "name is required"))
		return
	}
	if req.Slug == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "slug is required"))
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())

	site, err := h.svc.DuplicateSite(r.Context(), projectID, siteID, sitedom.DuplicateSiteInput{
		Name:         req.Name,
		Slug:         req.Slug,
		RepositoryID: req.RepositoryID,
		CreatedBy:    &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SiteFromEntity(site))
}

// GetSite handles GET /projects/:projectId/sites/:siteId.
func (h *SiteHandler) GetSite(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	site, err := h.svc.GetSite(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFromEntity(site))
}

// UpdateSite handles PATCH /projects/:projectId/sites/:siteId — the name,
// the Git repository link and the auto-deploy switch (slice G) are the
// mutable fields.
func (h *SiteHandler) UpdateSite(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateSiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	site, err := h.svc.UpdateSite(r.Context(), projectID, siteID, sitedom.UpdateSiteInput{
		Name:         req.Name,
		RepositoryID: req.RepositoryID,
		AutoDeploy:   req.AutoDeploy,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFromEntity(site))
}

// UpdateSiteHosting handles PATCH /projects/:projectId/sites/:siteId/hosting
// — the site's hosting configuration (slice F): the hosting mode selector
// ('interstorm' | 'external'), the domain and the public URL. Absent fields are
// left unchanged, null clears them.
func (h *SiteHandler) UpdateSiteHosting(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateSiteHostingRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	site, err := h.svc.UpdateSiteHosting(r.Context(), projectID, siteID, sitedom.UpdateSiteHostingInput{
		HostingMode: req.HostingMode,
		Domain:      hostingDouble(req.Domain),
		PublicURL:   hostingDouble(req.PublicURL),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFromEntity(site))
}

// GetSiteDomainStatus handles GET
// /projects/:projectId/sites/:siteId/hosting/status — the connect-domain
// wizard's read (slice F3): the site's effective host, the DNS records
// pointing it at the instance, the current resolution and the certificate
// state. Interstorm-hosted sites only; 'external' sites answer 409.
func (h *SiteHandler) GetSiteDomainStatus(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	status, err := h.svc.GetSiteDomainStatus(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteDomainStatusFromEntity(status))
}

// UpdateSiteLanguages handles PATCH /projects/:projectId/sites/:siteId/languages
// — the site's language set (slice L, decision 15). The body replaces the whole
// set; the answer also says whether the choice reached the workspace, which is
// a state the panel shows rather than an error it fails on.
func (h *SiteHandler) UpdateSiteLanguages(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateSiteLanguagesRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	res, err := h.svc.SetSiteLanguages(r.Context(), projectID, siteID, sitedom.SetSiteLanguagesInput{
		Locales:       req.Locales,
		DefaultLocale: req.DefaultLocale,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteLanguagesFromResult(res))
}

// -------------------------------------------------------------------------
// Branding, themes and favicon (migration 000144)
// -------------------------------------------------------------------------

// SetSiteBranding handles PUT /projects/:projectId/sites/:siteId/branding —
// the branding panel's save: the site's whole color set plus the theme
// switch, submitted together. The answer also says whether the set reached
// the workspace, which is a state the panel shows rather than an error it
// fails on (the same posture the language set takes).
func (h *SiteHandler) SetSiteBranding(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SetSiteBrandingRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	res, err := h.svc.SetSiteBranding(r.Context(), projectID, siteID, sitedom.SetSiteBrandingInput{
		Branding:      req.Branding,
		ThemesEnabled: req.ThemesEnabled,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteBrandingFromResult(res))
}

// ProposeSiteBranding handles POST .../sites/:siteId/branding/propose — the
// site's environment renders the given URL and suggests colors and favicon
// candidates from it. Nothing is persisted; the panel's save is the PUT.
func (h *SiteHandler) ProposeSiteBranding(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.ProposeBrandingRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "url is required"))
		return
	}
	proposal, err := h.svc.ProposeSiteBranding(r.Context(), projectID, siteID, req.URL)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.BrandingProposalFromEntity(proposal))
}

// ApplySiteKit handles POST .../sites/:siteId/kit/apply — the site kit's
// re-apply: the shared head/header/footer/layout and the Button/LeadForm
// components, forms.json with the site's named lead forms, and the 'site'
// content collection's wiring. The answer reports whether the workspace took it
// and what the pass found, the same shape the branding save uses. It writes the
// workspace and commits, so it sits on sites:write.
func (h *SiteHandler) ApplySiteKit(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	res, err := h.svc.ApplySiteKit(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteKitFromResult(res))
}

// UploadSiteFavicon handles POST .../sites/:siteId/favicon — one
// base64-encoded icon into object storage plus the workspace copy (the same
// shape UploadSiteImage takes; the service enforces the type and size
// policy). It touches the workspace, so it sits on sites:write.
func (h *SiteHandler) UploadSiteFavicon(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UploadSiteFaviconRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	res, err := h.svc.SetSiteFavicon(r.Context(), projectID, siteID, sitedom.SetSiteFaviconInput{
		Name:        req.Name,
		ContentB64:  req.ContentB64,
		ContentLen:  int64(len(req.ContentB64) * 3 / 4),
		ContentType: req.ContentType,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFaviconFromResult(res))
}

// SetSiteFaviconFromURL handles POST .../sites/:siteId/favicon/from-url —
// downloads the icon from an absolute http(s) URL and stores it the same way
// an upload does.
func (h *SiteHandler) SetSiteFaviconFromURL(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SiteFaviconFromURLRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "url is required"))
		return
	}
	res, err := h.svc.SetSiteFaviconFromURL(r.Context(), projectID, siteID, req.URL)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFaviconFromResult(res))
}

// ClearSiteFavicon handles DELETE .../sites/:siteId/favicon — removes the
// icon from the row, the object storage and the workspace. The answer carries
// the updated site and whether the workspace pass followed in the same call,
// the same shape the branding save and the favicon upload use.
func (h *SiteHandler) ClearSiteFavicon(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	res, err := h.svc.ClearSiteFavicon(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFaviconFromResult(res))
}

// GetSiteFavicon handles GET .../sites/:siteId/favicon — the stored icon's
// raw bytes with their MIME type (the panel's preview and SiteResponse's
// favicon_url ride on it). Not cacheable: replacing the icon must show up at
// once.
func (h *SiteHandler) GetSiteFavicon(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	content, err := h.svc.GetSiteFavicon(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	mime := content.MIME
	if mime == "" {
		mime = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content.Bytes)
}

// -------------------------------------------------------------------------
// Site fonts (the branding panel's typography section)
// -------------------------------------------------------------------------

// siteFontsBodyLimit caps one font-package body: the service stores at most
// 32 MiB per site, so base64 (×4/3) plus the JSON envelope has generous room
// here — and nothing past this limit is ever buffered.
const siteFontsBodyLimit = 96 << 20

// UploadSiteFonts handles POST .../sites/:siteId/branding/fonts — one font
// package (single face files and/or .zip archives, base64-encoded). The
// service parses the families out of the file names, enforces the type/size
// policy and re-applies the branding, so it sits on sites:write like the
// favicon routes.
func (h *SiteHandler) UploadSiteFonts(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, siteFontsBodyLimit)
	var req dto.UploadSiteFontsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		// A body past the ceiling must answer as a too-large package, not as an
		// internal error; malformed JSON is the caller's mistake.
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, fmt.Errorf("%w: the package is larger than %d MiB", sitedom.ErrSiteFontTooLarge, siteFontsBodyLimit>>20))
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	in := sitedom.UploadSiteFontsInput{}
	for _, f := range req.Files {
		in.Files = append(in.Files, sitedom.SiteFontUploadFile{Name: f.Name, ContentB64: f.ContentB64})
	}
	site, err := h.svc.UploadSiteFonts(r.Context(), projectID, siteID, in)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFromEntity(site))
}

// AddGoogleFont handles POST .../sites/:siteId/branding/fonts/google —
// imports the chosen weights of one open-licensed catalog family.
func (h *SiteHandler) AddGoogleFont(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddGoogleFontRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	site, err := h.svc.AddGoogleFont(r.Context(), projectID, siteID, sitedom.AddGoogleFontInput{
		Family:        req.Family,
		Weights:       req.Weights,
		IncludeItalic: req.IncludeItalic,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFromEntity(site))
}

// DeleteSiteFont handles DELETE .../sites/:siteId/branding/fonts/:familyId —
// drops one collected family, its stored bytes and the slots that used it.
func (h *SiteHandler) DeleteSiteFont(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	familyID, err := uuid.Parse(chi.URLParam(r, "familyId"))
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "familyId must be a UUID"))
		return
	}
	if err := h.svc.DeleteSiteFont(r.Context(), projectID, siteID, familyID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"deleted": true})
}

// SearchSiteFonts handles GET .../sites/:siteId/branding/fonts/search?q= —
// the open-font catalog. A read, but it lives behind sites:write like the
// rest of the panel's non-public actions; the route gate is the project's.
func (h *SiteHandler) SearchSiteFonts(w http.ResponseWriter, r *http.Request) {
	if _, _, err := h.parseSite(r); err != nil {
		presenter.Error(w, r, err)
		return
	}
	items, err := h.svc.SearchSiteFonts(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.FontSearchResponse{Results: items})
}

// ListStdFontStacks handles GET .../sites/:siteId/branding/fonts/standard —
// the built-in typography catalog the slot selects render from. Static data,
// no service call; the web ships no copy of the stacks so the domain stays
// their single source of truth.
func (h *SiteHandler) ListStdFontStacks(w http.ResponseWriter, r *http.Request) {
	if _, _, err := h.parseSite(r); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.StdFontStacksResponse{Stacks: sitedom.StdFontStacks})
}

// -------------------------------------------------------------------------
// Site AI documents (migration 000146 — the materials the site's AI editing
// receives as conversation attachments)
// -------------------------------------------------------------------------

// The upload ceiling mirrors the service's document cap plus room for the
// multipart envelope (boundaries, part headers) — the service refuses an
// oversized document anyway; the reader just stops buffering it early.
const (
	siteAIDocumentMaxBytes       = 25 << 20
	siteAIDocumentUploadOverhead = 1 << 20
)

// ListSiteAIDocuments handles GET .../sites/:siteId/ai-documents — one page
// of the site's materials, newest first:
//   - page_size=<1-100>  (default 30)
//   - page=<n>           1-indexed page (default 1)
func (h *SiteHandler) ListSiteAIDocuments(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 30, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	page, err := parsePage(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	docs, err := h.svc.ListSiteAIDocuments(r.Context(), projectID, siteID, pageSize, pageOffset(page, pageSize))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.SiteAIDocumentResponse, 0, len(docs))
	for _, d := range docs {
		resp = append(resp, dto.SiteAIDocumentFromEntity(d))
	}
	presenter.OK(w, r, map[string]any{
		"items":     resp,
		"page_size": pageSize,
		"page":      page,
	})
}

// UploadSiteAIDocument handles POST .../sites/:siteId/ai-documents — one
// file (Word, PDF, spreadsheet, text, image) from the caller's disk, the
// same multipart shape a conversation attachment upload takes. The service
// enforces the type/size/cap policy and extracts the text synchronously, so
// the response carries the document's status right away.
func (h *SiteHandler) UploadSiteAIDocument(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, siteAIDocumentMaxBytes+siteAIDocumentUploadOverhead)
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, sitedom.ErrSiteAIDocumentTooLarge)
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, `a multipart "file" field is required`))
		return
	}
	defer func() { _ = file.Close() }()

	// One byte past the limit, so an oversized file is detected rather than
	// silently truncated into a corrupt stored object.
	data, err := io.ReadAll(io.LimitReader(file, siteAIDocumentMaxBytes+1))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, sitedom.ErrSiteAIDocumentTooLarge)
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "the uploaded file could not be read"))
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	doc, err := h.svc.StoreSiteDocument(r.Context(), projectID, siteID, sitedom.StoreSiteDocumentInput{
		Name:        header.Filename,
		ContentType: header.Header.Get("Content-Type"),
		Content:     data,
		CreatedBy:   &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SiteAIDocumentFromEntity(doc))
}

// GetSiteAIDocument handles GET .../sites/:siteId/ai-documents/:docId — one
// document's metadata with the extracted-text preview (capped at the DTO).
func (h *SiteHandler) GetSiteAIDocument(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	docID, err := parseParamUUID(r, "docId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	doc, err := h.svc.GetSiteAIDocument(r.Context(), projectID, siteID, docID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteAIDocumentFromEntity(doc))
}

// GetSiteAIDocumentContent handles GET .../sites/:siteId/ai-documents/
// :docId/content — the document's raw bytes with their MIME type (the
// preview download).
func (h *SiteHandler) GetSiteAIDocumentContent(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	docID, err := parseParamUUID(r, "docId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	data, contentType, err := h.svc.GetSiteAIDocumentContent(r.Context(), projectID, siteID, docID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	doc, err := h.svc.GetSiteAIDocument(r.Context(), projectID, siteID, docID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", conversationAttachmentContentDisposition("attachment", doc.Name))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// DeleteSiteAIDocument handles DELETE .../sites/:siteId/ai-documents/:docId
// — removes the row and, best effort, the stored bytes.
func (h *SiteHandler) DeleteSiteAIDocument(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	docID, err := parseParamUUID(r, "docId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteSiteAIDocument(r.Context(), projectID, siteID, docID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"deleted": true})
}

// AttachSiteDocument handles POST .../sites/:siteId/ai-documents/:docId/
// attach — copies the document's bytes into a conversation as an attachment
// (the composer's first-message pattern for the site's AI panel) and answers
// with the new attachment's ID.
func (h *SiteHandler) AttachSiteDocument(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	docID, err := parseParamUUID(r, "docId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AttachSiteDocumentRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.ConversationID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "conversation_id is required"))
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	attachmentID, err := h.svc.AttachSiteDocument(r.Context(), projectID, siteID, sitedom.AttachSiteDocumentInput{
		DocumentID:     docID,
		ConversationID: req.ConversationID,
		CreatedBy:      &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"attachment_id": attachmentID})
}

// hostingDouble converts a request's JsonField into the double pointer the
// service input takes: absent stays nil (unchanged), null — and the empty
// string, which no hostname can be — is a pointer-to-nil (an explicit
// clear), a value is a pointer to it.
func hostingDouble(f dto.JsonField[string]) **string {
	if !f.Present {
		return nil
	}
	if f.Value == "" {
		var cleared *string
		return &cleared
	}
	value := f.Value
	pointer := &value
	return &pointer
}

// DeleteSite handles DELETE /projects/:projectId/sites/:siteId. Soft delete
// of the row only — the environment and the Git repository are deliberately
// NOT touched (see SiteHandler's DeleteSite service doc comment).
func (h *SiteHandler) DeleteSite(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteSite(r.Context(), projectID, siteID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// RetrySite handles POST /projects/:projectId/sites/:siteId/retry — moves an
// errored site back to StatusCreating so the provisioning worker picks it
// up again. Only status "error" sites are retryable.
func (h *SiteHandler) RetrySite(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	site, err := h.svc.RetryProvisioning(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFromEntity(site))
}

// -------------------------------------------------------------------------
// Content (the CMS editor over the site's Astro content collections)
// -------------------------------------------------------------------------

// RefreshContentSchemas handles POST /projects/:projectId/sites/:siteId/
// content/refresh — re-runs the schema dump inside the site's environment
// and caches the result. Gated on sites:write: the dump bootstraps a posts
// collection into a starter that ships none, so it touches the workspace.
func (h *SiteHandler) RefreshContentSchemas(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	dump, err := h.svc.RefreshContentSchemas(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.ContentCollectionResponse, 0, len(dump.Collections))
	for _, c := range dump.Collections {
		resp = append(resp, dto.ContentCollectionFromEntity(c))
	}
	presenter.OK(w, r, map[string]any{"collections": resp, "dumped_at": dump.DumpedAt})
}

// ListContentCollections handles GET /projects/:projectId/sites/:siteId/
// content/collections — the cached schema dump (dumped once on the first
// call when the cache is empty). The editor renders its collection tabs
// and forms from the schemas here.
func (h *SiteHandler) ListContentCollections(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	collections, err := h.svc.ListContentCollections(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.ContentCollectionResponse, 0, len(collections))
	for _, c := range collections {
		resp = append(resp, dto.ContentCollectionFromEntity(c))
	}
	presenter.OK(w, r, map[string]any{"collections": resp})
}

// GetContentEntry handles GET .../sites/:siteId/content/:collection/entry
// ?path=<collection-relative path> — reads one content file live from the
// environment (markdown returns its frontmatter as the data payload).
func (h *SiteHandler) GetContentEntry(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	collection := chi.URLParam(r, "collection")
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	data, err := h.svc.GetContentEntry(r.Context(), projectID, siteID, collection, relPath)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ContentEntryResponse{Collection: collection, Path: relPath, Data: data})
}

// SaveContentEntry handles PUT .../sites/:siteId/content/:collection/entry
// ?path=<collection-relative path> — validates the payload against the
// collection's real Zod schema inside the environment, writes the file and
// auto-commits/pushes when the site has a Git repository linked.
func (h *SiteHandler) SaveContentEntry(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SaveContentEntryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Path == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "path is required"))
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	if err := h.svc.SaveContentEntry(r.Context(), projectID, siteID, sitedom.SaveContentEntryInput{
		Collection: chi.URLParam(r, "collection"),
		Path:       req.Path,
		Data:       req.Data,
		CreatedBy:  &callerID,
	}); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ContentEntryResponse{Collection: chi.URLParam(r, "collection"), Path: req.Path, Data: req.Data})
}

// EnsurePreview handles POST .../sites/:siteId/preview — brings the site's
// astro dev server up inside its environment, wires the click-to-edit
// integration in, and publishes the dev port so the answer carries the address
// the panel embeds (slice J plus the port-forward/TLS plan). It touches the
// workspace, so it sits on sites:write like the save.
//
// Three of the answers are progress rather than failure and are carried as
// flags, because the panel's job differs for each: `installing` means keep
// polling, `pending_restart` means offer the restart button, and `ready` with
// no `preview_url` means the deployment cannot expose this preview at all.
func (h *SiteHandler) EnsurePreview(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	state, err := h.svc.EnsurePreview(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	body := map[string]any{"ready": state.Ready, "port": state.Port}
	if state.Installing {
		body["installing"] = true
	}
	if state.PendingRestart {
		body["pending_restart"] = true
	}
	if state.PreviewURL != "" {
		body["preview_url"] = state.PreviewURL
	}
	presenter.OK(w, r, body)
}

// siteImagePageParam is the optional ?page= query one of the library's routes
// carries: the page whose folder holds the picture. Absent is the library's
// root, exactly as before the per-page folders existed, and the service maps a
// route to its folder name for the caller.
func siteImagePageParam(r *http.Request) string {
	return strings.TrimSpace(r.URL.Query().Get("page"))
}

// ListSiteImages handles GET .../sites/:siteId/images — the site's image
// library (slice J): the public/images files plus those of the page folders
// under public/images/pages, with their size and the details stored in the
// .metadata.json of each folder. ?page= narrows the answer to one page.
// Read-only, so it sits on sites:read like the content collections.
func (h *SiteHandler) ListSiteImages(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	images, err := h.svc.ListSiteImages(r.Context(), projectID, siteID, siteImagePageParam(r))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"images": images})
}

// UploadSiteImage handles POST .../sites/:siteId/images — one file into the
// library (the content travels base64-encoded; the service chunks it into the
// environment, and the body's optional page picks the page's folder). It touches
// the workspace, so it sits on sites:write.
func (h *SiteHandler) UploadSiteImage(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UploadSiteImageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	image, err := h.svc.UploadSiteImage(r.Context(), projectID, siteID, sitedom.UploadSiteImageInput{
		Name:       req.Name,
		Page:       req.Page,
		ContentB64: req.ContentB64,
		ContentLen: int64(len(req.ContentB64) * 3 / 4),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, image)
}

// GenerateSiteImage handles POST .../sites/:siteId/images/generate — draws
// one library image with the instance's configured image provider (slice K,
// decision 14). Generation runs server-side and takes tens of seconds; the
// finished bytes then land through the upload's write + auto-commit path, into
// the folder the body's page names.
func (h *SiteHandler) GenerateSiteImage(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.GenerateSiteImageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	image, err := h.svc.GenerateSiteImage(r.Context(), projectID, siteID, sitedom.GenerateSiteImageInput{
		Prompt: req.Prompt,
		Name:   req.Name,
		Size:   req.Size,
		Page:   req.Page,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, image)
}

// CommitSiteWorkspace handles POST .../sites/:siteId/commit — the landing
// half of "Править с ИИ" (slice K): an agent turn that edited files inside
// the site's environment commits and pushes the whole workspace through the
// same auto-commit path the CMS save uses; the push is what the auto-deploy
// trigger (slice G) listens to.
func (h *SiteHandler) CommitSiteWorkspace(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.CommitSiteWorkspaceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	committed, err := h.svc.CommitSiteWorkspace(r.Context(), projectID, siteID, req.Message)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"committed": committed})
}

// UpdateSiteImageMetadata handles PUT .../sites/:siteId/images/:imageName/
// metadata — alt/focalPoint/crop into the .metadata.json of the folder the
// picture lives in (?page=). Only the keys the body carries change; an explicit
// null clears one.
func (h *SiteHandler) UpdateSiteImageMetadata(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateSiteImageMetadataRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	patch := sitedom.SiteImageMetadataPatch{Keys: map[string]bool{}}
	if req.Alt != nil {
		patch.Keys["alt"] = true
		var alt *string
		if err := json.Unmarshal(*req.Alt, &alt); err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeSiteImageMetadataInvalid, "alt must be a string or null"))
			return
		}
		patch.Alt = alt
	}
	if req.FocalPoint != nil {
		patch.Keys["focalPoint"] = true
		var fp *sitedom.ImageFocalPoint
		if err := json.Unmarshal(*req.FocalPoint, &fp); err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeSiteImageMetadataInvalid, "focalPoint must be {x, y} or null"))
			return
		}
		patch.FocalPoint = fp
	}
	if req.Crop != nil {
		patch.Keys["crop"] = true
		var crop *sitedom.ImageCrop
		if err := json.Unmarshal(*req.Crop, &crop); err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeSiteImageMetadataInvalid, "crop must be {x, y, width, height} or null"))
			return
		}
		patch.Crop = crop
	}
	image, err := h.svc.UpdateSiteImageMetadata(r.Context(), projectID, siteID, chi.URLParam(r, "imageName"), siteImagePageParam(r), patch)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, image)
}

// GetSiteImageContent handles GET .../sites/:siteId/images/:imageName/
// content — one library image's bytes as base64, the library's thumbnail
// source (the browser has no route to the environment's filesystem). ?page=
// names the folder the picture sits in.
func (h *SiteHandler) GetSiteImageContent(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	content, err := h.svc.GetSiteImageContent(r.Context(), projectID, siteID, chi.URLParam(r, "imageName"), siteImagePageParam(r))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"content_base64": content})
}

// DeleteSiteImage handles DELETE .../sites/:siteId/images/:imageName —
// unlinks the file and its metadata entry from the folder ?page= names.
func (h *SiteHandler) DeleteSiteImage(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteSiteImage(r.Context(), projectID, siteID, chi.URLParam(r, "imageName"), siteImagePageParam(r)); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"deleted": true})
}

// -------------------------------------------------------------------------
// Publish (publish targets and the deploy ledger — slice C)
// -------------------------------------------------------------------------

// ListPublishTargets handles GET /projects/:projectId/publish-targets — the
// targets visible to the project: the workspace-wide rows plus its own.
// Sealed credentials never travel here (secret_set only). Gated on
// connections:read — the same permission that already covers connector
// credentials (decision 6 of the architecture plan).
func (h *SiteHandler) ListPublishTargets(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	targets, err := h.svc.ListPublishTargets(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.PublishTargetResponse, 0, len(targets))
	for _, t := range targets {
		resp = append(resp, dto.PublishTargetFromEntity(t, t.SecretSet))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// CreatePublishTarget handles POST /projects/:projectId/publish-targets.
// The target is registered project-scoped; the raw secret is sealed by the
// service and never returned.
func (h *SiteHandler) CreatePublishTarget(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.CreatePublishTargetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	target, err := h.svc.CreatePublishTarget(r.Context(), projectID, sitedom.CreatePublishTargetInput{
		Name:      req.Name,
		Kind:      req.Kind,
		Config:    req.Config,
		Secret:    req.Secret,
		Workspace: false,
		CreatedBy: &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.PublishTargetFromEntity(target, target.SecretSet))
}

// UpdatePublishTarget handles PATCH /projects/:projectId/publish-targets/
// :targetId — name/config/secret are the mutable fields; the kind is
// immutable.
func (h *SiteHandler) UpdatePublishTarget(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	targetID, err := parseParamUUID(r, "targetId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdatePublishTargetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	target, err := h.svc.UpdatePublishTarget(r.Context(), projectID, targetID, sitedom.UpdatePublishTargetInput{
		Name:   req.Name,
		Config: req.Config,
		Secret: req.Secret,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.PublishTargetFromEntity(target, target.SecretSet))
}

// DeletePublishTarget handles DELETE /projects/:projectId/publish-targets/
// :targetId — soft delete; existing deploys keep their history via the SET
// NULL link.
func (h *SiteHandler) DeletePublishTarget(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	targetID, err := parseParamUUID(r, "targetId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeletePublishTarget(r.Context(), projectID, targetID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// SetupTargetWebServer handles POST
// /projects/:projectId/publish-targets/:targetId/webserver/setup — the SSH
// wizard (slice F, variant B): fingerprint the target's web server, write
// the domain's vhost with the target's publish path as its docroot, reload
// the server and attempt the ACME certificate.
func (h *SiteHandler) SetupTargetWebServer(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	targetID, err := parseParamUUID(r, "targetId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SetupTargetWebServerRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Domain) == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "domain is required"))
		return
	}
	setup, err := h.svc.SetupTargetWebServer(r.Context(), projectID, targetID, sitedom.SSHWebServerSetupInput{
		Domain: req.Domain,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TargetWebServerSetupFromEntity(setup))
}

// PublishSite handles POST /projects/:projectId/sites/:siteId/publish — the
// deploy ledger row is created pending and the build+ship pass runs off the
// request path; clients poll the deploys list for the terminal status. The
// body is optional: a 'interstorm'-hosted site publishes without a target_id (an
// empty body is the normal shape), an 'external' one requires it.
func (h *SiteHandler) PublishSite(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.PublishSiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		// An empty body means "no target" — only malformed JSON is a client
		// error here.
		if !errors.Is(err, io.EOF) {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
			return
		}
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	var targetID uuid.UUID
	if req.TargetID != nil {
		targetID = *req.TargetID
	}
	deploy, err := h.svc.Publish(r.Context(), projectID, siteID, sitedom.PublishInput{
		TargetID:  targetID,
		CreatedBy: &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.DeployFromEntity(deploy))
}

// ListDeploys handles GET /projects/:projectId/sites/:siteId/deploys — one
// page of the site's deploy ledger, newest first:
//   - page_size=<1-100>  (default 30)
//   - page=<n>           1-indexed page (default 1)
func (h *SiteHandler) ListDeploys(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 30, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	page, err := parsePage(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	deploys, err := h.svc.ListDeploys(r.Context(), projectID, siteID, pageSize, pageOffset(page, pageSize))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.DeployResponse, 0, len(deploys))
	for _, d := range deploys {
		resp = append(resp, dto.DeployFromEntity(d))
	}
	presenter.OK(w, r, map[string]any{
		"items":     resp,
		"page_size": pageSize,
		"page":      page,
	})
}

// GetPublishStatus handles GET /projects/:projectId/sites/:siteId/publish-status
// — the studio header's single read (sites studio plan, stage 1): the address
// the site answers on, whether the workspace is ahead of what is published and
// the deploy pass in flight, if any. Cheap and pollable: the git half is a
// best-effort probe with its own short timeout, so a stopped environment leaves
// those fields empty instead of failing or hanging the call.
func (h *SiteHandler) GetPublishStatus(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	status, err := h.svc.GetPublishStatus(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.PublishStatusFromEntity(status))
}

// RollbackDeploy handles POST /projects/:projectId/sites/:siteId/deploys/
// :deployId/rollback — rebuild the site from a past successful deploy's
// commit (slice G, decision 5). The new ledger row links back to the source
// via rollback_of; the rebuild ships to the source deploy's destination off
// the request path, exactly like PublishSite.
func (h *SiteHandler) RollbackDeploy(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	deployID, err := parseParamUUID(r, "deployId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	deploy, err := h.svc.RollbackDeploy(r.Context(), projectID, siteID, deployID, &callerID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.DeployFromEntity(deploy))
}

// DiscoverSiteImport handles POST /projects/:projectId/sites/:siteId/imports/
// discover — the import wizard's first step (slice L, decision 13): read the
// source's robots.txt and the sitemaps it announces and answer with the page
// tree to check boxes against. Only those documents are fetched, so the call
// stays inside the server's write deadline; the page bodies travel later, on
// the import's own path.
func (h *SiteHandler) DiscoverSiteImport(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.DiscoverImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	pages, err := h.svc.DiscoverSiteImport(r.Context(), projectID, siteID, req.SourceURL)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DiscoverImportResponse{SourceURL: req.SourceURL, Pages: pages})
}

// StartSiteImport handles POST /projects/:projectId/sites/:siteId/imports —
// the wizard's selection. The ledger row is created pending and the crawl-
// plus-write pass runs off the request path; clients poll the import row (or
// the list below) for the terminal status, exactly like PublishSite.
func (h *SiteHandler) StartSiteImport(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.ImportSiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	imp, err := h.svc.StartSiteImport(r.Context(), projectID, siteID, sitedom.ImportSiteInput{
		SourceURL:  req.SourceURL,
		Pages:      req.Pages,
		Collection: req.Collection,
		Mode:       req.Mode,
		CreatedBy:  &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SiteImportFromEntity(imp))
}

// ListSiteImports handles GET /projects/:projectId/sites/:siteId/imports — one
// page of the site's import history, newest first:
//   - page_size=<1-100>  (default 30)
//   - page=<n>           1-indexed page (default 1)
func (h *SiteHandler) ListSiteImports(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 30, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	page, err := parsePage(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	imports, err := h.svc.ListSiteImports(r.Context(), projectID, siteID, pageSize, pageOffset(page, pageSize))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.SiteImportResponse, 0, len(imports))
	for _, imp := range imports {
		resp = append(resp, dto.SiteImportFromEntity(imp))
	}
	presenter.OK(w, r, map[string]any{
		"items":     resp,
		"page_size": pageSize,
		"page":      page,
	})
}

// GetSiteImport handles GET /projects/:projectId/sites/:siteId/imports/
// :importId — one ledger row, the wizard's polling target while the pass runs.
func (h *SiteHandler) GetSiteImport(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	importID, err := parseParamUUID(r, "importId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	imp, err := h.svc.GetSiteImport(r.Context(), projectID, siteID, importID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteImportFromEntity(imp))
}

// GetLeads handles GET /projects/:projectId/sites/:siteId/leads — the site's
// lead intake (slice D): the webhook node the site's form posts to, its path
// under /api/v1, the token (unsealed for this caller) and the newest runs.
// The first call provisions the intake when it does not exist yet.
//   - page_size=<1-100>  (default 20)
func (h *SiteHandler) GetLeads(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 20, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	intake, err := h.svc.LeadIntake(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	runs, err := h.svc.ListLeadRuns(r.Context(), projectID, siteID, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.LeadRunResponse, 0, len(runs))
	for _, run := range runs {
		resp = append(resp, dto.LeadRunFromEntity(run))
	}
	presenter.OK(w, r, dto.LeadIntakeResponse{
		AutomationID:    intake.AutomationID,
		NodeID:          intake.NodeID,
		WebhookPath:     intake.WebhookPath,
		HasToken:        intake.HasToken,
		Token:           intake.Token,
		InboxTaskID:     intake.InboxTaskID,
		TargetProjectID: intake.TargetProjectID,
		Tags:            intake.Tags,
		AssigneeID:      intake.AssigneeID,
		Runs:            resp,
		PageSize:        pageSize,
	})
}

// RegenerateLeadToken handles POST /projects/:projectId/sites/:siteId/leads/
// token — revokes the intake's current webhook token and returns the new
// one's plaintext; the only time the credential is available. Provisioning
// happens first when the site never opened its Leads tab.
func (h *SiteHandler) RegenerateLeadToken(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	token, err := h.svc.RegenerateLeadToken(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.LeadTokenResponse{Token: token})
}

// UpdateLeadRouting handles PUT /projects/:projectId/sites/:siteId/leads/
// routing — reconfigures where the site's leads land (slice H, decision 8):
// the receiving project, the extra lead tags and the default assignee. Any
// routing change re-provisions the intake, so the response carries the new
// webhook token's plaintext — the only time it is available.
func (h *SiteHandler) UpdateLeadRouting(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateLeadRoutingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	intake, err := h.svc.UpdateLeadRouting(r.Context(), projectID, siteID, callerID, sitedom.SiteLeadRoutingInput{
		ProjectID:  req.ProjectID,
		Tags:       req.Tags,
		AssigneeID: req.AssigneeID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.LeadIntakeResponse{
		AutomationID:    intake.AutomationID,
		NodeID:          intake.NodeID,
		WebhookPath:     intake.WebhookPath,
		HasToken:        intake.HasToken,
		Token:           intake.Token,
		InboxTaskID:     intake.InboxTaskID,
		TargetProjectID: intake.TargetProjectID,
		Tags:            intake.Tags,
		AssigneeID:      intake.AssigneeID,
		Runs:            []dto.LeadRunResponse{},
		PageSize:        20,
	})
}

// =========================================================================
// Named forms (migration 000152)
// =========================================================================
//
// The /leads endpoints above are the legacy shape over one form — the site's
// 'main'. These eight are the whole set: a site's forms, each with its own
// field set, its own webhook node and credential and its own destination. The
// primary form is protected from deletion because /leads is served from it.

// ListSiteForms handles GET /projects/:projectId/sites/:siteId/forms — the
// site's named forms, the primary one first. The first call over a site that
// holds none creates its 'main' row and adopts the intake the legacy sites
// columns carry, so the listing never answers empty for a site that collects
// leads. Each form carries its webhook path and its credential unsealed,
// exactly as GET /leads has always done: the token is in the site's own client
// HTML anyway.
func (h *SiteHandler) ListSiteForms(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	forms, err := h.svc.ListSiteForms(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := dto.SiteFormListResponse{Items: make([]dto.SiteFormResponse, 0, len(forms))}
	for _, form := range forms {
		resp.Items = append(resp.Items, dto.SiteFormFromEntity(form))
	}
	presenter.OK(w, r, resp)
}

// CreateSiteForm handles POST /projects/:projectId/sites/:siteId/forms — one
// named form. It starts without a destination: PUT .../destination is what
// provisions its graph and mints its token, so a create never builds an
// automation the caller may not want.
func (h *SiteHandler) CreateSiteForm(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SiteFormRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	read, err := h.svc.CreateSiteForm(r.Context(), projectID, siteID, req.ToDomain())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SiteFormFromEntity(read))
}

// UpdateSiteForm handles PATCH /projects/:projectId/sites/:siteId/forms/
// {formId} — the labels and the field set. The slug is immutable: a payload
// carrying a different one is refused, because a page already renders the old
// one and the caller believes it renamed the form.
func (h *SiteHandler) UpdateSiteForm(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	formID, err := parseParamUUID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SiteFormRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	read, err := h.svc.UpdateSiteForm(r.Context(), projectID, siteID, formID, req.ToDomain())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SiteFormFromEntity(read))
}

// DeleteSiteForm handles DELETE /projects/:projectId/sites/:siteId/forms/
// {formId} — removes one form and takes its provisioned graph down with it.
// The site's primary form is protected (SITE_FORM_MAIN_PROTECTED): /leads is
// served from it, so it is re-pointed instead of deleted.
func (h *SiteHandler) DeleteSiteForm(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	formID, err := parseParamUUID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteSiteForm(r.Context(), projectID, siteID, formID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"deleted": true})
}

// SetFormDestination handles PUT /projects/:projectId/sites/:siteId/forms/
// {formId}/destination — where the form's submissions go: a lead task behind
// its own provisioned graph, or a webhook node of one of the project's
// automations. The response carries the form and its credential; token is
// empty when the write kept the one the form already had, because minting
// would revoke a token the live page may be using.
func (h *SiteHandler) SetFormDestination(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	formID, err := parseParamUUID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SiteFormDestinationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	read, token, err := h.svc.SetFormDestination(r.Context(), projectID, siteID, callerID, formID, req.ToDomain())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := dto.SiteFormFromEntity(read)
	// A fresh mint answers with the plaintext directly; a write that kept the
	// credential leaves it empty and the read's unsealed copy stands.
	if token != "" {
		resp.Token = token
		resp.HasToken = true
	}
	presenter.OK(w, r, resp)
}

// RegenerateFormToken handles POST /projects/:projectId/sites/:siteId/forms/
// {formId}/token — revokes the form's current webhook token and returns the
// new one's plaintext; the only time the credential is available. A form with
// no destination yet is provisioned first, so the call always ends with a
// credential the form can post under.
func (h *SiteHandler) RegenerateFormToken(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	formID, err := parseParamUUID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	token, err := h.svc.RegenerateFormToken(r.Context(), projectID, siteID, formID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.LeadTokenResponse{Token: token})
}

// ListFormRuns handles GET /projects/:projectId/sites/:siteId/forms/{formId}/
// runs — one form submission per run, the journal the panel shows next to the
// form. A form with no destination has none (SITE_FORM_NO_DESTINATION).
//   - page_size=<1-100>  (default 20)
func (h *SiteHandler) ListFormRuns(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	formID, err := parseParamUUID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 20, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	runs, err := h.svc.ListFormRuns(r.Context(), projectID, siteID, formID, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.LeadRunResponse, 0, len(runs))
	for _, run := range runs {
		resp = append(resp, dto.LeadRunFromEntity(run))
	}
	presenter.OK(w, r, dto.SiteFormRunsResponse{Items: resp, PageSize: pageSize})
}

// ListFormDestinations handles GET /projects/:projectId/sites/:siteId/forms/
// destinations — the destination picker's candidates: the project's automations
// and the webhook nodes each already has. Nothing is created or changed here;
// the write that names one is PUT .../forms/{formId}/destination.
func (h *SiteHandler) ListFormDestinations(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	opts, err := h.svc.ListFormDestinations(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := dto.SiteFormDestinationsResponse{
		Items: make([]dto.SiteFormDestinationOptionResponse, 0, len(opts)),
	}
	for _, opt := range opts {
		out := dto.SiteFormDestinationOptionResponse{
			AutomationID: opt.AutomationID,
			Name:         opt.Name,
			Status:       opt.Status,
			WebhookNodes: make([]dto.SiteFormWebhookNodeResponse, 0, len(opt.WebhookNodes)),
		}
		for _, n := range opt.WebhookNodes {
			out.WebhookNodes = append(out.WebhookNodes, dto.SiteFormWebhookNodeResponse{NodeID: n.NodeID})
		}
		resp.Items = append(resp.Items, out)
	}
	presenter.OK(w, r, resp)
}

// =========================================================================
// Pages (slice 3)
// =========================================================================
//
// The inventory and the writes behind it: a site's routes, read live from the
// workspace, a new page over the site kit's layout (or from an existing source
// file), the chrome toggles, the code view that reads and saves one page's own
// file text, and the removal of one page. A page's structure belongs to whoever
// wrote it, so nothing here reshapes a page's content — that stays the AI panel's
// job ("Править с ИИ") — and the delete is a danger-zone action rather than a row
// menu: it unlinks exactly the file the inventory reported and never the site's
// home page. What the studio edits inline is a template page's content, through
// the content-entry routes; the code view edits the file text itself; and the
// kit's manifest below is what tells the editor which fields a page has.

// ListSitePages handles GET /projects/:projectId/sites/:siteId/pages — the
// site's routes, sorted: the kit's 'pages' collection entries (kind template,
// inline-editable, each naming its entry) and the .astro files the kit does not
// own (kind custom), each with the route it answers at, the locale it belongs to
// when its first segment names one, whether the site menu links it, and the
// title it declares. The walk runs inside the site's environment, so routes
// created by hand or by an agent appear without a sync step.
func (h *SiteHandler) ListSitePages(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pages, err := h.svc.ListSitePages(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := dto.SitePageListResponse{Items: make([]dto.SitePageResponse, 0, len(pages))}
	for _, page := range pages {
		resp.Items = append(resp.Items, dto.SitePageFromEntity(page))
	}
	presenter.OK(w, r, resp)
}

// CreateSitePage handles POST /projects/:projectId/sites/:siteId/pages — one
// new page. The route becomes a file under src/pages over the kit's layout; a
// route the workspace already answers is refused (SITE_PAGE_EXISTS) rather
// than overwritten, and add_to_menu appends the page to the site settings'
// menu when the settings exist. The new file commits when the site has a Git
// repository linked.
func (h *SiteHandler) CreateSitePage(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SitePageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	page, err := h.svc.CreateSitePage(r.Context(), projectID, siteID, callerID, req.ToDomain())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SitePageFromEntity(*page))
}

// SetSitePageChrome handles PATCH /projects/:projectId/sites/:siteId/pages/
// chrome — the header and footer toggles of one template page. The flags live
// in the page's own 'pages' collection entry, so one route drops the chrome the
// rest of the site keeps; the write commits when the site has a Git repository
// linked. A page the workspace does not have answers SITE_PAGE_NOT_FOUND, and
// an entry that is not a bare lowercase path answers SITE_PAGE_ROUTE_INVALID.
func (h *SiteHandler) SetSitePageChrome(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SitePageChromeRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	page, err := h.svc.SetSitePageChrome(r.Context(), projectID, siteID, callerID, req.ToDomain())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SitePageFromEntity(*page))
}

// GetSitePageSource handles GET /projects/:projectId/sites/:siteId/pages/
// source?file=... — one page's whole file text for the studio's code view. The
// path is the workspace path the inventory reported (a 'pages' collection entry
// or a custom page under src/pages); a bad path answers
// SITE_PAGE_SOURCE_INVALID, a file the workspace does not have
// SITE_PAGE_SOURCE_NOT_FOUND, and the kit's own generated markup
// SITE_PAGE_SOURCE_KIT.
func (h *SiteHandler) GetSitePageSource(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	src, err := h.svc.GetSitePageSource(r.Context(), projectID, siteID, r.URL.Query().Get("file"))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SitePageSourceFromEntity(src))
}

// SaveSitePageSource handles PUT /projects/:projectId/sites/:siteId/pages/
// source — the code view's save: the whole new file text replaces the page's
// file and auto-commits when the site has a Git repository linked. The domain
// validates the path, the byte cap and a collection entry's JSON shape before
// the workspace is touched.
func (h *SiteHandler) SaveSitePageSource(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SitePageSourceRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	src, err := h.svc.SaveSitePageSource(r.Context(), projectID, siteID, callerID, req.ToDomain())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SitePageSourceFromEntity(src))
}

// DeleteSitePage handles DELETE /projects/:projectId/sites/:siteId/pages?file=…
// — the danger zone's removal of one page. The path is the workspace file the
// inventory reported (a 'pages' collection entry or a custom page under
// src/pages), so the action deletes exactly the row the studio shows. An unsafe
// or unknown path answers SITE_PAGE_SOURCE_INVALID, a file the workspace no
// longer holds SITE_PAGE_NOT_FOUND, the kit's own markup SITE_PAGE_SOURCE_KIT,
// and the page answering the site's root SITE_PAGE_HOME_PROTECTED. The removal
// commits like every other page write and publishes nothing: the live site keeps
// serving the old page until the owner publishes again.
func (h *SiteHandler) DeleteSitePage(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())
	gone, err := h.svc.DeleteSitePage(r.Context(), projectID, siteID, callerID,
		sitedom.SitePageDeleteInput{File: r.URL.Query().Get("file")})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SitePageDeletionFromEntity(gone))
}

// GetKitManifest handles GET /projects/:projectId/sites/:siteId/kit/manifest —
// the kit's editable-field contract, keyed by the same path the preview marks
// with data-paca-field. The studio reads it to label the inline editor's popover
// and to know which fields a page is expected to carry. A site whose kit has no
// manifest answers an empty field set (version 0), not an error: the editor falls
// back to the paths themselves.
func (h *SiteHandler) GetKitManifest(w http.ResponseWriter, r *http.Request) {
	projectID, siteID, err := h.parseSite(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	manifest, err := h.svc.GetKitManifest(r.Context(), projectID, siteID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KitManifestFromDomain(manifest))
}
