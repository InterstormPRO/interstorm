package sitesvc

// The branding panel's service half (migration 000144): the color set and the
// theme switch persist on the row first and reach the workspace through
// brand.mjs; the favicon's canonical bytes live in object storage under the
// site's own prefix. The tests mirror the language pass's — fakeContentEnvs
// answers the script execs, an in-memory siteObjectStore carries the bytes.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// -------------------------------------------------------------------------
// Fakes
// -------------------------------------------------------------------------

// fakeSiteStore is the in-memory object store: the site's favicon and AI
// documents keep their bytes here, and the map is the assertion surface — what
// a key holds, and whether a delete actually dropped it.
type fakeSiteStore struct {
	objs map[string]fakeStoredObj
}

type fakeStoredObj struct {
	contentType string
	data        []byte
}

func newFakeSiteStore() *fakeSiteStore {
	return &fakeSiteStore{objs: map[string]fakeStoredObj{}}
}

func (f *fakeSiteStore) PutObject(_ context.Context, _, key, contentType string, data []byte) error {
	f.objs[key] = fakeStoredObj{contentType: contentType, data: data}
	return nil
}

func (f *fakeSiteStore) GetObject(_ context.Context, _, key string, _ int64) ([]byte, error) {
	o, ok := f.objs[key]
	if !ok {
		return nil, errors.New("fake store: object missing")
	}
	return o.data, nil
}

func (f *fakeSiteStore) DeleteObject(_ context.Context, _, key string) error {
	delete(f.objs, key)
	return nil
}

// fakeImportHTTP answers the favicon download's outbound request — the same
// seam the import's tests use (importHTTP), here a fixed response.
type fakeImportHTTP struct {
	status int
	header http.Header
	body   string
}

func (f *fakeImportHTTP) Do(*http.Request) (*http.Response, error) {
	h := f.header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{
		StatusCode: f.status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(f.body)),
	}, nil
}

// kitAnswer reports a successful kit pass, so the branding tests stay about
// branding: saving the identity re-applies the kit in the same call and an
// unanswered exec would fail that pass.
func kitAnswer(string) (string, int, error) {
	return kitJSON, 0, nil
}

// brandingEnvs answers the two execs the branding pass makes: brand.mjs, whose
// report the test asserts on, and the kit pass that follows it.
func brandingEnvs(answer func(script string) (string, int, error)) *fakeContentEnvs {
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"node " + contentScriptsDir + "/brand.mjs": answer,
			"node " + contentScriptsDir + "/kit.mjs":   kitAnswer,
		},
	}
}

// brandingSite wires a ready site with a running environment, the content env
// and the object store together.
func brandingSite(t *testing.T, envs siteEnvironmentAccess) (*Service, *fakeSiteRepo, *fakeSiteStore, *sitedom.Site) {
	t.Helper()
	svc, repo, site := contentReadySite(t, envs)
	store := newFakeSiteStore()
	svc = svc.WithSiteFiles(store, "site-files")
	return svc, repo, store, site
}

// decodeBrandingPayload pulls brand.mjs's base64 argv argument back out of the
// launch command, so a test can see the exact set the script was handed.
func decodeBrandingPayload(t *testing.T, exec string) brandingScriptInput {
	t.Helper()
	const marker = "node " + contentScriptsDir + "/brand.mjs "
	i := strings.LastIndex(exec, marker)
	if i < 0 {
		t.Fatalf("no brand.mjs launch in exec: %s", exec)
	}
	raw := exec[i+len(marker):]
	if end := strings.IndexAny(raw, " \n"); end >= 0 {
		raw = raw[:end]
	}
	// shellQuote wraps the argument in single quotes.
	raw = strings.Trim(raw, "'")
	payload, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("brand.mjs argument is not base64: %v", err)
	}
	var in brandingScriptInput
	if err := json.Unmarshal(payload, &in); err != nil {
		t.Fatalf("branding payload: %v", err)
	}
	return in
}

// -------------------------------------------------------------------------
// normalizeBranding / hexOrEmpty
// -------------------------------------------------------------------------

func TestNormalizeBrandingLowercasesAndRefusesNonHex(t *testing.T) {
	got, err := normalizeBranding(sitedom.SetSiteBrandingInput{Branding: sitedom.SiteBranding{
		Background: " #FFFFFF ", Surface: "#1a1a1a", Text: "", Brand: "#FF0000AA",
	}})
	if err != nil {
		t.Fatalf("normalizeBranding: %v", err)
	}
	want := sitedom.SiteBranding{Background: "#ffffff", Surface: "#1a1a1a", Brand: "#ff0000aa"}
	// SiteBranding carries the font set (a slice inside), so it no longer
	// compares with ==; the shapes are compared element-wise instead.
	if !reflect.DeepEqual(got, want) {
		t.Errorf("normalized = %+v, want %+v", got, want)
	}

	_, err = normalizeBranding(sitedom.SetSiteBrandingInput{Branding: sitedom.SiteBranding{Text: "red"}})
	if !errors.Is(err, sitedom.ErrSiteBrandingInvalid) {
		t.Errorf("named color err = %v, want ErrSiteBrandingInvalid", err)
	}
	if v := hexOrEmpty("RGB(1, 2, 3)"); v != "" {
		t.Errorf("hexOrEmpty(%q) = %q, want empty", "RGB(1, 2, 3)", v)
	}
	if v := hexOrEmpty("#ABCDEF"); v != "#abcdef" {
		t.Errorf("hexOrEmpty(#ABCDEF) = %q, want #abcdef", v)
	}
}

// -------------------------------------------------------------------------
// SetSiteBranding
// -------------------------------------------------------------------------

func TestSetSiteBrandingAppliesToWorkspace(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) {
		return `{"ok":true,"css":"written","theme":"written","favicon":"kept","patched":3}`, 0, nil
	})
	svc, _, _, site := brandingSite(t, envs)

	res, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteBrandingInput{
			Branding:      sitedom.SiteBranding{Background: "#FFFFFF", Brand: "#0055ff"},
			ThemesEnabled: true,
		})
	if err != nil {
		t.Fatalf("SetSiteBranding: %v", err)
	}
	if !res.Applied || res.Reason != "" {
		t.Fatalf("result = %+v, want applied with no reason", res)
	}
	if site.Branding.Background != "#ffffff" || site.Branding.Brand != "#0055ff" || !site.ThemesEnabled {
		t.Errorf("row = %+v / themes=%v, want the normalized set persisted", site.Branding, site.ThemesEnabled)
	}
	var ran bool
	for _, cmd := range envs.snapshot() {
		if !strings.Contains(cmd, "node "+contentScriptsDir+"/brand.mjs") {
			continue
		}
		ran = true
		in := decodeBrandingPayload(t, cmd)
		if in.Branding.Background != "#ffffff" || !in.Themes {
			t.Errorf("script payload = %+v, want the site's set", in)
		}
		if in.Favicon != nil {
			t.Errorf("favicon ext = %v, want nil for a site without one", *in.Favicon)
		}
	}
	if !ran {
		t.Fatal("brand.mjs never ran in the workspace")
	}
}

func TestSetSiteBrandingWorkspaceFailureKeepsTheRow(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) {
		return "boom: stylesheet not found", 1, nil
	})
	svc, _, _, site := brandingSite(t, envs)

	res, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteBrandingInput{Branding: sitedom.SiteBranding{Text: "#111111"}})
	if err != nil {
		t.Fatalf("SetSiteBranding: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonBrandingWorkspace {
		t.Fatalf("result = %+v, want workspace-failed", res)
	}
	if !strings.Contains(res.Detail, "boom") {
		t.Errorf("detail = %q, want the script's own failure", res.Detail)
	}
	if site.Branding.Text != "#111111" {
		t.Errorf("row text = %q, want the user's choice kept", site.Branding.Text)
	}
}

func TestSetSiteBrandingDefersToProvisioning(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, repo, _, site := brandingSite(t, envs)
	site.Status = sitedom.StatusCreating

	res, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteBrandingInput{Branding: sitedom.SiteBranding{Brand: "#ff0000"}, ThemesEnabled: true})
	if err != nil {
		t.Fatalf("SetSiteBranding: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonBrandingNotReady {
		t.Fatalf("result = %+v, want not-ready", res)
	}
	if repo.sites[site.ID].Branding.Brand != "#ff0000" || !repo.sites[site.ID].ThemesEnabled {
		t.Errorf("stored set = %+v, want the choice persisted", repo.sites[site.ID].Branding)
	}
	if len(envs.snapshot()) != 0 {
		t.Error("a provisioning site must not be touched in the workspace")
	}
}

func TestSetSiteBrandingWithoutWorkspaceAccess(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Status: sitedom.StatusReady}
	repo.sites[site.ID] = site
	svc := New(repo, nil)

	res, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteBrandingInput{Branding: sitedom.SiteBranding{Text: "#222222"}})
	if err != nil {
		t.Fatalf("SetSiteBranding: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonBrandingNoWorkspace {
		t.Fatalf("result = %+v, want no-workspace", res)
	}
}

func TestSetSiteBrandingRejectsBadColor(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, _, site := brandingSite(t, envs)

	_, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteBrandingInput{Branding: sitedom.SiteBranding{Background: "rgb(1,2,3)"}})
	if !errors.Is(err, sitedom.ErrSiteBrandingInvalid) {
		t.Fatalf("err = %v, want ErrSiteBrandingInvalid", err)
	}
	if site.Branding.Background != "" {
		t.Errorf("row background = %q, want untouched on a rejected set", site.Branding.Background)
	}
}

// -------------------------------------------------------------------------
// The favicon's canonical bytes
// -------------------------------------------------------------------------

const pngBytes = "\x89PNG\r\n\x1a\nfake"

func TestSetSiteFaviconStoresAndApplies(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) {
		return `{"ok":true,"css":"written","theme":"none","favicon":"written","patched":2}`, 0, nil
	})
	svc, _, store, site := brandingSite(t, envs)

	res, err := svc.SetSiteFavicon(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteFaviconInput{
		Name:       "icon.svg",
		ContentB64: base64.StdEncoding.EncodeToString([]byte("<svg></svg>")),
	})
	if err != nil {
		t.Fatalf("SetSiteFavicon: %v", err)
	}
	if !res.Applied || res.Reason != "" || res.Detail != "" {
		t.Errorf("result = %+v, want applied with no reason", res)
	}
	got := res.Site
	if got.FaviconKey == nil || !strings.HasPrefix(*got.FaviconKey, "sites/"+site.ID.String()+"/favicon/") {
		t.Fatalf("favicon key = %v, want the site's own prefix", got.FaviconKey)
	}
	if !strings.HasSuffix(*got.FaviconKey, ".svg") {
		t.Errorf("favicon key = %q, want the whitelisted extension", *got.FaviconKey)
	}
	if got.FaviconName != "icon.svg" || got.FaviconMime != "image/svg+xml" {
		t.Errorf("row = %q / %q, want the upload's shape", got.FaviconName, got.FaviconMime)
	}
	obj, ok := store.objs[*got.FaviconKey]
	if !ok || string(obj.data) != "<svg></svg>" {
		t.Fatalf("stored object = %+v, want the bytes", obj)
	}
	// The workspace pass follows with the favicon staged for brand.mjs.
	var staged bool
	for _, c := range envs.copySnapshot() {
		if _, ok := c.files[siteFaviconStagingName]; ok {
			staged = true
		}
	}
	if !staged {
		t.Error("the favicon was never staged into the workspace")
	}
	var ext string
	for _, cmd := range envs.snapshot() {
		if !strings.Contains(cmd, "node "+contentScriptsDir+"/brand.mjs") {
			continue
		}
		ext = *decodeBrandingPayload(t, cmd).Favicon
	}
	if ext != ".svg" {
		t.Errorf("script favicon ext = %q, want .svg", ext)
	}
}

func TestSetSiteFaviconReplacesAndDropsTheOldObject(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) {
		return `{"ok":true}`, 0, nil
	})
	svc, _, store, site := brandingSite(t, envs)

	if _, err := svc.SetSiteFavicon(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteFaviconInput{
		Name: "old.png", ContentB64: base64.StdEncoding.EncodeToString([]byte(pngBytes)),
	}); err != nil {
		t.Fatalf("first upload: %v", err)
	}
	// The fake repo hands out the same site pointer the service mutates, so
	// the key is snapshotted here — the real repository stores copies.
	oldKey := *site.FaviconKey
	second, err := svc.SetSiteFavicon(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteFaviconInput{
		Name: "new.png", ContentB64: base64.StdEncoding.EncodeToString([]byte("newbytes")),
	})
	if err != nil {
		t.Fatalf("second upload: %v", err)
	}
	if _, ok := store.objs[oldKey]; ok {
		t.Error("the replaced favicon's object survived")
	}
	if _, ok := store.objs[*second.Site.FaviconKey]; !ok {
		t.Error("the new favicon's object is missing")
	}
}

func TestSetSiteFaviconWorkspaceFailureKeepsTheRow(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) {
		return "boom: brand pass failed", 1, nil
	})
	svc, _, store, site := brandingSite(t, envs)

	res, err := svc.SetSiteFavicon(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteFaviconInput{
		Name: "icon.png", ContentB64: base64.StdEncoding.EncodeToString([]byte(pngBytes)),
	})
	if err != nil {
		t.Fatalf("SetSiteFavicon: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonBrandingWorkspace {
		t.Fatalf("result = %+v, want workspace-failed", res)
	}
	if !strings.Contains(res.Detail, "boom") {
		t.Errorf("detail = %q, want the script's own failure", res.Detail)
	}
	if res.Site.FaviconKey == nil || len(store.objs) != 1 {
		t.Error("the row and object store must keep the uploaded favicon")
	}
}

func TestSetSiteFaviconDefersToProvisioning(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, _, site := brandingSite(t, envs)
	site.Status = sitedom.StatusCreating

	res, err := svc.SetSiteFavicon(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteFaviconInput{
		Name: "icon.png", ContentB64: base64.StdEncoding.EncodeToString([]byte(pngBytes)),
	})
	if err != nil {
		t.Fatalf("SetSiteFavicon: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonBrandingNotReady {
		t.Fatalf("result = %+v, want not-ready", res)
	}
	if len(envs.snapshot()) != 0 {
		t.Error("a provisioning site must not be touched in the workspace")
	}
}

func TestSetSiteFaviconRejectsBadInput(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)

	cases := []struct {
		name string
		in   sitedom.SetSiteFaviconInput
		want error
	}{
		{"not an icon", sitedom.SetSiteFaviconInput{Name: "logo.txt", ContentB64: base64.StdEncoding.EncodeToString([]byte("hi"))}, sitedom.ErrSiteFaviconInvalid},
		{"traversal", sitedom.SetSiteFaviconInput{Name: "../icon.png", ContentB64: base64.StdEncoding.EncodeToString([]byte(pngBytes))}, sitedom.ErrSiteFaviconInvalid},
		{"not base64", sitedom.SetSiteFaviconInput{Name: "icon.png", ContentB64: "!!!not b64!!!"}, sitedom.ErrSiteFaviconInvalid},
		{"empty content", sitedom.SetSiteFaviconInput{Name: "icon.png", ContentB64: ""}, sitedom.ErrSiteFaviconInvalid},
		{"oversized", sitedom.SetSiteFaviconInput{Name: "icon.png", ContentB64: base64.StdEncoding.EncodeToString(make([]byte, maxSiteFaviconBytes+1))}, sitedom.ErrSiteFaviconTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.SetSiteFavicon(context.Background(), site.ProjectID, site.ID, tc.in)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if len(store.objs) != 0 {
		t.Errorf("rejected uploads stored %d object(s)", len(store.objs))
	}
}

func TestSetSiteFaviconWithoutStore(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, site := contentReadySite(t, envs)

	_, err := svc.SetSiteFavicon(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteFaviconInput{
		Name: "icon.png", ContentB64: base64.StdEncoding.EncodeToString([]byte(pngBytes)),
	})
	if !errors.Is(err, sitedom.ErrSiteStorageUnavailable) {
		t.Fatalf("err = %v, want ErrSiteStorageUnavailable", err)
	}
}

func TestSiteFaviconRoundtrip(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{"ok":true}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)

	_, err := svc.SetSiteFavicon(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteFaviconInput{
		Name: "icon.png", ContentB64: base64.StdEncoding.EncodeToString([]byte(pngBytes)),
	})
	if err != nil {
		t.Fatalf("SetSiteFavicon: %v", err)
	}
	content, err := svc.GetSiteFavicon(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetSiteFavicon: %v", err)
	}
	if string(content.Bytes) != pngBytes || content.MIME != "image/png" {
		t.Errorf("content = %q / %q, want the stored bytes and png", content.Bytes, content.MIME)
	}
	cleared, err := svc.ClearSiteFavicon(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ClearSiteFavicon: %v", err)
	}
	if !cleared.Applied || cleared.Reason != "" {
		t.Errorf("clear result = %+v, want applied with no reason", cleared)
	}
	if site.FaviconKey != nil || site.FaviconName != "" || site.FaviconMime != "" {
		t.Errorf("row = %v / %q / %q, want cleared", site.FaviconKey, site.FaviconName, site.FaviconMime)
	}
	if len(store.objs) != 0 {
		t.Errorf("%d object(s) survived the clear", len(store.objs))
	}
	if _, err := svc.GetSiteFavicon(context.Background(), site.ProjectID, site.ID); !errors.Is(err, sitedom.ErrSiteFaviconNotFound) {
		t.Errorf("get after clear err = %v, want ErrSiteFaviconNotFound", err)
	}
	if _, err := svc.ClearSiteFavicon(context.Background(), site.ProjectID, site.ID); !errors.Is(err, sitedom.ErrSiteFaviconNotFound) {
		t.Errorf("clear without a favicon err = %v, want ErrSiteFaviconNotFound", err)
	}
}

// -------------------------------------------------------------------------
// The favicon download
// -------------------------------------------------------------------------

func TestSetSiteFaviconFromURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(pngBytes))
	}))
	defer srv.Close()

	envs := brandingEnvs(func(string) (string, int, error) { return `{"ok":true}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)
	svc = svc.WithImportHTTP(&fakeImportHTTP{status: 200, body: pngBytes})

	res, err := svc.SetSiteFaviconFromURL(context.Background(), site.ProjectID, site.ID, srv.URL+"/favicon.png")
	if err != nil {
		t.Fatalf("SetSiteFaviconFromURL: %v", err)
	}
	got := res.Site
	if got.FaviconName != "favicon.png" || got.FaviconMime != "image/png" {
		t.Errorf("row = %q / %q, want favicon.png / image/png", got.FaviconName, got.FaviconMime)
	}
	if len(store.objs) != 1 {
		t.Errorf("%d object(s) stored, want exactly one", len(store.objs))
	}
}

func TestSetSiteFaviconFromURLRefusesNonIcon(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, site := contentReadySite(t, envs)

	// A page, not an icon: neither the path nor the content type says favicon.
	svc = svc.WithImportHTTP(&fakeImportHTTP{status: 200, header: http.Header{"Content-Type": []string{"text/html"}}, body: "<html></html>"})
	if _, err := svc.SetSiteFaviconFromURL(context.Background(), site.ProjectID, site.ID, "https://example.com/page"); !errors.Is(err, sitedom.ErrSiteFaviconInvalid) {
		t.Errorf("page err = %v, want ErrSiteFaviconInvalid", err)
	}
	// A failing source is refused the same way.
	svc = svc.WithImportHTTP(&fakeImportHTTP{status: 404})
	if _, err := svc.SetSiteFaviconFromURL(context.Background(), site.ProjectID, site.ID, "https://example.com/favicon.png"); !errors.Is(err, sitedom.ErrSiteFaviconInvalid) {
		t.Errorf("404 err = %v, want ErrSiteFaviconInvalid", err)
	}
	// A scheme the product never fetches never reaches the network.
	if _, err := svc.SetSiteFaviconFromURL(context.Background(), site.ProjectID, site.ID, "file:///etc/passwd"); err == nil {
		t.Error("file:// URL was accepted")
	}
}

// -------------------------------------------------------------------------
// The proposal
// -------------------------------------------------------------------------

func TestProposeSiteBranding(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"node " + contentScriptsDir + "/render.mjs": func(string) (string, int, error) {
				return `{"ok":true,"colors":{"background":"#FFFFFF","surface":"#f5f5f5","text":"rgb(1,2,3)","brand":"#0055FF","brand_secondary":""},"faviconUrls":["https://example.com/favicon.ico"]}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)

	prop, err := svc.ProposeSiteBranding(context.Background(), site.ProjectID, site.ID, "https://example.com/landing")
	if err != nil {
		t.Fatalf("ProposeSiteBranding: %v", err)
	}
	want := sitedom.SiteBranding{Background: "#ffffff", Surface: "#f5f5f5", Brand: "#0055ff"}
	if !reflect.DeepEqual(prop.Colors, want) {
		t.Errorf("colors = %+v, want %+v (rgb() and empties dropped)", prop.Colors, want)
	}
	if len(prop.FaviconURLs) != 1 || prop.FaviconURLs[0] != "https://example.com/favicon.ico" {
		t.Errorf("favicon urls = %v, want the probe's candidate", prop.FaviconURLs)
	}
	if prop.SourceURL != "https://example.com" {
		t.Errorf("source = %q, want the origin", prop.SourceURL)
	}
}

func TestProposeSiteBrandingMalformedProbe(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"node " + contentScriptsDir + "/render.mjs": func(string) (string, int, error) {
				return "not json", 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)

	_, err := svc.ProposeSiteBranding(context.Background(), site.ProjectID, site.ID, "https://example.com")
	if !errors.Is(err, sitedom.ErrContentExecFailed) {
		t.Fatalf("err = %v, want ErrContentExecFailed", err)
	}
}
