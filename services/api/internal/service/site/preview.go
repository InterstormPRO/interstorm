package sitesvc

// The live preview half of the CMS (growth-plan slice J, decision 7 — the
// astroadmin cherry-pick): EnsurePreview brings the site's astro dev server
// up inside its environment and wires the click-to-edit integration into
// the Astro config. The web panel then exposes the dev port through the
// environment's existing port forwarding and embeds the result in an
// iframe; this method only makes the server answer on 4321.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// EnsurePreview makes the site's dev server answer on port 4321 inside its
// environment. Two steps, both best-effort-safe:
//
//  1. preview-inject.mjs writes the click-to-edit runtime into the project
//     and patches the Astro config with it — idempotent, and a config it
//     cannot patch safely stays untouched (the preview still runs, only the
//     click-to-edit runtime is missing), so a failure here never fails the
//     call;
//  2. preview-dev.mjs installs the project's dependencies when the workspace
//     has none (a starter whose create-astro --install step only warned),
//     launches astro dev detached (PACA_PREVIEW=1) when port 4321 isn't
//     answering, and polls until it responds. An install that outlives the
//     call maps to ErrPreviewInstalling — the same npm keeps running and the
//     next call finds it; a server that never comes up maps to
//     ErrPreviewFailed with the log tail attached.
func (s *Service) EnsurePreview(ctx context.Context, projectID, siteID uuid.UUID) error {
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return err
	}

	// Step 1 — best effort: the runtime and the config patch. A failure
	// here never fails the call — the preview still works, only the
	// click-to-edit runtime is missing.
	_, _, _ = s.execContentScript(ctx, site, env, dir, "preview-inject.mjs")

	// Step 2 — the dev server.
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "preview-dev.mjs")
	if err != nil {
		return err
	}
	if exitCode != 0 {
		return fmt.Errorf("%w: dev script failed (exit %d): %s", sitedom.ErrPreviewFailed, exitCode, tailOutput(out))
	}
	var parsed struct {
		Ready      bool   `json:"ready"`
		Installing bool   `json:"installing"`
		Log        string `json:"log"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		return fmt.Errorf("%w: malformed dev output: %v", sitedom.ErrPreviewFailed, err)
	}
	if parsed.Installing {
		return fmt.Errorf("%w: %s", sitedom.ErrPreviewInstalling, strings.TrimSpace(parsed.Log))
	}
	if !parsed.Ready {
		return fmt.Errorf("%w: %s", sitedom.ErrPreviewFailed, strings.TrimSpace(parsed.Log))
	}
	return nil
}
