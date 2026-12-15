package sitesvc

// Multilingual sites (growth-plan slice L, decision 15) — the language half of
// the Site service. Two halves, deliberately separable:
//
//   - the product's state: the site row's locale set (migration 000140), which
//     is what the CMS renders its language picker from and what a new entry
//     defaults to;
//   - the workspace's files: Astro's own i18n routing in astro.config plus an
//     optional locale field in every content collection schema, written by
//     languages.mjs inside the environment — the same posture every other
//     content step takes, the API never touches the workspace directly.
//
// The row is always written; the files only when there is a workspace to write
// to. A site that is still provisioning gets the identical pass from the
// provisioner before its initial commit, so a language choice is deferred,
// never lost — and the answer says which of the two happened.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// localeTagPattern accepts the language tags a site can serve: a two- or
// three-letter language with optional script/region subtags ("en", "pt-BR",
// "zh-Hans-CN"). The tags become URL segments (/<locale>/) and directory names,
// so nothing looser is allowed through.
var localeTagPattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)

const (
	// maxLocaleTagLen is BCP 47's own length limit; anything longer is a typo
	// rather than a language.
	maxLocaleTagLen = 35
	// localeSchemaDescription is the help line the injected field carries — the
	// editor renders it under the picker.
	localeSchemaDescription = "Which language this entry is written in."
	// languageDetailCap bounds the workspace failure the panel can show.
	languageDetailCap = 200
)

// normalizeSiteLocales validates and canonicalises a language set: tags are
// trimmed, repeats (compared case-insensitively) dropped, the default resolved
// to the set's own spelling and moved to the front — Astro serves the first
// locale without a URL prefix and the editor defaults a new entry to the first
// value its picker offers, so the order IS the default.
func normalizeSiteLocales(in sitedom.SetSiteLanguagesInput) ([]string, string, error) {
	locales := make([]string, 0, len(in.Locales))
	seen := make(map[string]bool, len(in.Locales))
	for _, raw := range in.Locales {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if len(tag) > maxLocaleTagLen || !localeTagPattern.MatchString(tag) {
			return nil, "", fmt.Errorf("%w: %q is not a language tag", sitedom.ErrSiteLanguagesInvalid, tag)
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		if len(locales) >= sitedom.MaxSiteLocales {
			return nil, "", fmt.Errorf("%w: more than %d languages", sitedom.ErrSiteLanguagesInvalid, sitedom.MaxSiteLocales)
		}
		seen[key] = true
		locales = append(locales, tag)
	}
	if len(locales) == 0 {
		if strings.TrimSpace(in.DefaultLocale) != "" {
			return nil, "", fmt.Errorf("%w: a single-language site declares no default language", sitedom.ErrSiteLanguagesInvalid)
		}
		return nil, "", nil
	}
	def := strings.TrimSpace(in.DefaultLocale)
	if def == "" {
		def = locales[0]
	}
	matched := ""
	for _, l := range locales {
		if strings.EqualFold(l, def) {
			matched = l
			break
		}
	}
	if matched == "" {
		return nil, "", fmt.Errorf("%w: %q is not one of the site's languages", sitedom.ErrSiteLanguagesInvalid, def)
	}
	ordered := make([]string, 0, len(locales))
	ordered = append(ordered, matched)
	for _, l := range locales {
		if l != matched {
			ordered = append(ordered, l)
		}
	}
	return ordered, matched, nil
}

// SetSiteLanguages stores the site's language set and carries it into its
// workspace. The row is written first and always: a workspace that cannot be
// reached costs the file half, never the user's choice.
func (s *Service) SetSiteLanguages(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteLanguagesInput) (*sitedom.SetSiteLanguagesResult, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	locales, def, err := normalizeSiteLocales(in)
	if err != nil {
		return nil, err
	}
	site.Locales = locales
	site.DefaultLocale = def
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		return nil, err
	}
	res := &sitedom.SetSiteLanguagesResult{Site: site}
	switch {
	case site.Status != sitedom.StatusReady:
		// Nothing to write yet — the provisioner applies the same pass to the
		// workspace it is about to scaffold.
		res.Reason = sitedom.ReasonLanguagesNotReady
	case s.contentEnv == nil || site.EnvironmentID == nil:
		res.Reason = sitedom.ReasonLanguagesNoWorkspace
	default:
		if applyErr := s.applySiteLanguages(ctx, projectID, siteID, site); applyErr != nil {
			res.Reason = sitedom.ReasonLanguagesWorkspace
			res.Detail = capLanguageDetail(applyErr.Error())
		} else {
			res.Applied = true
		}
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return res, nil
}

// applySiteLanguages writes the language set into the site's workspace: the
// i18n config and the schema field through languages.mjs, then the refreshed
// schema cache, then — when a repository is linked — an auto-commit, so the
// config lives in the history the site builds and deploys from.
func (s *Service) applySiteLanguages(ctx context.Context, projectID, siteID uuid.UUID, site *sitedom.Site) error {
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return err
	}
	dir := siteProjectDirRoot + "/" + site.Slug
	// A starter that ships no content config has no schema to declare the
	// field in, and the dump is what bootstraps one — refreshing an empty
	// cache first gives the patch a real file to write into.
	if _, cacheErr := s.repo.GetContentSchema(ctx, siteID); cacheErr != nil {
		if _, refreshErr := s.RefreshContentSchemas(ctx, projectID, siteID); refreshErr != nil {
			return refreshErr
		}
	}
	if _, err := runLanguagesScript(ctx, s.contentEnv, site, env, dir); err != nil {
		return err
	}
	// Best effort: the cache should carry the picker for the next paint, and a
	// failed dump never undoes what the workspace now holds.
	_, _ = s.RefreshContentSchemas(ctx, projectID, siteID)
	if site.RepositoryID != nil {
		if _, err := s.autoCommitContent(ctx, site, env, dir, "languages: configure site i18n"); err != nil {
			return err
		}
	}
	return nil
}

// languagesReport is languages.mjs's answer: what each of the two writes did to
// the workspace's files.
type languagesReport struct {
	OK      bool   `json:"ok"`
	Astro   string `json:"astro"`
	Content string `json:"content"`
	Patched int    `json:"patched"`
	Locales int    `json:"locales"`
}

// runLanguagesScript executes the language pass inside the site's environment.
// Package-level rather than a Service method because provisioning runs it too:
// a site's i18n config is written the same way whichever path got there first.
func runLanguagesScript(ctx context.Context, envs siteEnvironmentAccess, site *sitedom.Site, env *environmentdom.Environment, dir string) (*languagesReport, error) {
	locales, err := json.Marshal(site.Locales)
	if err != nil {
		return nil, fmt.Errorf("%w: encode locales: %v", sitedom.ErrContentExecFailed, err)
	}
	out, exitCode, err := envs.ExecInEnvironment(ctx, site.ProjectID, env.ID,
		[]string{"bash", "-lc", contentScriptLaunch(dir, "languages.mjs", string(locales), site.DefaultLocale)})
	if err != nil {
		return nil, fmt.Errorf("%w: run languages: %v", sitedom.ErrContentExecFailed, err)
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: languages failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var report languagesReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &report); err != nil {
		return nil, fmt.Errorf("%w: malformed languages output: %v", sitedom.ErrContentExecFailed, err)
	}
	return &report, nil
}

// -------------------------------------------------------------------------
// The CMS language picker
// -------------------------------------------------------------------------

// injectLocaleSchemas gives every dumped collection schema a locale picker: the
// field is declared as a string enum over the site's languages, which the
// schema-driven editor renders as a select. It runs on the dump rather than
// only on the workspace's file, because the set of languages is product state —
// a site whose files could not be reached still has to say which language an
// entry is written in. A single-language site gets nothing: its collections keep
// exactly what they declare.
func injectLocaleSchemas(collections []sitedom.ContentCollection, locales []string) {
	if len(locales) < 2 {
		return
	}
	for i := range collections {
		injectLocaleSchema(&collections[i], locales)
	}
}

// injectLocaleSchema rewrites one collection's JSON-Schema in place. An
// existing locale property keeps its position and gains the enum (a collection
// that declares the field itself wins on everything but the choices); a new one
// is placed first, since the language is picked before the content is written.
func injectLocaleSchema(c *sitedom.ContentCollection, locales []string) {
	var schema jsonObject
	if err := json.Unmarshal(bytes.TrimSpace(c.Schema), &schema); err != nil {
		return
	}
	props := jsonObject{}
	if raw, ok := schema.get("properties"); ok {
		if err := json.Unmarshal(raw, &props); err != nil {
			return
		}
	}
	existing, hasField := props.get("locale")
	field, err := localeFieldSchema(existing, locales)
	if err != nil {
		return
	}
	if hasField {
		props.set("locale", field)
	} else {
		props.prepend("locale", field)
	}
	propsRaw, err := json.Marshal(props)
	if err != nil {
		return
	}
	schema.set("properties", propsRaw)
	if _, ok := schema.get("type"); !ok {
		schema.set("type", json.RawMessage(`"object"`))
	}
	out, err := json.Marshal(schema)
	if err != nil {
		return
	}
	c.Schema = out
}

// localeFieldSchema is the locale property's JSON-Schema: the site's languages
// as an enum over a string, keeping whatever the collection declared (its
// description, a default) beside them.
func localeFieldSchema(existing json.RawMessage, locales []string) (json.RawMessage, error) {
	field := jsonObject{}
	if len(bytes.TrimSpace(existing)) > 0 {
		if err := json.Unmarshal(existing, &field); err != nil {
			field = jsonObject{}
		}
	}
	enumRaw, err := json.Marshal(locales)
	if err != nil {
		return nil, err
	}
	field.set("type", json.RawMessage(`"string"`))
	field.set("enum", enumRaw)
	if _, ok := field.get("description"); !ok {
		desc, err := json.Marshal(localeSchemaDescription)
		if err != nil {
			return nil, err
		}
		field.set("description", desc)
	}
	return json.Marshal(field)
}

// jsonObject is a JSON object that keeps its properties in the order they were
// written. The editor renders a form in the schema's own order, so a dumped
// schema cannot travel through a Go map and come back alphabetised.
type jsonObject struct {
	keys   []string
	values map[string]json.RawMessage
}

// UnmarshalJSON reads an object property by property, keeping every value's raw
// bytes — an untouched property is written back exactly as it arrived.
func (o *jsonObject) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("expected a JSON object")
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("expected a property name")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		o.set(key, raw)
	}
	_, err = dec.Token()
	return err
}

// MarshalJSON writes the properties back in their stored order.
func (o jsonObject) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		b.Write(name)
		b.WriteByte(':')
		b.Write(o.values[key])
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// set replaces a property, keeping its position, or appends a new one.
func (o *jsonObject) set(key string, raw json.RawMessage) {
	if o.values == nil {
		o.values = make(map[string]json.RawMessage)
	}
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = raw
}

// prepend inserts a property ahead of every other one.
func (o *jsonObject) prepend(key string, raw json.RawMessage) {
	if _, ok := o.values[key]; ok {
		o.set(key, raw)
		return
	}
	if o.values == nil {
		o.values = make(map[string]json.RawMessage)
	}
	o.keys = append([]string{key}, o.keys...)
	o.values[key] = raw
}

// get returns a property's raw bytes.
func (o jsonObject) get(key string) (json.RawMessage, bool) {
	raw, ok := o.values[key]
	return raw, ok
}

// capLanguageDetail keeps a workspace failure's message to the size the
// languages panel has room for, on rune boundaries.
func capLanguageDetail(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= languageDetailCap {
		return s
	}
	return string(r[:languageDetailCap])
}
