package sitesvc

// The import pass (growth-plan slice L, decision 13): fetch each selected page
// of the source site, turn it into content blocks, land its pictures in the
// site's image library and write one editable entry per page into a content
// collection. What travels is the page's texts, pictures and structure — never
// its markup: the starter's look is what the user picked, and cloning another
// site's design is the thing that was rejected.
//
// Everything the pass learns about a page degrades locally: a page that cannot
// be read is reported in the ledger's per-page report and the pass continues,
// because losing one page of a forty-page import must not lose the other
// thirty-nine. Only "the workspace itself refused" ends the whole row as failed.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

const (
	// importBodyStagingName is the file a page's markdown body waits as inside the
	// environment and importBodyStaging its full path: prose is far larger than one
	// exec argument may carry, so it travels as an uploaded file (see env_files.go)
	// and save.mjs reads it from there.
	importBodyStagingName = "paca-import-body.md"
	importBodyStaging     = envScratchDir + "/" + importBodyStagingName
	// maxImportImagesPerPage / maxImportImagesTotal bound how many pictures one
	// pass downloads: a picture-heavy page is a signal to import the text and
	// pick the art deliberately, not to mirror a gallery.
	maxImportImagesPerPage = 8
	maxImportImagesTotal   = 60
	// maxImportBodyRunes caps one entry's markdown body.
	maxImportBodyRunes = 120000
)

// zodPathRe picks the field names out of the save script's zod refusal, so a
// required field the JSON-Schema did not declare still gets a second chance.
var zodPathRe = regexp.MustCompile(`"path"\s*:\s*\[\s*"([^"]+)"`)

// runImportPass drives one ledger row to a terminal status.
func (s *Service) runImportPass(ctx context.Context, site *sitedom.Site, imp *sitedom.SiteImport, pages []string) {
	imp.Status = sitedom.ImportStatusRunning
	imp.UpdatedAt = s.now()
	if err := s.repo.UpdateSiteImport(ctx, imp); err != nil {
		return
	}
	err := s.executeImport(ctx, site, imp, pages)

	finishCtx, cancel := context.WithTimeout(context.Background(), importPageTimeout)
	defer cancel()
	if err != nil {
		msg := err.Error()
		imp.Status = sitedom.ImportStatusFailed
		imp.ErrorMessage = &msg
		imp.UpdatedAt = s.now()
		_ = s.repo.UpdateSiteImport(finishCtx, imp)
		return
	}
	imp.Status = sitedom.ImportStatusSuccess
	imp.UpdatedAt = s.now()
	if err := s.repo.UpdateSiteImport(finishCtx, imp); err != nil {
		return
	}
	s.record(finishCtx, site, events.TopicSiteUpdated)
}

// executeImport is the pass body: workspace, collection, one page at a time,
// then the single commit and schema refresh the batch earns.
func (s *Service) executeImport(ctx context.Context, site *sitedom.Site, imp *sitedom.SiteImport, pages []string) error {
	site, env, dir, err := s.readyWorkspace(ctx, site.ProjectID, site.ID)
	if err != nil {
		return err
	}

	origin, err := importOrigin(imp.SourceURL)
	if err != nil {
		return err
	}
	// The pass re-reads robots.txt rather than trusting the discovery's answer:
	// a selection made an hour ago must not smuggle a page the source has since
	// closed off. When the site now refuses every selected page, the whole import
	// is refused before a single fetch.
	policy := s.fetchRobots(ctx, origin)
	if !anyPageAllowed(policy, origin, pages) {
		return fmt.Errorf("%w: %s disallows importing the selected pages", sitedom.ErrImportBlockedByRobots, origin.Host)
	}

	// The html mode mirrors pages as raw HTML at their own routes: no
	// collection is resolved, no entry is written — the pages are the content.
	if imp.Mode == sitedom.ImportModeHTML {
		return s.executeHTMLImport(ctx, site, env, dir, imp, origin, pages, policy)
	}

	collections, err := s.contentCollections(ctx, site.ProjectID, site.ID)
	if err != nil {
		return err
	}
	// A kit site's pages are JSON entries the studio lists and edits — not
	// markdown in a starter collection. The kit path ignores the caller's
	// collection choice: the destination is always the kit's 'pages'.
	if s.isKitImportSite(ctx, site, env, dir, collections) {
		return s.executeKitImport(ctx, site, env, dir, imp, origin, pages, policy)
	}
	collection, err := pickImportCollection(collections, imp.Collection)
	if err != nil {
		return err
	}
	imp.Collection = collection.Name
	_ = s.repo.UpdateSiteImport(ctx, imp)

	st := &importState{
		names:      usedEntryNames(collection),
		imagesLeft: maxImportImagesTotal,
		date:       s.now().Format("2006-01-02"),
	}
	// A path the source disallows is skipped without a fetch, and the page
	// counts as reported rather than imported.
	for i, pageURL := range pages {
		if path, ok := originPath(pageURL, origin); ok && !policy.allows(path) {
			imp.Pages = append(imp.Pages, sitedom.SiteImportPageResult{
				SourceURL: pageURL,
				Error:     sitedom.ErrImportBlockedByRobots.Error(),
			})
			imp.UpdatedAt = s.now()
			_ = s.repo.UpdateSiteImport(ctx, imp)
			continue
		}
		res := s.importOnePage(ctx, site, env, dir, collection, origin, st, pageURL)
		imp.Pages = append(imp.Pages, res)
		if res.Error == "" {
			imp.ImportedCount++
		}
		imp.UpdatedAt = s.now()
		_ = s.repo.UpdateSiteImport(ctx, imp)
		// The source asked for this spacing between reads; the page's own
		// timeout has already been spent, so the wait is on top of it. Only
		// between reads, though — after the last page there is nothing left to
		// pace, and the wait would only hold the pass (and the commit that ends
		// it) open for nothing.
		if i < len(pages)-1 {
			waitCrawlDelay(ctx, policy.crawlDelay)
		}
		if ctx.Err() != nil {
			break
		}
	}

	if imp.ImportedCount == 0 {
		reason := "no page of the selection could be read"
		for _, p := range imp.Pages {
			if p.Error != "" {
				reason = p.Error
				break
			}
		}
		return fmt.Errorf("%w: %s", sitedom.ErrImportFailed, reason)
	}

	// One commit for the batch — the repository history says "imported this
	// site", and the auto-deploy (slice G) picks the push up once.
	msg := fmt.Sprintf("content: import %d pages from %s", imp.ImportedCount, origin.Host)
	if _, err := s.autoCommitContent(ctx, site, env, dir, msg); err != nil {
		return fmt.Errorf("%w: %v", sitedom.ErrImportFailed, err)
	}
	// Best effort, like every other refresh: the entries are already written.
	_, _ = s.RefreshContentSchemas(ctx, site.ProjectID, site.ID)
	return nil
}

// importState carries what one pass has already used: entry names, so nothing
// is overwritten, and the picture budget. firstImage and pageImages describe the
// page being worked on right now — the pass is single-threaded, so they are
// rewritten per page while the rest accumulates.
type importState struct {
	names      map[string]bool
	imagesLeft int
	date       string
	firstImage string
	pageImages int
}

// importOnePage reads one page and writes its entry. The result always carries
// the source URL; Error is set when the page never became an entry.
func (s *Service) importOnePage(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir string,
	collection *sitedom.ContentCollection,
	origin *url.URL,
	st *importState,
	pageURL string,
) sitedom.SiteImportPageResult {
	res := sitedom.SiteImportPageResult{SourceURL: pageURL}

	pageCtx, cancel := context.WithTimeout(ctx, importPageTimeout)
	defer cancel()

	body, _, staticErr := s.fetchRaw(pageCtx, pageURL, maxImportPageBytes)
	var staticBlocks []webfetch.Block
	docTitle, blocks, _ := webfetch.ExtractStructure(bytes.NewReader(body))
	if staticErr == nil {
		staticBlocks = blocks
	}
	// The render is the page (decision D1, D3): it runs for every selected URL,
	// and its post-JavaScript DOM is what the entry is built from. The static
	// read stays underneath as the fallback, so a source that will not render
	// is still importable — with the degradation named in the page's report.
	capRep, capErr := s.capturePage(pageCtx, site, env, dir, pageURL)
	client := false
	if capRep != nil {
		if title2, blocks2, err2 := webfetch.ExtractStructure(strings.NewReader(capRep.HTML)); err2 == nil && len(blocks2) > 0 {
			client = isClientRendered(staticBlocks, blocks2)
			docTitle, blocks = title2, blocks2
			res.Rendered = true
		}
	}
	res.Report = capRep.pageReport(client, capRep == nil, capErr, "")
	if len(blocks) == 0 {
		if staticErr != nil {
			res.Error = importReason(staticErr)
		} else {
			res.Error = "the page carries no text to import"
		}
		return res
	}

	path, _ := originPath(pageURL, origin)
	slug := importEntrySlug(path, st.names)
	title := strings.TrimSpace(docTitle)
	if title == "" {
		title = importPageName(path)
	}
	res.Title, res.EntryPath = title, slug+".md"

	// Pictures: same-origin files are downloaded into the library, under the
	// page's own folder, and rewritten to their library URL; anything else keeps
	// its absolute URL so the entry is still honest about what the page showed.
	// The render's network manifest rides along — a lazy or JS-injected picture
	// reaches the DOM without a reference the extractor can name, and the browser
	// is the one that knows which files the page actually asked for.
	var manifestImages []string
	if capRep != nil {
		manifestImages = capRep.sameOriginURLs("image")
	}
	blocks = appendRenderedImages(origin, blocks, manifestImages)
	res.Blocks = len(blocks)
	markdown, images, remote := s.renderImportBody(pageCtx, site, env, dir, origin, st, slug, blocks)
	res.Images = images
	if remote > 0 {
		res.Warning = fmt.Sprintf("%d picture(s) stay remote links", remote)
	}

	cover := firstImageRef(markdown)
	payload := map[string]any{"title": title, "description": firstTextBlock(blocks), "image": cover}
	// The page's own picture, once it is in the library: a collection whose
	// hero field is required gets the real one instead of an empty string.
	st.firstImage = cover
	data, note, err := s.buildImportEntryData(collection.Schema, payload, title, st)
	if err != nil {
		res.Error = importReason(err)
		return res
	}
	if note != "" {
		res.Warning = joinWarnings(res.Warning, note)
	}

	if err := s.saveImportedEntry(ctx, site, env, dir, collection.Name, res.EntryPath, data, markdown); err != nil {
		// The zod schema is the collection's own word on what an entry needs;
		// fill whatever it asked for and try once more before blaming the page.
		if filled, ok := applySchemaRefusal(err, data, title, st); ok {
			if err2 := s.saveImportedEntry(ctx, site, env, dir, collection.Name, res.EntryPath, filled, markdown); err2 == nil {
				res.Warning = joinWarnings(res.Warning, "added fields the collection requires")
				return res
			} else {
				res.Error = importReason(err2)
				return res
			}
		}
		res.Error = importReason(err)
	}
	return res
}

// -------------------------------------------------------------------------
// Entry writing
// -------------------------------------------------------------------------

// saveImportedEntry writes one entry with its markdown body through the same
// in-environment validation the CMS save runs — the schema is never bypassed —
// but without the per-save commit and refresh the interactive editor does; the
// batch ends in one of each.
func (s *Service) saveImportedEntry(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir, collection, relPath string,
	data map[string]any,
	markdown string,
) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("%w: %v", sitedom.ErrContentEntryInvalid, err)
	}
	bodyArg := ""
	if markdown != "" {
		if err := s.stageImportBody(ctx, site, env, markdown); err != nil {
			return err
		}
		bodyArg = "@" + importBodyStaging
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "save.mjs",
		collection, relPath, base64.StdEncoding.EncodeToString(payload), bodyArg)
	if err != nil {
		return err
	}
	switch exitCode {
	case 0:
		return nil
	case 2:
		return fmt.Errorf("%w: %s", sitedom.ErrContentEntryInvalid, tailOutput(out))
	default:
		return fmt.Errorf("%w: save failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
}

// stageImportBody lands one page's markdown inside the environment as the staging
// file save.mjs reads. The body travels as raw bytes in a single upload: tar carries
// anything the argument limit was built to work around, so neither the 64KB append
// loop nor the base64 round trip it needed is part of this path anymore.
func (s *Service) stageImportBody(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, markdown string) error {
	return s.uploadTar(ctx, site, env, envScratchDir, map[string][]byte{
		importBodyStagingName: []byte(markdown),
	})
}

// pickImportCollection resolves the destination collection: the caller's choice
// when it names one of the site's collections, else the first collection that
// holds markdown-ish entries (the starter's posts/pages), else the first.
func pickImportCollection(collections []sitedom.ContentCollection, wanted string) (*sitedom.ContentCollection, error) {
	if wanted != "" {
		if c := findCollection(collections, wanted); c != nil {
			return c, nil
		}
		return nil, sitedom.ErrContentCollectionNotFound
	}
	for i := range collections {
		if len(collections[i].EntryPaths) > 0 {
			for _, p := range collections[i].EntryPaths {
				if strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".mdx") {
					return &collections[i], nil
				}
			}
		}
	}
	return &collections[0], nil
}

// usedEntryNames seeds the collision guard with the collection's current files
// so an import appends to a starter's content instead of replacing it.
func usedEntryNames(collection *sitedom.ContentCollection) map[string]bool {
	used := map[string]bool{}
	prefix := "src/content/" + collection.Name + "/"
	for _, p := range collection.EntryPaths {
		rel := strings.TrimPrefix(p, prefix)
		if stem := strings.TrimSuffix(rel, ".md"); stem != rel {
			used[stem] = true
		} else if stem := strings.TrimSuffix(rel, ".mdx"); stem != rel {
			used[stem] = true
		}
	}
	return used
}

// buildImportEntryData keeps only the fields the collection's JSON-Schema
// declares and fills the required ones the page could not answer, so an entry
// passes the collection's own validation instead of failing on a missing
// pubDate. The note reports how many were invented.
func (s *Service) buildImportEntryData(schema json.RawMessage, values map[string]any, title string, st *importState) (map[string]any, string, error) {
	fields, required, err := schemaFields(schema)
	if err != nil {
		return nil, "", err
	}
	data := map[string]any{}
	for key, value := range values {
		if len(fields) == 0 || fields[key] {
			if value == nil || value == "" {
				continue
			}
			data[key] = value
		}
	}
	filled := 0
	for _, key := range required {
		if _, ok := data[key]; ok {
			continue
		}
		guess, ok := guessImportValue(key, title, st)
		if !ok {
			continue
		}
		data[key] = guess
		filled++
	}
	note := ""
	if filled > 0 {
		names := make([]string, 0, filled)
		for key := range data {
			if !holdsPageValue(values, key) {
				names = append(names, key)
			}
		}
		sort.Strings(names)
		if len(names) > 0 {
			note = fmt.Sprintf("filled the required fields %s", strings.Join(names, ", "))
		}
	}
	return data, note, nil
}

// schemaFields reads the JSON-Schema the dump script reports: the declared
// property names and which of them are required. An empty schema declares
// nothing, so the importer keeps every field it has.
func schemaFields(raw json.RawMessage) (fields map[string]bool, required []string, err error) {
	fields = map[string]bool{}
	if len(raw) == 0 {
		return fields, nil, nil
	}
	var doc struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, fmt.Errorf("%w: malformed collection schema: %v", sitedom.ErrContentEntryInvalid, err)
	}
	for name := range doc.Properties {
		fields[name] = true
	}
	return fields, doc.Required, nil
}

func holdsPageValue(values map[string]any, key string) bool {
	_, ok := values[key]
	return ok
}

// guessImportValue answers a required field from its name — the starter
// collections all spell their fields the same way, and an import that gets the
// common ones right beats failing the entry.
func guessImportValue(key, title string, st *importState) (any, bool) {
	lower := strings.ToLower(key)
	switch {
	case containsAny(lower, []string{"image", "hero", "cover", "photo", "picture", "avatar", "banner"}):
		// The page's own picture when it had one in the library; a page with no
		// readable picture gets no invented one — an empty hero string fails
		// the collection's validation, and the report says so.
		if st.firstImage == "" {
			return nil, false
		}
		return st.firstImage, true
	case containsAny(lower, []string{"date", "time", "created", "published"}):
		return st.date, true
	case containsAny(lower, []string{"tag", "keyword", "category", "categories"}):
		return []string{}, true
	case containsAny(lower, []string{"draft", "published_"}):
		return false, true
	case containsAny(lower, []string{"slug"}):
		return slugify(title), true
	case containsAny(lower, []string{"title", "name", "heading"}):
		return title, true
	case containsAny(lower, []string{"desc", "summary", "excerpt", "subtitle"}):
		return title, true
	case containsAny(lower, []string{"lang", "locale"}):
		return "en", true
	default:
		return nil, false
	}
}

// applySchemaRefusal reads the field names out of the save script's zod refusal
// and fills the ones the importer can answer, reporting whether anything changed
// (the retry is worth one attempt, not a loop).
func applySchemaRefusal(err error, data map[string]any, title string, st *importState) (map[string]any, bool) {
	if err == nil || !strings.Contains(err.Error(), "invalid_type") && !strings.Contains(err.Error(), "Required") {
		return nil, false
	}
	merged := make(map[string]any, len(data)+4)
	for k, v := range data {
		merged[k] = v
	}
	changed := false
	for _, m := range zodPathRe.FindAllStringSubmatch(err.Error(), -1) {
		key := m[1]
		if _, ok := merged[key]; ok {
			continue
		}
		if guess, ok := guessImportValue(key, title, st); ok {
			merged[key] = guess
			changed = true
		}
	}
	return merged, changed
}

// -------------------------------------------------------------------------
// Pictures
// -------------------------------------------------------------------------

// appendRenderedImages gives the entry the pictures the browser saw and the
// markup never named. A lazy <img> or a gallery the app injects keeps its URL out
// of the DOM the extractor reads — src is filled in at paint time — so the
// render's network manifest is the only place those files exist. Each one joins
// the block list as its own image, in the order the page downloaded it, unless the
// markup already referenced the same file.
func appendRenderedImages(origin *url.URL, blocks []webfetch.Block, manifest []string) []webfetch.Block {
	if len(manifest) == 0 {
		return blocks
	}
	seen := map[string]bool{}
	for _, blk := range blocks {
		if blk.Kind != webfetch.BlockImage {
			continue
		}
		if abs, ok := resolveOriginURL(origin, blk.Src); ok {
			seen[abs] = true
		}
	}
	out := blocks
	for _, raw := range manifest {
		abs, ok := resolveOriginURL(origin, raw)
		if !ok || seen[abs] {
			continue
		}
		seen[abs] = true
		out = append(out, webfetch.Block{Kind: webfetch.BlockImage, Src: abs})
	}
	return out
}

// renderImportBody turns the blocks into the entry's markdown, downloading
// same-origin pictures into the library on the way — into the page's own folder,
// so the page's editor finds them again. It returns the markdown, how many
// pictures landed and how many stayed remote links.
func (s *Service) renderImportBody(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir string,
	origin *url.URL,
	st *importState,
	slug string,
	blocks []webfetch.Block,
) (markdown string, landed, remote int) {
	var b strings.Builder
	listOpen := false
	st.pageImages = 0
	// The entry's slug is the picture folder's name; a slug the folder rules refuse
	// falls back to the library's root rather than losing the picture.
	page := siteImagePageFromRoute(slug)
	for _, blk := range blocks {
		if listOpen && blk.Kind != webfetch.BlockListItem {
			b.WriteString("\n")
			listOpen = false
		}
		switch blk.Kind {
		case webfetch.BlockHeading:
			level := blk.Level
			if level < 1 {
				level = 2
			}
			b.WriteString(strings.Repeat("#", level) + " " + blk.Text + "\n\n")
		case webfetch.BlockParagraph:
			b.WriteString(blk.Text + "\n\n")
		case webfetch.BlockListItem:
			b.WriteString("- " + blk.Text + "\n")
			listOpen = true
		case webfetch.BlockQuote:
			for _, line := range strings.Split(blk.Text, "\n") {
				b.WriteString("> " + line + "\n")
			}
			b.WriteString("\n")
		case webfetch.BlockCode:
			b.WriteString("```\n" + blk.Text + "\n```\n\n")
		case webfetch.BlockImage:
			ref := blk.Src
			abs, ok := resolveOriginURL(origin, blk.Src)
			if ok {
				// Same-origin picture: land it in the library. Anything the
				// library, the per-page cap or the pass's total budget refuses
				// keeps its absolute source URL, so the entry stays honest about
				// what the page showed.
				ref = abs
				if st.imagesLeft > 0 && st.pageImages < maxImportImagesPerPage {
					st.pageImages++
					if name, raw, err := s.fetchImportImage(ctx, abs, slug); err == nil && name != "" {
						st.imagesLeft--
						if _, werr := s.writeImage(ctx, site, env, dir, name, page, raw); werr == nil {
							ref = siteImageURL(page, name)
							landed++
						}
					} else {
						st.imagesLeft-- // the budget is about the network, not the write
					}
				}
			}
			alt := strings.ReplaceAll(strings.ReplaceAll(blk.Alt, "[", "("), "]", ")")
			b.WriteString("![" + alt + "](" + ref + ")\n\n")
			if !strings.HasPrefix(ref, "/images/") {
				remote++
			}
		}
		if b.Len() > maxImportBodyRunes {
			break
		}
	}
	if listOpen {
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String()) + "\n", landed, remote
}

// resolveOriginURL turns one <img src> of the source page into an absolute URL
// of the source origin. Off-origin references (a CDN, another site) answer
// false: the import downloads pictures of the site the user pointed it at and
// links the rest.
func resolveOriginURL(origin *url.URL, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "data:") || strings.HasPrefix(ref, "blob:") {
		return "", false
	}
	u, err := url.Parse(ref)
	if err != nil {
		return "", false
	}
	if u.Host == "" {
		if strings.HasPrefix(ref, "//") {
			return "", false // protocol-relative: a different host
		}
		if strings.HasPrefix(ref, "/") {
			return origin.Scheme + "://" + origin.Host + ref, true
		}
		return "", false
	}
	// The host alone decides ownership, as in originPath: a page that spells its
	// own pictures with the other scheme — or with the site's other spelling of
	// the same host — is still this site's picture, and the URL is rebuilt on the
	// origin's scheme. Any other scheme is not a picture of ours. The reference's
	// own host survives, exactly as a selected page keeps the host it was written
	// with: this is the URL the page itself published, and when the picture
	// cannot land in the library the URL is what stays in the entry.
	if !sameSiteHost(u.Host, origin.Host) || !isImportScheme(u.Scheme) {
		return "", false
	}
	return origin.Scheme + "://" + u.Host + u.EscapedPath() + u.RawQuery, true
}

// isImportScheme reports whether a reference names plain web content.
func isImportScheme(scheme string) bool {
	return scheme == "" || strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
}

// fetchImportImage reads one picture and names it for the library. A picture
// the library would refuse (a type it cannot show, a size it cannot carry) is
// skipped here rather than failing the page; the name carries the page's slug so
// two pages using the same file do not overwrite each other blindly.
func (s *Service) fetchImportImage(ctx context.Context, abs, slug string) (string, []byte, error) {
	raw, err := url.Parse(abs)
	if err != nil {
		return "", nil, err
	}
	body, _, err := s.fetchRaw(ctx, abs, maxImportImageBytes)
	if err != nil {
		return "", nil, err
	}
	if len(body) == 0 {
		return "", nil, fmt.Errorf("%w: empty picture", sitedom.ErrImportUnreachable)
	}
	ext := strings.ToLower(pathExt(raw.Path))
	if !siteImageExts[ext] {
		return "", nil, nil
	}
	stem := slugify(pathBase(raw.Path))
	name := slug
	if stem != "page" {
		name = slug + "-" + stem
	}
	if len(name) > 100 {
		name = name[len(name)-100:] // the tail is the specific half of the name
	}
	name += ext
	if err := validateSiteImageName(name); err != nil {
		return "", nil, err
	}
	return name, body, nil
}

// -------------------------------------------------------------------------
// Names and text
// -------------------------------------------------------------------------

// importEntrySlug derives the entry's file name from the page's path: the
// segments joined with dashes, so a nested URL still lands as one flat,
// readable file the collection's glob certainly matches.
func importEntrySlug(p string, used map[string]bool) string {
	segments := splitPath(p)
	base := "index"
	if len(segments) > 0 {
		base = slugify(strings.Join(segments, "-"))
	}
	if base == "" {
		base = "page"
	}
	name := base
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	used[name] = true
	return name
}

// importPageName is the readable fallback title of a page with no <title>: its
// last path segment, humanized.
func importPageName(p string) string {
	segments := splitPath(p)
	if len(segments) == 0 {
		return "Home"
	}
	return humanizeSegment(segments[len(segments)-1])
}

// humanizeSegment turns "hello-world_2" into "Hello world 2" — the wizard's node
// label and the fallback entry title.
func humanizeSegment(seg string) string {
	seg = strings.TrimSuffix(seg, ".html")
	seg = strings.TrimSuffix(seg, ".htm")
	words := strings.FieldsFunc(seg, func(r rune) bool {
		return r == '-' || r == '_' || r == '+' || r == '%' || r == ' '
	})
	if len(words) == 0 {
		return seg
	}
	for i, w := range words {
		words[i] = strings.ToLower(w)
	}
	out := strings.Join(words, " ")
	r := []rune(out)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// slugify keeps a URL-safe file stem: lowercase letters, digits and single
// dashes. Anything that would vanish entirely falls back to "page".
var slugTrimRe = regexp.MustCompile(`-+`)

func slugify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	out := slugTrimRe.ReplaceAllString(strings.ReplaceAll(b.String(), "_", "-"), "-")
	out = strings.Trim(out, "-")
	if len(out) > 60 {
		out = strings.Trim(out[:60], "-")
	}
	if out == "" {
		return "page"
	}
	return out
}

// firstTextBlock is the entry's description: the first paragraph-level text.
func firstTextBlock(blocks []webfetch.Block) string {
	for _, blk := range blocks {
		if blk.Kind == webfetch.BlockParagraph || blk.Kind == webfetch.BlockQuote {
			if len(blk.Text) > 300 {
				return strings.ToValidUTF8(blk.Text[:300], "")
			}
			return blk.Text
		}
	}
	return ""
}

// firstImageRef reports the entry's cover image: the first /images/ reference of
// the rendered body, so a collection with a hero field points at the library by
// itself.
func firstImageRef(markdown string) string {
	for _, line := range strings.Split(markdown, "\n") {
		i := strings.Index(line, "](/images/")
		if i < 0 {
			continue
		}
		rest := line[i+2:]
		if j := strings.Index(rest, ")"); j > 0 {
			return rest[:j]
		}
	}
	return ""
}

// joinWarnings merges two notes about one page's degraded import.
func joinWarnings(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "; " + b
	}
}

// importReason shortens an outbound failure for the ledger's per-page report —
// the wizard shows it next to the page, not a wrapped chain.
func importReason(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 && len(msg)-i < 240 {
		if head := msg[:i]; strings.HasPrefix(head, sitedom.ErrImportUnreachable.Error()) ||
			strings.HasPrefix(head, sitedom.ErrContentEntryInvalid.Error()) {
			return msg[i+2:]
		}
	}
	if len(msg) > 240 {
		return msg[:240]
	}
	return msg
}

// pathExt / pathBase are the two path reads the importer needs, without
// dragging path/filepath into the service's imports for URL paths.
func pathExt(p string) string {
	base := pathBase(p)
	dot := strings.LastIndex(base, ".")
	if dot <= 0 {
		return ""
	}
	return base[dot:]
}

func pathBase(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}
