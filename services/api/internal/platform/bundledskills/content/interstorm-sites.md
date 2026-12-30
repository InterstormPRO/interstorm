---
name: interstorm-sites
description: Build and restyle an Astro site in Interstorm PRO's Sites section — find an existing site with list_sites, scaffold a starter, duplicate a ready site as a variant, edit its pages and content collections, design something that doesn't look like a template, draw its pictures, then land the change with commit_site. Use when asked to create a landing page, corporate site, blog or portfolio, to find out which sites a project has or what state one is in, to redesign or "make it prettier", to branch a site into a second version, to add a section, a lead form or a page to an existing site, to edit a site's CMS content, to serve the site in a second language, or to fix a site whose build broke.
compatibility: Requires Interstorm PRO MCP server. Run /interstorm-setup if Interstorm PRO tools are not available.
---

You are working on an Astro site hosted in Interstorm PRO. A site is an Astro project living in its own static environment, with its own git inside the workspace: **the workspace is the site's version store**, a linked repository is an optional mirror, and a published version is always a commit. Use Interstorm PRO MCP tools for the site's own actions (`list_sites`, `get_site`, `create_site`, `duplicate_site`, `apply_site_kit`, `list_site_pages`, `create_site_page`, `generate_site_image`, `commit_site`, and the CMS content tools `list_site_collections`, `read_site_entry`, `write_site_entry`) and the environment's file/terminal tools for editing.

**Never report a site as live from an edit alone.** An uncommitted workspace publishes as nothing; say which of the three states you left it in — edited, committed, or deployed.

---

## Step 1 — Know where the files are

| Thing | Where |
|---|---|
| The project | `/home/interstorm/workspaces/<site-slug>` inside the conversation's attached environment |
| Pages | `src/content/pages/<route>.json` — the pages the studio edits inline, rendered by `src/pages/[...route].astro` over the kit's `SitePage`. Hand-written `.astro` files under `src/pages/` still answer their route and win over the catch-all (`index.astro` is the home page only when no `src/content/pages/home.json` exists) |
| Reusable UI | `src/components/` |
| Layouts | `src/layouts/` |
| The site kit — the shared chrome | `src/paca-kit/`: `SiteLayout`, `SiteHead`, `SiteHeader`, `SiteFooter`, `SitePage`, `PageHero`, `PageSection`, `Button`, `LeadForm`, `site-kit.css`, `collections.mjs`, `forms.json`, `kit.manifest.json`, `README.md`. Product-owned — every file opens with a `paca:site-kit` generated line and the next apply rewrites them. **`README.md` is the kit's own contract: read it before restyling a kit component** |
| The site's identity — name, menu, call to action, contacts, legal line | `src/content/site/site.json`, the single entry of the `site` collection. Yours: seeded once, never rewritten |
| Content collections (the CMS-editable part) | `src/content/` with the schema in `src/content.config.ts` (or `src/content/config.ts` on older starters) — the kit contributes `site` and `pages` |
| Pictures | `public/images/` — served at `/images/<file>` |
| Styles | the starter's global stylesheet imported from the base layout, plus per-component `<style>` blocks |

A site you did not create in this conversation still has an id you can look up: call `list_sites` (narrow it with `search` on the name or slug, or `statuses`) and take the id from the row — never invent one, and never make the user paste a UUID they can read off a screen themselves. `get_site` answers the questions about one site: whether provisioning finished (`ready`), whether it failed (`error`, with the reason), and what repository, environment, domain and languages it has. The entry points only answer for a site in status `ready`, so check before you write.

When the ask is a variant of a site that already exists ("same site, different brand", "a second landing for the other segment"), use `duplicate_site` instead of scaffolding and rebuilding: it copies the workspace files into a new site with its own environment and leaves the original's domain, public address, auto-deploy and lead intake behind. The repository it can push to has to exist first — the user creates and links it, since the product cannot create repositories in the providers.

Read before you write: `package.json` (what the Astro version and scripts actually are), the base layout, one existing page and the content schema. Matching the site's own conventions beats inventing new ones; if the starter already has a color or spacing scale, use it instead of hardcoding.

## The site kit — one chrome, every page

Every site carries a kit. `src/paca-kit/` holds the pieces a page is built from: `SiteLayout` (html, head, body, skip link, header, main, footer), `SiteHead` (title, description, OpenGraph, canonical), `SiteHeader` and `SiteFooter` (both read the `site` entry), `SitePage` (one entry of the `pages` collection, rendered as a hero plus its sections), `PageHero` and `PageSection` (the section blocks: `text`, `features`, `imageText`, `cta`, `faq`, `form`), `Button` (`variant`, `href`, `form`, `type`), `LeadForm` (`form="slug"`) and `site-kit.css`, which styles them from the brand variables the Branding panel writes. `collections.mjs` contributes the `site` **and `pages`** collections, and the kit's wiring into `src/content.config.ts` is a marked block the product owns.

Three rules follow from that, and they are the whole reason the kit exists:

- **A new page starts from the `pages` collection, not from a file.** `src/pages/[...route].astro` (kit-owned, generated) renders `src/content/pages/<route>.json` through `SitePage`, so the owner can change the words afterwards in the studio without you. Write a `src/pages/<route>.astro` only when the page needs markup the section blocks cannot express — the studio then lists it as `custom` and edits it through chat instead.
- **Keep the `data-paca-field` markers.** Every text and picture node the kit renders carries `data-paca-field="<collection>/<entry>/<path>"` and `data-paca-kind`; that attribute pair is how the studio finds a field on the preview and where it writes the change back. Restyle freely, wrap a node, reorder blocks — drop a marker and the field silently stops being editable. `src/paca-kit/README.md` states the same contract for the site you are in.
- **Do not hand-edit what the kit owns.** `src/paca-kit/*`, the `paca:site-kit` block and the `paca:head` block are rewritten on the next apply — a change there is lost, and a hand-written component also stops the tree from reading as installed. Colors, fonts, the theme switch and the favicon belong to the Branding panel; the menu, the call to action, the contacts, the socials and the legal line belong to `src/content/site/site.json`, which is the owner's file and is never rewritten.

When a site's chrome is missing, stale or hand-modified, call `apply_site_kit`. It is idempotent and safe at any time: product-owned files are rewritten, `src/content/site/site.json`, the `pages` entries and the site's own pages are left alone, and the write is committed to the workspace. Its answer says whether the kit is in the tree, how many files this pass changed (0 on a re-apply that found the kit in place), how many lead forms `forms.json` holds, whether `src/pages/[...route].astro` and `index.astro` were written or kept, and which routes the site's own files still shadow. A site that is not `ready` answers `not-ready` — its provisioner installs the kit before the initial commit, so wait for `ready` instead of retrying.

## Step 2 — Fix the brief in one sentence

Before the first edit, state the target out loud in the reply: who the page is for, what it must make them do, what it should feel like. If one of those three is genuinely ambiguous and changes the layout (a lead-gen landing page and a documentation home are different builds), ask exactly one question with a recommended answer instead of guessing. When creating a site, pick the starter from that answer: `minimal` for a hand-built page, `blog` for collection-driven writing, `portfolio` for project case studies, `marks` for a product/pricing page.

## Step 3 — Design so it doesn't read as generated

Templates are recognisable: centered headline over centered subhead over a row of three equal cards, `#6366f1` on white, everything the same weight. Do the opposite deliberately.

- **Open with the subject, not a slogan.** The first screen should carry the most characteristic thing about the offer — a real number, a product shot, the interface, the question the visitor came with — not a centered hero trio.
- **Typography does the heavy lifting.** Pair one display face with one text face (or one face at two weights), set a scale with visible steps — roughly 1.25–1.5 between them — and let `clamp()` handle the viewport. Body copy 16px and up, measure 60–75 characters, generous line-height (1.5–1.7 for prose, tighter for headings).
- **One accent, used sparingly.** Pick a single accent color and reserve it for the primary action and one or two moments of emphasis; the rest is neutral ink on neutral ground. Check every text/background pair reaches WCAG AA (4.5:1 body, 3:1 large).
- **Space is structure.** Build on a consistent rhythm (4/8px steps), scale section spacing up on wide screens, and keep one clear alignment edge. A layout that reads as designed usually just has fewer, larger gaps.
- **Contrast in density.** Alternate a tight, information-heavy section with an open, single-idea section. Headline sizes should differ by role, not by taste — an `h2` next to an `h3` at nearly the same size is what makes a page look unfinished.
- **Don't default to card grids.** Use a card row only when the items really are parallel and comparable. Otherwise prefer a list with numbering, a two-column split with an image, a timeline, a table, or one wide feature block.
- **Show the state you're claiming.** Case studies, plans and portfolios need specifics — real names, prices, dates, numbers, captions, an image — not lorem-style placeholders. If you don't have the fact, ask for it or write plainly generic copy; never invent a client, a metric or a testimonial.
- **Motion is a finishing touch.** Animate one thing well (a section entering, a hover state lifting) rather than several things loudly; respect `prefers-reduced-motion`. Keep transitions 150–300ms and animate `transform`/`opacity` only.
- **Every control looks like a control.** Visible `:focus-visible` outlines, hover feedback, disabled states, and a hit area of at least 44px on touch. This is where "polished" usually actually comes from.
- **Mobile is the base case.** Test the narrow layout in your head as you write: single column below ~640px, no horizontal scroll, no full-bleed text under 14px, images with an aspect ratio set so nothing jumps.

Astro specifics that keep a page fast by default: ship markup, not frameworks — a component with no `script` costs zero JS; use `client:*` directives only where interactivity is genuinely needed; use `astro:assets` (`Image`) for local images so they are optimized and get `width`/`height`; lazy-load below-the-fold media; set a real `<title>` and meta description per page.

## Step 4 — Pictures come from the tool, never from imagination

Draw what the page needs with `generate_site_image` (the instance's configured image provider) — it writes the file into `public/images/` and returns the url. Reference **only the url it returned**; an invented filename is a broken image on the published site.

- Ask for one subject per call, describing medium, framing, lighting and palette so the set of pictures looks related ("soft studio light, muted olive and bone, 3:2 crop").
- Give it a readable `name` tied to its role (`hero-workshop.png`, `team-alexey.jpg`), and a `size` matched to the slot: wide banner sizes for heroes, square for avatars and card thumbnails.
- Fill `alt` with what the picture shows in context, not "image". Where the collection has `focalPoint`/`crop` metadata, set them rather than pre-cropping the file.
- If the call fails with `IMAGE_PROVIDER_NOT_CONFIGURED`, stop: say the instance has no image provider and point to the admin's image settings. Do not retry in a loop and do not substitute a stock-photo URL.

## Step 5 — Content goes into collections, not hard-coded pages

Anything the owner will want to change without you — page copy, plans, posts, case studies, testimonials, nav labels — belongs in a content collection entry so it shows up in the CMS editor **and on the preview as an inline-editable field**. Check the schema first and write fields that satisfy it; add a field to the schema only when the design genuinely needs one, and keep it optional so existing entries still parse. Reuse the starter's existing collections before creating a new one. A page's own words are a `pages` entry (`src/content/pages/<route>.json`: `title`, `hero`, `sections`, `seo`), which is why a section you invent has to be one of the kinds the schema lists rather than free markup.

`list_site_collections` is that check, in the site's own words: the collections it has, the fields each one's real schema requires, and the entry files present. `read_site_entry` reads one entry's data, `write_site_entry` creates or updates one — the schema is validated inside the site's environment before anything is written, and the save is committed to the workspace and queued for auto-deploy, which is what republishes the site. Prefer them over hand-editing files under `src/content/`: a refused save quotes the field instead of leaving a file the build chokes on. One limit — these tools carry the entry's **data**, not a markdown file's body: a save leaves the prose exactly as the file has it, so write or rewrite an article's text with the workspace file tools and use the entry tools for its frontmatter. `CONTENT_ENTRY_INVALID` means the schema said no: fix the field, do not retry the same payload.

A lead-capture form is a kit component, not markup you write: `<LeadForm form="slug" />` renders the fields, the honeypot, the timing check and the submit button from `src/paca-kit/forms.json`, and `<Button form="slug">` jumps to it and focuses its first input. The server writes that file, so the webhook url and its token never pass through your hands — **never print a token, never hardcode a `fetch` to the intake in a page, never copy the url out of `forms.json`**. Keep the fields to the minimum the request needs.

## Forms — one form per ask, never one per page

Check before you write: `list_site_forms` answers the site's forms with the slug each is rendered under, the fields it collects and where its submissions go. A slug that is not in that list has nothing behind it, so `<LeadForm form="…">` would render nothing — that is the whole reason to read it first. Every site carries a `main` form (the one the lead routes serve); the rest are the owner's.

When the ask needs a form that does not exist, create it — do not describe one in prose and do not hand-write a `<form>`:

1. `create_site_form` with a URL-safe `slug` (lowercase letters, digits, single dashes — it never changes, because pages and `forms.json` name it), a name, the fields the request needs (`text`, `email`, `tel`, `textarea`, `select` with its options, `checkbox`; at most 12, each keyed with a bare lowercase identifier — that key is both the input's name and the automation's `{{event.<key>}}`), plus the submit label and the success message. `update_site_form` changes the copy or the fields later; `fields` replaces the whole list, so send every field you want to keep.
2. `set_site_form_destination` to say where submissions go: `lead_task` for a task routed to a project with tags and a default assignee (`leadProjectId` null keeps the leads in the site's own project — the common case), or `automation` to feed one of the project's automations — read `list_site_form_destinations` for the ids and the webhook nodes they already expose, and leave `nodeId` unset to let the service create the node the form needs. A form with no destination collects nothing, so this step is not optional.

Every write also rewrites `src/paca-kit/forms.json` and commits it, so the component finds the form on the site's next build — no file editing on your side, and no credential in the conversation. `slug` is immutable: renaming a form means creating another one and moving the page's `<LeadForm>`/`<Button>` to it.

**Another project only where that project says so.** Routing leads somewhere else is the one place a site writes outside itself, and the receiver has to sit on the site project's cross-project allow-list — the list under **Settings → Access → Access to other projects**, which only a super admin can see or edit. So a project you were merely invited to is not automatically a destination: ask who administers the site's project, and until the grant exists point the form at the site's own project rather than leaving it with no destination at all. Read the refusal instead of retrying the same call — `CROSS_PROJECT_ACCESS_DENIED` is the missing grant, `LEAD_ROUTING_TARGET_FORBIDDEN` means the caller is not a member of the receiver, and `LEAD_ASSIGNEE_INVALID` means `assigneeId` is not a member *of the receiver*: pick from its members or leave the assignee unset. The same list is what lets a pinned agent file or update a task in another project; past it, a task write comes back 403 too.

The grant is reach, never a licence. It says this site's submissions may create tasks there — not that anything there may be read: no task list, no board, no comment history of the receiving project comes through it, and a lead stays alone — links join two tasks of one project, never a foreign pair. Anything you need from the receiver (its statuses, an id, a member) comes from the user, not from a lookup.

## Pages and internal linking

Read the inventory before you add or link a page: `list_site_pages` answers every route the site serves in two kinds. `template` is a `pages` collection entry (`editable` true — the studio edits it inline on the preview, and `entry` names its file), `custom` is a hand-written file under `src/pages` that the studio lists but does not open. Each row carries the route it answers at, the file behind it, its title and description, whether it is in the header menu (`in_menu`) and its language. It is read live inside the environment, so a page written by hand or in an earlier run is there without a sync step.

`create_site_page` lands one page at a time: a lowercase `route` (about, blog/post), a `title`, an optional meta `description`, and one of three templates — page for a plain body, landing with a call-to-action button, contacts with a `form` section pointing at the site's `main` lead form. It writes a `src/content/pages/<route>.json` entry, so the page is inline-editable from its first build and the chrome comes from the kit's `SitePage`. A route the site already answers is refused (`SITE_PAGE_EXISTS`) — and a route an owner's `.astro` file shadows is refused as hidden, because deleting that file is the owner's call, not a cleanup. `addToMenu` asks the product to append the page to the `site` collection's menu, so the chrome stays in one place.

- A page you write yourself in the workspace still starts from `SiteLayout` — that is what makes it look like the rest of the site.
- Link only to routes the inventory has. Step 7 fails a build review on exactly this: no page linking a route that isn't there.
- The menu lives in the `site` collection — `addToMenu` or an edit of `src/content/site/site.json` — not in chrome a page hardcodes.
- Across languages, link the way Step 6 says: locale-aware helpers (`getRelativeLocaleUrl`) rather than a raw `/about`.

## Step 6 — Several languages on one site

The language set is the owner's product setting, not a file to invent: the site page's **Languages** section holds it, and saving writes Astro's own routing into the config on a line the product owns (`/* paca:i18n begin */ … /* paca:i18n end */`) — the default language at `/`, the rest at `/<tag>/` — plus an optional `locale` field on every content collection. Do not edit that marked line or delete the field: the next save rewrites what the product owns, and hand-written routing is only tolerated because the product steps back from a config that declares `i18n` itself. When the ask is a translation and the site serves one language, ask the user to add the language first.

A translation is **new content, not an edited file**:

- Copy the entry into a new one in the same collection, set its `locale` to the target tag, and file it under a folder named after that tag (`src/content/blog/ru/index.md` beside `src/content/blog/index.md`) so two languages sharing a slug cannot fight over one file. The `locale` field is what the CMS and any by-language filtering read; the folder is collision insurance.
- Translate the text fields and leave the rest alone — dates, image urls, ids, ordering. Swap a picture only when the copy needs a different one, and then through `generate_site_image`, never an invented path.
- Invent no facts for the new language. Prices, names, legal lines and product terms stay as the owner wrote them; ask rather than guessing a local equivalent.
- Resolve links inside the language: Astro's locale helpers (`getRelativeLocaleUrl`, or the starter's own nav) instead of a hardcoded `/about`, which drops the visitor back into the default language.
- What is rendered from `.astro` files — nav labels, section headings, button text — is not a collection and does not translate itself. Move those strings into a collection or a per-locale data file the layout reads, or say plainly which chrome stays in the source language.
- A second language nobody can reach is not finished: when the site has no switcher, add one — a link per locale over the same page — as part of the change.

## Step 7 — Verify the build, then commit

1. In the environment's terminal, run the site's own check from the project directory: `npm run build` (and `npx astro check` when the starter has it). A build error is yours to fix, not yours to commit.
2. Re-read what you changed: no leftover placeholder text, every image path resolves to a file that exists, no page linking a route that isn't there.
3. Land the turn with `commit_site` and a message that says what changed. The commit is local to the site's workspace — that is the version store — and it queues the auto-deploy that republishes `{slug}.<domain>`; when a repository is linked the same call mirrors the commit there, and a push that fails is reported without losing the commit. The answer carries `committed`, the `sha` and whether it `pushed`.

Report back: what the visitor now sees, which files/collections you touched, the commit result, and what still needs the owner's input (real copy, a logo, pricing).

---

## If Interstorm PRO MCP is not connected

> Interstorm PRO MCP tools are not available. Run `/interstorm-setup` to configure the connection.

---

## Tool reference

**Sites:** `list_sites` (find a site and its id; narrow it by the search text or by status) · `get_site` (one site's state: status, the error reason, repository, environment, domain, languages, brand colors and typography) · `create_site` (starter, slug, optional `repositoryId`) · `duplicate_site` (name, slug, optional `repositoryId`; copies a provisioned site's files, not its domain or lead intake) · `apply_site_kit` (install or refresh the shared chrome in src/paca-kit — layout, SitePage, the section blocks, the manifest and README; idempotent, answers installed, files changed, forms, the `[...route]`/`index.astro` decisions and the shadowed routes) · `generate_site_image` (prompt, name, size → library url) · `commit_site` (message; commits the workspace, queues the auto-deploy, mirrors to the linked repository when there is one)
**Site content (the CMS):** `list_site_collections` (collections, the schema each really enforces, the entries it holds — the kit contributes the site settings and the pages collection) · `read_site_entry` (one entry's data) · `write_site_entry` (create or update an entry's data; schema-validated, committed to the workspace, a markdown body left untouched)
**Site forms (the intake):** `list_site_forms` (the site's forms with the slug each renders under, its fields and its destination) · `create_site_form` (immutable slug, name, up to 12 fields, submit label, success message) · `update_site_form` (name, fields, copy — the slug stays and the field list is replaced whole) · `list_site_form_destinations` (the project's automations and their webhook nodes) · `set_site_form_destination` (a routed lead task with project, tags and assignee, or one of those automations, whose webhook node is created when the form needs one; a lead project outside the site is refused unless a super admin put it on the project's cross-project allow-list)
**Site pages (the routes):** `list_site_pages` (every route the site serves, split by what it is made of: a template page is a pages-collection entry the studio edits inline — its entry id and whether the menu links it — a custom page is a hand-written file under src/pages; read live in the environment) · `create_site_page` (lowercase route, title, optional description, templates page/landing/contacts, optional addToMenu that keeps the menu in the site collection; writes a pages-collection entry over the kit's SitePage and refuses a route that exists or is shadowed)
**Around a site:** `list_repositories` · environment file and terminal tools (read, edit, `npm run build`)
