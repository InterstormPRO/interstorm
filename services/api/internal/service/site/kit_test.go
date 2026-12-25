package sitesvc

// The site kit's service half (plan: Sites — кит, формы, страницы). kit.mjs does
// the writing, so what these tests own is the input the product hands it and the
// posture the panel sees: which forms belong in forms.json, how the instance's
// origin reaches a relative webhook, and that an explicit re-apply commits what
// it wrote. The script's own behaviour is verified against real Astro trees in
// scripts/tests, not through a fake exec.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	gitdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/git"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// kitJSON is the report a successful kit pass answers with.
const kitJSON = `{"ok":true,"installed":true,"files":9,"forms":1,"siteJson":"seeded","siteCollection":"wired","config":"src/content.config.ts"}`

// kitEnvs answers the kit exec and lets every other exec (the auto-commit) fall
// through to the fake's empty success.
func kitEnvs(answer func(script string) (string, int, error)) *fakeContentEnvs {
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"node " + contentScriptsDir + "/kit.mjs": answer,
		},
	}
}

// kitService wires a ready site that owns a repository, so a successful kit pass
// has somewhere to commit to.
func kitService(t *testing.T, envs siteEnvironmentAccess) (*Service, *sitedom.Site, *fakeMinter) {
	t.Helper()
	svc, _, site := contentReadySite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID
	minter := &fakeMinter{}
	finder := &fakeRepoFinder{repo: &gitdom.Repository{
		ID: repoID, ProjectID: site.ProjectID, CloneURL: "https://git.example/acme/landing",
	}}
	svc = svc.WithContent(envs, minter, finder).WithSiteAPIOrigin("https://app.example.com/console")
	return svc, site, minter
}

// decodeKitPayload pulls kit.mjs's base64 argv back out of the launch command.
func decodeKitPayload(t *testing.T, exec string) kitScriptInput {
	t.Helper()
	const marker = "node " + contentScriptsDir + "/kit.mjs "
	i := strings.LastIndex(exec, marker)
	if i < 0 {
		t.Fatalf("no kit.mjs launch in exec: %s", exec)
	}
	raw := exec[i+len(marker):]
	if end := strings.IndexAny(raw, " \n"); end >= 0 {
		raw = raw[:end]
	}
	payload, err := base64.StdEncoding.DecodeString(strings.Trim(raw, "'"))
	if err != nil {
		t.Fatalf("kit.mjs argument is not base64: %v", err)
	}
	var in kitScriptInput
	if err := json.Unmarshal(payload, &in); err != nil {
		t.Fatalf("kit payload: %v", err)
	}
	return in
}

// execCarrying returns the first recorded command containing needle.
func execCarrying(envs *fakeContentEnvs, needle string) (string, bool) {
	for _, cmd := range envs.snapshot() {
		if strings.Contains(cmd, needle) {
			return cmd, true
		}
	}
	return "", false
}

// -------------------------------------------------------------------------
// The input the script is handed
// -------------------------------------------------------------------------

func TestNormalizeAPIOriginKeepsTheBaseTheWebhookHangsOff(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://app.example.com/console/", "https://app.example.com/console"},
		{"https://app.example.com/console", "https://app.example.com/console"},
		{"  http://localhost:8080/", "http://localhost:8080"},
		{"", ""},
		{"app.example.com", ""},
		{"not a url", ""},
	} {
		if got := normalizeAPIOrigin(tc.in); got != tc.want {
			t.Errorf("normalizeAPIOrigin(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildKitInputFallsBackToTheLegacyIntake(t *testing.T) {
	// A site whose intake was never provisioned gets the chrome alone: forms.json
	// must not point at a webhook node that does not exist.
	plain := buildKitInput(&sitedom.Site{Name: "Landing", DefaultLocale: "en"}, "https://app.example.com", nil, nil)
	if len(plain.Forms) != 0 {
		t.Fatalf("forms = %+v, want none without an intake", plain.Forms)
	}
	if plain.BootstrapConfig == "" {
		t.Error("bootstrap config not carried: a site without a content config would get no wiring")
	}

	nodeID := uuid.New()
	autoID := uuid.New()
	sealed := "sealed-token"
	site := &sitedom.Site{
		Name: "Лендинг", DefaultLocale: "ru", Slug: "landing",
		LeadAutomationID: &autoID, IngestNodeID: &nodeID, LeadSealedToken: &sealed,
	}
	unsealed := map[string]string{sealed: "plain-webhook-secret"}
	// No form rows: the intake the sites row used to describe is rebuilt as one,
	// so a site whose graph predates migration 000152 keeps its form.
	withForm := buildKitInput(site, "https://app.example.com", func(s string) (string, error) {
		v, ok := unsealed[s]
		if !ok {
			return "", errors.New("unknown seal")
		}
		return v, nil
	}, nil)
	if len(withForm.Forms) != 1 {
		t.Fatalf("forms = %+v, want the main form", withForm.Forms)
	}
	f := withForm.Forms[0]
	if f.Slug != mainFormSlug {
		t.Errorf("slug = %q, want %q", f.Slug, mainFormSlug)
	}
	if f.Name != "Заявка" {
		t.Errorf("name = %q, want the Russian label for a ru site", f.Name)
	}
	if want := leadWebhookPathPrefix + nodeID.String(); f.Webhook != want {
		t.Errorf("webhook = %q, want %q", f.Webhook, want)
	}
	if f.Token != "plain-webhook-secret" {
		t.Errorf("token = %q, want the unsealed webhook secret", f.Token)
	}
	// The fields mirror the Leads panel's copyable snippet, so installing the kit
	// over an existing form cannot change what the intake receives.
	if len(f.Fields) != 3 || f.Fields[0].Key != "name" || !f.Fields[0].Required || f.Fields[1].Type != "email" || f.Fields[2].Type != "textarea" {
		t.Errorf("fields = %+v, want name/email/message", f.Fields)
	}

	// A seal that cannot be opened leaves the form out entirely: forms.json
	// written without a token would render a form that always fails to post.
	broken := buildKitInput(site, "", func(string) (string, error) { return "", errors.New("key rotated") }, nil)
	if len(broken.Forms) != 0 {
		t.Errorf("forms = %+v, want none when the token cannot be unsealed", broken.Forms)
	}
}

func TestBuildKitInputCarriesEveryRoutedFormRow(t *testing.T) {
	unseal := func(s string) (string, error) { return "plain-" + s, nil }
	sealedA, sealedB := "seal-a", "seal-b"
	nodeA, nodeB := uuid.New(), uuid.New()
	forms := []*sitedom.SiteForm{
		{
			Slug:        mainFormSlug,
			Name:        "Заявка",
			Fields:      defaultMainFormFields(),
			NodeID:      &nodeA,
			SealedToken: &sealedA,
			SubmitLabel: "Отправить",
		},
		{
			// A form with no destination yet posts nowhere, so forms.json does
			// not name it and <LeadForm form="callback"> renders nothing.
			Slug: "callback",
			Name: "Заказать звонок",
		},
		{
			Slug:        "demo",
			Fields:      []sitedom.SiteFormField{{Key: "email", Label: "Email", Type: sitedom.FormFieldEmail}},
			NodeID:      &nodeB,
			SealedToken: &sealedB,
			SuccessText: "Спасибо!",
		},
	}

	got := buildKitInput(&sitedom.Site{Name: "Лендинг", DefaultLocale: "ru"}, "https://app.example.com", unseal, forms)
	if len(got.Forms) != 2 {
		t.Fatalf("forms = %+v, want the two routed rows in order", got.Forms)
	}
	if got.Forms[0].Slug != mainFormSlug || got.Forms[1].Slug != "demo" {
		t.Errorf("slugs = %q/%q, want main/demo in creation order", got.Forms[0].Slug, got.Forms[1].Slug)
	}
	first := got.Forms[0]
	if first.Name != "Заявка" {
		t.Errorf("name = %q, want the row's own label", first.Name)
	}
	if first.Token != "plain-seal-a" {
		t.Errorf("token = %q, want the row's unsealed secret", first.Token)
	}
	if first.SubmitLabel != "Отправить" {
		t.Errorf("submit label = %q, want the row's override", first.SubmitLabel)
	}
	if want := leadWebhookPathPrefix + nodeA.String(); first.Webhook != want {
		t.Errorf("webhook = %q, want %q", first.Webhook, want)
	}
	if len(first.Fields) != 3 || first.Fields[0].Key != "name" || !first.Fields[0].Required {
		t.Errorf("fields = %+v, want the main form's three inputs", first.Fields)
	}
	second := got.Forms[1]
	if second.SuccessText != "Спасибо!" || second.Token != "plain-seal-b" {
		t.Errorf("second form = %+v, want its own success text and token", second)
	}
	if len(second.Fields) != 1 || second.Fields[0].Type != "email" {
		t.Errorf("second form fields = %+v, want the row's single email input", second.Fields)
	}
}

func TestMainFormLabelFollowsTheLocale(t *testing.T) {
	if got := mainFormLabel("RU"); got != "Заявка" {
		t.Errorf("mainFormLabel(RU) = %q", got)
	}
	if got := mainFormLabel(""); got != "Lead form" {
		t.Errorf("mainFormLabel(empty) = %q", got)
	}
	if got := mainFormLabel("ru-RU"); got != "Заявка" {
		t.Errorf("mainFormLabel(ru-RU) = %q", got)
	}
}

// -------------------------------------------------------------------------
// ApplySiteKit
// -------------------------------------------------------------------------

func TestApplySiteKitWritesWorkspaceAndCommits(t *testing.T) {
	envs := kitEnvs(func(string) (string, int, error) { return kitJSON, 0, nil })
	// The kit wrote files, so the workspace commit that follows reports one.
	envs.responses["WORKSPACE_SHA"] = func(string) (string, int, error) {
		return "WORKSPACE_COMMITTED\nWORKSPACE_SHA=kit1234\nWORKSPACE_TS=" +
			strconv.FormatInt(time.Now().Unix(), 10), 0, nil
	}
	svc, site, minter := kitService(t, envs)

	res, err := svc.ApplySiteKit(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ApplySiteKit: %v", err)
	}
	if !res.Applied || res.Reason != "" {
		t.Fatalf("result = %+v, want applied with no reason", res)
	}
	if res.Files != 9 || res.Forms != 1 || res.SiteCollection != "wired" {
		t.Errorf("report = %+v, want the script's numbers carried out", res)
	}
	// installed is the script's read of the tree and the half an agent acts on, so
	// it travels out untouched.
	if !res.Installed {
		t.Errorf("report = %+v, want the script's installed flag carried out", res)
	}

	cmd, ok := execCarrying(envs, "node "+contentScriptsDir+"/kit.mjs")
	if !ok {
		t.Fatal("kit.mjs never ran in the workspace")
	}
	in := decodeKitPayload(t, cmd)
	if in.SiteName != "Landing" || in.APIOrigin != "https://app.example.com/console" {
		t.Errorf("payload = %+v, want the site's name and the instance origin", in)
	}
	// The workspace write is committed like every other product-side edit, or the
	// kit would vanish on the next clone. Stage 2 splits that into two execs: the
	// commit is local and must not depend on a remote, the mirror push is its own.
	commit, ok := execCarrying(envs, "kit: apply site kit")
	if !ok {
		t.Fatalf("the kit pass was never committed: %v", envs.snapshot())
	}
	if strings.Contains(commit, "git push") {
		t.Errorf("the commit must stand without a remote: %q", commit)
	}
	if _, ok := execCarrying(envs, "git push origin HEAD"); !ok {
		t.Errorf("nothing reached the mirror after the kit commit: %v", envs.snapshot())
	}
	if minter.mints != 1 {
		t.Errorf("mints = %d, want one credential for the kit push", minter.mints)
	}
}

// TestApplySiteKitCarriesTheFormsRows pins the other half of the coupling: the
// kit pass reads the site's form rows, so a destination write shows up in
// forms.json on the next apply and the legacy site columns stay out of it.
func TestApplySiteKitCarriesTheFormsRows(t *testing.T) {
	envs := kitEnvs(func(string) (string, int, error) { return kitJSON, 0, nil })
	svc, site, _ := kitService(t, envs)
	nodeID := uuid.New()
	sealed := "seal-a"
	if err := svc.repo.CreateSiteForm(context.Background(), &sitedom.SiteForm{
		ID:          uuid.New(),
		SiteID:      site.ID,
		Slug:        "callback",
		Name:        "Обратный звонок",
		Fields:      []sitedom.SiteFormField{{Key: "phone", Label: "Телефон", Type: sitedom.FormFieldTel, Required: true}},
		NodeID:      &nodeID,
		SealedToken: &sealed,
	}); err != nil {
		t.Fatalf("create form: %v", err)
	}

	if _, err := svc.ApplySiteKit(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("ApplySiteKit: %v", err)
	}
	cmd, ok := execCarrying(envs, "node "+contentScriptsDir+"/kit.mjs")
	if !ok {
		t.Fatal("kit.mjs never ran in the workspace")
	}
	in := decodeKitPayload(t, cmd)
	if len(in.Forms) != 1 {
		t.Fatalf("forms = %+v, want the site's one routed form", in.Forms)
	}
	f := in.Forms[0]
	if f.Slug != "callback" || f.Name != "Обратный звонок" {
		t.Errorf("form = %+v, want the row's own slug and label", f)
	}
	if want := leadWebhookPathPrefix + nodeID.String(); f.Webhook != want {
		t.Errorf("webhook = %q, want %q", f.Webhook, want)
	}
	if f.Token != sealed {
		t.Errorf("token = %q, want the row's secret (no encryptor = passthrough)", f.Token)
	}
	if len(f.Fields) != 1 || f.Fields[0].Key != "phone" || !f.Fields[0].Required || f.Fields[0].Type != "tel" {
		t.Errorf("fields = %+v, want the row's single required phone", f.Fields)
	}
}

// Stage 2 inverted this case's name along with its meaning: what a site
// without a repository skips is the mirror push, never the commit — the
// workspace keeps its own history either way.
func TestApplySiteKitCommitsWithoutARepository(t *testing.T) {
	envs := kitEnvs(func(string) (string, int, error) { return kitJSON, 0, nil })
	envs.responses["WORKSPACE_SHA"] = func(string) (string, int, error) {
		return "WORKSPACE_COMMITTED\nWORKSPACE_SHA=kit1234\nWORKSPACE_TS=" +
			strconv.FormatInt(time.Now().Unix(), 10), 0, nil
	}
	svc, site, minter := kitService(t, envs)
	site.RepositoryID = nil

	res, err := svc.ApplySiteKit(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ApplySiteKit: %v", err)
	}
	if !res.Applied {
		t.Fatalf("result = %+v, want applied — a site without a repository still gets its chrome", res)
	}
	if _, ok := execCarrying(envs, "kit: apply site kit"); !ok {
		t.Errorf("the kit was never committed: %v", envs.snapshot())
	}
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "git push") {
			t.Errorf("a site with no mirror pushed anyway: %q", script)
		}
	}
	if minter.mints != 0 {
		t.Errorf("mints = %d, want no credential for a site that cannot push", minter.mints)
	}
}

func TestApplySiteKitPostures(t *testing.T) {
	t.Run("not ready", func(t *testing.T) {
		envs := kitEnvs(func(string) (string, int, error) { return kitJSON, 0, nil })
		svc, site, _ := kitService(t, envs)
		site.Status = sitedom.StatusCreating

		res, err := svc.ApplySiteKit(context.Background(), site.ProjectID, site.ID)
		if err != nil {
			t.Fatalf("ApplySiteKit: %v", err)
		}
		if res.Applied || res.Reason != sitedom.ReasonKitNotReady {
			t.Errorf("result = %+v, want reason %q", res, sitedom.ReasonKitNotReady)
		}
		if _, ok := execCarrying(envs, "node "+contentScriptsDir+"/kit.mjs"); ok {
			t.Error("a provisioning site must not be exec'd — the provisioner writes its kit")
		}
	})

	t.Run("no workspace", func(t *testing.T) {
		repo := newFakeSiteRepo()
		site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Name: "Landing", Slug: "landing", Status: sitedom.StatusReady}
		repo.sites[site.ID] = site
		// A service built without WithContent has no environment access at all.
		svc := New(repo, nil)

		res, err := svc.ApplySiteKit(context.Background(), site.ProjectID, site.ID)
		if err != nil {
			t.Fatalf("ApplySiteKit: %v", err)
		}
		if res.Applied || res.Reason != sitedom.ReasonKitNoWorkspace {
			t.Errorf("result = %+v, want reason %q", res, sitedom.ReasonKitNoWorkspace)
		}
	})

	t.Run("workspace failure is a reason, not an error", func(t *testing.T) {
		envs := kitEnvs(func(string) (string, int, error) {
			return "", 1, errors.New("exec failed")
		})
		svc, site, _ := kitService(t, envs)

		res, err := svc.ApplySiteKit(context.Background(), site.ProjectID, site.ID)
		if err != nil {
			t.Fatalf("ApplySiteKit: %v", err)
		}
		if res.Applied || res.Reason != sitedom.ReasonKitWorkspace {
			t.Errorf("result = %+v, want reason %q", res, sitedom.ReasonKitWorkspace)
		}
		if res.Detail == "" {
			t.Error("detail empty — the panel has nothing to show for the failed pass")
		}
		// Nothing was written, so nothing may be committed.
		if _, ok := execCarrying(envs, "kit: apply site kit"); ok {
			t.Error("a failed kit pass must not commit")
		}
	})

	t.Run("malformed report is a workspace failure", func(t *testing.T) {
		envs := kitEnvs(func(string) (string, int, error) { return "not json", 0, nil })
		svc, site, _ := kitService(t, envs)

		res, err := svc.ApplySiteKit(context.Background(), site.ProjectID, site.ID)
		if err != nil {
			t.Fatalf("ApplySiteKit: %v", err)
		}
		if res.Reason != sitedom.ReasonKitWorkspace {
			t.Errorf("reason = %q, want %q", res.Reason, sitedom.ReasonKitWorkspace)
		}
	})
}

// TestSetSiteBrandingAlsoAppliesTheKit pins the coupling the branding panel
// relies on: saving the identity refreshes the chrome that reads it, in one call.
func TestSetSiteBrandingAlsoAppliesTheKit(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) {
		return `{"ok":true,"css":"written","theme":"written","favicon":"kept","patched":0}`, 0, nil
	})
	svc, _, _, site := brandingSite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID
	svc = svc.WithContent(envs, &fakeMinter{}, &fakeRepoFinder{repo: &gitdom.Repository{
		ID: repoID, ProjectID: site.ProjectID, CloneURL: "https://git.example/acme/landing",
	}})

	if _, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteBrandingInput{Branding: sitedom.SiteBranding{Brand: "#0055ff"}}); err != nil {
		t.Fatalf("SetSiteBranding: %v", err)
	}
	for _, needle := range []string{
		"node " + contentScriptsDir + "/brand.mjs",
		"node " + contentScriptsDir + "/kit.mjs",
		"branding: apply site branding and kit",
	} {
		if _, ok := execCarrying(envs, needle); !ok {
			t.Errorf("branding save did not run %q", needle)
		}
	}
}
