package sitesvc

// The site kit — the shared chrome and the named lead forms (plan: Sites кит).
//
// kit.mjs writes src/paca-kit/ inside the site's environment: the stylesheet and
// the header/footer/head/layout components every page can import, the <Button>
// and <LeadForm> components, forms.json with the site's named forms, the 'site'
// content collection that carries the menu and the contacts, and the wiring that
// puts that collection into the site's own content config. The kit is written the
// same way the branding pass is: idempotently, from the row's state, with the
// owner's files left alone.
//
// The product owns the components; the owner owns src/content/site/site.json and
// every page. The seed runs once — afterwards the CMS, the owner's editor and the
// site's AI agent are the only writers, which is what keeps a re-apply from
// undoing a hand-made menu.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// mainFormSlug is the form every site gets: the intake the Sites section
// provisions on the Leads panel. Slice 2 turns it into one of many named
// forms, so the slug is already a slug rather than a special case.
const mainFormSlug = "main"

// kitScriptInput is what kit.mjs receives as one base64 JSON argv: the name the
// header brand falls back to, the locale the component labels follow, the API
// origin that turns a relative webhook path into an absolute URL, the content
// config template for a site that has none yet, and the forms forms.json carries.
type kitScriptInput struct {
	SiteName        string    `json:"siteName"`
	DefaultLocale   string    `json:"defaultLocale"`
	APIOrigin       string    `json:"apiOrigin,omitempty"`
	BootstrapConfig string    `json:"bootstrapConfig,omitempty"`
	Forms           []kitForm `json:"forms"`
	// ClaimIndex lets the import pass hand the site root over to the kit even
	// when the starter's demo src/pages/index.astro is in the way: the import
	// wrote home.json, so the kit's index is the page that route must render.
	ClaimIndex bool `json:"claimIndex,omitempty"`
}

// kitForm is one named lead form as the component needs it: where it posts, the
// token that authorises the post, and the fields to render. The token is the
// plaintext webhook secret — it lands in forms.json inside the site's own
// workspace, which is the same trust boundary the copyable snippet already
// crosses. It never travels back out through an API response.
type kitForm struct {
	Slug        string         `json:"slug"`
	Name        string         `json:"name"`
	Webhook     string         `json:"webhook"`
	Token       string         `json:"token,omitempty"`
	SubmitLabel string         `json:"submitLabel,omitempty"`
	SuccessText string         `json:"successText,omitempty"`
	Fields      []kitFormField `json:"fields"`
}

// kitFormField is one input: the payload key, the label, the HTML type and
// whether it is required. Options only mean anything to a select.
type kitFormField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// kitReport is kit.mjs's answer: how many files it wrote, how many forms reached
// forms.json, what happened to the settings entry and the config wiring.
type kitReport struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
	// Installed reports the kit's components present in the workspace, which a
	// successful re-apply answers with even though it rewrote no byte.
	Installed bool `json:"installed"`
	// Files is how many component files this pass changed: the kit's whole
	// inventory on a first apply, 0 on a re-apply that found it in place.
	Files          int    `json:"files"`
	Forms          int    `json:"forms"`
	SiteJSON       string `json:"siteJson"`
	SiteCollection string `json:"siteCollection"`
	Config         string `json:"config"`
	// The stage-3 routing claim: what happened to the kit's catch-all and to
	// the home entry, and which routes an owner's file still answers.
	RouteFile string   `json:"routeFile"`
	IndexFile string   `json:"indexFile"`
	Shadowed  []string `json:"shadowed"`
}

// runKitScript executes the kit pass inside the site's environment. Package-level
// rather than a Service method because provisioning runs it too, exactly like
// runBrandingScript: the chrome is written the same way whichever path got there
// first. No staging files are needed — everything travels in the argv.
func runKitScript(ctx context.Context, envs siteEnvironmentAccess, site *sitedom.Site, env *environmentdom.Environment, dir string, input kitScriptInput) (*kitReport, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("%w: encode site kit: %v", sitedom.ErrContentExecFailed, err)
	}
	out, exitCode, err := envs.ExecInEnvironment(ctx, site.ProjectID, env.ID,
		[]string{"bash", "-lc", contentScriptLaunch(dir, "kit.mjs", base64.StdEncoding.EncodeToString(payload))})
	if err != nil {
		return nil, fmt.Errorf("%w: run site kit: %v", sitedom.ErrContentExecFailed, err)
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: site kit failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var report kitReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &report); err != nil {
		return nil, fmt.Errorf("%w: malformed site kit output: %v", sitedom.ErrContentExecFailed, err)
	}
	if !report.OK {
		return nil, fmt.Errorf("%w: site kit failed: %s", sitedom.ErrContentExecFailed, report.Reason)
	}
	return &report, nil
}

// kitInputFor assembles the script's input from the site's rows. The forms are
// read, never provisioned and never created here: a form with no destination yet
// gets no entry, and the Forms panel is where a destination is set.
func (s *Service) kitInputFor(ctx context.Context, site *sitedom.Site) (kitScriptInput, error) {
	forms, err := s.repo.ListSiteForms(ctx, site.ID)
	if err != nil {
		// Refusing to guess is the point: writing forms.json from a partial read
		// would drop forms the site already has, and the caller reports the
		// failure like any other kit failure.
		return kitScriptInput{}, err
	}
	return buildKitInput(site, s.apiOrigin, s.decryptSecret, forms), nil
}

// buildKitInput is the shared half of the kit payload: the Service reaches it
// through kitInputFor, the provisioner calls it directly with no forms and no
// decryptor (a site being scaffolded has neither a form row nor an intake yet).
//
// forms carries the site's rows in creation order. An empty list falls back to
// the legacy columns on the site row, so a site whose intake predates the form
// rows never loses its form from forms.json; a row with no webhook node is left
// out, because <LeadForm> with nothing to post to renders nothing rather than
// aiming at a path that 404s.
func buildKitInput(site *sitedom.Site, apiOrigin string, unseal func(string) (string, error), forms []*sitedom.SiteForm) kitScriptInput {
	input := kitScriptInput{
		SiteName:        site.Name,
		DefaultLocale:   site.DefaultLocale,
		APIOrigin:       apiOrigin,
		BootstrapConfig: contentBootstrapConfig,
	}
	if len(forms) == 0 {
		forms = legacyMainForm(site)
	}
	for _, form := range forms {
		if form.NodeID == nil {
			// No destination yet: the form posts nowhere, and <LeadForm form="slug">
			// renders nothing for a slug forms.json does not carry.
			continue
		}
		kit := kitForm{
			Slug:        form.Slug,
			Name:        formDisplayName(form),
			Webhook:     leadWebhookPathPrefix + form.NodeID.String(),
			SubmitLabel: form.SubmitLabel,
			SuccessText: form.SuccessText,
			Fields:      kitFields(form.Fields),
		}
		if form.SealedToken != nil && *form.SealedToken != "" && unseal != nil {
			plain, err := unseal(*form.SealedToken)
			if err != nil {
				// A form whose credential cannot be read would render and then
				// fail every post, so it is left out entirely — the rule the
				// legacy intake always followed.
				continue
			}
			kit.Token = plain
		}
		input.Forms = append(input.Forms, kit)
	}
	return input
}

// legacyMainForm is the one form the sites row used to describe, rebuilt as a
// form so the fallback needs no second payload shape. It is empty for a site
// that never had an intake, which is what keeps forms.json empty there.
func legacyMainForm(site *sitedom.Site) []*sitedom.SiteForm {
	if site.LeadAutomationID == nil || site.IngestNodeID == nil {
		return nil
	}
	return []*sitedom.SiteForm{{
		Slug:        mainFormSlug,
		Name:        mainFormLabel(site.DefaultLocale),
		Fields:      defaultMainFormFields(),
		NodeID:      site.IngestNodeID,
		SealedToken: site.LeadSealedToken,
	}}
}

// kitFields is one form's field list as the component needs it. The two shapes
// carry the same keys, so this is a copy rather than a translation.
func kitFields(fields []sitedom.SiteFormField) []kitFormField {
	out := make([]kitFormField, 0, len(fields))
	for _, f := range fields {
		out = append(out, kitFormField{
			Key:         f.Key,
			Label:       f.Label,
			Type:        f.Type,
			Required:    f.Required,
			Placeholder: f.Placeholder,
			Options:     f.Options,
		})
	}
	return out
}

// normalizeAPIOrigin reduces the instance's public URL to the base a webhook
// path is appended to: scheme, host and — because PUBLIC_URL is a base URL, so a
// deployment reached under a path prefix serves its API under that same prefix —
// the path without its trailing slash. Empty or unparsable input yields empty,
// which leaves the kit on the same-origin relative shape.
func normalizeAPIOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/")
}

// mainFormLabel names the seeded form in the owner's language. The name is a
// label for forms.json only — the component never renders it.
func mainFormLabel(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "ru") {
		return "Заявка"
	}
	return "Lead form"
}

// applySiteKit writes the kit into a ready site's workspace and commits it,
// sharing the environment handle the caller already waited for. branding.go and
// the provisioner call it right after their branding pass, so a save that
// changes the identity also refreshes the chrome that reads it.
func (s *Service) applySiteKit(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) (*kitReport, error) {
	input, err := s.kitInputFor(ctx, site)
	if err != nil {
		return nil, err
	}
	report, err := runKitScript(ctx, s.contentEnv, site, env, dir, input)
	if err != nil {
		return nil, err
	}
	if _, err := s.autoCommitContent(ctx, site, env, dir, "kit: apply site kit"); err != nil {
		return report, err
	}
	return report, nil
}

// ApplySiteKit is the panel's and the agent's explicit re-apply: it writes the
// components, forms.json and the collection wiring into the site's workspace.
// Nothing is stored — the kit is derived state — so the answer is the report
// plus the same applied/reason shape the branding save returns.
func (s *Service) ApplySiteKit(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteKitResult, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	res := &sitedom.SiteKitResult{Site: site}
	switch {
	case site.Status != sitedom.StatusReady:
		// The provisioner applies the kit before the initial commit.
		res.Reason = sitedom.ReasonKitNotReady
	case s.contentEnv == nil || site.EnvironmentID == nil:
		res.Reason = sitedom.ReasonKitNoWorkspace
	default:
		env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
		if err != nil {
			res.Reason = sitedom.ReasonKitWorkspace
			res.Detail = capLanguageDetail(err.Error())
			s.record(ctx, site, events.TopicSiteUpdated)
			return res, nil
		}
		report, applyErr := s.applySiteKit(ctx, site, env, siteProjectDirRoot+"/"+site.Slug)
		if applyErr != nil {
			res.Reason = sitedom.ReasonKitWorkspace
			res.Detail = capLanguageDetail(applyErr.Error())
		} else {
			res.Applied = true
			if report != nil {
				res.Installed = report.Installed
				res.Files = report.Files
				res.Forms = report.Forms
				res.SiteCollection = report.SiteCollection
				res.RouteFile = report.RouteFile
				res.IndexFile = report.IndexFile
				res.Shadowed = report.Shadowed
			}
		}
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return res, nil
}
