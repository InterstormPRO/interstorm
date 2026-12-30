package sitesvc

// Pages (slice 3, studio stage 3): the service half. The inventory is a live
// dump — a walk of the site's workspace inside its environment — so a route an
// owner added by hand, an agent generated or the studio created appears without a
// row to keep in sync, and there is no cache to invalidate: the environment is
// the only source of truth. The dump joins two halves, the kit's 'pages'
// collection (template pages, inline-editable) and the .astro files the kit does
// not own (custom pages, listed and previewed only).
//
// The write half lands one new collection entry through pages-write.mjs, which
// refuses a route the workspace already answers; the service maps that refusal to
// the conflict the panel shows, and commits the new page the way an image upload
// commits. The same script also lands a page from an existing source file: the
// markup is staged into the environment and written verbatim as a custom page.
//
// page-source.mjs reads and saves one page's own file text for the studio's code
// view — a template page's collection entry or a custom page's markup. Like the
// chrome write it auto-commits, and a saved entry refreshes the schema dump.
//
// pages-delete.mjs unlinks one page's file for the code view's danger zone. It is
// the same write posture in reverse: the file is re-validated inside the
// environment, the workspace commits, and — deliberately — nothing else changes:
// menu links, footer links and the page's picture folder outlive the page, and the
// published site keeps serving it until the owner publishes again.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// pageSourceStagingName is the staging file inside the environment's scratch
// dir that carries a page's markup into the scripts: one tar upload lands it,
// and the scripts decode the base64 and unlink it.
const pageSourceStagingName = "paca-page-source.b64"

// ListSitePages inventories the site's routes: pages.mjs joins the kit's
// 'pages' collection with the .astro files under src/pages the kit does not own,
// and answers every route with its kind, entry, editability, menu state, locale
// and the title it declares — sorted by route.
func (s *Service) ListSitePages(ctx context.Context, projectID, siteID uuid.UUID) ([]sitedom.SitePage, error) {
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	// The site's languages travel with the dump so the script can mark the
	// routes that belong to one.
	payload, err := json.Marshal(map[string]any{"locales": site.Locales})
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "pages.mjs", base64.StdEncoding.EncodeToString(payload))
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: listing pages failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var parsed struct {
		OK    bool               `json:"ok"`
		Pages []sitedom.SitePage `json:"pages"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		return nil, fmt.Errorf("%w: malformed listing output: %v", sitedom.ErrContentExecFailed, err)
	}
	return parsed.Pages, nil
}

// CreateSitePage lands one new page. The route is validated before the write
// as a file path, the script refuses a route the workspace already answers,
// and the entry commits when the site has a Git repository linked — the same
// path an image upload takes. The answer is a template page: the studio can
// click into it as soon as the list refreshes.
func (s *Service) CreateSitePage(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageInput) (*sitedom.SitePage, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	if err := in.Validate(); err != nil {
		return nil, err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{
		"route":       in.CleanRoute(),
		"title":       in.Title,
		"description": in.Description,
		"addToMenu":   in.AddToMenu,
		// The page is written in the site's own language: the templates name
		// their headings in the word table the script carries, and a locale the
		// entry does not know falls back to English there.
		"locale": site.DefaultLocale,
	}
	if in.HasSource() {
		// An existing source file becomes a custom page verbatim: the markup
		// travels as one staging upload, and the script writes it under
		// src/pages instead of building a collection entry.
		b64 := base64.StdEncoding.EncodeToString([]byte(in.Source))
		if err := s.uploadTar(ctx, site, env, envScratchDir, map[string][]byte{pageSourceStagingName: []byte(b64)}); err != nil {
			return nil, err
		}
		fields["sourceStaged"] = true
		fields["sourceExt"] = in.CleanSourceExt()
	} else {
		fields["template"] = in.Template
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "pages-write.mjs", base64.StdEncoding.EncodeToString(payload))
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, mapSitePageScriptFailure(out)
	}
	var written struct {
		OK        bool   `json:"ok"`
		Kind      string `json:"kind"`
		File      string `json:"file"`
		Entry     string `json:"entry"`
		Route     string `json:"route"`
		Size      int64  `json:"size"`
		UpdatedAt string `json:"updatedAt"`
		Menu      string `json:"menu"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &written); err != nil {
		return nil, fmt.Errorf("%w: malformed write output: %v", sitedom.ErrContentExecFailed, err)
	}
	// A custom page sits under src/pages and is only ever read as code; its
	// locale follows the same first-segment rule the inventory applies.
	kind := sitedom.PageKindTemplate
	editable := true
	toggleable := false
	locale := site.DefaultLocale
	if written.Kind == sitedom.PageKindCustom {
		kind = sitedom.PageKindCustom
		editable = false
		locale = sitePageLocale(written.Route, site.Locales)
	}
	if _, err := s.autoCommitContent(ctx, site, env, dir, "content: add page "+written.Route); err != nil {
		return nil, err
	}
	// The route comes back from the report rather than being rebuilt here:
	// 'home' is the site root, and the script is the one place that knows how
	// an entry id addresses itself.
	return &sitedom.SitePage{
		Route:       written.Route,
		File:        written.File,
		Kind:        kind,
		Entry:       written.Entry,
		Editable:    editable,
		InMenu:      written.Menu == "added",
		Locale:      locale,
		Title:       in.Title,
		Description: in.Description,
		UpdatedAt:   written.UpdatedAt,
		Size:        written.Size,
		Toggleable:  toggleable,
	}, nil
}

// SetSitePageChrome toggles the header and the footer on one template page by
// writing the flags into its 'pages' collection entry. The kit's zod schema is
// what decides whether those flags survive the next content read, so a
// workspace whose collections.mjs predates them gets the kit re-applied first —
// writing them into an old schema would mean the studio reads them right back
// without them. The write auto-commits like the page create does, and the
// schema dump is refreshed so the content editor sees the new fields.
func (s *Service) SetSitePageChrome(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageChromeInput) (*sitedom.SitePage, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	entry := in.CleanEntry()
	if err := s.ensureKitChromeSchema(ctx, site, env, dir); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{
		"entry":      entry,
		"hideHeader": in.HideHeader,
		"hideFooter": in.HideFooter,
	})
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "pages-chrome.mjs", base64.StdEncoding.EncodeToString(payload))
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, mapSitePageScriptFailure(out)
	}
	var written struct {
		OK          bool   `json:"ok"`
		File        string `json:"file"`
		Entry       string `json:"entry"`
		Route       string `json:"route"`
		Title       string `json:"title"`
		Description string `json:"description"`
		HideHeader  bool   `json:"hideHeader"`
		HideFooter  bool   `json:"hideFooter"`
		Size        int64  `json:"size"`
		UpdatedAt   string `json:"updatedAt"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &written); err != nil {
		return nil, fmt.Errorf("%w: malformed chrome output: %v", sitedom.ErrContentExecFailed, err)
	}
	if _, err := s.autoCommitContent(ctx, site, env, dir, "content: page chrome "+written.Route); err != nil {
		return nil, err
	}
	// Best effort, like a saved entry: the flags are written either way, and a
	// failed refresh only means the next read refreshes again.
	_, _ = s.RefreshContentSchemas(ctx, projectID, siteID)
	locale := ""
	if segs := strings.Split(entry, "/"); len(segs) > 0 {
		for _, code := range site.Locales {
			if strings.EqualFold(strings.TrimSpace(code), segs[0]) {
				locale = strings.ToLower(strings.TrimSpace(code))
				break
			}
		}
	}
	return &sitedom.SitePage{
		Route:       written.Route,
		File:        written.File,
		Kind:        sitedom.PageKindTemplate,
		Entry:       written.Entry,
		Editable:    true,
		Toggleable:  true,
		HideHeader:  written.HideHeader,
		HideFooter:  written.HideFooter,
		Locale:      locale,
		Title:       written.Title,
		Description: written.Description,
		UpdatedAt:   written.UpdatedAt,
		Size:        written.Size,
	}, nil
}

// DeleteSitePage removes one page's own file — a 'pages' collection entry or a
// custom file under src/pages — and commits the workspace the way a create does.
// The page is named by the path the inventory reported, so the danger zone deletes
// exactly the row it shows; the site's home page is refused here and again inside
// the environment. Nothing else is tidied: the header menu, the footer links and
// the page's picture folder outlive the file, and no publish runs — the live site
// keeps serving what was published until the owner publishes again.
func (s *Service) DeleteSitePage(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageDeleteInput) (*sitedom.SitePageDeletion, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	file := in.CleanFile()
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{"file": file})
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "pages-delete.mjs", base64.StdEncoding.EncodeToString(payload))
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, mapSitePageDeleteFailure(out)
	}
	var gone sitedom.SitePageDeletion
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &gone); err != nil {
		return nil, fmt.Errorf("%w: malformed delete output: %v", sitedom.ErrContentExecFailed, err)
	}
	if gone.File == "" {
		gone.File = file
	}
	if _, err := s.autoCommitContent(ctx, site, env, dir, "content: delete page "+gone.Route); err != nil {
		return nil, err
	}
	if strings.HasPrefix(file, "src/content/pages/") {
		// Best effort, like a saved entry: the file is gone either way, and a
		// failed refresh only means the next read refreshes again.
		_, _ = s.RefreshContentSchemas(ctx, projectID, siteID)
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return &gone, nil
}

// sitePageLocale reports the site language a route belongs to: its first
// segment when it names one of the site's languages, empty otherwise. The same
// rule pages.mjs applies to the inventory.
func sitePageLocale(route string, locales []string) string {
	route = strings.Trim(route, "/")
	if route == "" {
		return ""
	}
	first := strings.ToLower(strings.Split(route, "/")[0])
	for _, code := range locales {
		if strings.EqualFold(strings.TrimSpace(code), first) {
			return first
		}
	}
	return ""
}

// GetSitePageSource reads one page's whole file text for the studio's code
// view. The path is the one the inventory reported and is validated here before
// the environment exec; the script refuses a file the workspace does not have
// and the kit's own generated markup.
func (s *Service) GetSitePageSource(ctx context.Context, projectID, siteID uuid.UUID, file string) (*sitedom.SitePageSource, error) {
	file = strings.TrimSpace(file)
	if err := sitedom.ValidateSitePageSourceFile(file); err != nil {
		return nil, err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{"op": "read", "file": file})
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "page-source.mjs", base64.StdEncoding.EncodeToString(payload))
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, mapSitePageSourceFailure(out)
	}
	var src sitedom.SitePageSource
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &src); err != nil {
		return nil, fmt.Errorf("%w: malformed page source output: %v", sitedom.ErrContentExecFailed, err)
	}
	if src.File == "" {
		src.File = file
	}
	return &src, nil
}

// SaveSitePageSource replaces one page's whole file text and auto-commits the
// workspace when the site has a Git repository linked, like the chrome write.
// The body validates here first (path shape, byte cap, a collection entry must
// still be a JSON object); the script re-checks the same rules inside the
// environment. A saved entry refreshes the schema dump best-effort, because a
// hand-edited entry can gain fields the content editor should see.
func (s *Service) SaveSitePageSource(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageSourceInput) (*sitedom.SitePageSource, error) {
	in.File = strings.TrimSpace(in.File)
	if err := in.Validate(); err != nil {
		return nil, err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(in.Content))
	if err := s.uploadTar(ctx, site, env, envScratchDir, map[string][]byte{pageSourceStagingName: []byte(b64)}); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{"op": "write", "file": in.File})
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "page-source.mjs", base64.StdEncoding.EncodeToString(payload))
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, mapSitePageSourceFailure(out)
	}
	var written sitedom.SitePageSource
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &written); err != nil {
		return nil, fmt.Errorf("%w: malformed page source output: %v", sitedom.ErrContentExecFailed, err)
	}
	if _, err := s.autoCommitContent(ctx, site, env, dir, "content: edit "+in.File); err != nil {
		return nil, err
	}
	if strings.HasPrefix(in.File, "src/content/pages/") {
		// Best effort, like a saved entry: the write landed either way, and a
		// failed refresh only means the next read refreshes again.
		_, _ = s.RefreshContentSchemas(ctx, projectID, siteID)
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return &sitedom.SitePageSource{
		File:      in.File,
		Content:   in.Content,
		Kind:      written.Kind,
		Size:      written.Size,
		UpdatedAt: written.UpdatedAt,
	}, nil
}

// ensureKitChromeSchema re-applies the kit when the workspace's collections
// schema knows nothing about the chrome flags. The probe is one grep inside
// the site's directory: a workspace the exec cannot reach at all is left for
// the write below to report, since the files may still be perfectly current.
func (s *Service) ensureKitChromeSchema(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) error {
	probe := fmt.Sprintf("grep -q hideHeader %s", shellQuote(dir+"/src/paca-kit/collections.mjs"))
	_, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", probe})
	if err == nil && exitCode == 0 {
		return nil
	}
	_, err = s.applySiteKit(ctx, site, env, dir)
	return err
}

// mapSitePageScriptFailure turns the script's refusal into the sentinel the
// error surface knows: an entry that already exists and a route an owner's file
// answers are the same conflict the panel reports — the studio cannot land a
// page where one is already served — a malformed route is the bad request, and
// anything else is the invalid payload. The script only refuses what the domain
// already validated, so the rest is an exec problem.
func mapSitePageScriptFailure(out string) error {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var report struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &report); err == nil && !report.OK {
		switch report.Reason {
		case "exists", "hidden":
			return sitedom.ErrSitePageExists
		case "missing":
			return sitedom.ErrSitePageMissing
		case "bad-route":
			return sitedom.ErrSitePageRouteInvalid
		case "bad-source", "staging-missing", "bad-json":
			return sitedom.ErrSitePageSourceInvalid
		case "too-large":
			return sitedom.ErrSitePageSourceTooLarge
		case "kit":
			return sitedom.ErrSitePageSourceKit
		default:
			return sitedom.ErrSitePageInvalid
		}
	}
	return fmt.Errorf("%w: writing page failed: %s", sitedom.ErrContentExecFailed, tailOutput(out))
}

// mapSitePageSourceFailure turns page-source.mjs's refusal into the sentinel
// the error surface knows: a missing file is the not-found, the kit's own
// markup and an oversized body have their own answers, and everything else is
// the invalid source — the script only refuses what the domain already
// validated, so a report that is not there at all is an exec problem.
func mapSitePageSourceFailure(out string) error {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var report struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &report); err == nil && !report.OK {
		switch report.Reason {
		case "missing":
			return sitedom.ErrSitePageSourceNotFound
		case "kit":
			return sitedom.ErrSitePageSourceKit
		case "too-large":
			return sitedom.ErrSitePageSourceTooLarge
		case "staging-missing":
			return fmt.Errorf("%w: the upload staging file is gone", sitedom.ErrContentExecFailed)
		default:
			return sitedom.ErrSitePageSourceInvalid
		}
	}
	return fmt.Errorf("%w: page source failed: %s", sitedom.ErrContentExecFailed, tailOutput(out))
}

// mapSitePageDeleteFailure turns pages-delete.mjs's refusal into the sentinel the
// error surface knows: a file the workspace does not hold means the studio's
// inventory was stale, the site's root page and the kit's own markup have their
// own answers, and everything else is the unsafe path. The script only refuses
// what the domain already validated, so a report that is not there at all is an
// exec problem.
func mapSitePageDeleteFailure(out string) error {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var report struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &report); err == nil && !report.OK {
		switch report.Reason {
		case "home":
			return sitedom.ErrSitePageHomeProtected
		case "missing":
			return sitedom.ErrSitePageMissing
		case "kit":
			return sitedom.ErrSitePageSourceKit
		default:
			return sitedom.ErrSitePageSourceInvalid
		}
	}
	return fmt.Errorf("%w: deleting the page failed: %s", sitedom.ErrContentExecFailed, tailOutput(out))
}

// GetKitManifest reads the kit's editable-field contract out of the site's
// workspace. The manifest is derived state — kit.mjs writes it with the
// components — so there is nothing to invalidate here: a re-apply is picked up
// on the next read.
//
// A workspace without the file is not a failure: a site scaffolded before the
// kit carried the manifest, or one whose kit apply never ran, answers an empty
// one, and the studio falls back to the field paths it gets from the preview.
// Only an unreachable workspace errors.
func (s *Service) GetKitManifest(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.KitManifest, error) {
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	// The file's own absence is the common case worth separating from a broken
	// read, so the command answers a marker instead of failing: a non-zero exit
	// here means the workspace could not be reached at all. The newlines are
	// stripped because the manifest is written pretty-printed, and one line is
	// what survives a shell banner intact — a JSON document never needs a raw
	// newline inside it.
	manifest := sitedom.KitManifestRelPath
	script := fmt.Sprintf(
		"cd %s && if [ -f %s ]; then tr -d '\\n\\r' < %s; else echo '{\"absent\":true}'; fi",
		shellQuote(dir), shellQuote(manifest), shellQuote(manifest),
	)
	out, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return nil, fmt.Errorf("%w: read kit manifest: %v", sitedom.ErrContentExecFailed, err)
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: reading the kit manifest failed (exit %d): %s",
			sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	body := strings.TrimSpace(lines[len(lines)-1])
	if body == "" || body == `{"absent":true}` {
		return emptyKitManifest(), nil
	}
	var parsed sitedom.KitManifest
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		// A manifest the kit did not write (an owner edited it by hand) is worth
		// reading around rather than refusing: the fields the preview marks are
		// still editable, they just come without labels.
		return emptyKitManifest(), nil
	}
	if parsed.Fields == nil {
		parsed.Fields = map[string]sitedom.KitField{}
	}
	return &parsed, nil
}

// emptyKitManifest is the answer for a workspace the kit never wrote a manifest
// into: a shape the studio reads as "no labels", never as a missing document.
func emptyKitManifest() *sitedom.KitManifest {
	return &sitedom.KitManifest{Fields: map[string]sitedom.KitField{}}
}
