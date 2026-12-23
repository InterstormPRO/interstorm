package sitesvc

// Pages (slice 3): the service half. The inventory is a live dump — a walk of
// src/pages inside the site's environment — so a page created by hand, by an
// agent or by the panel appears without a row to keep in sync, and there is no
// cache to invalidate: the environment is the only source of truth.
//
// The write half lands one new file over the site kit's layout through
// pages-write.mjs, which refuses a route the workspace already answers; the
// service maps that refusal to the conflict the panel shows, and commits the
// new page the way an image upload commits.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// ListSitePages inventories the site's routes: pages.mjs walks src/pages and
// answers every file with its route, kind, locale and the title the page
// declares, sorted by route.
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
// and the file commits when the site has a Git repository linked — the same
// path an image upload takes.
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
	payload, err := json.Marshal(map[string]any{
		"route":       in.CleanRoute(),
		"title":       in.Title,
		"description": in.Description,
		"template":    in.Template,
		"addToMenu":   in.AddToMenu,
	})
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
		File      string `json:"file"`
		Size      int64  `json:"size"`
		UpdatedAt string `json:"updatedAt"`
		Menu      string `json:"menu"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &written); err != nil {
		return nil, fmt.Errorf("%w: malformed write output: %v", sitedom.ErrContentExecFailed, err)
	}
	if site.RepositoryID != nil {
		if _, err := s.autoCommitContent(ctx, site, env, dir, "content: add page /"+in.CleanRoute()); err != nil {
			return nil, err
		}
	}
	return &sitedom.SitePage{
		Route:       "/" + in.CleanRoute(),
		File:        written.File,
		Kind:        sitedom.PageKindStatic,
		Title:       in.Title,
		Description: in.Description,
		UpdatedAt:   written.UpdatedAt,
		Size:        written.Size,
	}, nil
}

// mapSitePageScriptFailure turns the script's refusal into the sentinel the
// error surface knows: 'exists' is the conflict, a malformed route the bad
// request, and anything else the generic failure — the script only refuses
// what the domain already validated, so the rest is an exec problem.
func mapSitePageScriptFailure(out string) error {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var report struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &report); err == nil && !report.OK {
		switch report.Reason {
		case "exists":
			return sitedom.ErrSitePageExists
		case "bad-route":
			return sitedom.ErrSitePageRouteInvalid
		default:
			return sitedom.ErrSitePageInvalid
		}
	}
	return fmt.Errorf("%w: writing page failed: %s", sitedom.ErrContentExecFailed, tailOutput(out))
}
