package middleware

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// SiteModuleLookup answers whether a project's sites module is switched on
// (projects.sites_enabled, migration 000155). It is a property of the project
// row, not a permission: only a super admin writes it, and the cached project
// service answers it from the same entity every other project read uses.
type SiteModuleLookup interface {
	SitesEnabled(ctx context.Context, projectID uuid.UUID) (bool, error)
}

// RequireSiteModule refuses a project's sites routes while its sites module is
// off, with 403 SITE_MODULE_DISABLED.
//
// It is declared inside the route's action gate rather than as its own route
// middleware (see router.guards.Sites / SiteEntity), so the order is fixed once
// for all sixty-odd sites routes: IAM first, the flag second. A caller with no
// rights therefore gets the same 403 FORBIDDEN as anywhere else and learns
// nothing about the project, while a member who does have sites:write learns
// that the section is simply not turned on yet.
//
// A missing lookup refuses with 500 instead of letting the route through
// ungated, the way the other lookup-backed gates do: unwiring the flag would
// otherwise read as "sites are enabled everywhere".
//
// The published sites themselves are not this API — they are served by the
// hosting layer, and a form's public intake is a token-authenticated webhook —
// so switching the module off takes away the editor, not the live pages.
func RequireSiteModule(lookup SiteModuleLookup, projectParam string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if lookup == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}
			id, err := urlUUID(r, projectParam, "project")
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			enabled, err := lookup.SitesEnabled(r.Context(), uuid.MustParse(id))
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			if !enabled {
				presenter.Error(w, r, apierr.New(apierr.CodeSiteModuleDisabled,
					"the sites module is switched off for this project"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
