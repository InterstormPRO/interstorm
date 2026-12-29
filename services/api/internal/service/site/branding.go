package sitesvc

// Site branding, themes and favicon (migration 000144) — the identity half of
// the Site service, mirroring the language half (languages.go): the site row
// is the source of truth, and the workspace copy is what brand.mjs writes
// inside the site's environment. A ready site applies the change in the same
// call; an unready one waits for the provisioner's pre-commit pass, so a
// branding choice is deferred, never lost.
//
// The favicon's canonical bytes live in object storage under
// 'sites/<siteID>/favicon/' — the same model the platform's own favicon
// follows (migration 000035) — because the panel's preview needs them without
// an environment exec, and the workspace copy is regenerated from them on
// every apply.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

const (
	// siteFaviconStagingName is the scratch file brand.mjs reads the favicon's
	// base64 bytes from — the same /tmp staging route every upload takes (see
	// env_files.go), never an exec argument.
	siteFaviconStagingName = "paca-favicon.b64"
	// maxSiteFaviconBytes caps one favicon: a real favicon is at most a few
	// tens of kilobytes, and the cap is what keeps a giant upload from ever
	// reaching object storage.
	maxSiteFaviconBytes = 512 << 10
)

// faviconMimeByExt is the favicon whitelist: the only extensions the product
// stores, each with the MIME its object is stored under.
var faviconMimeByExt = map[string]string{
	".png":  "image/png",
	".ico":  "image/x-icon",
	".svg":  "image/svg+xml",
	".webp": "image/webp",
}

// hexColorPattern is the color shape the stylesheet can carry: "#rrggbb" or
// "#rrggbbaa".
var hexColorPattern = regexp.MustCompile(`^#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

// siteObjectStore is the object-storage client the site's canonical files keep
// their bytes in — satisfied by platform/storage.Client (the same client
// attachments use). Only the three methods the favicon needs are declared.
type siteObjectStore interface {
	PutObject(ctx context.Context, bucket, key, contentType string, data []byte) error
	GetObject(ctx context.Context, bucket, key string, maxBytes int64) ([]byte, error)
	DeleteObject(ctx context.Context, bucket, key string) error
}

// WithSiteFiles wires the object store the site's canonical files (favicon,
// AI documents) keep their bytes in. Optional: without it those operations
// fail with ErrSiteStorageUnavailable while everything else keeps working.
func (s *Service) WithSiteFiles(store siteObjectStore, bucket string) *Service {
	s.files = store
	s.objectBucket = bucket
	return s
}

// normalizeBranding validates and canonicalises the submitted color set: every
// field is an empty string (a real state — the starter's own palette stays in
// play) or a "#rrggbb"/"#rrggbbaa" hex, lowercased so the stylesheet and the
// panel compare the same spelling. The font set rides the same save and is
// validated against its own rules (slots resolve, families are CSS-safe).
func normalizeBranding(in sitedom.SetSiteBrandingInput) (sitedom.SiteBranding, error) {
	b := in.Branding
	fields := []*string{&b.Background, &b.Surface, &b.Text, &b.Brand, &b.BrandSecondary}
	for _, p := range fields {
		v := strings.TrimSpace(*p)
		if v == "" {
			*p = ""
			continue
		}
		if !hexColorPattern.MatchString(v) {
			return sitedom.SiteBranding{}, fmt.Errorf("%w: %q is not a #rrggbb color", sitedom.ErrSiteBrandingInvalid, v)
		}
		*p = strings.ToLower(v)
	}
	if err := b.Fonts.Validate(); err != nil {
		return sitedom.SiteBranding{}, err
	}
	return b, nil
}

// hexOrEmpty keeps only valid hex colors — a probe that reports something else
// (rgb(...), a named color) is dropped rather than written into the
// stylesheet.
func hexOrEmpty(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if !hexColorPattern.MatchString(v) {
		return ""
	}
	return v
}

// SetSiteBranding stores the site's branding set and carries it into its
// workspace — the mirror of SetSiteLanguages: the row is written first and
// always; the files only when there is a workspace to write to.
func (s *Service) SetSiteBranding(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteBrandingInput) (*sitedom.SiteBrandingResult, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	// The family collection belongs to the font endpoints (upload, catalog
	// import, delete) — a branding save only picks the slots. Adopting the
	// row's families also means a client echoing back the view (which never
	// carries the storage keys) cannot rewrite or strand the faces.
	in.Branding.Fonts.Families = site.Branding.Fonts.Families
	branding, err := normalizeBranding(in)
	if err != nil {
		return nil, err
	}
	site.Branding = branding
	site.ThemesEnabled = in.ThemesEnabled
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		return nil, err
	}
	res := &sitedom.SiteBrandingResult{Site: site}
	res.Applied, res.Reason, res.Detail = s.brandingOutcome(ctx, projectID, siteID, site)
	s.record(ctx, site, events.TopicSiteUpdated)
	return res, nil
}

// brandingOutcome reports whether a just-saved identity write reached the
// workspace in the same call — the shared three-half story every identity
// endpoint tells: the row always carries the change, while Applied names
// whether the workspace followed and Reason why not (ReasonBrandingWorkspace
// with Detail when the pass failed).
func (s *Service) brandingOutcome(ctx context.Context, projectID, siteID uuid.UUID, site *sitedom.Site) (applied bool, reason, detail string) {
	switch {
	case site.Status != sitedom.StatusReady:
		// Nothing to write yet — the provisioner applies the same pass to the
		// workspace it is about to scaffold.
		return false, sitedom.ReasonBrandingNotReady, ""
	case s.contentEnv == nil || site.EnvironmentID == nil:
		return false, sitedom.ReasonBrandingNoWorkspace, ""
	default:
		if applyErr := s.applySiteBranding(ctx, projectID, siteID, site); applyErr != nil {
			return false, sitedom.ReasonBrandingWorkspace, capLanguageDetail(applyErr.Error())
		}
		return true, "", ""
	}
}

// applySiteBranding writes the branding set into the site's workspace: the
// stylesheet, the theme switch, the favicon copy and the head injection
// through brand.mjs, then — when a repository is linked — an auto-commit, so
// the identity lives in the history the site builds and deploys from.
func (s *Service) applySiteBranding(ctx context.Context, projectID, siteID uuid.UUID, site *sitedom.Site) error {
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return err
	}
	dir := siteProjectDirRoot + "/" + site.Slug
	favicon, err := s.readFaviconObject(ctx, site)
	if err != nil {
		return err
	}
	plan := buildFontsPlan(site)
	fontBytes, err := readFontPlanBytes(ctx, s.files, s.objectBucket, site, plan)
	if err != nil {
		return err
	}
	if _, err := runBrandingScript(ctx, s.contentEnv, site, env, dir, favicon, plan, fontBytes); err != nil {
		return err
	}
	// The kit follows the branding in the same call: its stylesheet reads the
	// brand tokens this pass just wrote, and forms.json carries the site's forms,
	// so an identity save is also the moment the shared chrome is refreshed. Its
	// failure is reported like a branding failure — the row is already saved
	// either way — and a re-apply is one POST away.
	kitInput, err := s.kitInputFor(ctx, site)
	if err != nil {
		return err
	}
	if _, err := runKitScript(ctx, s.contentEnv, site, env, dir, kitInput); err != nil {
		return err
	}
	if _, err := s.autoCommitContent(ctx, site, env, dir, "branding: apply site branding and kit"); err != nil {
		return err
	}
	return nil
}

// brandingScriptInput is what brand.mjs receives: the whole set in one base64
// JSON argv — colors, the theme switch, the favicon's file extension (null
// when the site has none), the resolved font plan (null when no slot is
// chosen) and the default locale the theme toggle's labels follow.
type brandingScriptInput struct {
	Branding      sitedom.SiteBranding `json:"branding"`
	Themes        bool                 `json:"themes"`
	Favicon       *string              `json:"favicon"`
	Fonts         *brandingFontsPlan   `json:"fonts,omitempty"`
	DefaultLocale string               `json:"defaultLocale"`
}

// brandingFontsPlan is the script's whole typography instruction: the three
// slot values already resolved to CSS (a built-in stack verbatim, a collected
// family quoted with its generic fallback) and the faces whose bytes the
// staging step lands in /tmp. The server resolves everything the script must
// not guess at; brand.mjs only concatenates validated shapes.
type brandingFontsPlan struct {
	Body     string         `json:"body,omitempty"`
	Headings string         `json:"headings,omitempty"`
	Mono     string         `json:"mono,omitempty"`
	Faces    []brandingFace `json:"faces,omitempty"`
}

// brandingFace is one @font-face to write: the family name to declare, the
// public/fonts/ file name to write, the /tmp staging file holding its base64
// bytes, and the declaration fields.
type brandingFace struct {
	Family string `json:"family"`
	File   string `json:"file"`
	Staged string `json:"staged"`
	Weight int    `json:"weight"`
	Style  string `json:"style"`
	Ranges string `json:"ranges,omitempty"`
}

// buildFontsPlan resolves the site's font set into the script's plan. nil
// means "no slot chosen" — brand.mjs then removes any stale font section.
func buildFontsPlan(site *sitedom.Site) *brandingFontsPlan {
	fonts := site.Branding.Fonts
	if !fonts.HasFonts() {
		return nil
	}
	plan := &brandingFontsPlan{}
	staged := map[string]bool{}
	nextStaging := 0
	resolve := func(slot, fallback string) string {
		if slot == "" {
			return ""
		}
		if id, ok := sitedom.StdID(slot); ok {
			if stack, found := sitedom.StdFontStackByID(id); found {
				return stack.Stack
			}
			return ""
		}
		fam, ok := fonts.FamilyByID(slot)
		if !ok {
			return ""
		}
		for _, file := range fam.Files {
			name := fmt.Sprintf("paca-font-%d.b64", nextStaging)
			nextStaging++
			// One family referenced by two slots stages its faces once; the
			// plan lists them per (family, weight, style) regardless.
			key := fam.ID.String() + "|" + file.Key
			if staged[key] {
				continue
			}
			staged[key] = true
			plan.Faces = append(plan.Faces, brandingFace{
				Family: fam.Name, File: file.Name, Staged: name,
				Weight: file.Weight, Style: file.Style, Ranges: file.Ranges,
			})
		}
		return `"` + fam.Name + `", ` + fallback
	}
	plan.Body = resolve(fonts.Body, "sans-serif")
	plan.Headings = resolve(fonts.Headings, "sans-serif")
	plan.Mono = resolve(fonts.Mono, "monospace")
	if plan.Body == "" && plan.Headings == "" && plan.Mono == "" && len(plan.Faces) == 0 {
		return nil
	}
	return plan
}

// readFontPlanBytes loads the staged bytes for a plan's faces. A deployment
// wired no store (or a vanished object) fails the apply rather than writing a
// stylesheet whose @font-face points at nothing.
func readFontPlanBytes(ctx context.Context, store siteObjectStore, bucket string, site *sitedom.Site, plan *brandingFontsPlan) (map[string][]byte, error) {
	if plan == nil || len(plan.Faces) == 0 {
		return nil, nil
	}
	if store == nil || bucket == "" {
		return nil, fmt.Errorf("%w: apply branding needs the font files' canonical bytes", sitedom.ErrSiteStorageUnavailable)
	}
	byName := map[string]sitedom.FontFile{}
	for _, fam := range site.Branding.Fonts.Families {
		for _, file := range fam.Files {
			byName[file.Name] = file
		}
	}
	out := map[string][]byte{}
	for _, face := range plan.Faces {
		file, ok := byName[face.File]
		if !ok {
			return nil, fmt.Errorf("%w: font file %q left the collection", sitedom.ErrSiteFontNotFound, face.File)
		}
		data, err := store.GetObject(ctx, bucket, file.Key, sitedom.MaxSiteFontBytes)
		if err != nil {
			return nil, fmt.Errorf("site fonts: read object: %w", err)
		}
		out[face.Staged] = data
	}
	return out, nil
}

// brandingReport is brand.mjs's answer: what each of the writes did to the
// workspace's files.
type brandingReport struct {
	OK      bool   `json:"ok"`
	CSS     string `json:"css"`
	Theme   string `json:"theme"`
	Favicon string `json:"favicon"`
	Fonts   string `json:"fonts"`
	Patched int    `json:"patched"`
}

// runBrandingScript executes the branding pass inside the site's environment.
// Package-level rather than a Service method because provisioning runs it too:
// a site's identity is written the same way whichever path got there first.
// favicon carries the canonical bytes when the site has one — nil otherwise,
// and brand.mjs then removes any stale copy. plan/fontBytes carry the resolved
// typography and the staged face files; a nil plan tells the script to drop
// the font section entirely.
func runBrandingScript(ctx context.Context, envs siteEnvironmentAccess, site *sitedom.Site, env *environmentdom.Environment, dir string, favicon []byte, plan *brandingFontsPlan, fontBytes map[string][]byte) (*brandingReport, error) {
	staging := map[string][]byte{}
	if len(favicon) > 0 {
		staging[siteFaviconStagingName] = []byte(base64.StdEncoding.EncodeToString(favicon))
	}
	for name, data := range fontBytes {
		staging[name] = []byte(base64.StdEncoding.EncodeToString(data))
	}
	if len(staging) > 0 {
		if err := uploadFiles(ctx, envs, site.ProjectID, env, envScratchDir, staging); err != nil {
			return nil, err
		}
	}
	payload, err := json.Marshal(brandingScriptInput{
		Branding:      site.Branding,
		Themes:        site.ThemesEnabled,
		Favicon:       faviconScriptExt(site),
		Fonts:         plan,
		DefaultLocale: site.DefaultLocale,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: encode branding: %v", sitedom.ErrContentExecFailed, err)
	}
	out, exitCode, err := envs.ExecInEnvironment(ctx, site.ProjectID, env.ID,
		[]string{"bash", "-lc", contentScriptLaunch(dir, "brand.mjs", base64.StdEncoding.EncodeToString(payload))})
	if err != nil {
		return nil, fmt.Errorf("%w: run branding: %v", sitedom.ErrContentExecFailed, err)
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: branding failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var report brandingReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &report); err != nil {
		return nil, fmt.Errorf("%w: malformed branding output: %v", sitedom.ErrContentExecFailed, err)
	}
	return &report, nil
}

// faviconScriptExt is the favicon's file extension for brand.mjs (".png",
// ".svg", ...) — derived from the stored name, defaulting to the most common
// favicon shape. nil when the site has no favicon.
func faviconScriptExt(site *sitedom.Site) *string {
	if site.FaviconKey == nil || *site.FaviconKey == "" {
		return nil
	}
	ext := strings.ToLower(path.Ext(site.FaviconName))
	if _, ok := faviconMimeByExt[ext]; !ok {
		ext = ".png"
	}
	return &ext
}

// -------------------------------------------------------------------------
// The branding proposal
// -------------------------------------------------------------------------

// brandingProbeReport is render.mjs's probe answer: the colors the page shows
// (already normalized to hex by the script) and the favicon candidates it
// found.
type brandingProbeReport struct {
	OK          bool                `json:"ok"`
	Colors      brandingProbeColors `json:"colors"`
	FaviconURLs []string            `json:"faviconUrls"`
}

// brandingProbeColors mirrors SiteBranding's JSON shape one field per color.
type brandingProbeColors struct {
	Background     string `json:"background"`
	Surface        string `json:"surface"`
	Text           string `json:"text"`
	Brand          string `json:"brand"`
	BrandSecondary string `json:"brand_secondary"`
}

// ProposeSiteBranding renders the URL inside the site's environment and reads
// the page's own identity back — colors and favicon candidates for the panel
// to show before the user applies them. Nothing is persisted: the proposal is
// the panel's suggestion, the save is the user's.
func (s *Service) ProposeSiteBranding(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) (*sitedom.BrandingProposal, error) {
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	u, err := importOrigin(rawURL)
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "render.mjs", "probe", u.String())
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: branding probe failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var report brandingProbeReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &report); err != nil {
		return nil, fmt.Errorf("%w: malformed probe output: %v", sitedom.ErrContentExecFailed, err)
	}
	return &sitedom.BrandingProposal{
		Colors: sitedom.SiteBranding{
			Background:     hexOrEmpty(report.Colors.Background),
			Surface:        hexOrEmpty(report.Colors.Surface),
			Text:           hexOrEmpty(report.Colors.Text),
			Brand:          hexOrEmpty(report.Colors.Brand),
			BrandSecondary: hexOrEmpty(report.Colors.BrandSecondary),
		},
		FaviconURLs: report.FaviconURLs,
		SourceURL:   u.String(),
	}, nil
}

// -------------------------------------------------------------------------
// The favicon's canonical bytes
// -------------------------------------------------------------------------

// SetSiteFavicon stores one favicon: the bytes are validated against the
// whitelist and the size cap, written to object storage under the site's own
// prefix, and the row points at them. The workspace copy follows in the same
// posture as the branding save: the canonical bytes are stored either way,
// and the result says whether the pass reached the workspace and why not — a
// failed or deferred pass is never an error, and the next branding save or the
// provisioner retries it.
func (s *Service) SetSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteFaviconInput) (*sitedom.SiteFaviconResult, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	ext := strings.ToLower(path.Ext(name))
	mime, ok := faviconMimeByExt[ext]
	if name == "" || !ok || strings.ContainsAny(name, `/\`) || path.Base(name) != name {
		return nil, sitedom.ErrSiteFaviconInvalid
	}
	content, err := base64.StdEncoding.DecodeString(in.ContentB64)
	if err != nil || len(content) == 0 {
		return nil, sitedom.ErrSiteFaviconInvalid
	}
	if int64(len(content)) > maxSiteFaviconBytes {
		return nil, sitedom.ErrSiteFaviconTooLarge
	}
	if s.files == nil || s.objectBucket == "" {
		return nil, sitedom.ErrSiteStorageUnavailable
	}
	contentType := strings.TrimSpace(in.ContentType)
	if contentType == "" {
		contentType = mime
	}
	// The key is built from a fresh UUID plus the whitelisted extension, never
	// from the file name itself — a name is user-controlled text and must not
	// be able to steer the key to another prefix.
	newKey := fmt.Sprintf("sites/%s/favicon/%s%s", siteID, uuid.NewString(), ext)
	if err := s.files.PutObject(ctx, s.objectBucket, newKey, contentType, content); err != nil {
		return nil, fmt.Errorf("site favicon: store object: %w", err)
	}
	oldKey := site.FaviconKey
	site.FaviconKey = &newKey
	site.FaviconName = name
	site.FaviconMime = contentType
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		// The object is already there; drop it rather than leaving an orphaned
		// blob nobody will ever reference.
		_ = s.files.DeleteObject(ctx, s.objectBucket, newKey)
		return nil, err
	}
	if oldKey != nil && *oldKey != newKey {
		_ = s.files.DeleteObject(ctx, s.objectBucket, *oldKey)
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	res := &sitedom.SiteFaviconResult{Site: site}
	res.Applied, res.Reason, res.Detail = s.brandingOutcome(ctx, projectID, siteID, site)
	return res, nil
}

// SetSiteFaviconFromURL downloads a favicon from an absolute http(s) URL
// through the import's SSRF-safe client and stores it like any upload — the
// "take it from the source site" path of the branding panel.
func (s *Service) SetSiteFaviconFromURL(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) (*sitedom.SiteFaviconResult, error) {
	if _, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID); err != nil {
		return nil, err
	}
	// The download keeps the full URL — unlike the crawler's origin, this one
	// names the icon's own address, and its path is what tells the file's
	// shape. importOrigin's scheme/host gate still applies.
	u, err := importOrigin(rawURL)
	if err != nil {
		return nil, err
	}
	full, err := url.Parse(strings.TrimSpace(rawURL))
	if err == nil {
		u.Path, u.RawQuery = full.Path, full.RawQuery
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", sitedom.ErrSiteFaviconInvalid, err)
	}
	resp, err := s.importHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: fetch favicon: %v", sitedom.ErrSiteFaviconInvalid, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%w: source answered %d", sitedom.ErrSiteFaviconInvalid, resp.StatusCode)
	}
	content, err := io.ReadAll(io.LimitReader(resp.Body, maxSiteFaviconBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read favicon: %v", sitedom.ErrSiteFaviconInvalid, err)
	}
	if int64(len(content)) > maxSiteFaviconBytes {
		return nil, sitedom.ErrSiteFaviconTooLarge
	}
	ext, mime := faviconFromResponse(u, resp.Header.Get("Content-Type"))
	if ext == "" {
		return nil, sitedom.ErrSiteFaviconInvalid
	}
	base := path.Base(u.Path)
	if base == "" || base == "." || base == "/" || strings.ContainsAny(base, `/\`) {
		base = "favicon"
	}
	if _, ok := faviconMimeByExt[strings.ToLower(path.Ext(base))]; !ok {
		base += ext
	}
	return s.SetSiteFavicon(ctx, projectID, siteID, sitedom.SetSiteFaviconInput{
		Name:        base,
		ContentB64:  base64.StdEncoding.EncodeToString(content),
		ContentLen:  int64(len(content)),
		ContentType: mime,
	})
}

// faviconFromResponse derives the favicon's extension and MIME from the
// download's URL path and Content-Type — the URL wins when both know the
// shape, the Content-Type covers a server that serves one under another name.
// An empty extension means the response is not a favicon shape the product
// stores.
func faviconFromResponse(u *url.URL, contentType string) (string, string) {
	ext := strings.ToLower(path.Ext(u.Path))
	if mime, ok := faviconMimeByExt[ext]; ok {
		return ext, mime
	}
	normalized := strings.ToLower(strings.TrimSpace(contentType))
	for candidate, candidateMime := range faviconMimeByExt {
		if normalized == candidateMime || strings.HasPrefix(normalized, candidateMime+";") {
			return candidate, candidateMime
		}
	}
	return "", ""
}

// ClearSiteFavicon removes the favicon from the row and object storage. The
// workspace copy follows the same posture — brand.mjs drops the file and its
// head link on the next apply — and the result says whether that pass happened
// in this call.
func (s *Service) ClearSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteFaviconResult, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.FaviconKey == nil || *site.FaviconKey == "" {
		return nil, sitedom.ErrSiteFaviconNotFound
	}
	oldKey := *site.FaviconKey
	site.FaviconKey = nil
	site.FaviconName = ""
	site.FaviconMime = ""
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		return nil, err
	}
	if s.files != nil && s.objectBucket != "" {
		_ = s.files.DeleteObject(ctx, s.objectBucket, oldKey)
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	res := &sitedom.SiteFaviconResult{Site: site}
	res.Applied, res.Reason, res.Detail = s.brandingOutcome(ctx, projectID, siteID, site)
	return res, nil
}

// GetSiteFavicon returns the stored favicon's bytes with their MIME type — the
// GET route serves them raw, like an attachment's content, so the panel's
// preview never needs an environment exec.
func (s *Service) GetSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteFaviconContent, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.FaviconKey == nil || *site.FaviconKey == "" {
		return nil, sitedom.ErrSiteFaviconNotFound
	}
	if s.files == nil || s.objectBucket == "" {
		return nil, sitedom.ErrSiteStorageUnavailable
	}
	data, err := s.files.GetObject(ctx, s.objectBucket, *site.FaviconKey, maxSiteFaviconBytes)
	if err != nil {
		return nil, fmt.Errorf("site favicon: get object: %w", err)
	}
	mime := site.FaviconMime
	if mime == "" {
		if m, ok := faviconMimeByExt[strings.ToLower(path.Ext(site.FaviconName))]; ok {
			mime = m
		} else {
			mime = "application/octet-stream"
		}
	}
	return &sitedom.SiteFaviconContent{Bytes: data, MIME: mime}, nil
}

// readFaviconObject loads the canonical favicon bytes for the workspace pass.
// A site without one yields nil — brand.mjs then removes any stale copy.
func (s *Service) readFaviconObject(ctx context.Context, site *sitedom.Site) ([]byte, error) {
	return readSiteFaviconObject(ctx, s.files, s.objectBucket, site)
}

// readSiteFaviconObject is the package-level half: the provisioner's branding
// pass reads the same canonical bytes before the initial commit.
func readSiteFaviconObject(ctx context.Context, store siteObjectStore, bucket string, site *sitedom.Site) ([]byte, error) {
	if site.FaviconKey == nil || *site.FaviconKey == "" {
		return nil, nil
	}
	if store == nil || bucket == "" {
		return nil, fmt.Errorf("%w: apply branding needs the favicon's canonical bytes", sitedom.ErrSiteStorageUnavailable)
	}
	data, err := store.GetObject(ctx, bucket, *site.FaviconKey, maxSiteFaviconBytes)
	if err != nil {
		return nil, fmt.Errorf("site favicon: read object: %w", err)
	}
	return data, nil
}
