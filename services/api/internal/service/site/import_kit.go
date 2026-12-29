package sitesvc

// The kit import path (slice A of the import/favicon/chrome plan): a site that
// runs the kit has one JSON entry per route in its 'pages' collection, rendered
// by SitePage and routed by [...route].astro. Content import on such a site
// writes those entries instead of markdown into a collection the studio does
// not list: the source route picks the entry path (home.json for '/',
// blog/intro.json for '/blog/intro'), the extracted blocks become the kit's
// hero and sections, and pictures land in the page's own image folder. A route
// an owner file already serves is skipped with the reason in the report; the
// starter's demo index is replaced by the kit index when the import writes the
// site root.

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"strings"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

const (
	// kitPagesCollection is the kit's JSON collection the studio lists and the
	// importer writes on a kit site.
	kitPagesCollection = "pages"
	// kitCollectionsFile is what marks a workspace as running the kit: the
	// content config imports pacaCollections from it.
	kitCollectionsFile = "src/paca-kit/collections.mjs"
	// kitDemoIndexFile is the starter's own home page. A plain kit apply never
	// claims it; the import of '/' replaces it because home.json would otherwise
	// be shadowed by it.
	kitDemoIndexFile = "src/pages/index.astro"
)

// isKitImportSite reports whether the site runs the kit's pages collection. The
// dump's 'pages' collection is the primary signal; the kit's own collections
// file confirms it so a starter with an unrelated markdown collection called
// 'pages' keeps the markdown import.
func (s *Service) isKitImportSite(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir string,
	collections []sitedom.ContentCollection,
) bool {
	if findCollection(collections, kitPagesCollection) == nil || s.contentEnv == nil {
		return false
	}
	script := fmt.Sprintf("cd %s && test -f %s", shellQuote(dir), shellQuote(kitCollectionsFile))
	_, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	return err == nil && exitCode == 0
}

// kitImportState is what one kit pass has already claimed: entry ids in use
// (so a second page never overwrites the first) and the routes the site's own
// pages answer. indexClaimed records whether the demo home was already handed
// over to the kit during this pass.
type kitImportState struct {
	usedEntries  map[string]bool
	ownerRoutes  map[string]string
	indexClaimed bool
}

// newKitImportState seeds the pass from the studio's page inventory: template
// entries are taken paths, custom files are routes that must not be shadowed.
func newKitImportState(pages []sitedom.SitePage) *kitImportState {
	st := &kitImportState{
		usedEntries: map[string]bool{},
		ownerRoutes: map[string]string{},
	}
	for _, p := range pages {
		switch p.Kind {
		case sitedom.PageKindTemplate:
			if p.Entry != "" {
				st.usedEntries[p.Entry] = true
			}
		case sitedom.PageKindCustom:
			if p.Route != "" && p.File != "" {
				st.ownerRoutes[p.Route] = p.File
			}
		}
	}
	return st
}

// executeKitImport is the kit-site content pass: one JSON entry per page
// through save.mjs (the kit's zod schema is never bypassed), then the single
// commit and schema refresh the batch earns.
func (s *Service) executeKitImport(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir string,
	imp *sitedom.SiteImport,
	origin *url.URL,
	pages []string,
	policy *robotsPolicy,
) error {
	// The inventory is what tells a template entry from an owner's page file;
	// pages.mjs is the one place that knows how entries and routes relate.
	listing, err := s.ListSitePages(ctx, site.ProjectID, site.ID)
	if err != nil {
		return err
	}
	st := newKitImportState(listing)
	img := &importState{
		names:      map[string]bool{},
		imagesLeft: maxImportImagesTotal,
		date:       s.now().Format("2006-01-02"),
	}
	imp.Collection = kitPagesCollection
	_ = s.repo.UpdateSiteImport(ctx, imp)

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
		res := s.importOneKitPage(ctx, site, env, dir, origin, st, img, pageURL)
		imp.Pages = append(imp.Pages, res)
		if res.Error == "" {
			imp.ImportedCount++
		}
		imp.UpdatedAt = s.now()
		_ = s.repo.UpdateSiteImport(ctx, imp)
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

	msg := fmt.Sprintf("content: import %d pages from %s", imp.ImportedCount, origin.Host)
	if _, err := s.autoCommitContent(ctx, site, env, dir, msg); err != nil {
		return fmt.Errorf("%w: %v", sitedom.ErrImportFailed, err)
	}
	_, _ = s.RefreshContentSchemas(ctx, site.ProjectID, site.ID)
	return nil
}

// importOneKitPage reads one page and writes its kit page entry. The result
// always carries the source URL; Error is set when the page never became an
// entry, with the owner conflict or the workspace refusal named.
func (s *Service) importOneKitPage(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir string,
	origin *url.URL,
	st *kitImportState,
	img *importState,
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

	path, ok := originPath(pageURL, origin)
	if !ok {
		res.Error = "the page is not of the source site"
		return res
	}
	routeBase := kitSourceRoute(path)
	if owner := st.ownerRoutes[routeBase]; owner != "" {
		// The starter's demo index is the one owner file the import of the root
		// replaces: the kit's home takes the route over so home.json is visible.
		if !(routeBase == "/" && owner == kitDemoIndexFile) {
			res.Error = fmt.Sprintf("the route %s is served by %s", routeBase, owner)
			return res
		}
	}
	entryID, route := kitEntryForPath(path, st)
	title := strings.TrimSpace(docTitle)
	if title == "" {
		title = importPageName(path)
	}
	res.Title = title
	res.EntryPath = entryID + ".json"
	res.Route = route

	var manifestImages []string
	if capRep != nil {
		manifestImages = capRep.sameOriginURLs("image")
	}
	blocks = appendRenderedImages(origin, blocks, manifestImages)
	res.Blocks = len(blocks)

	// Pictures land in the page's own folder, the same mapping the studio and
	// the editor use: '/' is 'home', '/blog/intro' is 'blog-intro'.
	page := siteImagePageFromRoute(path)
	img.pageImages = 0
	data, landed, remote := s.buildKitPageData(pageCtx, site, env, dir, origin, img, page, title, blocks)
	res.Images = landed
	if remote > 0 {
		res.Warning = fmt.Sprintf("%d picture(s) stay remote links", remote)
	}

	if err := s.saveImportedEntry(ctx, site, env, dir, kitPagesCollection, res.EntryPath, data, ""); err != nil {
		res.Error = importReason(err)
		return res
	}

	if routeBase == "/" && st.ownerRoutes["/"] == kitDemoIndexFile && !st.indexClaimed {
		if err := s.claimKitIndex(ctx, site, env, dir); err != nil {
			res.Error = importReason(err)
			res.Warning = joinWarnings(res.Warning, "the home entry was written but src/pages/index.astro was not replaced")
			return res
		}
		st.indexClaimed = true
		delete(st.ownerRoutes, "/")
		res.Warning = joinWarnings(res.Warning, "replaced the starter demo src/pages/index.astro with the kit home")
	}
	return res
}

// claimKitIndex re-runs the kit with claimIndex so src/pages/index.astro is
// rewritten to the kit's index. The kit script owns the file's content — only
// it knows the exact component it renders — and its idempotent pass leaves
// every other kit file untouched.
func (s *Service) claimKitIndex(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) error {
	input, err := s.kitInputFor(ctx, site)
	if err != nil {
		return err
	}
	input.ClaimIndex = true
	_, err = runKitScript(ctx, s.contentEnv, site, env, dir, input)
	return err
}

// -------------------------------------------------------------------------
// Route → kit entry path
// -------------------------------------------------------------------------

// kitSourceRoute normalizes a source path into the route its kit entry will
// answer: the segments are made safe file names one by one, so nested routes
// stay nested folders rather than one flattened slug.
func kitSourceRoute(p string) string {
	segments := splitPath(p)
	if len(segments) == 0 {
		return "/"
	}
	out := make([]string, 0, len(segments))
	for _, seg := range segments {
		out = append(out, kitRouteSegment(seg))
	}
	return "/" + strings.Join(out, "/")
}

// kitRouteSegment turns one URL path segment into a page-entry segment: lower
// case letters, digits, dashes and underscores, a safe first character and a
// length that keeps the file name readable.
func kitRouteSegment(seg string) string {
	s := strings.ToLower(strings.TrimSpace(seg))
	for _, ext := range []string{".html", ".htm"} {
		if strings.HasSuffix(s, ext) {
			s = strings.TrimSuffix(s, ext)
			break
		}
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		case r == '-' || r == ' ':
			b.WriteRune('-')
		}
	}
	out := slugTrimRe.ReplaceAllString(b.String(), "-")
	out = strings.Trim(out, "-_")
	if len(out) > 60 {
		out = strings.Trim(out[:60], "-_")
	}
	if out == "" {
		return "page"
	}
	return out
}

// kitRouteOfEntry mirrors pages.mjs's routeOfEntry: home.json is the site root,
// index segments collapse into their folder.
func kitRouteOfEntry(entry string) string {
	if entry == "home" {
		return "/"
	}
	segs := []string{}
	for _, s := range strings.Split(entry, "/") {
		if s != "" && s != "index" {
			segs = append(segs, s)
		}
	}
	return "/" + strings.Join(segs, "/")
}

// kitEntryForPath maps a source path to the kit page entry id and its route.
// The root is home.json; '/about' is about.json; '/blog/intro' nests as
// blog/intro.json. A segment the entry router would interpret — a trailing
// 'index', a top-level 'home' — is rewritten so the entry answers its own
// route. An entry or route already taken gets a numeric suffix.
func kitEntryForPath(p string, st *kitImportState) (entryID, route string) {
	segments := splitPath(p)
	if len(segments) == 0 {
		st.usedEntries["home"] = true
		return "home", "/"
	}
	segs := make([]string, 0, len(segments))
	for _, seg := range segments {
		mapped := kitRouteSegment(seg)
		if mapped == "index" {
			mapped = "index-page"
		}
		segs = append(segs, mapped)
	}
	if len(segs) == 1 && segs[0] == "home" {
		// 'home.json' is the site root; '/home' must stay its own route.
		segs = append(segs, "index")
	}
	base := strings.Join(segs, "/")
	candidate := base
	for i := 2; ; i++ {
		r := kitRouteOfEntry(candidate)
		if !st.usedEntries[candidate] && st.ownerRoutes[r] == "" {
			st.usedEntries[candidate] = true
			return candidate, r
		}
		if idx := strings.LastIndex(base, "/"); idx >= 0 {
			candidate = fmt.Sprintf("%s/%s-%d", base[:idx], base[idx+1:], i)
		} else {
			candidate = fmt.Sprintf("%s-%d", base, i)
		}
	}
}

// -------------------------------------------------------------------------
// Blocks → kit page JSON
// -------------------------------------------------------------------------

// buildKitPageData turns a page's extracted blocks into the kit's page JSON:
// the leading heading, text and picture open the hero, the rest become section
// blocks, and pictures are downloaded into the page's own library folder on the
// way. It returns the document, how many pictures landed and how many stayed
// remote links.
func (s *Service) buildKitPageData(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir string,
	origin *url.URL,
	img *importState,
	page, title string,
	blocks []webfetch.Block,
) (data map[string]any, landed, remote int) {
	namingSlug := page
	if namingSlug == "" {
		namingSlug = "page"
	}
	resolve := func(src string) string {
		src = strings.TrimSpace(src)
		if src == "" {
			return ""
		}
		abs, ok := resolveOriginURL(origin, src)
		if !ok {
			remote++
			return src
		}
		ref := abs
		if img.imagesLeft > 0 && img.pageImages < maxImportImagesPerPage {
			img.pageImages++
			if name, raw, err := s.fetchImportImage(ctx, abs, namingSlug); err == nil && name != "" {
				img.imagesLeft--
				if _, werr := s.writeImage(ctx, site, env, dir, name, page, raw); werr == nil {
					ref = siteImageURL(page, name)
					landed++
				}
			} else {
				img.imagesLeft-- // the budget is about the network, not the write
			}
		}
		if !strings.HasPrefix(ref, "/images/") {
			remote++
		}
		return ref
	}

	idx := 0
	hero := map[string]any{}
	// An opening picture with the headline right behind it is the hero's; the
	// heading still names the page.
	if idx < len(blocks) && blocks[idx].Kind == webfetch.BlockImage &&
		idx+1 < len(blocks) && blocks[idx+1].Kind == webfetch.BlockHeading {
		if ref := resolve(blocks[idx].Src); ref != "" {
			hero["image"] = ref
		}
		idx++
	}
	if idx < len(blocks) && blocks[idx].Kind == webfetch.BlockHeading {
		if t := strings.TrimSpace(blocks[idx].Text); t != "" {
			hero["title"] = t
		}
		idx++
	}
	if _, ok := hero["title"]; !ok {
		hero["title"] = title
	}
	// Leading prose and picture under the heading ride the hero; the rest is
	// grouped into section chunks starting at every heading.
	for idx < len(blocks) && blocks[idx].Kind != webfetch.BlockHeading {
		b := blocks[idx]
		if b.Kind == webfetch.BlockParagraph && hero["text"] == nil {
			if t := strings.TrimSpace(b.Text); t != "" {
				hero["text"] = t
				idx++
				continue
			}
		}
		if b.Kind == webfetch.BlockImage && hero["image"] == nil {
			if ref := resolve(b.Src); ref != "" {
				hero["image"] = ref
			}
			idx++
			continue
		}
		break
	}

	sections := []map[string]any{}
	for _, chunk := range kitSplitChunks(blocks[idx:]) {
		sections = append(sections, kitConvertChunk(chunk, resolve)...)
	}

	description := firstTextBlock(blocks)
	data = map[string]any{"title": title}
	if description != "" {
		data["description"] = description
	}
	data["hero"] = hero
	if len(sections) > 0 {
		data["sections"] = sections
	}
	seo := map[string]any{"title": title}
	if description != "" {
		seo["description"] = description
	}
	data["seo"] = seo
	return data, landed, remote
}

// kitImportChunk is one section's worth of blocks: its heading (empty for the
// blocks before the first heading) and the blocks under it.
type kitImportChunk struct {
	heading string
	blocks  []webfetch.Block
}

// kitSplitChunks groups blocks under their headings. A heading inside a FAQ
// section stays in the section — it is the question — every other heading opens
// a new section.
func kitSplitChunks(blocks []webfetch.Block) []kitImportChunk {
	var chunks []kitImportChunk
	cur := kitImportChunk{}
	inFAQ := false
	flush := func() {
		if cur.heading != "" || len(cur.blocks) > 0 {
			chunks = append(chunks, cur)
		}
		cur = kitImportChunk{}
		inFAQ = false
	}
	for _, b := range blocks {
		if b.Kind == webfetch.BlockHeading && !(inFAQ && b.Level >= 3) {
			flush()
			cur = kitImportChunk{heading: strings.TrimSpace(b.Text)}
			inFAQ = kitIsFAQHeading(cur.heading)
			continue
		}
		cur.blocks = append(cur.blocks, b)
	}
	flush()
	return chunks
}

// kitConvertChunk maps one chunk onto kit sections: FAQ headings become a faq
// block, call-to-action headings a cta, lists become feature cards, and the
// remaining text and pictures become text or imageText blocks.
func kitConvertChunk(c kitImportChunk, resolve func(string) string) []map[string]any {
	heading := strings.TrimSpace(c.heading)
	if heading != "" && kitIsFAQHeading(heading) {
		if items := kitFAQItems(c.blocks); len(items) > 0 {
			return []map[string]any{{"type": "faq", "heading": heading, "items": items}}
		}
	}
	var (
		parts  []string
		items  []string
		images []string
	)
	for _, b := range c.blocks {
		switch b.Kind {
		case webfetch.BlockParagraph, webfetch.BlockQuote, webfetch.BlockCode:
			if t := strings.TrimSpace(b.Text); t != "" {
				parts = append(parts, t)
			}
		case webfetch.BlockListItem:
			if t := strings.TrimSpace(b.Text); t != "" {
				items = append(items, t)
			}
		case webfetch.BlockImage:
			if ref := resolve(b.Src); ref != "" {
				images = append(images, ref)
			}
		case webfetch.BlockHeading:
			if t := strings.TrimSpace(b.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}
	body := strings.Join(parts, "\n\n")

	if heading != "" && kitIsCTAHeading(heading) && body != "" && len(items) == 0 && len(images) == 0 {
		return []map[string]any{{"type": "cta", "heading": heading, "body": body}}
	}
	if len(items) > 0 {
		cards := make([]map[string]any, 0, len(items))
		for _, it := range items {
			cards = append(cards, kitFeatureCard(it))
		}
		out := make([]map[string]any, 0, len(items)+len(images)+1)
		if body != "" {
			sec := map[string]any{"type": "text", "body": body}
			if heading != "" {
				sec["heading"] = heading
			}
			out = append(out, sec)
		}
		features := map[string]any{"type": "features", "items": cards}
		if body == "" && heading != "" {
			features["heading"] = heading
		}
		out = append(out, features)
		for _, ref := range images {
			out = append(out, map[string]any{"type": "imageText", "image": ref})
		}
		return out
	}
	if len(images) > 0 {
		out := make([]map[string]any, 0, len(images))
		first := map[string]any{"type": "imageText", "image": images[0]}
		if heading != "" {
			first["heading"] = heading
		}
		if body != "" {
			first["body"] = body
		}
		out = append(out, first)
		for _, ref := range images[1:] {
			out = append(out, map[string]any{"type": "imageText", "image": ref})
		}
		return out
	}
	if heading != "" || body != "" {
		sec := map[string]any{"type": "text"}
		if heading != "" {
			sec["heading"] = heading
		}
		if body != "" {
			sec["body"] = body
		}
		return []map[string]any{sec}
	}
	return nil
}

// kitFeatureCard turns one list item into a feature card: a "Title — text",
// "Title: text" or "Title - text" line splits into title and text; anything
// else is the card's title.
func kitFeatureCard(text string) map[string]any {
	title, body := kitSplitLabelText(text)
	card := map[string]any{}
	if title != "" {
		card["title"] = title
	}
	if body != "" {
		card["text"] = body
	}
	if len(card) == 0 {
		card["title"] = strings.TrimSpace(text)
	}
	return card
}

// kitSplitLabelText splits "Title — explanation" at the first separator. A
// string with no separator is all title.
func kitSplitLabelText(text string) (string, string) {
	text = strings.TrimSpace(text)
	for _, sep := range []string{" — ", " – ", " - ", ": ", " | "} {
		if i := strings.Index(text, sep); i > 0 {
			title := strings.TrimSpace(text[:i])
			body := strings.TrimSpace(text[i+len(sep):])
			if title != "" && body != "" {
				return title, body
			}
		}
	}
	return text, ""
}

// kitFAQItems turns the blocks under a FAQ heading into question/answer pairs:
// a sub-heading opens a question, a question-ending paragraph pairs with the
// paragraph after it, and a list item splits at its question mark or separator.
func kitFAQItems(blocks []webfetch.Block) []map[string]any {
	items := make([]map[string]any, 0, 4)
	question, answer := "", ""
	flush := func() {
		q := strings.TrimSpace(question)
		a := strings.TrimSpace(answer)
		if q != "" && a != "" {
			items = append(items, map[string]any{"q": q, "a": a})
		}
		question, answer = "", ""
	}
	appendAnswer := func(text string) {
		if answer == "" {
			answer = text
		} else {
			answer += " " + text
		}
	}
	for _, b := range blocks {
		switch b.Kind {
		case webfetch.BlockHeading:
			flush()
			question = strings.TrimSpace(b.Text)
		case webfetch.BlockParagraph, webfetch.BlockQuote, webfetch.BlockCode:
			text := strings.TrimSpace(b.Text)
			if text == "" {
				continue
			}
			if question == "" {
				question = text
				continue
			}
			if answer == "" && strings.HasSuffix(text, "?") {
				// The previous question never got an answer; this paragraph is
				// the next question, not its answer.
				question = text
				continue
			}
			appendAnswer(text)
		case webfetch.BlockListItem:
			flush()
			q, a := kitSplitQuestionAnswer(b.Text)
			if q != "" && a != "" {
				items = append(items, map[string]any{"q": q, "a": a})
			}
		}
	}
	flush()
	return items
}

// kitSplitQuestionAnswer splits one list item into a question and an answer at
// its question mark, falling back to the label/text separators.
func kitSplitQuestionAnswer(text string) (string, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ""
	}
	if i := strings.Index(text, "?"); i >= 0 && i < len(text)-1 {
		q := strings.TrimSpace(text[:i+1])
		a := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(text[i+1:]), "—–-:"))
		if q != "" && a != "" {
			return q, a
		}
	}
	return kitSplitLabelText(text)
}

// kitIsFAQHeading recognizes a section heading that introduces questions.
func kitIsFAQHeading(heading string) bool {
	lower := strings.ToLower(strings.TrimSpace(heading))
	if lower == "" {
		return false
	}
	for _, needle := range []string{"faq", "frequently asked", "questions", "вопрос", "ответы на"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// kitIsCTAHeading recognizes a closing call-to-action heading.
func kitIsCTAHeading(heading string) bool {
	lower := strings.ToLower(strings.TrimSpace(heading))
	if lower == "" {
		return false
	}
	for _, needle := range []string{
		"get started", "get in touch", "contact us", "ready to", "request a quote",
		"start today", "talk to us", "оставить заявку", "свяжитесь", "связаться",
		"готовы начать", "начните",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}
