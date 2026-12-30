# Changelog

All notable changes to Interstorm PRO are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project
follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## Versioning in this repository

Interstorm PRO ships as a single versioned release, not as independently versioned
packages. There is no version constant to bump by hand:

- `deploy/helm/interstorm/Chart.yaml`'s `version`/`appVersion` and the
  `image.tag: "latest"` defaults in `values.yaml` and
  `deploy/docker-compose.prod.yml` are **placeholders for local development**.
- Publishing a GitHub release is what assigns a version: `.github/workflows/cd.yml`
  strips the leading `v` from the release tag, stamps it on every image, passes
  it to `helm package --version/--app-version`, and pins the compose and chart
  defaults to it.
- `install.sh`/`upgrade.sh` download a release's assets and default to that
  release's own tag rather than `:latest`.

So: cut a release, then add its entry below. Entries live under
`## [Unreleased]` until the tag exists, at which point the heading is renamed to
the released version with its date.

## [1.2.5] — 2026-12-31

### Added

**A lead from a site form can bring a task type, a due date and an e-mail with it.**
The `lead_task` destination of a site form grew three optional fields —
`lead_task_type_id`, `lead_due_days` and `lead_notify_emails` (migration 000156) — set
in the site's Leads panel next to the target project and tags. The provisioned graph
creates the task with that type and a due date of today plus N days, and when e-mail
addresses are listed it appends a `mail_send` node that answers them from a sendable
mailbox of the project. A destination naming a type of another project, a due-day
offset outside 0–365, a malformed address or a project with no sendable mailbox is
refused with a named error code instead of being saved half-way.

**The AI agent can read the roster behind a cross-project grant, plugin node types
and document-automation forms.** `get_cross_access_roster` returns the target
project's members (principal id, type and name — never an e-mail), task types and
statuses, so a cross-project node can be built from the destination's own ids.
`list_plugin_node_types` lists the reverse-DNS node types a plugin contributes, each
with its JSON Schema `configSchema`, `eventTopic` and taskless flag, and
`list_docauto_forms` lists the project's forms with status, format and field count
(only a published form runs). The MCP server now registers 163 tools.

### Changed

**Automations accept a run with no task from a wider set of nodes.** A trigger
without `target_task_id` — an `api_trigger`, a `cron`, a sprint lifecycle event, an
incoming letter or `predecessor_done` — may now continue into `wait`, `update_sprint`,
`complete_sprint`, `mail_send`, `mail_wait_reply`, a `create_task` without a link or
task-bound dynamic values, a `notify` addressed by explicit members, and
`trigger_ai_agent` with its own message. The set is decided from each node's config
rather than its type alone, and a notification raised that way is stored without a
task.

**The agent-facing description of automations catches up with the engine.**
`get_automation` now carries the whole config vocabulary — sprint and mail triggers,
the mail and wait actions, the document and drive blocks, targets and cross-project
reach — alongside the built-in trigger and action types. The site tools spell out the
permission each needs and the error codes they may return, and the
`interstorm-automation` skill covers the newer blocks and the lookups that feed them.

### Removed

**The interface ships two languages instead of nine.** `apps/web` keeps `en` (the
`fallbackLng`, and the file every key is checked against) and `ru`. The seven
locales the fork inherited — `vi`, `ko`, `zh-CN`, `ja`, `es`, `fr`, `pt-BR` — are
removed: 84 JSON files and about 2.5 MB of translations, and above them the gate
in `src/i18n/locales.test.ts` that turned every new interface string into a
nine-way translation job before CI would pass. Nothing else had to change: both
language pickers (the user menu and the auth screens) build themselves from
`SUPPORTED_LANGUAGES`, the chosen locale is stored only in `localStorage`, and
`resolveLocale` maps a stored value for a dropped language back to `en`. A site's
own languages in the CMS are a separate feature and keep working as before.

## [1.2.4] — 2026-12-30

### Added

**A site is a kind of project, and the studio switches with the project.**
`projects.type` (`standard` | `site`) and `projects.sites_enabled` are columns on
the row now, and the workspace-wide `sections.sites` toggle is gone: migration
000155 turns the module on for the projects that already own sites and leaves it
off everywhere else. Every sites route — the studio's sixty-odd endpoints and
`/publish-targets` — answers 403 `SITE_MODULE_DISABLED` while the flag is off,
checked after the IAM gate so a caller with no rights learns nothing new, and an
agent working through MCP meets the same gate the browser does. Published pages are
served by the hosting layer and a form's intake is a token-authenticated webhook, so
switching the module off takes away the editor, not the live site. Only a super admin
changes either setting: `PATCH /projects/{projectId}/access` sits on an action
deliberately given no platform root, so only a `"*"` holder passes, and it surfaces as
an Access block in the project settings beside a kind chooser in the create dialog.

**A cross-project allow-list, held by that same person.** `project_cross_access`
records which projects a project may send task work to, managed by
`GET`/`POST`/`DELETE /projects/{projectId}/cross-access` and edited in the same Access
block. It constrains a project of the site kind only — any other project keeps the
reach it always had, which for an automation is none beyond its own board. The list is
reach, never a licence: it opens a write into the receiving project and lets nothing
there be read.

**A form's leads can be filed in another project.** The destination picker lists the
projects a super admin granted rather than every project the editor can browse, and
stays on the site's own project by default. A write into a project that is not on the
list is refused instead of quietly retargeted — 403 `CROSS_PROJECT_ACCESS_DENIED` for
the missing grant, 403 `LEAD_ROUTING_TARGET_FORBIDDEN` when the caller is not a member
of the receiver, 422 `LEAD_ASSIGNEE_INVALID` when the default assignee belongs to the
site rather than to the receiving project.

**Automations may write there too, within the same list.** `create_task` can name a
destination project and `update_task`/`add_comment` can target a task in one while the
grant stands. A node reaching outside is refused with 400
`AUTOMATION_NODE_CROSS_PROJECT` when the graph is saved, and the worker judges the same
write again when the node runs, so a grant withdrawn yesterday stops the walk today. A
condition may never name a foreign task and `link` stays inside one project
(`TASK_LINK_CROSS_PROJECT`), because reading is not what was granted.

**An agent pinned to a site project can route a lead out of it.** The single-project
pin (`INTERSTORM_PROJECT_ID`) refused every call naming another project, which left a
site's own agent unable to file a lead where the allow-list said it should. The pin now
releases exactly the projects `GET /api/v1/projects/:projectId/cross-access/targets`
grants to the pinned one, and only when that project is a constrained one; past the list
the refusal is word-for-word what it was. The granted set is read lazily on the first
call that leaves the pinned project, a failed read refuses rather than guesses, and a
refusal names the granted projects by name and id so the model corrects itself in one
turn instead of probing. The `interstorm-sites` and `interstorm-automation` skills and
the site tool descriptions carry the same rule.

**A page can be deleted from the studio.** `DELETE
/projects/{projectId}/sites/{siteId}/pages?file=…` removes the one file the page came
from — a `pages` collection entry or a custom file under `src/pages` — and auto-commits
the workspace the way a save does. The Code view offers it for the file it is showing
and refuses the site's home page, so what is deleted is exactly the row the inventory
showed. Nothing else is tidied: the header menu, the footer links, the page's picture
folder and the live site outlive the file until the owner publishes again.

### Fixed

- **An agent no longer reads projects through its own memberships.** A project-less
  chat ran every API call as the global agent, so a user who is not a member of a
  project could still see it through the agent's memberships. Agent API-key calls are
  now bound to the conversation named by `X-Interstorm-Conversation-Id` — it has to
  exist, belong to the calling agent and not be deleted, or a project-data route answers
  403 — and for a conversation without a project that conversation's account becomes the
  effective principal for permission gates, activity origin and created-by attribution.
- **A gateway-backed provider reaches the gateway.** An agent on a provider Goose
  implements natively but pointed at the Interstorm gateway exported that native provider,
  so Goose dialed `generativelanguage.googleapis.com` with a gateway key and the turn died
  on "API key not valid". The runner keeps a native provider only when the host really is
  that provider's own and otherwise runs the request through Goose's OpenAI client. A
  project's sandbox environment is shared, and the first agent to attach used to freeze
  its provider into the container for every later one: an attach with a different provider
  now re-bakes an idle environment and refuses as busy while another conversation is
  running, instead of marking a shared environment as errored under a live turn.

## [1.2.3] — 2026-12-29

### Added

**The studio preview shows and edits a page's own source.** The preview could
draw a page but not let its owner look at the file behind it. A Code view beside
the preview reads the active page's workspace file — `src/pages/*.astro` for a
custom page, `src/content/pages/*.json` for a kit template — through the new
`GET/PUT /projects/{projectId}/sites/{siteId}/pages/source` route, edits it in
place and saves the whole draft back with an auto-committed workspace write,
republishing the frame. Reading sits on `sites:read` and writing on
`sites:write`, so a visitor without write permission sees the source read-only
with no Save action. Empty source, markup over 256 KiB and an entry that is not
a JSON object are refused in the browser before the request leaves it, with
the same caps the API enforces and its `SITE_PAGE_SOURCE_*` error codes: a
missing file, an unsafe path or unsupported extension, an over-cap body, and
the kit's own generated markup, which is not editable through this view.

**A page can be created from an existing source file.** The create dialog
accepts a local `.astro`, `.html`, `.md` or `.mdx` file instead of a kit
template: the file is previewed before submit, capped at 256 KiB, and sent as
`source` + `source_ext`, which writes the markup as a custom page under
`src/pages` (an omitted extension means `.astro`). The template picker hides
while a source is attached, and removing the file brings it back.

**The header and footer have a visual editor, page by page too.** The chrome
tab is now laid out as the page reads, with a live header and footer preview: a
logo (upload into the site library, pick from it, or remove), the menu as an
ordered list with page suggestions and add, remove, reorder, the header call to
action with either a link or a named lead form as its target (only the chosen
target travels), footer contacts, socials and the legal line, and the global
show/hide switches that remove the flag rather than store it. Below it a Pages
section toggles header and footer on each template page through the new
`PATCH /projects/{projectId}/sites/{siteId}/pages/chrome` route, which writes
`hideHeader`/`hideFooter` into the page's `pages` entry and auto-commits; a
workspace whose kit schema predates the flags gets the kit re-applied first so
the write is not silently stripped. The pages inventory now carries
`hide_header`, `hide_footer` and `toggleable`.

**Content import writes kit pages on a kit site.** A site running the kit lists
its pages as the `pages` collection, not as a blog, so content import used to
write markdown into a collection the studio never listed. It now writes the
kit's pages JSON: the route picks the entry path (`home.json` for `/`,
`blog/intro.json` for `/blog/intro`), the extracted blocks become the kit's
hero and sections, pictures land in the page's own image folder, a route an
owner file already serves is skipped with the reason in the report, and the
starter's demo index is replaced when the import writes the site root. The
import panel and wizard drop the collection picker on such a site, label a page
by its route alongside its entry path, and refresh the workspace-backed reads
when a pass settles.

### Fixed

- **Font archives upload to the site.** The branding panel compared every chosen
  file — the `.zip` archive included — against the 4 MiB single-face ceiling, so
  a font package never left the browser, and the refusal was printed up in the
  favicon block where nobody saw it. The archive is now bounded by the 32 MiB
  package budget the service enforces, single faces keep the 4 MiB bar, and font
  errors render right under the upload controls. The gateway capped every
  non-storage request at 10 MB while the API accepts ~43 MiB of base64 font
  payload, so packages past ~7.4 MiB got a 413 before reaching the API; all
  three Caddyfiles now give the fonts endpoint a 64 MB ceiling, and the API
  answers a body over its own cap as `SITE_FONT_TOO_LARGE` and malformed JSON as
  `BAD_REQUEST`, which the panel maps to the package-too-large message.
- **The favicon preview and its workspace apply agree.** The branding panel
  previews the favicon with the row `updated_at` as a cache-bust, and every
  favicon write (upload, from-url, clear) answers with the workspace outcome
  `applied`/`reason`/`detail` like the branding save, warning the user when the
  site files did not follow. The kit brand script rewrites existing icon links
  in starter and owner files to the uploaded `paca-favicon` with the original
  kept in `data-paca-orig` and restores them when the favicon is removed;
  `SiteHead` falls back to a starter `public/favicon` and emits the type from
  the extension.
- **Mail OAuth settings load again.** The API registers the mail OAuth
  application routes inside the `/admin` group, at
  `/api/v1/admin/settings/mail/oauth`. The settings screen called
  `/api/v1/settings/mail/oauth` and showed a load error on the resulting 404.
  The client now asks the admin path, with a regression test for the list, save
  and delete URLs.

## [1.2.2] — 2026-12-27

### Added

**The site studio keeps an archive of its chats.** A chat started from a site was
reachable only while it stayed the open one: the column rendered a single
conversation, the query fetched twenty rows and never asked for more, and opening
the composer hid everything else. The chat column now carries its own history —
every chat of the site, newest first, each row showing the status of its last turn,
the time it last moved and a snippet of its last message, with open, rename-in-place
and delete beside it; "Show more" pages through the rest, "New chat" opens the
composer without closing the list, and deleting the chat that is open falls back to
the newest one. Names are made on the server: the first message of a session titles
it, the first real turn of a draft session titles it too, and a name that already
exists — a goose auto-title or a manual rename — is never overwritten. The snippet
arrives as `last_message_snippet` on the conversation payload, read from the last
text event with no migration, and `updated_at`, which apps/web had declared all
along, is finally sent.

**Header and footer have a settings tab of their own.** The kit's `<head>` and
footer used to be editable only as raw JSON in the CMS. A new tab in the site's
settings edits the same `src/content/site/site.json` entry through the existing
content-entry API — no table, no endpoint: site name, description, share image,
logo and home link; the menu as an ordered list of label and href pairs you can
add, remove and reorder; the header call to action with its optional form; the
footer's contacts, social links and legal line. Saving runs the same path the CMS
uses, so the schema validates inside the environment and the commit is automatic; a
site whose kit was never applied is offered to apply it instead of an empty form,
and a reader sees the same screen without the writes.

**Library pictures are stored per page.** Everything the agent generated and
everything a user uploaded landed in one flat `public/images` folder, where a
twenty-page site loses track of which hero belongs where. Each page now owns
`public/images/pages/<page>/` with its own metadata file: the library filters by
page, uploads and generations name the page they write into, and the URL follows the
folder, while the root keeps serving every older picture exactly as before. The
content editor's picture fields gained a picker over that folder — preview, choose
from the page's own library, upload into it, generate into it — with "all site
pictures" one toggle away.

**Imports read a page the way a browser does.** Both import modes now render every
selected page in the site environment's Chromium before writing it, and the render
is what the pass trusts. Content entries are built from the post-JavaScript DOM, and
a lazy picture that never had a `src` still reaches the page's own image folder,
because the browser's network log names it. HTML import decides a page's shape by
what the render showed rather than by reading its markup: a page the server sent
complete keeps its own HTML and runtime, with resources localized from the static
links and the network log together, while a JavaScript shell is mirrored as the DOM
it produced with the app's scripts stripped and its structured data kept — carrying a
warning and the list of external API origins it would still call, so nobody is told a
shell page works offline. Files the page's own script downloaded are mirrored at the
paths it will ask for again, and a mirrored chunk can never shadow a site route. When
the render fails the page degrades to the static read and says so instead of vanishing.
The diagnosis — server or client, script and origin counts, the page's own console
complaints, its palette and fonts — rides in the import ledger as JSON, without
screenshots and without a migration, and the import history shows it per page.

### Fixed

- A site whose environment had its host ports assigned during boot left the preview
  answering 502. Starting an existing container cannot add the port bindings the
  reconciliation had just recorded, so the API saw a forward with a host port and no
  restart pending and skipped the restart the preview depends on. The bridge now
  reports whether it assigned any port, and a start that reused a container flags the
  environment as needing a restart.
## [1.2.1] — 2026-12-26

### Added

**The site preview opens over HTTPS.** On an HTTPS installation the studio built
its preview URL from `PORT_FORWARD_HOST` and the forward's host port, so a TLS
page tried to embed a plain-HTTP frame: the browser refused it and the preview
went blank next to a header that said the site was ready. `POST
/projects/{projectId}/sites/{siteId}/preview` now answers with the address itself
(`preview_url`), and over HTTPS that address is `https://pv-<id>.<base domain>` —
a host-matched route the API registers inside the gateway's public Caddy server,
which puts it under automatic HTTPS exactly like a published site and stamps
`X-Robots-Tag: noindex, nofollow`. Nothing new has to be opened on the firewall:
the traffic arrives on the gateway's existing 443. `*.<base domain>` DNS and a
wildcard certificate remain an operator prerequisite. Plain-HTTP installations keep
the direct `http://<host>:<port>` link, and an HTTPS installation with no base
domain gets no URL at all rather than one that would be blocked. Manual port
forwards on an environment's Connect page are deliberately untouched — only the
studio's own preview is proxied. See
[docs/architecture/sites-studio.md](docs/architecture/sites-studio.md).

- **Port-forward ranges are chosen, not guessed.** `install.sh` and `upgrade.sh`
  now write `PORT_FORWARD_HOST`, `PORT_FORWARD_RANGE_START` and
  `PORT_FORWARD_RANGE_END` themselves: the first free 100-port window from 2300
  up, skipping ports that already have a listener on the host (including Docker's
  published ports) and the SSH bastion range. A key that is present but empty in
  an existing `.env` still means "off" and is left alone; explicit overrides are
  used as given.
- **Helm parity for site hosting.** New `sites` and `sitesHosting` values give
  the chart the shared `sites_hosting` volume the API writes and the gateway
  reads, its own ClusterIP Service for Caddy's admin API (so a public
  `LoadBalancer` can never expose config writes), and the four `INTERSTORM_SITES_*`
  variables the API needs. `ingress.extraHosts` routes the wildcard to the
  gateway alongside the main host. Without the shared volume the API would
  report hosting as configured and write into storage nobody could serve.
- `internal/portcheck` asks the host which ports are taken before the database
  hands one out: `net.Listen` per port on Docker, the sandbox namespace's
  `NodePort` list on Kubernetes.

**A failing request can be reported by mail.** Someone who hits an error used to be
handed a GitHub issue link, which is dead weight on a self-hosted workspace. The report
button and the toast action now open a form whose letter reaches the operator's mailbox:
the browser keeps a ring buffer of console errors, unhandled rejections and failed
requests keyed by their `X-Request-ID`, the API adds the matching window of its own
server log, and the report lands in the `feedback_reports` queue (migration 000154) for
a worker that mails it and retries whatever the server refused.

- **Delivery is configured in the admin, not in the environment.** A singleton
  `feedback_settings` row holds the SMTP server (STARTTLS, implicit TLS on 465, PLAIN and
  LOGIN auth), the sender and the recipient list; a superadmin edits it on an Error
  reports tab guarded by the new `settings.feedback:write` action, the password is sealed
  with `ENCRYPTION_KEY` like every other stored secret, and a test letter proves the
  settings before a real report depends on them. `GET /branding` publishes
  `feedback_delivery_ready`, so the affordance only shows where mail can actually go out.
- **Reports stay bounded.** Fields are validated and sanitised, the reporter snapshot is
  taken server-side rather than trusted from the client, and a per-account hourly limit
  keeps one broken screen from filling a mailbox.

### Changed

- `AssignHostPort`/`AssignSSHPort` take an exclude list, and a create or restart
  that fails with a port-allocated error releases the conflicting rows and
  retries once with a freshly probed set, instead of failing the environment on a
  port something else had already taken.
- The studio's preview hook stopped assembling URLs from the environment's
  config: it polls `POST .../preview` while dependencies install, and follows
  what the server returns — including "restart pending", which keeps its Retry
  banner.

### Fixed

- A site whose environment predated port forwarding left the preview broken with
  no way out: its forward row carried no `host_port`, so nothing ever published
  the dev-server port. The preview now adds the forward it needs and restarts the
  environment to apply it before launching the dev server.
- Site slugs starting with `pv-` are refused — that prefix belongs to preview
  hosts, and a site owning one would have its route overwritten by a preview.
- The gateway answers a preview's dev server as `localhost`. Vite, and so Astro,
  refuses a `Host` it was not told about and replied `403 Blocked request` to the
  `pv-` name, which exists only on the gateway, so the proxied preview would have
  been a blank frame in production. The preview route rewrites the upstream `Host`
  to `localhost`: content answers, a developer's own host guard stays in place, and
  no `server.allowedHosts` has to be written into the site itself.

## [1.2.0] — 2026-12-25

### Added

**The site studio.** A site's detail page stacked twelve panels in one column, so
the everyday path — look at the site, tell the agent what to change, publish —
made the owner scroll for it. It is now a shell with three tabs under
`/projects/{projectId}/sites/{siteId}`: the studio (live preview, the assistant
chat bound to the site's own environment, a strip of the site's pages, and
click-to-edit on the preview itself), settings (the panels that need a form,
including content collections and leads) and dev (the workspace files, external
publishing, the import wizard). See
[docs/architecture/sites-studio.md](docs/architecture/sites-studio.md).

- **One publish pipeline.** A site's versions now live in its own workspace git
  rather than in GitHub, which becomes an optional mirror: the platform commits
  every edit locally (`interstorm-agent` as author), so the pipeline works with no
  remote at all and a refused push never blocks a publish. Every write — a CMS
  save, a new page, an image, an agent's edit — ends in one queue instead of a
  bespoke deploy call: a three-second debounce so a burst of saves costs one
  build, coalescing so a write that lands mid-build schedules exactly one
  follow-up, and a single per-site slot shared with the «Опубликовать» button and
  the push trigger. A failed pass writes a `failed` row and stays failed rather
  than retrying against a broken build — only a build the studio killed by
  restarting its environment is run again, once: either the process died before it
  could report anything, or the exec came back naming a container that no longer
  exists, and neither says anything about the site. A restart
  closes the rows it abandoned and re-queues any site still ahead of the live
  tree. Migration 000153 adds
  `site_deploys."trigger"` (`manual` / `auto` / `push` / `rollback`) and turns
  auto-publish on for platform-hosted sites; an existing site keeps whatever its
  owner had chosen.
- **`GET …/sites/{siteId}/publish-status`** joins the site row, the deploy ledger,
  the hosting volume and one bounded git probe into the single pollable read the
  header needs: the address the site answers on, whether the workspace is ahead of
  it (`needs_publish` compares commit times, so a rollback does not read as
  unpublished work), and which pass is in flight. An environment that is stopped
  costs one empty git half, never a failed read.
- **Pages and inline editing.** The route inventory is a live dump of the
  workspace — the kit's `pages` collection entries, which are editable field by
  field, and the `.astro` files the kit does not own, which are listed and
  previewed but never clicked into — so a page an owner added by hand, an agent
  generated or the studio created appears without a row to keep in sync. The kit
  marks each editable node with `data-paca-field`/`data-paca-kind` and writes
  `src/paca-kit/kit.manifest.json` describing every field it marks, so a kit that
  grows a field needs no frontend change; the popover's editor is placed by the
  preview's own `fieldRect`, and the message stream is accepted only from the
  preview's origin and its live iframe window.
- **Forms in the page.** A kit form carries `data-paca-form`, and clicking it
  opens that form's fields, destination and submissions without leaving the
  preview. The named-form routes and the leads panel are unchanged.
- **Version history.** The header's sheet lists the deploy ledger with its date,
  status, trigger and sha, marks what is live, and rolls any successful commit
  back through the existing endpoint.
- **Import wizard** — source → what we found → transfer → done → open in the
  studio — entered from the create dialog and from dev. It migrates a site into
  the kit's shape instead of copying foreign markup, so what arrives stays
  editable.
- **E2E**: `apps/e2e/tests/projects/sites-studio.spec.ts` drives the whole path —
  create a site, open the studio, add a page, edit it inline, watch the automatic
  publish, fetch the live `{slug}.{domain}`, roll back, and start a second
  chat on a site that already has one.

### Changed

- `commit_site` answers `{committed, sha, pushed}` and the queue publishes what it
  committed, so no agent tool triggers a deploy directly.
- A site's conversations are filtered by the site's `environment_id`, so two sites
  in one project no longer share a chat history.
- The studio's agent panel and the standalone preview panel are gone: the chat and
  the preview live in one screen now.

### Fixed

- **Chats from another site's studio.** The site conversation list was not scoped
  to the site's environment, so the assistant of one site could show the history of
  another.
- **Every site content operation died with "argument list too long".** The API
  ships its embedded workspace scripts to the site's environment as one `bash -lc`
  argument, and Linux caps a *single* argument at 128 KiB regardless of the total
  environment size. The studio's page and kit scripts pushed the bundle past that
  ceiling, so the preview, the page list, the manifest, the image library and the
  brand pass all failed at once. The payloads now travel gzipped and base64-encoded
  (the launch is ~70 KiB, half the ceiling), and a test asserts it stays that way.
- **Auto-publish failed on every kit-generated site.** `SiteFooter.astro` built its
  contact lines in a frontmatter helper that returned markup, but Astro's
  frontmatter fence is plain TypeScript and does not parse JSX — `astro build`
  stopped with "Expected `>` but found `Identifier`". The ternaries are written in
  the template again, and a guard test rejects JSX in any generated frontmatter.
- **The kit's catch-all route broke the build.** `getStaticPaths` read two
  constants declared beside it in the frontmatter; Astro hoists an `export` into
  the module scope, where those declarations never ran, so the build failed with a
  bare "SHADOWED is not defined". Everything the function needs is now inside it,
  the shadow test uses `Set#has`, and the generated function is executed on its own
  in a test.
- **The deploy ledger never said what started it.** Migration 000153 added
  `site_deploys."trigger"` and the studio renders it, but the response view dropped
  the column, so the ledger's source column and the version-history badges were
  silently empty. The field is part of the contract now, with a test on the wire
  shape.
- **The studio header's status overlapped the site's name.** A right-aligned flex
  row whose content cannot shrink further overflows to the left, so at narrow
  widths the publish indicator landed on top of the title and the buttons. The
  row wraps now.
- **A freshly provisioned site could not be previewed or published.** `npm create
  astro --install` reports a failed install as a warning and still exits 0, so a
  workspace reached `ready` with no `node_modules`; the preview then started the
  astro that npx fetched for itself, which cannot resolve the project's own
  imports and dies mid-boot, and `astro build` failed the same way. Provisioning
  installs the dependencies after the scaffold, and `preview-dev.mjs` runs only
  the astro inside the project — when an install outlives the call it answers
  `ready:false, installing:true`, so the studio waits for the npm it started
  instead of showing an empty frame.
- **A new site never published itself.** Migration 000153 switched auto-publish on
  for the sites that already existed, but the creation path writes its own column
  list, so every row created afterwards arrived with `auto_deploy = false` and the
  queue refused to build it: the studio kept reporting unpublished changes and only
  the manual button did anything. A new platform-hosted site is created with
  auto-publish on, which is what the single pipeline means.
- **Opening a preview could fail the publish that was already running.** The first
  preview of a workspace adds a port forward, and Docker publishes it by recreating
  the environment's container — which kills the `astro build` of a publish pass that
  started a second earlier. A killed build returns a failed exit with no output at
  all, unlike a real one, whose script tails its own log; the pass now repeats such a
  build once the environment is back, so the version history stops recording
  failures the owner never caused. The same restart has a second signature — an exec
  aimed at a container that is already gone, answered `No such container` — and that
  one is retried too, while every other exec refusal keeps its failure. The retry first
  waits for the environment to answer an exec, not merely for its status row to say
  `running` — compose returns while the replacement is still being created under the old
  id, so a retry aimed at the row lands on the corpse of the container it replaced.
- **Placeholders reached the screen as literal text.** i18next interpolates
  `{{param}}`, but ten site strings were written with a single brace, so the rollback
  confirmation offered to move the site to commit `{sha}`, the page strip named the
  route `{route}`, and the language panels said `{locale}`. All ten are fixed in
  every locale, and the locale test now rejects a single-brace placeholder in any
  translated string, in any namespace.
- **The rollback was described as something it is not.** Rolling back rebuilds a past
  commit in a detached git worktree beside the workspace, so the main checkout — and every
  commit made after the version being returned — survives. The version-history hint and
  its confirmation both promised that the *workspace* moves to that commit, which would
  have told an owner their newer work was being thrown away. Both now name what actually
  changes: the site's live address.

## [1.1.1] — 2026-12-24

### Fixed

- **The named-forms migration applies on upgrade.** The 000152
  backfill cast bound to the last string literal of the concatenated
  JSON, so Postgres rejected it with "invalid input syntax for type
  json" and every upgrade to 1.1.0 stopped at the migration step. The
  cast now wraps the whole concatenation; the CI upgrade rehearsal
  that caught this is green again.

## [1.1.0] — 2026-12-23

### Added

The second wave of ports from upstream Paca (v0.23.0) opens here. Same
procedure as the first wave below: one pull-request diff per entry, applied by
hand where our tree has diverged, and rebranded where the upstream text carried
the old product naming.

- **`StringNotLike` is available to a policy condition.** The operator is true
  when the attribute is absent or does not match the glob, which is what a
  "must not be set" rule needs. The Analyst role moved its draft restriction
  onto it inside `RefineDrafts` and dropped the two `Deny` statements that made
  a member with Editor too — a refinement task with an assignee or a sprint was
  refused for both roles, not only for a draft (upstream #872, migration
  000149).
- **An unsent comment survives a reload.** What was typed into a task's or a
  document's comment box was lost by a refresh, by a click on the backdrop and
  by switching to another entity. It is kept per user, project and entity,
  restored when the pane opens again, expires after two weeks without a change,
  goes away on logout, and is cleared by the send itself — including a send
  whose pane had already unmounted (upstream #949).

### Fixed

The first wave of ports from upstream Paca (v0.22.x - v0.23.0). Each fix was
applied as its own pull-request diff against our tree and rebranded where the
upstream text carried the old product naming; upstream numbering is given per
entry.

- **A deny on one child no longer hides the allow above it.**
  `iam.PossiblyAllowed` answered "nothing can match" as soon as a deny pattern
  covered the concrete path, even where a wildcard grant reached it and only
  this one child was refused — so a list could be rejected while its parent was
  readable. The helper now tracks wildcard allows, allowed children and denied
  patterns separately and returns false only for an unconditional deny
  (upstream #1002).
- **A Bool policy operand with more than one value is refused at validation.**
  A `Bool` condition given several values used to save and then never evaluate
  correctly; the validator rejects it with the count it found (upstream #1004).
- **The ACP bridge stores its connection only after the handshake.**
  The websocket was published before `hello_ack` had been read, so frames
  queued against a connection the server had not accepted yet
  (upstream #1014).
- **A late heartbeat cannot vouch for a replaced ACP session.** When the
  presence key had already lapsed, `Heartbeat` rewrote it for whichever agent
  id asked. It now takes the connection's session id and restores the key with
  SETNX only while that session is still the registered one, so a connection
  that has been replaced can no longer keep a newer one alive (upstream #878).
- **A turn that produced nothing says so.** An agent reply made up only of
  metadata updates (`available_commands_update`, `session_info_update` and the
  rest) ended as an empty message the user could not act on. Such a turn is now
  finished as a failure with a retryable text (upstream #905).
- **A NUL byte no longer drops a conversation event.** Postgres rejects
  U+0000 inside jsonb (SQLSTATE 22P05), so one NUL in a tool's output lost the
  whole event silently. `jsonbSafeEventPayload` rewrites the escape to U+FFFD
  in both services/api and services/agent-runner, at the single point where
  events are turned into rows (upstream #836).
- **An editor's late save is still recognised as its own.** A save stalled on a
  bad link could reach the collab hub after its socket had left the room, where
  it was merged as an external write and inserted the editor's blocks a second
  time. The hub now remembers up to fifty departed sockets per room for ten
  minutes (upstream #824).
- **Git text is cut on rune boundaries.** Router output, provider detail
  strings and the generated git prompt were truncated by byte count, which
  split multi-byte characters and corrupted the text that followed
  (upstream #851, #854, #932).
- **A review that arrives first no longer fails the webhook.** Review actions
  carry no change-request lifecycle state, and storing the empty state broke
  the `git_change_requests` check constraint, sinking the entire delivery. An
  unseen request is now recorded as open (upstream #935).
- **Automation conditions on story points and numeric custom fields.**
  `story_points` answered "is empty" but never "is not empty", so a rule on
  populated points never fired, and a number stored as text failed every
  numeric operator because it was never parsed. Both are fixed, the latter in
  the shared `toFloat`, so custom-field comparisons gain it too
  (upstream #881, #884).
- **A search snippet is located in the text it shows.** The MCP search tool
  took its index from a lowercased copy while returning the original, and
  lowercasing can change length, shifting the highlight. Matching is
  case-insensitive on the original now (upstream #882).
- **BlockNote tables reach the CSV export.** A table block used to contribute
  nothing; each row becomes one tab-separated line (upstream #952).
- **A task type cannot be renamed into a reserved system name.** The rename
  path accepted what the create path rejects (upstream #890).
- **A view reorder listing the same id twice is rejected.** The duplicate
  silently left another view at a stale position (upstream #892).
- **Plugins served from the configured host load behind the SSRF guard.** The
  plugin loader refused any private address, which is exactly what a LAN or
  split-horizon deployment's own gateway is, so plugin MCP tools never loaded.
  The host is compared as hostname plus effective port against the operator's
  base URL, and the same comparison now backs the `http://` trust decision
  (upstream #831).
- **A toast puts its action under the message.** The action shared a row with
  the text and squeezed it to a word per line wherever the translated label is
  longer than the English one (upstream #887).
- **An uncapped Valkey stream no longer grows the instance out of memory.**
  Both writers appended without a bound: the agent event stream and the api's
  activity, trigger, assignment, plugin, automation, sprint and
  conversation-status streams are trimmed approximately at 100,000 entries
  (50,000 for conversation status, so both writers bound it the same way), with
  `AGENT_EVENTS_STREAM_MAXLEN` and `agentRunner.eventStreamMaxLen` to change it.
  A stream is only an event history - the conversation is read from the database
  (upstream #981, #986).
- **A plugin that loops in its own memory no longer freezes the API.** Each
  plugin's wazero runtime is built with `CloseOnContextDone`, so
  `MaxCallDuration` and a cancelled caller can interrupt generated machine code;
  without it a runaway plugin was never preempted and could hold a
  stop-the-world phase, taking the whole service down with the health endpoint.
  A terminated instance is rebuilt on the next call, and one deadline covers the
  payload write as well as the export, since that write runs the plugin's own
  allocator (upstream #937).
- **Two more read shapes for a sensitive column are refused.** A wildcard
  between the table and its alias (`FROM users * u`) parsed as a missing name, so
  the alias was never recorded and a whole-row leak like `SELECT to_jsonb(u)`
  passed the checker; the star is stepped over and the alias tracked now. A table
  alias list (`FROM users u(c1, c2)`) renames columns the checker cannot see
  through, so naming one of them is rejected outright (upstream #1013).
- **A wrong GitHub App organization is caught in the dialog.** The field is
  checked against GitHub's own login rules - at most 39 characters,
  alphanumeric, no leading or trailing hyphen - so a display name typed there is
  refused locally instead of after a round trip to github.com. When the provider
  still rejects the flow, its message is shown under the fixed error text, which
  is the only way to tell "organization not found" from "insufficient
  permissions" (upstream #919).
- **A task cannot be parented to a task of another project.** Creating a task,
  or updating one whose parent actually changes, resolves the parent and refuses
  one that is not a task of the same project. An unknown id and an id from a
  project the caller cannot read get the same `TASK_PARENT_NOT_IN_PROJECT`, so
  the answer cannot enumerate other projects' tasks, and rows written before the
  rule stay editable (upstream #940).
- **Missing project membership asks to join instead of returning a bare 403.** A
  caller who holds the action through a workspace-wide role but is not a member
  of the project hit the repository's `ErrMemberNotFound`, which reads as a
  deleted row or a bad uuid. `PROJECT_MEMBERSHIP_REQUIRED` is emitted from the
  shared helper the plugin, task, document and comment handlers use, and the chat
  view turns it into "add your account on the project's Team page"
  (upstream #951).
- **Linking a task authorizes the task the link points at.**
  `POST /projects/{p}/tasks/{t}/links` only checked `tasks:write` on the task in
  the path, so a member could attach - and then list - any task id, including one
  their role hides. `target_task_id` is authorized for `tasks:read` before the
  handler runs, and an unreadable target is refused exactly as a nonexistent one
  is, so the answer cannot probe ids (upstream #995).

The second wave of ports from upstream Paca (v0.23.0).

- **A name limit counts characters, not bytes.** The workspace brand name, the
  API key name and the SSO provider's display name were measured with `len()`,
  so a Cyrillic value was refused after a third of the 100 characters the field
  promises; the agent context item title made the same slip against its
  500-character cap (upstream #883, #888).
- **A due-date trigger fires by the UTC clock.** `due_date_reached` compared the
  task's calendar date with `NOW()`, and the date arithmetic is promoted against
  the session zone, so the firing moment moved with the server's timezone: at
  UTC+14 a task due tomorrow was already due, at UTC-12 a task due today stayed
  undiscovered until noon (upstream #972).
- **A sprint cannot end before it starts.** Neither create nor update compared
  the two dates, so a reversed pair was stored and every consumer of the sprint
  window had to guess what it meant. `SPRINT_DATE_RANGE_INVALID` is returned
  now; an update is checked only when it touches a date, and a sprint may still
  end on the day it starts (upstream #886).
- **A cut export name no longer ends in a dot.** A title over the byte budget
  was trimmed of spaces only after the cut, so the path segment kept a trailing
  dot — which extractors and Windows hide, leaving the file on disk with a
  different name from the one in the zip (upstream #953).
- **A comment refuses block types the editor cannot render.** The payload only
  had to be an array of objects carrying a `type`, and one unknown type takes
  the whole editor view down while it renders. The validator now lists the
  types our editor really registers — BlockNote's default specs plus `mermaid`
  and `annotationCard` — and walks nested children (upstream #838).
- **A mention is found wherever the editor can put it.** `Block.Content` was
  typed as a slice of inline content, so a single table block failed the outer
  unmarshal and the comment yielded no mentions at all: no notification, no
  agent trigger. Nested children were never walked either, and the cells of a
  table were never searched once the outer pass survived. Content stays raw per
  block, an unreadable block is skipped, and children and table cells are
  visited recursively (upstream #846, #956).
- **A table no longer empties a comment's text.** Both comment-to-text helpers
  had the same typing slip, so a mention reached its notification with no text
  and an agent was started with an empty message. Each block is decoded on its
  own now, and the paragraphs around it still arrive (upstream #958).
- **A saved document ends where its text ends.** Trailing empty paragraphs and
  the trailing spaces of the last run were stored, and the editor renders text
  with `white-space: pre-wrap`, so a few Return presses left a gap nobody could
  delete. The trim drops every trailing whitespace-only text block, trims the
  last run, walks into nested children, and leaves blocks that are not plain
  text alone (upstream #840).
- **`list_tasks` keeps its cursor where a cap cannot cut it.** Every row was a
  whole task body and the "call again with cursor=…" line came after the list,
  so a size-limited client truncated the response before the cursor and
  pagination simply stopped. Rows are a compact summary unless
  `includeDescription` is set, the count, the total and the cursor are printed
  first, and the base64 cursor is url-encoded so that a `+` in it no longer
  reaches the server as a space (upstream #805).
- **Text inside angle brackets survives the Markdown conversion.** The MCP
  converter ran Markdown through the editor's own parser, which treats `<…>` as
  raw HTML: `Close the <store> on <day>` lost both bracketed words and
  `<!-- note -->` took the sentence with it. Conversion now goes through a
  remark tree with the HTML parser switched off (upstream #849).
- **`list_tasks` and `search_tasks` take a null `sprintId`.** Both described
  "pass null to list the backlog" and their runtime validators accepted it, but
  the JSON Schema they advertised declared the field a plain string, so a
  client that trusted the contract could not send the one documented value
  (upstream #880).
- **Sprint date fields ask for an RFC 3339 timestamp.** "ISO 8601" invited a
  date-only value, which the API cannot decode into its `time.Time`, so
  `create_sprint` failed with a request error instead of creating anything
  (upstream #885).
- **Project membership tools take the member ID.** `update_project_member_role`
  and `remove_project_member` named their argument `userId` and pointed at
  `list_project_members`, but the endpoint resolves a project member id, which
  differs from the user id for every human member. A caller still sending the
  user id now gets a schema error rather than a request that cannot match
  (upstream #889).
- **`update_task_type` can clear the icon, colour and description.** The
  endpoint distinguishes an absent field from an explicit null precisely so that
  null blanks the stored value — which is how the web UI does it — but the tool
  accepted a string only, so an agent had to invent a placeholder
  (upstream #891).
- **A pipe in a table cell survives an export round trip.** BlockNote escapes
  `|` only inside code, so cell text with a pipe was written raw and reading it
  back split the cell and shifted the rest of the row, growing the table on
  every pass (upstream #970).
- **A file name that starts with two dots is not an escape.** Both path checks
  refused any relative path beginning with `..`, so `..notes.md` inside an
  allowed root could not be written, and its leftover `remote_copy` survived a
  pull. A path that actually climbs out is still refused, and both checks share
  one predicate now (upstream #957).
- **A cleared multi-select counts as empty.** Clearing every option leaves the
  field stored as an empty list, and the condition evaluator called only `nil`
  and `""` unset — so a rule waiting for a cleared field never fired, while the
  task list filter already counted an empty array as no value
  (upstream #954).
- **Two active projects cannot share a task ID prefix.** Prefixes differing only
  by case both resolved, so a key like `PAY-12` answered with whichever project
  the lookup reached first, and a soft-deleted project still answered for its
  prefix. A partial unique index makes the prefix unique among active projects
  ignoring case, the API answers `409 PROJECT_PREFIX_TAKEN`, and a generated
  prefix retries with a numeric suffix (upstream #780, migration 000147).
- **An agent handle is unique across the workspace.** Handles were unique per
  project and, separately, among global agents, so inviting a global agent into
  a project that already had a project-scoped agent of the same handle collided
  at invite time, where `@`-resolution is handle-based. Migration 000151
  deduplicates the live handles — oldest keeps its name, the rest become
  `<handle>-2`, `<handle>-3` — and then constrains them (upstream #977).
- **Roles keep the read actions their own templates grant.** The shipped
  templates offer `connections:read` and, for Analyst, `sites:read`, but the
  policies frozen into migrations 000082 and 000098 predate those actions, so a
  project created before them had a role that could not list data connectors.
  Migration 000150 adds them back; only the two roles that can drift this way
  are touched (fork-local, found while porting #872).
- **A review bot can talk to the agent that opened the change request.** The
  blanket "bots never start runs" guard dropped bot reviews of an agent's own
  pull request, so the agent never learned what the reviewer asked. Bot feedback
  is an exception now, limited to the owning agent's own-CR-feedback trigger,
  and the loop guard moved with it: a post the agent itself caused is recognised
  by the comment index first and by the attribution footer second
  (upstream #870).
- **The add-skill dialog keeps its buttons on screen.** The dialog sized itself
  to its content, so on a laptop the skill textarea pushed Save and Cancel past
  the fold and there was nothing to scroll. It is bounded to the viewport now
  and scrolls in its body, while the textarea keeps a height of its own
  (upstream #976).
- **A plugin that threw once is not broken for good.** The error boundary around
  a remote component had no key, so React kept it mounted: navigating to another
  plugin exposing the same component name, or to a second component of the same
  plugin, still showed the old error. The boundary is keyed on the remote entry
  and the exposed name, and a props-only change still keeps the component
  mounted (upstream #989).
- **A document save says what it was based on.** A content save sent the whole
  block tree and nothing about the version it read, so whoever wrote last
  quietly replaced whoever wrote first — a second tab, a second person, an
  automation. The save sends the hash of the content it read as an `If-Match`
  precondition; on 412 it adopts the server's hash only where nothing can be
  lost, and otherwise saves nothing, leaves the text marked unsaved and warns
  before overwriting (upstream #988).
- **A private Anthropic gateway is used.** Goose's anthropic provider reads its
  host from `ANTHROPIC_HOST`, while the environment builder only ever wrote
  `OPENAI_HOST`, so an agent configured with the named `anthropic` provider and
  a private base URL silently ignored that URL. Both sandbox backends now
  reconcile the variable the same way they do `OPENAI_HOST` (upstream #916).
- **The overdue branch of the home calendar respects its filters.** The window
  query OR-ed the overdue clause outside the base expression, and SQL's
  AND-over-OR precedence read it as `(base AND span) OR overdue`: deleted tasks,
  membership and project scope all stopped applying to that branch, so a
  calendar could list past-due tasks from a deleted project — and the people
  lookup for those rows failed the whole page (fork-local).

The third wave of ports from upstream Paca (v0.23.0): eight security merges,
each named with the advisory it answers, and nine ordinary fixes.

- **`GET /agents` no longer answers with a global agent's configuration.** It
  mounted the same handler as `GET /admin/agents`, so every signed-in caller
  could read each global agent's model, base URL, API-key presence, system
  prompt, git committer identity, MCP servers, skills, environment variable
  names and role summary — exactly the reconnaissance one needs before driving
  an agent through the chat surface. The listing has its own view and handler,
  and `ChattableAgentResponse` names the fields a chat may use and nothing else
  (upstream security merge 6f54686cc, GHSA-98xv-pw56-x8xj).
- **Configuring a global agent is a workspace right, not a project one.** Every
  route that edits an agent's settings, deletion, model credentials, bridge and
  MCP keys, avatar, MCP servers, skills, environment variables or git identity
  was gated with `agents:write` on `project/<P>/agent/<A>`. A global agent is a
  single shared row and credential set invited into many projects, so a role
  scoped to one project could rewrite it, mint its keys or delete it for
  everyone. Configuration routes now resolve the agent before authorizing:
  `agent/<A>` for a global one and `project/<P>/agent/<A>` for one the project
  owns, while `AgentUse` stays for reads, chat sessions and memories (upstream
  security merge afbdd47fd, GHSA-4g24-wfv6-mqg9 and GHSA-xxc8-ggm7-vmxp).
- **A plugin request that matches no declared route is refused by the host.**
  `PluginHandler.ProxyRequest` forwarded the request even when nothing matched,
  and the declared route is where a plugin's auth policy lives — middlewares,
  requireActions, project scope. The SDK normalises the path there and matches
  again, which let a project-prefixed variant of a gated global route run with
  no host-side policy while the host reported the plugin's own 404. An
  undeclared path now answers `PLUGIN_NOT_FOUND` and never reaches the runtime
  (upstream security merge 1d9499be4, GHSA-rpcg-5h3x-p743).
- **The task-link listing is scoped to the tasks the caller may read.** `GET
  /projects/{p}/tasks/{t}/links` answered from an unscoped query, so the page
  named every task linked to the requested one — id, number, title, status and
  type — including tasks the caller's IAM data scope exists to hide, and the
  total counted them too. Its two siblings in that repository already ran under
  `scopeSQL`; this one was missed, and the route gate cannot help because it
  authorizes the task named in the path, never the far side of its links
  (upstream security merge 5ab67ad8).
- **A global agent's credential is bound to role assignment.** The two key
  routes and their project twins asked for `agents:write` alone. A key
  authenticates its holder with the agent's platform roles, so an ADMIN — which
  holds `agents:write` on every global agent and no `roles:assign` — could mint
  a credential for a SUPER_ADMIN agent and act with authority it could not
  grant itself; nothing bound the mint to a session either, so a leaked agent
  key could mint more of them. They now require a JWT session and
  `HoldGlobalAgentRoles`, which asks for `roles:assign` on every platform role
  the agent holds (upstream security merge 8a73c1d4, GHSA-h3wf-x2v5-x7xf).
- **A project agent's credential is bound to project role assignment.** The
  credential of a project agent carries its roles inside that project, and the
  built-in Editor role holds `agents:write` on the project's agents with no
  `roles:assign`, so a project Editor could mint a credential for an agent
  holding project Admin and act with that authority — including adding a member
  as Admin, which the same routes were meant to make impossible.
  `HoldProjectAgentRoles` now guards both project routes (upstream security
  merge 5c28aef7, GHSA-ff88-f94w-7fqc).
- **An uploaded page that is really a script is served as a download.** Project
  files come from `/storage` on the app's own origin and the presigned URL
  carried a `Content-Disposition` only when the caller asked for a download,
  while the declared content type comes from the uploader: an uploaded
  `report.html`, or a `notes.txt` that is HTML under a different name, opened
  inline and ran script with the app's cookies. `storage.DownloadDisposition`
  is the shared answer — active content is always `attachment`, checked by type
  and by name because the type lies — and all three presigns use it (upstream
  security merge 784434d0, GHSA-6cw3-9qj7-7ch6).
- **A task cannot point at another project's sprint, task type or member.** The
  write took `sprint_id`, `task_type_id` and `assignee_ids` as opaque ids and
  stored whatever it was given, and an answer that distinguishes "belongs to
  another project" from "does not exist" turns the endpoint into a probe for
  objects behind other people's project boundaries. A missing id and a foreign
  id now give the same `TASK_REFERENCE_NOT_IN_PROJECT`, answered as 400, and
  the check runs before the row is written (upstream security merge 6fffdd84,
  GHSA-5v29-jg4g-whmm).
- **A transient git failure keeps the provider's own words.** A wasm git
  provider that dies inside a trap answers with a transient code and an
  explanation of which plugin broke and why; `providerError` flattened that
  into a bare 503 `GIT_PROVIDER_UNAVAILABLE` with a fixed sentence, leaving a
  status the platform returns for a hundred other reasons as the only trace.
  The handler already had `withProviderMessage`, which attaches
  `details.provider_message`, redacted and capped, but only the settings-page
  path used it, so every agent-facing operation lost the text (upstream #936).
- **A member who cannot edit the project is told that they cannot.**
  `GeneralSettings` sends `PATCH /projects/:id`, and a person who can open the
  page but holds no `project:update` right got a 403 that fell through to
  "Failed to update project. Please try again." — an invitation to retry an
  action that can never succeed, with no hint that the problem is their role.
  The missing `Forbidden` branch now answers with the no-permission message
  (upstream #907).
- **The project settings page is judged by a project-scoped permission.** The
  route decided its flags with `hasPermission(X) || hasProjectPermission(X)`,
  and the left side reads the workspace query, which answers actions on their
  platform roots: it does contain `projects:write`, `projects:delete` and
  `roles:write` for anyone allowed to create projects. Such a person, holding
  no role in this project, got an editable General form and a live "Delete
  project" button while the server answered 403 (upstream #908).
- **Avatar initials stay inside the box they are drawn in.** `EntityAvatar`
  sets its box and its font together, but that text size reached the initials
  only through inheritance while `AvatarFallback` declares its own `text-sm`,
  so a 20px avatar drew 14px glyphs that spilled past the circle — and a
  fallback is where every human without an uploaded picture ends up. The size
  is repeated on the fallback through a `FALLBACK_TEXT` map, with
  `leading-none` so the line box cannot push the glyph out vertically either
  (upstream #826).
- **A wide mermaid diagram scrolls instead of being clipped.** BlockNote
  renders a custom block's view as a flex item of `.bn-block-content`, a row
  flex container whose `min-width` resolves to `auto`, so the block grew to the
  SVG's natural width instead of stopping at the editor column and the clipping
  happened above the element meant to scroll. `w-full min-w-0` on the block's
  own box makes it shrinkable again, so the scrollbar lands inside the diagram
  where it belongs (upstream #842).
- **The gantt task column handle can be dragged along the chart.** It lived
  inside the sticky task-column header cell, which is `h-11`, so the grip was a
  44px strip at the top of a chart that can be thousands of pixels tall and the
  edge it was meant to drag was visible only above the header row. It is now
  rendered in a `pointer-events-none` overlay spanning the whole chart body,
  with a sticky full-height box inside it whose width follows the column; only
  the handle re-enables pointer events, so the overlay cannot eat clicks on the
  rows (upstream #922).
- **A new LLM agent starts on the presets' default model.** The create dialog
  seeded its model field with `claude-sonnet-4-5-20250929`, which Anthropic
  retires on 2026-11-30, while every Anthropic preset already named
  `claude-sonnet-4-6`. The literal became an exported `DEFAULT_LLM_MODEL` that
  the five presets, the dialog's initial value and its reset all read (upstream
  #822).
- **An over-long list column header is clipped, not overlapped.** The list
  view's column-header row gives every visible field a fixed-width cell, and a
  label longer than its column — normal for inflected languages — ran over the
  header beside it. Each dynamic cell now carries `truncate` plus a `title`
  with the full label, so the text is cut with an ellipsis and the whole label
  stays reachable on hover (upstream #896).
- **The board keeps its scroll position when a task modal opens and closes.**
  Opening a task rewrote `?taskId=` with `history.pushState({}, "", url)`: the
  empty state object dropped TanStack Router's `__TSR_key`, so scroll
  restoration cached the board under the bare href at whatever position the
  modal had left it — usually top-left — and snapped it back there on every
  close. The URL write now goes through one helper that keeps
  `window.history.state` and silences router subscribers while it runs, and a
  column that starts fetching after the view has loaded no longer unmounts the
  board (upstream #855).

### Changed

- **The bundled RustFS moved to 1.0.7.** Object storage is no longer pinned to
  the `1.0.0-rc.6` tag in the compose files, the e2e containers and the Helm
  chart dependency (upstream #857).
- **The due-date list and the run history have indexes, and runs can be
  pruned.** Neither the task list's due-date sort nor its `DueDateAfter` /
  `DueDateBefore` filters had an index covering `due_date`, and
  `automation_runs` had nothing for a retention delete reading "oldest finished
  run first". Migration 000148 adds both indexes;
  `AUTOMATION_RUN_RETENTION_DAYS` (default 0, keep everything) lets a worker
  prune finished runs when an operator asks for it (upstream #865).
- **`klauspost/compress` went to 1.20.2** in services/agent-runner and
  services/api (upstream #959, #962). Neither module reaches it in the build
  graph — it arrives only through testcontainers and `moby/go-archive` — and of
  #962's four bumps this was the only one the fork carries.
- **The browser extension builds on vite 8.3.7** (upstream #1015).

## [1.0.4] — 2026-12-20

### Added

- **Site branding — colors, favicon and a suggest-from-link flow.** The
  site detail grew a branding panel: the five identity colors (page
  background, surface, text, brand, secondary brand) with a swatch picker
  and hex input, a favicon uploaded as PNG/ICO/SVG/WebP or pulled from a
  public URL, and an automatic suggestion — send any address and the
  system reads the source site's colors and favicon and offers them for a
  one-click apply. Saving rewrites the site's Astro config and commits it.
- **Three themes per site, decided at creation.** Every site can ship the
  auto/light/dark theme set — follow the user's system, light and dark —
  picked by a checkbox in the create dialog (Russian locked as the default
  language, English optional, the rest added by hand) and toggled later
  from the branding panel.
- **Site typography: three font slots, uploaded packages, open fonts.** The
  branding panel also decides the faces for the three places a site sets type:
  body, headings and code. Each slot takes one of six system CSS stacks, a
  package the user uploads (a zip or loose woff2/woff/ttf/otf files whose
  family, weight and style are read out of their names) or an open font found
  by search in the panel and imported latin + cyrillic from the Google Fonts
  catalog. Imported faces live in object storage under the prefix of the site
  the way the favicon ones do, and brand.mjs writes them into public/fonts/
  with the matching @font-face block and --paca-font-* tokens, deleting only
  its own paca-* files.
- **JS-aware scanning and an HTML import mode.** Site scanning now renders
  pages that need scripts in a headless Chromium, so JS-driven sources
  discover properly; import gained a second mode that copies pages as
  authored HTML with working scripts instead of extracting their content.
- **AI materials page per site.** A library of Word/PDF/text files (with a
  per-site limit and extracted text for preview) that «Edit with AI» can
  check and attach to the agent's first message.
- **A louder way out of the preview.** The preview's open-in-new-tab link
  is now a labeled, highlighted button instead of a ghost icon.

### Fixed

- **An environment command that hangs no longer strands every later one.**
  `sandbox/docker`'s `Exec` read a container exec's output with a blocking
  `StdCopy` over a hijacked connection, and context cancellation has no effect
  on that read: a command whose process never exited pinned its goroutine, its
  context and — on the environment-command consumer — its semaphore slot
  and advisory DB lock for as long as the process lived. Everything queued
  behind it failed the same way, so a site died on `executor: environment is
  not ready (status=error)` while its container was healthy. The read is broken
  from `ctx` now (`copyExecStream`), which turns a cancelled waiter into a
  retried failure instead of a permanent leak, and the partial output is still
  returned because the diagnostic paths want the truncated tail.
- **A command orphaned by a restart answers instead of going quiet.** The
  consumer drains its own PEL backlog on startup (`reclaimPending`) and answers
  every leftover with "lost on restart" before acking it — never
  re-dispatching, since `create`/`start`/`restart_ports` have no idempotency
  guard. Before this, a command read off the stream by a process that died left
  its caller waiting out the full 10-minute budget, and the PEL grew across
  every restart. Each command's own context is bounded at 8 minutes, below that
  budget, so the normal slow-case outcome is an error reply services/api can
  act on rather than a wait nobody is going to answer.
- **A start that timed out no longer rewrites history.** `ExecuteStart` stamped
  `error` over the environments row whenever agent-runner failed to reply,
  including the case where the row had moved on underneath it — the user
  pressed stop, or a command queued after this one set a different state. The
  status is re-read before the stamp, and `error` is written only while the row
  still says `starting` or the reply said so explicitly.
- **A row left mid-start settles by itself.** agent-runner reconciles
  environments parked in `creating`/`starting` for over 12 minutes
  (`unsettledEnvironmentGrace`), which clears the 8-minute command budget so a
  still-working command is never raced. The bootstrap a cold start waits on
  carries its own 60-second bound instead of inheriting the caller's timeout,
  and both failures now report the reason they gave up.
- **An import interrupted by a restart stops claiming it is running.** Rows of
  `site_imports` older than 45 minutes with no pass that could still be running
  them are swept to `failed` by the provisioning worker every 30 seconds, with a
  message saying what happened and that the import should be run again —
  previously such a row claimed an import was in progress forever, which is what
  the attempt frozen at `agent-runner did not reply to start within 10m0s` in
  the history was. Pages already written stay written. The grace is deliberately
  larger than a pass's own 30-minute budget, so a slow import still working is
  never failed out from under the person watching it.
- **A site that publishes under `www` imports.** Page discovery compared hosts
  verbatim, so pointing an import at `https://interstorm.ru` while its sitemap
  lists `https://www.interstorm.ru/…` declared no pages at all and the
  wizard refused with «Источник не объявляет ни одной страницы». A trailing dot
  and the `www.` alias are folded before the comparison — stripped as a
  prefix rather than matched as a suffix, so `interstorm.ru.evil.example` stays
  off-origin.
- **A retried provisioning starts the environment it needs.**
  `waitEnvironmentRunning` treated a row parked on `error` as terminal, yet that
  status is exactly the leftover of the failures above. The wait now issues one
  start for a `stopped`, `suspended` or `error` environment and reports the
  stored reason only if that start is refused or changes nothing — verbatim,
  because the reason is now the most useful thing the site has to say.
- **A site's environment is no longer suspended while someone edits it.** The
  idle reaper's clock is agent activity (a conversation attach, a browser
  terminal heartbeat) and a site's environment mostly never gets any: it is
  driven by short exec calls from services/api, so `last_active_at` goes stale
  during a perfectly active editing session. `ListIdleRunningEnvironments` now
  skips environments a live site owns; what reaping one cost was a cold start
  for the next request and the site's preview dev server. Published traffic was
  never the reason for the exemption — the gateway serves a hosted site from
  the deployment's dist volume, not from this container.

### Changed

- **Creating sites stopped being a queue.** The provisioning worker runs three
  claim loops per replica against `FOR UPDATE SKIP LOCKED`, so a person who
  creates three sites no longer watches the third wait behind two container
  starts and two `npm` installs. Three is modest on purpose: every provision
  holds an environment lifecycle and a ledger transaction, claims are per row,
  and more parallelism buys the third site nothing while deepening the pile of
  `npm` processes on the host.
- **Site files cross the wire in one request.** Placing a scaffold or an
  extracted archive into an environment was one exec per 64 KiB chunk —
  eighty round trips for a 5 MB site, each one a chance to hang on the exec path
  above. It is a tar stream now, posted to the new
  `POST /internal/environments/{id}/files` and unpacked inside the container,
  capped at 64 MiB; the endpoint and the exemption above are documented in
  `docs/ai-agent/environment-management.md`.
- **The content schema and the image library answer from cache.**
  `GET content/collections` and `GET images` ran a live dump through the
  environment on every read. Both serve a cached row and refresh behind the
  response once it is stale (5 minutes for a schema, 60 for the library), with
  concurrent refreshes collapsed into one, so opening a part of the editor
  costs a query instead of a container exec. A mutation still invalidates
  eagerly, so an edit is never hidden behind a TTL.
  `000143_site_images_cache.sql` adds the table.
- **The Sites screens stop refetching on every paint.** The collection list and
  the image library hold their data for 30 seconds and render the previous
  result while refetching; a content entry holds 5. Switching collections no
  longer blanks the panel, and mounting the panel no longer costs a request.

### Added

- **A site's error state says what to do next.** A site parked on `error`
  renders its stored `error_message` in full — line breaks and all, which
  matters because the useful half of these messages is the reason the
  environment's start carried — and, whenever the site has an environment, a
  **Restart the environment** button next to *Retry provisioning*:
  `POST /projects/{projectId}/environments/{environmentId}/start`, then
  invalidation of both the site and the environment query. A failed import row
  gained the same treatment from its side: its error renders in full, and
  **Retry** refills the wizard with that attempt's source, collection and page
  list — skipped and failed pages included, because those are the ones worth
  another try.
- **A running import says how far it got.** The history row's
  `imported/total` counters are joined by the last page the pass actually wrote,
  which is the furthest position a `site_imports` row honestly carries: the pass
  appends a page to its report only once it is finished with it.

## [1.0.3] — 2026-12-18

### Added

- **The Sites block is visible to an agent.** Every site tool on the Interstorm PRO MCP
  server addresses a site by id, and there was no way to find one: the tool text told the
  model to ask the user for a UUID, so "copy this site" and "fix the hero on my blog"
  both stalled on a human reading an address bar. `list_sites` pages through the same
  `GET /api/v1/projects/:projectId/sites` the Sites screens use (`search`, `statuses`),
  answering one line per site with its id, status, address, hosting, languages and links,
  and `get_site` reads one site whole — including the reason provisioning failed, which is
  how an agent learns a site is not live yet instead of saying it is. The CMS content trio
  `list_site_collections` / `read_site_entry` / `write_site_entry` runs content edits over the
  endpoints the in-product editor uses, so the collection's real schema validates a write
  before it lands and a linked repository gets the commit; a markdown file's body is left
  exactly as it is, so prose is still edited in the workspace. The reads sit on the project's
  `sites:read` action, the writes on `sites:write`, as the screens do. See `apps/mcp/CHANGELOG.md`.

### Fixed

- **An install that hosts a site now upgrades to 1.0.2 instead of restarting forever.**
  `000142_site_interstorm_hosting.sql` rewrote `sites.hosting_mode` from `paca` to
  `interstorm` *before* dropping `ck_sites_hosting_mode`, so while the old set still
  listed `('paca', 'external')` the `UPDATE` wrote a row the database refused: the
  migration aborted, the api exited on `bootstrap: auto-migrate`, and `upgrade.sh`
  left `interstorm-api-1` crash-looping with `realtime` and `agent-runner` never
  starting. The constraint is now dropped first, then the data moves, then the
  constraint is rebuilt around the new spelling. The statement order only breaks where
  a `sites` row exists, which is why it survived every existing check: a fresh install
  has an empty table, and the migration updates zero rows there. Installs already stuck
  on the bad image recover on their own once a fixed api boots — the runner records a
  filename only after it commits, so the migration was never marked applied and simply
  replays.
- **A first publish can write the hosting volume.** `sites_hosting` is created root-owned on
  a named volume's first mount, while the entrypoint drops to the `app` user before exec, so
  every publish of a fresh install died on `place dist: mkdir /var/www/sites: permission
  denied` — the site went `ready`, its deploy failed, and the address stayed empty.
  `docker-entrypoint.sh` now prepares the hosting directory the way it already prepares the
  four plugin ones (`mkdir -p`, `chown -R app:app`, `chmod -R 755`, honouring
  `INTERSTORM_SITES_HOSTING_DIR`), before the user switch, so a new volume is writable and an
  upgrade of an existing one converges on the same ownership.
- **"Edit with AI" on a site no longer stops at `environment folder not found`.** A chat
  session takes its working directory from the environment's folder rows, and when the caller
  names no folder it accepts the choice only if exactly one row exists. A site provisioned
  before the workspace folder was registered has none, and an environment where someone added
  a second folder is ambiguous — both cases refused the session before it started, so a site
  could not be handed to an agent from its own page. The site panel now resolves the site's
  workspace directory (`/home/interstorm/workspaces/<slug>`), creating the folder row when it
  is missing, and passes that folder's id: the agent is pointed at the site it was asked to
  edit rather than at whichever single folder happens to be registered.
- **A hosted site is served by its own address.** Publishing pushed a Caddy *server* per
  site with the hostnames in its `listen` list, but a raw JSON `listen` entry is a binding
  address: a bare hostname got Caddy's ephemeral "port 0" listener bound to the name's
  resolved address, so no request ever reached it, and a hostname with a port could not be
  added at all because two servers may not share one listener. Every site address therefore
  fell through to the gateway's own catch-all and answered the web app instead of the site
  - the publish reported success, `public_url` was right and the dist sat on the volume,
  while a visitor saw the platform. A site is now one host-matched, terminal `file_server`
  route inside the gateway's public server, tagged with the site's key: a re-publish
  replaces exactly its own route, moving a site to external hosting removes only that
  route, a leftover per-site server entry from the broken release is retired on the next
  publish, and the internal `:8080` listener is never given one. Host matchers also feed
  Caddy's automatic HTTPS, so a custom domain that resolves to the instance still gets a
  certificate while a plain `:80` gateway keeps serving over HTTP. A site published by the
  broken release recovers on its next publish, or as soon as its Hosting tab polls the
  status, which reconciles the entry too.
- **The home calendar stopped counting a deleted status as overdue.** `taskTone`
  asked only whether a task was not done, so a task whose status row had been
  deleted — its `status_category` is NULL — fell through to the deadline check,
  was drawn red and listed under **Overdue** as a debt nobody agreed to. A task
  whose status cannot be confirmed is planned now: it keeps its day and promises
  nothing. The grid also grows an **My tasks / All tasks** switch for the people
  who run a project: `GET /api/v1/users/me/tasks` takes `scope=all`, which
  resolves every member of the caller's projects instead of only the caller's own
  membership, so one click shows the whole team's month — and each project's IAM
  scope still decides what actually appears, so nothing widens for a
  non-admin.
- **The update hint reaches installs that follow the branch images.** The
  `fork-images` workflow stamped the api image with
  `INTERSTORM_VERSION=<branch>-<run number>`, and the version check needs a
  numeric core to compare against, so every install running those images — which is
  what `install.sh`'s default `:latest` yields, this workflow being the one that
  promotes `latest` on every push — reported a version it could not place and
  never showed the home banner, however many releases shipped after it. A branch
  build is now stamped with the next patch after the newest published release plus
  a `-dev.<run number>` suffix the comparison drops: `1.0.3-dev.214` between 1.0.2
  and 1.0.3. The banner appears as soon as a newer release exists, and the run
  number still ties a running container to the Actions run that built it.

### Changed

- **`latest` is no longer promotable on an untested schema upgrade.**
  `scripts/upgrade-rehearsal.sh` builds the previous release's schema from that
  release's own migration files, records each one in `schema_migrations` so the api
  replays only what is genuinely new, seeds `scripts/upgrade-rehearsal-seed.sql` — the
  rows a hosted install really holds, including two live sites sharing one slug and a
  soft-deleted one — and boots the image under test against them. A run passes when the
  api logs `schema migrations applied`, the ledger gained the new files, and the
  post-upgrade data checks (rebuilt constraint, no retired spelling left, one live slug
  per address, the renamed rows and the untouched ones each where they belong) all hold.
  `v1.0.1` is the baseline permanently: it is the last release before the hosting
  rename, so every migration real installs have been through since gets replayed. Both
  `fork-images.yml` and `cd.yml` now gate their promotion of `:latest` on this job, so
  downloading the images from GitHub yields a stack that starts.

## [1.0.2] — 2026-12-17

### Added

- **The home calendar carries the overdue backlog into the month.** `GET /api/v1/users/me/tasks`
  takes `overdue=1` and `with_done=1`, accepted only together with a `from`/`to` window: the window
  then pulls past-due tasks into the month they are being chased in and returns completed ones too,
  while the list view and the no-due-date bucket keep showing open tasks only. Every task in that
  response also names its `status_category`, so a chip knows what its status means without a second
  request. The grid colours chips by it — red past due, yellow due today, green done, planned as
  before — with an **Overdue** section above the month and a matching legend, and the day panel
  repeats the same tones. Closing a task repaints its chip green in place: the window query shares
  the `["users","me","tasks"]` key prefix, so a realtime task event invalidates the calendar too.
- **A meeting's full transcript can be downloaded.** The Transcript tab of a meeting gets a
  **Download** button that writes the transcript out as Markdown: the title, date, duration and
  status, then one timed line per segment (`- [0:20–0:41] …`), falling back to the stored plain text
  when a transcript has no segments. Nothing extra is fetched or kept — the file is assembled from
  the transcript the tab already loaded, so a meeting with a transcript can be handed over even after
  the room is gone.
- **Agents can book and read project meetings.** Three MCP tools — `create_meeting`,
  `list_meetings`, `get_meeting` — run over the routes the Meetings page already uses, so the
  project's `meetings:write` action decides what an agent may do and a workspace with meetings
  switched off answers with a sentence instead of a retryable error. A booking takes a title, an
  optional start (RFC 3339 with an explicit offset; absent means it starts now), an optional duration
  (5 minutes to `MEETING_MAX_DURATION_MINUTES`, 60 by default) and an optional task from the same
  project, which is where the protocol is attached later. The tool says the meeting is scheduled and
  not live, so an agent never reports a call as started. See `apps/mcp/ALL_TOOLS.md`.
- **Agent memory carries files, not just text.** A memory can now hold up to five
  files alongside (or instead of) its prose — a presentation template, a logo, a
  brand book — stored as original bytes in the shared `files` registry. Humans
  upload them from the agent's Memory tab; agents do it through the new
  `memory_save_file` MCP tool. A sandbox agent receives the whole set at cold
  start under `.memory/` (incremental by manifest after that, same 40 MiB cap as
  conversation attachments), and a chat agent gets a manifest of every memory
  file plus extracted text for the recalled ones. `create_presentation` /
  `create_document` are untouched: the agent opens the template itself with
  `python-pptx` or `python-docx`.
- **A hosted site answers on the instance's own address.** Built-in hosting is now
  Interstorm hosting: the stored mode is `interstorm` and the settings are
  `INTERSTORM_SITES_*`, with no alias left for the old names. The base domain comes
  from the host of `PUBLIC_URL` unless `INTERSTORM_SITES_BASE_DOMAIN` overrides it, so
  publishing a site is enough to reach it at `{slug}.<base domain>` — no DNS records,
  no deploy target, no certificate step. A site's own domain joins the same Caddy
  server as a second host instead of replacing the instance address, so both keep
  serving and nothing redirects from one to the other, and `public_url` moves to the
  custom domain only once the connection is proven: the domain resolves to an address
  the instance owns, or a TLS handshake to it succeeds. The Hosting tab lists the
  platform address, the instance addresses and the exact DNS records a domain needs
  (A/AAAA for an apex, a CNAME to the platform host plus an A fallback for a
  subdomain), polls while a domain waits and carries a **Check** button; publishing a
  built-in site no longer asks for a target, and deleting a site or switching it to
  `external` drops its Caddy entry.
- **Site slugs are unique across the instance, and safer to hand out.** The address is
  instance-wide, so `uq_sites_slug_live` replaces the per-project index and migration
  000142 renames existing rows to `interstorm` and gives every duplicated live slug an
  id suffix. Host labels the deployment itself answers on (`www`, `api`, `admin`,
  `gateway`, `mail`, `ws`, `storage`, `livekit`, `agent-bridge`, the plugin paths and
  more) are refused. The duplicate dialog seeds its slug from the source site rather
  than from the translated name, both dialogs enforce the real name and slug limits,
  and slugifying a Cyrillic name transliterates it instead of emptying the field.

### Fixed

- **The site CMS editor lists entries Astro actually loads.** The posts collection the CMS bootstraps
  into a starter globbed `**/*.json` only, while the editor invites, reads and writes markdown too: an
  entry saved as `intro.md` appeared in the collection and never reached the build. The bootstrap
  pattern now covers `**/*.md` as well, and every schema dump repairs a config still carrying the old
  JSON-only line — a project whose author chose JSON-only entries deliberately keeps its config
  untouched.
- **A cached content schema no longer outlives the files it describes.** `GET
  .../content/collections` answered from the cached dump for as long as it existed, so entries an agent
  wrote through the Edit-with-AI panel, the import pass or a hand edit in a terminal stayed invisible
  until someone pressed refresh. A dump older than five minutes is re-dumped on the read path — a
  failed re-dump keeps serving the cache rather than breaking the editor — and committing an agent's
  workspace changes refreshes it inline.
- **Frontmatter values that look like another YAML type survive the round trip.** A date the CMS
  validated as a string (`pubDate: 2026-12-16`) was written unquoted, read back by Astro as a Date and
  rejected by the collection schema with `InvalidContentEntryDataError`, which stops the whole build.
  Reserved words, numbers, sexagesimal ratios, dates and empty strings are quoted on write.

- **The web image builds again.** The home calendar's tone legend was declared as
  `Array<{ key: string; tone: TaskTone }>`, so `t(key)` handed a widened `string` to the typed
  translator, `tsc -b` inside the image build failed with TS2345 and every fork image run went
  down with it. The legend is `as const` now, which keeps each label a known key.

## [1.0.1] — 2026-12-17

### Added

- **Projects can grow Astro sites.** A new Sites section makes a site a first-class
  project entity with a provisioning pipeline: Interstorm PRO scaffolds an official
  Astro starter (`minimal`, `blog`, `portfolio`, `marks`) into a per-site static
  environment, links it to a Git repository through the existing Git integration and
  opens a preview; the site's code and content stay in Git as the source of truth,
  with Paca as the CMS and backend. Creation has two entries over one shared API from
  day one — the UI wizard in the Sites section and the agent entry, the `create_site`
  MCP tool, posting the same `POST /api/v1/projects/:projectId/sites` — so agents can
  scaffold sites autonomously. Access is the project-scoped `sites:read` /
  `sites:write` actions; migration `000132`.
- **Astro sites come with a built-in CMS.** The Content section renders editing
  forms directly from the site's Astro content-collection schemas: texts, images
  and lists become fields, and saving validates the entry inside the site's
  environment against the real schema before writing it. Saves auto-commit to the
  linked Git repository, so code and content stay in Git as the source of truth;
  a schema refusal surfaces as a field error rather than a silent write.
- **Astro sites publish to a target you own.** A publish target is an HTTP
  endpoint or an SSH server, its credential sealed at rest and gated by the
  existing connections permissions. Publishing runs the site's Astro build in
  its environment, archives `dist/` and ships it — a multipart upload over HTTP
  or a tar extraction over SSH — and records every attempt in a deploy ledger
  the site page polls while the build is in flight.
- **Astro sites collect leads as tasks.** A site's form posts to the site's
  own webhook — the public automation entry, provisioned automatically the
  first time the Leads section opens: an `api_trigger` → `create_task`
  automation under a per-site "Leads" inbox task, with a sealed-at-rest token
  the site page shows once and can regenerate. Every submission becomes a
  tagged (`site-lead`) task carrying the form's fields, so leads land on the
  project board with no CRM subsystem; the Leads panel lists the intake runs
  while they process. Migration `000134`.
- **Astro sites are edited with the agent, and it draws their pictures.** The
  site page gains an Edit with AI entry: choose the project's agent (or Auto),
  describe the change, and the conversation starts with the site's own static
  environment attached, so the agent edits the real Astro project rather than a
  throwaway sandbox. Two MCP tools close the loop: `commit_site` lands the
  workspace as a commit and pushes it, which auto-deploy then rebuilds and
  republishes (unlike `git_push` it works on the site's default branch, since
  that push is the release step), and `generate_site_image` draws through the
  instance's admin-configured image provider into the site's `public/images`
  library — the same entry the CMS's image fields and the image library offer
  as a Generate button. The bundled `interstorm-sites` skill holds the design
  rules that make a result look designed rather than templated. No new
  subsystem and no migration: `sites:write` gates every entry, and an instance
  without an image provider simply answers `IMAGE_PROVIDER_NOT_CONFIGURED`.
- **A site can be duplicated.** The Sites cards and the site page both offer
  Duplicate: the copy is a new site with a new name and slug, its own static
  environment, and the source's workspace files transferred into it (an
  archive over the environment's exec channel, falling back to a shallow clone
  of the source's repository when the workspace is gone) — so "make a second
  version of this landing page" is a copy rather than a rebuild from a
  starter, and the starter it keeps is the source's. None of the original's
  traffic follows: the copy starts on Paca hosting with no domain, no public
  address, auto-deploy off and its own lead intake, because two sites must not
  answer to one form or one certificate. The repository it may push to is one
  the user created first (the Git providers expose no create-repository API),
  and `duplicate_site` is the same entry for agents. Migration `000138`
  records the provenance as `clone_from_site_id`; `sites:write` gates it.
- **An existing site can be moved in by URL.** Import begins with an address: the
  product reads `robots.txt`, follows the sitemap it declares (falling back to the
  usual locations), and returns the result as a page tree — catalog pages kept as
  nodes with their children nested under them, disallowed paths never offered — so
  the user ticks the pages they want instead of taking a whole site. The crawl
  itself runs off the request path over a `site_imports` ledger row that the UI
  polls: each chosen page is fetched, reduced to headings, paragraphs, lists,
  links and pictures by a structural extractor, its images are pulled from the
  origin and rewritten to local paths, and the page is appended to one content
  collection of an already-provisioned starter site, committed once at the end.
  Nothing overwrites what the starter wrote, and a page that fails is reported on
  its own row while the rest continue. Only the origin host is ever contacted,
  `robots.txt` is re-read before the first byte of the crawl, and page, document
  and byte budgets bound the walk; loopback stays unreachable. The site page's
  Import section is the whole conversation — address, ticked tree, target
  collection, then the ledger with a per-page report (entry path, pictures
  carried over, why a page was skipped), refreshed while a pass runs and
  quiet after. A source that announces no sitemap is not a dead end: the same
  panel accepts a hand-written list of paths. Migration `000139` holds the
  ledger; `sites:write` gates discovery, the import and its history.
- **One site can serve several languages.** A site's language set is product state on
  the site row (migration `000140`): the tags are validated and deduplicated, the
  default language moves to the front, and clearing the set puts the site back to one
  language. The choice is carried into the workspace by a script run inside the site's
  environment — Astro's own `i18n` routing block is written on a line the product owns
  (a config that declares `i18n` by hand is left alone), and every content collection
  schema declares an optional `locale` field so an entry keeps its language through the
  build. The CMS language picker comes from the product's state rather than from the
  file, so a multilingual site offers its languages in the entry form even before its
  workspace was reached, and a new entry defaults to the default language. A site that
  is still provisioning keeps the choice on its row and the provisioner writes the same
  pass before the initial commit; a workspace that refuses costs the files, never the
  user's choice. Duplicating a site takes its languages with it. The site page's
  Languages section is the editor for that set — chips in routing order, a star on
  the language served at "/", and a save that says which of the two halves happened.
  The content editor offers the same set when an entry is created and files a
  non-default language under its own folder; "Translate with AI" hands a phrased
  request to the site's AI panel, so a translation stays the agent's work rather than
  a second write path. `sites:write` gates the setting.

## [1.0.0] — 2026-12-13

### Added

- **A team's mail is now worked inside the project it concerns.** A project connects its
  shared address — Microsoft 365 (OAuth, because Exchange Online switched basic
  authentication off), Yandex 360 and VK WorkSpace (an app password), or any raw
  IMAP/SMTP host — and everything that arrives becomes a **request**: one subject and
  every letter about it, triaged `new` → `in_progress` → `resolved` / `skipped`. A
  request is not a task, and the link between them is deliberately one-directional:
  completing the task the request produced closes it (`resolution_reason = task_done`),
  reopening that task puts the request back in the queue, while a request closed by
  hand stays closed. Headers of every letter are always stored; bodies only while the
  letter falls inside the mailbox's activity window (90 days by default), so a mailbox
  with ten years of history cannot decide the size of the database — an old letter is
  still reachable, fetched from the provider when somebody opens it. The consent
  application each provider needs is registered by an administrator on the new
  `?section=mail` settings screen; neither it nor a mailbox credential ever reads back
  out of the API, which answers `has_credential` the way the drive connectors do.
  Access is three project-scoped actions — `mail:read`, `mail:write`, `mail:connect`
  — with no platform root, so a workspace role's named permissions never reach a
  project's correspondence. Mail is wired into the three subsystems that already
  existed rather than given new ones: an arriving letter is appended to the durable
  `interstorm.mail_activities` stream and starts a graph through the new
  `mail_new_message` trigger, `mail_send` answers the request the run came from with a
  per-run idempotency key so a replayed node sends once, and `mail_wait_reply` pauses
  the walk until an outside letter resumes it or its deadline takes the timeout branch;
  a machine's letter (an out-of-office notice) neither starts a run nor wakes a pause,
  which is what stops two vacation responders from conversing. Four MCP tools
  (`mail_list_mailboxes`, `mail_list_threads`, `mail_get_thread`, `mail_send_reply`)
  call the same REST the screens use, so a project's own mail actions decide what an
  agent may do, and the bundled `interstorm-mail-triage` skill says how to work the queue.
  Migrations `000128`–`000131`; see
  [docs/architecture/mail-service-desk.md](docs/architecture/mail-service-desk.md).
- **Agents can read the web, and the platform is the one that does it.** Three tools on the
  built-in Interstorm PRO MCP server: `web_search` (titled, citable snippets, optionally with the text of
  the top one or two hits), `web_fetch` (one page as readable text) and
  `save_page_to_knowledge` (a page into a knowledge base the agent is bound to). Every call is
  made by `services/api` — `POST /agents/me/web/search`, `/agents/me/web/fetch` and
  `/agents/me/rag/sources`, authorized by the agent's own key like the memory, rag and SQL tools
  — so the address guard (`internal/platform/netguard`, reusing `internal/webfetch`), the
  15-minute result cache and the per-agent budgets apply to a chat loop with no sandbox, a Goose
  container and a provider CLI alike, instead of being a suggestion an agent can rewrite as
  `curl`. One provider for the whole deployment, chosen by a superadmin in the settings section
  that now sits under the LLM catalog: DuckDuckGo (no key, the default), SearXNG (your instance,
  whose private address needs `WEB_SEARCH_ALLOWED_HOSTS`), or the paid Yandex Search API (key
  sealed in `web_search_settings.api_key_ciphertext`). Access is on for every agent — the new
  `agents.web_enabled` and the row's `enabled` are both kill switches, not grants — and a refusal
  still answers with a status, because a model told "no results" stops looking while a model told
  "not configured" tells the human to configure it: `empty`, `blocked`, `not_configured`,
  `disabled`, `limited`, `failed` stay six different sentences. Cross-provider fallback is
  opt-in, since it changes where the deployment's queries are sent. Bing is not on the list: its
  search API closed on 11.08.2025. See
  [docs/ai-agent/web-tools.md](docs/ai-agent/web-tools.md) and
  [docs/api/web-tools.md](docs/api/web-tools.md).
- **The document worker is a real service of the stack now, and the installer turns it
  on by itself.** `services/doc-worker` always had a Dockerfile and never had a way to
  run: the compose service hid behind a `doc-worker` profile that nothing enabled, the
  image name pointed at a tag no registry published, and `DOC_WORKER_URL` was empty in
  a generated `.env`, so a scanned PDF could not be read on a default install and only a
  file carrying its own text survived the first tier. `.github/workflows/fork-images.yml`
  builds it as the sixth fork image, `deploy/docker-compose.prod.yml` takes its ref from
  `${INTERSTORM_DOC_WORKER_IMAGE}`, and `install.sh`/`upgrade.sh` resolve that ref, ask the
  deploy host whether it can obtain it (local image store first, then an anonymous
  manifest request) and, when the answer is yes, write `COMPOSE_PROFILES=doc-worker`,
  `DOC_WORKER_URL=http://doc-worker:8080` and a generated `DOC_WORKER_TOKEN` into `.env`.
  The profile stays, because an installation whose registry has never heard of the image
  must still come up: with nothing to pull, the installer says so in one line and changes
  nothing else. An upgrade never removes a profile it did not add and never re-probes a
  worker that is already running — a registry refusing an anonymous request is not a
  reason to switch a working tier off. `INTERSTORM_DOC_WORKER=no` skips even the check, and
  `scripts/build-images.sh doc-worker` covers a checkout with no registry at all. The
  container idles at tens of megabytes and under one percent CPU, which is why it runs
  rather than starting per document; the admin panel decides which tiers a run may use,
  but starting and stopping containers is not a web UI's job. See
  [docs/deployment/README.md](docs/deployment/README.md).
- **Reading a scan is configured where the rest of the document blocks are.** The three
  recognition tiers were deployment variables or nothing: `DOC_WORKER_URL` named a
  container, `DOCAUTO_OCR_*` an OCR key, `DOCAUTO_VISION_MODEL` a model, and moving one
  meant editing `.env` and restarting the API. Admin → Settings → Documents now holds
  each tier as its own block with a source — `env` (the variables, still the default, so
  an installation that never opens the tab reads scans exactly as it did before this
  migration), `own` (a URL, a key and a model typed here) or `off` (this tier is not part
  of the chain) — vision additionally offering `extraction`, which borrows the extraction
  provider's endpoint and key and differs only in the model. Migration
  `000126_docauto_recognition_providers.sql` adds the columns to the same single row;
  a key is sealed with the encryptor the agent keys use, written on save and returned by
  nothing (`*_api_key_set` only, and an empty string clears it). Resolution runs per tier
  as stored row → environment → absent, with no failover between tiers or between
  providers: a scan read by an engine nobody selected is both a surprise bill and a copy
  of the document in a place nobody pointed it. **Test** is the part a screenshot cannot
  prove: the worker is asked `GET /health`, while the two paid tiers are sent a picture
  this server draws itself (`image/draw`, the words `PROBE 1234`) and are asked to read
  those words back, so no user's document leaves the instance because someone pressed a
  button — and the panel says what the provider actually saw, not just that it answered.
  A tier switched `off` is not dialed and is named in the failure sentence when nothing
  else reads the file; a tier that is on but cannot be called is skipped with a
  `tier_unavailable` warning on the step, because one dead endpoint should not stop a
  scan another engine can read. `GET`/`PUT …/docauto-providers` and the new
  `POST …/docauto-providers/recognition-test` stay under `settings.llm:write`. The
  chat-attachment extractor keeps its environment clients: it reads an upload inside the
  request, with no form in front of it to escalate against. See
  [docs/architecture/document-automation.md](docs/architecture/document-automation.md).
- **A scan that reads badly is read again, once.** The chain stopped at the first tier
  that returned any text, which is the wrong question: a reading at forty percent
  confidence is a suggestion, not an answer, and the empty fields were the only place a
  person found out. Two gates decide now. Before the extraction model is called, the
  reading is measured against three numbers stored beside the tiers —
  `min_avg_confidence` (`0.60`), `max_low_confidence_share` (`0.35`) and `min_word_count`
  (`8`) — each of which is also the switch for its own check, so a `0` turns that check
  off and an installation that never opened the panel stops where it always stopped. A
  tier that reports no per-word confidence (Yandex OCR answers `-1`, a vision model
  returns prose without boxes) measures as unknown rather than bad, because escalating
  every one of its answers would buy a second opinion that cannot be compared with the
  first. After the extraction, the form gets its say: fill below that version's
  `coverage_threshold` — a column that has been stored since the beginning and read by
  nothing — and the step re-reads with the next tier and keeps whichever answer filled
  more single fields, discarding the loser together with its text, so a reviewer never
  sees values that are not in the source text printed beside them. **One repeat per
  step, across both gates**: a scan already pushed one tier further by the quality gate
  is not sent to a third engine for coming up short, and neither a rules-only strategy
  nor a run with no extraction model enters the coverage branch, because an empty field
  there is the strategy answering rather than the paper being unreadable. Nothing is
  rolled back and no document is failed for being read twice: the step keeps the better
  answer and carries a `recognition_escalated` warning naming the tiers and the counts,
  which the run history renders beside the warning lines that already worked. See
  [Document automation → Reading the same scan twice](docs/architecture/document-automation.md#reading-the-same-scan-twice).
- **The document blocks' extraction model is a setting, and a missing one degrades
  instead of failing.** Admin → Settings → Documents (`settings.llm:write`, the LLM
  catalog's tier, since this endpoint spends the company's money) stores which model
  turns recognised text into field values in `docauto_provider_settings` (migration
  `000123_docauto_provider_settings.sql`, one row): the server's own `DOCAUTO_LLM_*`
  as before, the endpoint already configured for meeting summaries, or the block's
  own OpenAI-compatible URL, model and key — the key sealed with the same encryptor
  the agent keys use, written on save and returned by nothing (`has_api_key` only).
  An installation that never opens the tab is unchanged: the row ships as `env`.
  Resolution per run is stored row → `DOCAUTO_LLM_*` → nothing, and there is no
  failover between providers, because a run billed at a rate nobody chose is worse
  than a run that says it has no model. **Test** asks the endpoint for one short
  completion and reports the answer and the latency; the same GET lists the
  recognition tiers (document worker, classic OCR, vision, files carrying their own
  text) as configured or not. What changed inside a
  workflow: a parse block with text but no model now completes, filling every field
  a mask or pattern reaches and leaving the rest empty with confidence `-1`, carrying
  `extraction_provider_missing` in the step's `output_snapshot.warnings` — not in the
  document's issues, because an issue is what puts a document up for review and a
  rules-only parse is nobody's mistake. A node that names the `llm` strategy still
  fails with `DOCAUTO_PROVIDER_NOT_CONFIGURED`, and so does a scan no tier can read,
  but that error now names the tiers that are off and the file types that need none
  of them. Both reach the run history: warning lines under a finished step, the
  error text under a failed one, so a degraded automation is visible without a
  server log. See
  [docs/architecture/document-automation.md](docs/architecture/document-automation.md).
- **A workflow's credential is no longer workflow text, and a replay cannot pay
  twice.** The two outbound blocks (`call_api`, `docauto_send_document`) now share
  one path that carries a stored secret, an author-declared business key and a
  journal. An **HTTP secret** is one named value scoped to the workspace
  (`settings:write`) or to one project (`connections:write`), sealed with the same
  encryptor the 1C and drive credentials use, addressed as `secret:<uuid>` in `url`,
  in any header value or in `body` — and returned by no route, so the settings table
  shows a name and a reference. The worker resolves a reference *before* the
  `{{variable}}` render, which is what makes it safe: a reference can only come from
  the node's own configuration, so a task title or a webhook payload quoting
  someone's id cannot attach that credential to a request its author never meant.
  Activation rejects an outbound node whose credential header carries the secret
  itself (`400 AUTOMATION_CREDENTIAL_IN_CONFIG`), and the node panel flags a token
  still sitting in an older graph with **Move to a secret**, so the migration path is
  a button rather than a rewrite. `idempotency_key` declares the business case as a
  `{{variable}}` template (`{{task.custom_field.order_no}}`, falling back to
  `run:<run_id>`); one row per `(node, key)` is taken in a single statement, so a
  replay that lands minutes later is suppressed — the step is recorded as skipped and
  the graph walks on — while a 5xx or a transport failure that proves nothing lands as
  `unknown`, holds the key for 24 hours and blocks the retry until someone releases
  it from the journal. Resetting a row that was actually `sent` is refused
  (`AUTOMATION_API_CALL_RESET_REFUSED`): releasing a completed call is exactly how an
  order gets booked twice. A DNS failure, `ECONNREFUSED` or an SSRF block proves the
  request never left, so those record `failed` and are retried at once, and an
  unreachable ledger stops the call instead of sending it unchecked. **Calls** is the
  automation's new third tab — method, host and path without the query string, the
  status, the attempt and suppression counters — with the callee's answer behind its
  own route: `workflows:read` lists a row, only `connections:read` reads a body, and a
  body is kept 24 hours (always for a failure, for a success only when the node set
  `save_response`) inside rows purged after 30 days. This also changes what the
  **Send document** entry below promised: a non-2xx answer still fails the step, but
  the step now names the status and points at the journal instead of quoting the
  callee's body into run history. No new IAM actions; migrations
  `000121_http_secret_values.sql` and `000122_automation_api_calls.sql`; see
  [docs/architecture/outbound-calls.md](docs/architecture/outbound-calls.md).
- **A template is marked up where you see it: Studio.** The uploaded docx/xlsx no
  longer sits unused next to a hand-kept field list — the file itself now carries
  the markup. **Studio** (`/projects/{id}/settings/forms/{formId}`, reachable from
  the form editor and the forms list) renders the template to PDF, lays the
  document's own text over it from a server-built map (paragraphs including those
  in tables, sheet cells, each with a stable id such as `p:12` or `Sheet1!B7`),
  and lets you select a spot and place `{{key}}` there; the API splits the run
  into before/token/after and copies `rPr`, leaving the rest of the zip
  byte-identical, and refuses a cell that holds a formula. A block the text layer
  could not align has no box and is edited in the structural tree instead — the
  editor falls back to that tree by itself when the preview cannot be produced.
  The field panel takes the field's key, type and hint, derives a **mask from a
  sample** (`А 111 АА 777` → `@ ### @@ ###`, with the normalized value shown
  before saving), binds a repeat group, and on a JSON form binds a path. Marked-up
  files are read back the moment they are uploaded: tokens already in the document
  — including `{{placeholders}}` written by hand — show up placed, tokens with no
  field are reported, reset restores the file from the untouched original upload
  (`source_file_id`), and rebind moves a token instead of retyping it. Publishing
  is now the gate it was meant to be: a draft is refused unless every field has a
  token or a path, a repeat group's row carries its `{{#group}}` markers, and a
  field sits in its own group's row (`DOCAUTO_TEMPLATE_NOT_MARKED`).
  Migration `000116_docauto_markup.sql` adds `source_file_id`, `json_template`,
  `coverage_threshold` (default 100) and `ocr_trace` to the form, and `path`,
  `anchor`, `repeat` to a field.
- **The template marks itself up where it can.** Studio's **Automatically**
  button (`POST …/forms/{formId}/markup/suggest`, read-only; `…/markup/suggest/apply`
  writes the accepted ones under `workflows:write`) reads the field list against
  the file and returns the places the document gives away: a mask or search
  pattern that occurs exactly once, a label the template prints followed by a
  separator and a blank (`Дата: 00.00.0000`) or a value (`ИНН: 7707001501`), a
  table heading whose cell below is still free, and — for a date field with
  nothing else to go on — a date shape that appears once in the whole document.
  Ambiguity ends the guess instead of starting one: two identical places name
  neither field, a label used twice is left to the person, and a field the file
  never mentions is reported as unresolved rather than placed somewhere likely.
  Matching runs on a compact view of the text (case-, space- and
  punctuation-free, `ё`→`е`), so `Грузополучатель` finds `ГРУЗОПОЛУЧАТЕЛЬ:`,
  while word boundaries are checked on the real text, so `Номер` does not find
  `Номерной`. The result is a preview — matched snippet, the reason, the repeat
  row it implies — with everything preselected: unchecking is the only editing,
  accepted tokens go in as one atomic pass, and a field that already has a place
  is left alone, so the button can be pressed twice. Nothing in the Studio can be
  fired against a document map that is still on its way — reading it means
  rendering the template — so the header actions wait for that read. Getting to
  Studio is no longer a matter of knowing it exists: the form editor has a
  **Mark template** action that saves the draft and opens the file, the forms
  list links to it by name instead of a bare icon, and the placeholder hint stops
  telling people to type `{{key}}` by hand.
- **A JSON form's output repeats the structure it was given.** A JSON document can
  be uploaded as the form's template: keys, their order, nesting and arrays are
  kept, each field is bound to a path in a tree beside the field list (paths cross
  arrays, `items[].price`), an array path doubles as a repeat group, and filling
  renders one element per record instead of a flat key→value object. A form
  without an uploaded structure keeps the old flat output.
- **Repeating rows.** A `{{#group}}`-marked Word table row, an Excel row and a JSON
  array element are expanded once per record — cloning `<w:tr>` with its
  formatting, shifting the rows below, dropping the row when a record list is
  empty — and the extracted records come from the same document that carries the
  scalar values.
- **A cheap first OCR pass, in Python.** `services/doc-worker` (FastAPI-ish, on
  `python:3.12-slim` with `tesseract-ocr` and `tesseract-ocr-rus`) preprocesses
  (deskew, denoise, contrast) and reads a scan with Tesseract, returns words with
  boxes and page numbers — `Word.Page` is new on the API side, so the document map
  can span pages — and serves `POST /pdf-text` for a digital PDF through
  `pdfminer.six`, which needs no OCR at all. The API calls it first and only falls
  back to the classic OCR and then the vision model when it errors or returns
  nothing, so clean scans no longer cost a paid engine; `DOC_WORKER_URL` empty
  starts the installation at the paid level exactly as before. Wired into the dev,
  prod and e2e compose files, the Helm chart (`docWorker.enabled`) and the
  `.env` examples. Escalating on the form's fill percentage and extracting values
  by anchor are stored but not executed yet — they belong to the automation nodes
  and are being designed separately.

- **A chat agent can build the Word, Excel or PowerPoint file itself.** The Interstorm PRO
  MCP server gained three writers — `create_document` (Word, PDF),
  `create_spreadsheet` (Excel, CSV) and `create_presentation` (PowerPoint) —
  rendered in-process (`apps/mcp/src/office/`) and attached to the conversation
  through the same attachment endpoint a sandbox turn uses, so the file appears in
  the thread as a normal downloadable card. A fast chat turn has no filesystem and
  cannot run code, which until now meant it could only answer in text or write a
  Interstorm PRO page; asking for a document, a table or a deck now produces the file, and a
  PDF keeps Cyrillic readable because the writer embeds DejaVu. Both ways to a file
  remain, and the skills, the fast turn's own system prompt and `interstorm-doc` now say
  which is which: content that needs no computation goes straight through the office
  tools, computed or drawn content goes to the sandbox (Code Interpreter), and
  `write_doc` is never the answer to "make me a file". Limits: 200 blocks and
  60 000 characters per document, 20 sheets, 60 slides at 12 bullets each, and a
  rendered file over the 10 MB attachment limit is refused with an explanation.

- **Files from a folder: documents on Yandex Disk can feed a task.** A new
  **Files from a folder** (`drive_folder_files`) action walks a cloud folder and
  attaches every file it has not seen before to the task the automation runs on.
  One selector says how the folder is reached: a fully public share link (no
  account at all), a **connection** of the project or installation, or a
  member's own account — the last records "от имени X" and pauses the node with
  the reason if that access is revoked rather than silently reading as somebody
  else. Connectors and member accounts hold either an OAuth refresh token (the
  "sign in" button appears once `DRIVE_OAUTH_CLIENT_*` is set; the browser lands
  on `/drive/setup/callback` and the signed state carries the authorization) or
  a pasted access token, and the secret is stored encrypted and never returned
  by the API. The first run over an existing folder only records what is there
  and attaches nothing unless **backfill** is on; after that the ledger keyed by
  the provider path and md5 makes "only files added or changed since the last
  run" exact. A run downloads a portion (10 default, 50 max) oldest-first, a
  file above the size cap (50 MB default) is skipped and counted, three failed
  attempts retire a file, a queue past 500 rows pauses the node, and subfolders
  are read only when asked (five levels). The folder is picked by browsing the
  same access the block will save. Yandex Disk ships today behind
  `internal/platform/drive`'s `Provider` interface. Connectors live in
  **Admin → Settings → Data → Cloud drives** and a member's own accounts in
  **Account → Drives**; see
  [docs/architecture/cloud-drive.md](docs/architecture/cloud-drive.md).

- **A finished document can be handed on to another system, and the document
  blocks' findings are available to the rest of the graph.** A new **Send
  document** (`docauto_send_document`) action takes the document the earlier
  blocks produced — the pinned one, else the newest on the task — and sends it
  either as JSON (`document_id`, `task_id`, `form_version_id`, `status`,
  `values`, `issues`, `disagreements`, `output_file_id`, `verified_at`; empty
  lists as `[]`, never `null`) or as the filled file itself with the form's own
  content type. `url`, header values and `body` are `{{variable}}` templates
  rendered like `call_api`'s, with JSON-string escaping in `body`;
  `field_name`/`file_name` switch to `multipart/form-data`, and a non-2xx
  answer fails the step with the response body so a refused document never
  looks delivered. After any document block runs, later nodes can template
  `{{docauto.document_id}}`, `{{docauto.status}}`, `{{docauto.issue_count}}`,
  `{{docauto.issues}}`, `{{docauto.disagreement_count}}`,
  `{{docauto.disagreements}}`, `{{docauto.output_file_id}}`,
  `{{docauto.source_file_id}}` and `{{docauto.field.<key>}}`; those values live
  in the run's saved walk context, so they survive a `wait` in the middle of a
  graph. `{{automation.run_id}}` and `{{task.custom_field.<key>}}` are now
  available too — the way an outside system's own id travels from the task into
  a request without a custom field being read by the sender.

- **A graph can branch on the document's result.** A condition node now offers
  three document-scoped fields — `docauto_status` (`equals`, `not_equals`,
  `is_empty`, `is_not_empty`), `docauto_issue_count` and
  `docauto_disagreement_count` (numeric comparisons too). They read the
  `{{docauto.*}}` values the run's document blocks published, falling back to
  the task's newest document when the walk has not produced one, so "clean →
  send it on, problems → tag someone" is expressible without a custom field; a
  run with no document behind it only satisfies `is_empty`.

- **The cron trigger is now a schedule builder, in the node's own time zone.**
  The trigger formerly called "Cron" reads "Schedule" and opens on a form
  instead of a bare expression: day chips with every-day / weekdays / weekends
  presets, a time window (`09:00`–`19:00`), a frequency (`every 45 min`, or any
  step from 5 minutes to a day that fits the window) and a time-zone selector
  defaulting to the viewer's own zone. Fires start at the window's beginning and
  never land later than its end, so "every weekday 09:00–19:00 every 45 min" is
  9:00, 9:45 … 18:45 — 14 runs a day — and the panel shows that count plus the
  next fires. The config is stored structurally in `automation_nodes.config` as
  `{days, time_from, time_to, interval_minutes, timezone}` (ISO weekdays, IANA
  zone), which surfaces as `schedule` on the node config for the MCP tools too.
  Existing nodes keep their 5-field `cron_expression`, still evaluated in UTC,
  open on an "Advanced cron" tab and can be converted to the builder in one
  click (prefilled in UTC); the two shapes are mutually exclusive and the API
  rejects a node that carries both. The scheduler's missed-run catch-up works
  the same for both. `services/api` now embeds `time/tzdata`, so zone names
  resolve in the slim runtime image.

- **Projects manage their own knowledge bases, databases and 1C connectors.** A
  new **Data** section in the project settings (`/projects/{id}/settings#data`)
  lists the workspace-wide rows read-only, marked "Shared", and lets anyone with
  the new `connections:write` action create, edit, test and delete the ones the
  project owns; `connections:read` shows the section without the controls. The
  action is seeded on the project templates — Editor and above for writing,
  Viewer / Analyst / Chat operator for reading — while the project Admin's `*`
  on `project/<id>/*` already covers it. Ownership lives in
  `sql_connections.project_id` / `onec_connections.project_id` (NULL stays
  workspace-wide) and `knowledge_bases.owner_project_id`, with name uniqueness
  per scope so two projects may keep their own "Billing" or "Handbook". The
  workspace lists keep returning the shared rows only; the project lists return
  shared ∪ own, and another project's id answers 404. The agent's "Knowledge and
  data" tab now draws its lists from the agent's project, and a project binding
  accepts only the project's own rows and the shared ones. Sync mirroring and
  reconcile stay workspace-admin actions.
- **Document automation blocks: parse a scan, fill Word, Excel or JSON.** Two
  new automation actions work on documents instead of tasks. *Parse scan into a
  form* takes the newest PDF or image on the task, runs the OCR engine (Yandex
  Vision) and escalates to a vision model only when an image comes back empty,
  has the extraction model fill the form's fields and validates them — a
  document with blocking issues lands in review with `docauto-review.json`
  attached, values, issues and evidence included. *Fill document form* renders
  the validated values into the form's uploaded DOCX/XLSX template (styles,
  tables, headers and footers stay byte-identical, only `{{placeholders}}`
  change) or writes a typed JSON document when the form's output format is
  `json`. Forms are project-scoped: draft fields with native hints, validation
  rules (required, regex, range, date, equals_field, in, sum; `llm` rules are
  recorded and reported as skipped, never silently passed), a template, and
  immutable published versions the blocks pin. A field may also carry a mask and
  a loose search pattern, so a value the mask can resolve never reaches the
  model: `#` is a digit, `@` a Russian letter, `&` a Latin one, everything else
  is literal, and `@ ### @@ ###` finds `А111АА777` yet stores `А 111 АА 777`.
  The parse block's **Extraction** setting picks `auto` (masks and rules first,
  the model asked only for the fields still missing — and never when none are),
  `rules` (no model call at all) or `llm`. Forms are authored in **Project
  settings → Documents** (`/projects/{id}/settings#documents`) with a native,
  template-first editor for the field list, masks, rules and the uploaded
  template; publishing reports which template placeholders are missing, and the
  parse block links straight to that tab instead of failing on an empty picker.
  Reviewing does not re-run the
  automation: correct values, approve (an override needs a written reason and
  is recorded with who and when), then fill. Routes live under
  `/projects/:projectId/docauto`, gated by the automation keys; providers come
  from `DOCAUTO_*` variables, and until they are set the blocks report
  “provider not configured” instead of guessing.
- **A third document block checks the filled file and issues a protocol of
  disagreements.** *Verify filled document* (`docauto_verify_document`) is the
  escalation step after *Fill document form*: for every field of the form it
  requires the value to appear both in the recognised scan text — stored once
  at parse time in a new `source_text` column, so a check never pays for OCR
  again — and in the rendered file, catches an unsubstituted `{{token}}` and a
  required field left empty, and folds whitespace, case and Latin/Cyrillic
  lookalikes so `А111АА777` matches `А 111 АА 777`. A clean document returns to
  `filled`; disagreements move it to the new `disputed` status with
  `verified_at` set, and the check always attaches `docauto-verification.json`
  while a disputed one also gets a generated
  `docauto-disagreements.docx` — a «Протокол разногласий» table of field, form
  value and problem. The block never fails a run, needs no `form_id` (it
  resolves the form from the document; the picker offers “any form”), is
  exposed as `POST …/documents/:documentId/verify`, also returns the
  disagreements on the document response so a review screen can highlight
  them, and joins the superadmin block registry as the thirteenth action.
- **Superadmins choose which automation blocks exist.** A new **Admin →
  Settings → Automation blocks** page lists every built-in block — triggers,
  conditions and actions — in three groups that mirror the builder's palette,
  each with an on/off switch (`automation_block_settings`, a missing row means
  enabled). It is gated by `settings.blocks:write`, which SUPER_ADMIN holds and
  ADMIN does not, and served by `GET`/`PUT /admin/automation-blocks`. Switching
  a block off stops new and edited nodes of that type — of any kind — with
  `AUTOMATION_BLOCK_DISABLED`, while automations already built keep running;
  plugin-contributed actions stay under the plugin's own switch.
- **Agents can generate and deliver pictures.** A workspace-wide image provider
  (**Admin → Settings → Image generation**) holds an OpenAI-compatible
  `/images/generations` endpoint — base URL, model, default size and a
  write-only key — with a “Test connection” button that really renders one
  image. The new `generate_image` MCP tool uses it: when someone asks an agent
  for a photo or a picture, the API renders it server-side and attaches the
  result to the conversation, so the key never reaches the model and no image
  bytes travel through the tool result. `IMAGE_PROVIDER_BASE_URL`/`_API_KEY`/
  `_MODEL`/`_SIZE`/`_TIMEOUT` work as an environment fallback while the
  matching field on that page is blank. Two pre-existing gaps are fixed
  alongside it: attachment cards now also appear for ordinary (non-sandboxed)
  chat turns — which is what shows the picture in the thread — and
  `attach_conversation_file`/`list_conversation_attachments` are actually
  routed by the MCP server (they were listed but never dispatched, so a call
  failed with “Unknown tool”).

- **Office documents preview in the app.** A `.docx`/`.xlsx`/`.pptx` (and
  their legacy/ODF siblings) is no longer download-only: on either attachment
  content endpoint, `?preview=pdf` renders the document to PDF with LibreOffice
  inside the API image, caches the result in the object store
  (`previews/office/<file_id>.pdf`) and serves it inline, so the preview dialog
  can show it. Task attachments open in that same in-app dialog, with
  `?preview=1` serving the file itself inline for the types a browser renders
  safely. Tuned by `OFFICE_PREVIEW_BIN`/`_TIMEOUT`/`_MAX_BYTES`/`_CONCURRENCY`;
  the API image ships `libreoffice-writer`, `-calc`, `-impress` and the DejaVu
  and Liberation fonts.

- **Pictures and more document formats from the sandbox.** The image now
  ships `python-pptx`, `reportlab` and `Pillow` alongside the existing
  `python-docx`/`openpyxl`, so a turn can produce a presentation, a PDF built
  from scratch and PNG/JPEG pictures — and bundled `artifact-builder` gained a
  format-to-library table with a recipe and a read-back check per format.
  Images are ordinary artifacts: they preview inline in the thread.
- **Conversation artifacts can be attached to tasks.** A dialog started from a
  task links every file its turn produced to that task automatically; any
  other dialog gets a paperclip on each artifact card that opens a task picker
  (`POST …/conversations/{c}/attachments/{a}/attach-to-task`). Either way the
  task points at the same stored file — nothing is copied, and linking twice
  is a no-op. A task's attachment list now shows an image as a thumbnail
  instead of an extension badge.
- **Code Interpreter escalation.** A chat agent can escalate a turn into the
  sandbox — a linked `llm`-type twin agent runs it with the real toolchain,
  and the conversation picks up where it left off. History is handed to the
  sandbox on cold start; the flag is per conversation,
  `PATCH /conversations/{id}` with `code_interpreter`.
- **Code Interpreter for automations.** A workflow's `trigger_ai_agent`
  action carries the same sandbox switch (`code_interpreter` in the node
  config, off by default), so the conversation it starts can execute and
  verify its answer with code — or stay off for a fast plain reply.
- **The sandbox switch never disappears.** Both the dialog composer's pill and
  the automation node's switch stay visible for every agent; where escalation
  cannot happen (an `llm` agent, which is sandboxed every turn already; an ACP
  agent, which runs on the user's own machine; an agent pinned to a static
  environment; or a dialog with no agent picked yet) they are disabled with the
  reason in the tooltip / hint line instead of silently vanishing.
- **Self-verify skill toggle** for chat agents: verification attempts before
  the final answer, on by default for escalated runs.
- **Knowledge bases** (`docs/architecture/knowledge-base.md`): documents are
  chunked, embedded through the configured provider, and searched with
  pgvector; per-project knowledge bases with document upload, reprocessing and
  citations in chat answers.
- **Answer from the knowledge base** switch on a chat agent's settings — the
  `auto` retrieval mode of `agents.rag_mode`: with it on, every turn searches
  the bases bound to the agent first and the reply carries a **Sources** block
  with each passage, its document, base, relevance and a preview.
- **Agent memory**: the Interstorm PRO MCP server's `memory_save`, `memory_list` and
  `memory_delete` tools, a **Memory** tab per agent to read, add and forget
  facts, and recall of the few most relevant ones into each chat turn.
- **Read-only data connectors** (`docs/architecture/data-connectors.md`):
  workspace-level SQL connections (PostgreSQL, MySQL, SQL Server) and 1C OData
  publications, bound to agents on the same tab as knowledge bases. SQL runs
  one `SELECT`/`WITH`/`SHOW`/`EXPLAIN` statement per call through a lexer guard
  (row and time caps included); the 1C client only ever issues GET. Bundled
  `data-analyst` and `db-navigator` skills carry the procedure.
- **Chat operator role template** (`project_chat_operator`) — read the project,
  its agents and conversations, and post to them, without touching tasks or
  settings.
- **Skills catalog** (`docs/plugins/skills-plugin-system.md`): browse installed
  skills with version, source and updated date; import a multi-file skill from a
  `.zip`, a folder or a public Git repository (GitHub, GitLab, Bitbucket,
  Codeberg); refresh a Git-sourced skill
  with a per-file diff before applying; preview a package as a file tree plus
  its manifest; toggle a skill per agent without detaching it.
- **Second PostgreSQL database for the knowledge base** — bundled as a
  `pgvector/pgvector` service in `deploy/docker-compose.prod.yml`,
  `docker-compose.dev.yml` and `docker-compose.e2e.yml` (own volume,
  `KB_APP_DSN`/`KB_READER_DSN`; the main postgres is unchanged), and as a
  bundled StatefulSet plus an init Job in the Helm chart
  (`knowledgeBase.enabled`). An external pgvector database is still supported
  through `KB_APP_DSN`/`KB_READER_DSN` or `knowledgeBase.appDsn`/`readerDsn`.
- `kb/init-kb-db.sh` is now a published release asset, so a release-based
  install and upgrade can always provision the `kb_app`/`kb_reader` roles and
  the `vector`/`pg_trgm` extensions.
- **A meeting is operated from a translated control bar.** Microphone, camera
  and screen sharing had always worked — the access token grants every source
  and the LiveKit prefab draws the buttons — but the prefab labels are hardcoded
  English (`Microphone`, `Share screen`, `Leave`), there is no translation API
  in `@livekit/components-react` 2.9.26, and the room already showed a second,
  duplicated leave button of its own. `meeting-control-bar.tsx` now draws the
  strip: state-aware mic/camera toggles with persistent user choices, screen
  sharing offered to every participant (a source restriction would mean
  `canPublishSources` in the token, which stays empty), device pickers,
  "start audio" for browsers that block playback, and one design-system leave
  button. The prefab's own `ControlBar` is hidden by a single scoped rule in
  `index.css` — the grid, focus layout and pinning stay the prefab's. Recording
  is unchanged and still audio-only (`AudioOnly: true` egress).
- **A task's deadline can name a time of day.** `tasks.due_time` (migration
  `000118_task_due_time.sql`) keeps a zone-free `HH:MM` beside `due_date`: a
  shape check refuses `9:00` and `24:00`, and `ck_tasks_due_time_needs_date`
  refuses a time without the day it belongs to, so the planner's "the task is
  due at 14:30" is as real as its date. The properties panel paints the time
  under the due date, the card appends it, clearing the date clears the time,
  and the change is logged as `due_time`. Every day-based query — cursors,
  `due_date_after`/`due_date_before`, the Gantt span, `due_date_reached` — is
  untouched: the date column still decides the day.
- **A meeting and a task name the same moment.** A meeting can be planned from
  a task: the create dialog starts at the task's due moment (`due_time`, or
  09:00 when the task only has a day) and keeps `source_task_id`, which already
  routes the protocol, the audio and the system comment back to that task. The
  same dialog works the other way round — any task in the project is reachable
  through one search picker, and the link can be dropped — and the meeting
  detail grew a **Task** row with *change/link*, *unlink* and **Align to task**,
  which moves the meeting's start onto the task's due moment on demand.
  Copy-on-link, never a live sync: editing the task afterwards moves the meeting
  only when asked. `PATCH /meetings/{id}` accepts `source_task_id` (absent =
  unchanged, `null` = unlink, a value = relink after the same-project check, and
  only while the meeting is still scheduled, so no protocol is ever left behind
  on the previous task), and the task detail's **Related meetings** block now
  prints when each meeting starts.
- **A dialog can start with a file from your own disk.** Attaching was the agent's
  privilege: `POST /agents/me/conversations/{id}/attachments` existed and a person
  had read-only routes. The composer now takes files three ways — the paperclip, a
  drag onto the input, a screenshot from the clipboard — and the bytes reach both
  places an agent works. Migration `000119_conversation_upload_attachments.sql` adds
  `conversation_attachments.extract_text`/`extract_status`, the upload policy on
  `workspace_settings` and `agents.vision_enabled`. Two transports: a form POST up to
  10 MiB, and a presigned path up to 50 MiB where the browser sends 5 MiB parts
  straight to the object store, so a big scan survives a dropped connection (its chip
  resumes from the parts that landed) and its bytes never pass through the API
  process. Text is read synchronously at upload — plain text, HTML, docx and xlsx, PDF
  through the doc-worker, pictures through the vision client — and a failure is a
  status (`failed`, `skipped`, `too_large`), never a refused upload, because the file
  itself already arrived. In a sandbox turn the runner copies the originals into
  `.attachments/` of the working directory — a delivered-id manifest makes it
  incremental and restart-safe — names them in `.goosehints`, and keeps the directory
  out of artifact collection; in a chat turn with no filesystem the extracted text
  rides the prompt under its own budget (8 000 characters a file, 24 000 a turn), and a
  picture rides as an image content part only when the agent is marked
  `vision_enabled`. Which message carried what lives in that event's `attachment_ids`
  payload: the event row is written by the runner, so its id cannot be a column at send
  time. `GET|PUT /admin/settings/attachment-limits` holds the policy — blocked
  extensions, the size and count ceilings per turn, the presigned switch — readable by
  any signed-in member, because the composer rejects a blocked extension before it
  uploads, and writable on `settings.security:write` beside the MFA policy, which is
  where the admin card sits (`?section=security`). Only the uploader can remove a file
  (`ATTACHMENT_NOT_AUTHOR`), a project dialog warns that the file becomes visible to
  the whole team, and a card can be pushed onto a task.

- **Meetings live on the home calendar, and the calendar can make one.** The home
  page opens on **Calendar** rather than the list: every day cell carries two lanes —
  meetings on top with their `HH:MM–HH:MM` range (a live one pulses, an ended one is
  muted), tasks below — and the panel beside the grid draws a 00:00–24:00 axis with a
  block per `scheduled_at + duration_minutes`, a task at its `due_time` or as an
  all-day marker, and a header that sums the day into hours of meetings and a task
  count. Clicking a free half-hour slot opens **Create meeting** with that time
  already filled in. A slot belongs to no project, so the dialog gained a project
  picker backed by a lazy capability check on the chosen project: **Create** stays
  disabled until the server says the caller may write there, and switching the
  project drops the source task, which is what the API's same-project FK rule
  requires anyway. The lanes read one new endpoint instead of fanning out per
  project: `GET /api/v1/users/me/meetings?from&to` returns the caller's meetings
  across every project — as organizer, through an active member invite or as a
  participant — oldest first with a keyset cursor, `scheduled`/`live`/`ended` only,
  and an `enabled` flag in the same envelope, so an installation with meetings turned
  off shows no lanes instead of an error. Creating a meeting now also records the
  organizer as an accepted `member` invite, which is what makes their own meeting
  findable by them without touching `meeting_participants` and without a
  notification. Dated tasks for the visible window come from the existing
  `/users/me/tasks` with `from`, `to` and `sort=date` under an interval-overlap
  predicate on `start_date`/`due_date`, so tasks with neither date stay exactly where
  they were — in the **Unscheduled** section. No migration: the meeting and task
  columns already carried everything the calendar draws.
- **A finished turn can be run again.** The newest answer in an agent dialog now
  carries **Regenerate** («Перегенерить»), and it replays the turn instead of adding
  one: `POST /api/v1/projects/{id}/conversations/{c}/regenerate` and its global twin
  `POST /api/v1/agents/conversations/{c}/regenerate` take the last `user_message` —
  its text, its `context_items` and its attachments — mark the transcript with a
  `turn_restarted` event holding `supersede_after`, and publish a trigger flagged
  `regenerate`. The events table stays append-only and no migration ships:
  superseded rows are hidden by a predicate in `ListConversationEvents`, applied to
  the page *and* to `COUNT(*)` so history pagination cannot start lying, while the
  flag keeps both writers of `user_message` — the runner and the ACP daemon — from
  recording the question a second time. A dialog that is still running, or has no
  finished turn to repeat, answers `409 AGENT_CONVERSATION_NOT_REGENERABLE`.
- **An automation can be started from outside, and it can be told something.** The
  `api_trigger` node used to swallow its request: the webhook route read
  `X-Webhook-Token`, queued a run and discarded the body, so an integration that
  needed to pass a value had to write it into a task field first. A trigger now
  declares its input — `input_fields` of `{key, type, required, enum, label,
  description}`, at most 30 — and the declaration is checked when the node is
  saved, so a key nothing could ever substitute (`raw`, a space, a dot, a hyphen) or a
  duplicate is the author's 400 rather than a caller's mystery. At the entry,
  required fields must be present, types must match and an `enum` value must be
  listed, or the call answers `400 AUTOMATION_INPUT_INVALID` **before a run row
  exists**; undeclared keys are never rejected, because integrators add fields and
  a graph should not break because of it. Every scalar of the body then becomes
  `{{event.<key>}}` (4000 bytes) and the body verbatim becomes `{{event.raw}}`
  (16 KiB) for block templates, and a third condition field group (`event_field`)
  branches on them with the operators a text value can honestly support — a run
  started by any other trigger satisfies only `is_empty`. `WalkContext.EventVars`
  is carried through `PendingDelay` and `PendingAgentWait`, so a node reached after
  a two-hour pause still resolves the call that started it. Two doors, one
  mechanism: the public `POST /api/v1/webhooks/automations/{nodeId}` — now with a
  1 MiB body cap, the same per-IP budget the Git platform webhook route carries
  and the token verified before the body is read — and the authenticated
  `POST /api/v1/projects/{p}/automations/{a}/run` behind `workflows:write`, which
  is what lets the builder's own **Run** button and
  a server-side caller exercise one path. Both answer `202` with a `run_id`
  generated at the entry rather than inside the walk, which is what makes a repeat
  deliverable as the same run: `(trigger_node_id, external_key)` is unique while a
  24-hour window is open (`000127_automation_external_run.sql`, released lazily
  inside the claiming transaction, since Postgres refuses a `now()` predicate in an
  index), the key coming from the `Idempotency-Key` header or the node's declared
  `idempotency_field`, and the caller that loses the race gets the existing run
  back with `duplicate: true` and publishes nothing. The authenticated door may
  additionally wait up to 5 s and report the status and per-node trace if the walk
  finished in that window; a graph that pauses returns `running` and the run id
  stands on its own via `GET .../runs/{runId}`. No new IAM action: the trusted door
  is `workflows:write`. In the interface, the trigger panel gains the field table,
  the repeat-key picker and a copyable `curl`; the condition editor hides
  **Target** for event fields exactly as it does for sprint and docauto ones; and a
  Run dialog plus a visible `external_key` in run history make a redelivered call
  one row instead of two indistinguishable ones. See
  [docs/architecture/external-automation-activation.md](docs/architecture/external-automation-activation.md).

### Changed

- **The protocol button says what the meeting hands over.** The action under a
  finished meeting is now named **Create protocol and transcript**
  («Создать протокол и расшифровку») instead of *Create protocol*, because the
  pair is what a person is after once the call ends. *Regenerate* keeps its
  narrower name on purpose: a second run rewrites the protocol from the
  transcript it already has and does not touch the transcript itself.
- **A recording starts without asking permission.** Starting one used to be
  blocked until everyone in the room had opted in, which turned a meeting's
  first minutes into paperwork. The room already paints a live **recording**
  badge for everyone inside it, and that badge is now the notice: joining is
  never blocked, and `POST /meetings/{id}/recording/start` (and `stop`) is
  allowed for anyone the project lets manage meetings — `meetings:write`, so
  members as well as the organizer — while ending the meeting stays with the
  host. The refusal kept is a practical one: an empty room still produces
  audio, a transcription and a protocol, so it answers
  `MEETING_NO_PARTICIPANT` (409) instead of spending on silence.
  `consent` leaves the join payload, `recording_consent_at` leaves the
  participant, the join form loses its switch, and migration
  `000120_drop_meeting_recording_consent.sql` drops the column.
- `install.sh` and `upgrade.sh` end with a **Verifying databases** step that
  checks each database separately: reachable, roles present, `vector`
  installed. Failures name the exact command to run. `upgrade.sh` re-applies
  the roles script, which is how an installation whose volume already existed
  gains the two roles — the postgres entrypoint only runs it on a first boot.
- `deploy/README.md` documents upgrading an existing installation, including
  what to do when the embedding model's dimension changes: the vector column
  cannot be `ALTER`ed, so the schema is recreated and documents re-ingested
  (`docs/architecture/knowledge-base.md`, `deploy/README.md`).
- Deleted skills that an agent is attached to are refused instead of silently
  detaching the agent.
- **Chat journeys in e2e** (`apps/e2e/tests/journeys`): the full path from a
  dialog through memory, a cited knowledge-base source, the SQL toolset and
  Code Interpreter escalation; a multi-file skill imported from Git through the
  UI and attached; and a cron automation dispatching an agent whose
  conversation lands under **Runs**. The stack answers with `mock-llm`, serves
  the Git archive from `mock-git`, and runs the checkout's `apps/mcp` inside
  agent-runner (`INTERSTORM_MCP_DEV_SOURCE_DIR`) instead of the npm package.
  `docs/perf/chat-tab.md` records a single dialog and a 50 × 5 load run against
  the same stub.

### Fixed

- **Answering one of an agent's questions no longer locks the others.** An agent
  that needed four clarifications asked four questions and the card accepted the
  first click: the answer went out immediately, the card locked and the remaining
  three were lost, so the agent had to ask again. A question now travels as a
  **batch** end to end. The MCP tool takes `questions[]` — 1 to 6 questions, 2 to
  10 options each, `question`/`options` still accepted for a single one, both at
  once refused — and writes the whole batch into ONE comment on a task or
  document; in chat, several `ask_user_question` calls made in the same turn are
  folded into the one card that is already there. The card collects an answer per
  question and sends them together: one **Send answers (N of M)** click, one
  message, one reply comment that @-mentions the agent (a mention is what wakes
  it). Answers go as a `interstorm-ask-answer` block rather than translated prose — a
  fenced JSON payload the web, the comment renderer and the agent all read, and
  nothing a localization can break; a question the person skipped comes back as
  `null` and is shown as *no answer* instead of quietly becoming one. A card is
  locked by the history rather than by a turn being over: answered state is
  derived from the messages (or reply comments) that already carry the answers,
  and only the newest ask card is answerable, so a reload cannot be clicked
  twice. Backwards compatible both ways — an older MCP payload renders its single
  question and still submits on one click, a newer payload renders in a web build
  that predates batching — and text the person types themselves is never decoded
  as an answer. See the `ask_user_question` section of
  `apps/mcp/ALL_TOOLS.md`; `apps/e2e/features/projects/agent-questions.feature`
  and `ask-question.test.ts` cover the batch, the skip and the folded calls.
- Saving a chat agent's settings from the **Overview** tab failed with
  `AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE`: the form sent the git committer,
  Docker and default environment/folder fields the server rejects for a
  `chat` agent. It now sends only what a chat agent owns, and hides the
  fields it cannot use.
- A release-based install mounted a `kb/init-kb-db.sh` it never downloaded,
  which made the bundled knowledge-base container fail to start. Both scripts
  and the release workflow now ship and fetch it.
- **Video meetings did not come up on a fresh install or after `upgrade.sh`.**
  The `livekit` container writes `LIVEKIT_API_KEY` into `webhook.api_key` with
  `sed`, and that `sed` was single-quoted, so the literal text
  `${LIVEKIT_API_KEY}` was written instead of the key. LiveKit does not expand
  environment variables inside its config file: it refuses a webhook key it
  does not know, prints `api_key is required to use webhooks` and exits with
  status 0, so `restart: unless-stopped` turned it into a silent restart loop
  about once a minute. The substitution is double-quoted now in both compose
  files and the Helm chart, and an empty key fails at once with a message
  instead of looping. Because `livekit-egress` listed `livekit` as a
  **required** health dependency, the loop also aborted the rest of `up`:
  `web`, `realtime` and `agent-runner` were created but never started, so an
  upgrade left them to be started by hand. That dependency is now
  `required: false`, and a broken LiveKit no longer holds back the rest of the
  stack. `upgrade.sh` also retries `up` once and, if the stack still does not
  start, prints `ps -a` and exits non-zero instead of announcing a successful
  upgrade; it now validates `LIVEKIT_API_KEY` as alphanumeric before starting,
  the same rule `install.sh` already enforced.
- **A meeting opened its window and never connected.** `LIVEKIT_PUBLIC_URL` was
  derived from `PUBLIC_URL` by substituting its scheme and appending `/livekit`,
  so an install whose public URL was still `localhost` — one set up before its
  domain existed, or a `PUBLIC_URL` left at its default — wrote
  `ws://localhost/livekit`. That value passes every check the API makes (it only
  requires the four LiveKit keys to be non-empty), LiveKit still creates the
  room over the compose network, and the browser is handed a URL it can never
  reach: Chrome refuses a `ws://localhost` connection from a public origin as
  the `loopback` address space, so no signalling runs, the room stays empty,
  and both scripts reported success. `install.sh` now detects a loopback host in
  `LIVEKIT_PUBLIC_URL` and replaces it with the value derived from the site's
  own `PUBLIC_URL` (only when the site itself is not loopback, so localhost
  installs keep working), warning loudly; `upgrade.sh` repairs an existing
  `.env` the same way, falling back to `wss://<SITE_ADDRESS>/livekit` when
  `PUBLIC_URL` is still `localhost` — the address Caddy actually serves — and
  otherwise says exactly what to set. A private/LAN address is left alone: a
  single-network install behind `ws://192.168.x.x/livekit` is legitimate.
- **The meeting room rendered as raw, unstyled markup.**
  `@livekit/components-styles` was never a dependency and nothing imported it,
  so `VideoConference` emitted its `lk-*` markup with no CSS behind it: tiles
  without size or `object-fit`, the grid not filling the frame, the control bar
  sitting in normal flow instead of overlaid on the video. LiveKit's own
  `warnAboutMissingStyles()` only speaks under `NODE_ENV=development` (it looks
  for the `--lk-has-imported-styles` variable), which is why the room looked
  merely ugly in `bun dev` and the defect was silent in a production build. The
  package is a pinned dependency now, imported once by `meeting-room.tsx`, and
  the room wrapper carries `data-lk-theme="default"` — the attribute the
  stylesheet scopes its `--lk-*` variables and colours to.
- **Attaching a file no longer waits on choosing an agent.** The clip button is
  offered whenever the person may reply, but staging an upload has to create the draft
  conversation first and `createDraft` refused without an agent
  (`aiChat.selectAgentFirst`) — so with JEV off and several agents in the project the
  tray was dead until someone noticed the picker. The picker now falls back the way a
  person would: the agent last used in this project (`interstorm:chat:lastAgent:<projectId>`,
  `interstorm:chat:lastAgent:global` outside a project) while it still exists, otherwise the
  first in the list, and only while nobody has clicked. Because an agent is fixed for
  the life of a conversation, the tray says so under the file chips
  (`agents.thread.attach.defaultAgentNotice`) instead of letting an upload pick silently.
- **A file the agent promised is either delivered or explained.** Turn artifacts were
  collected only when this process owned the sandbox handle, so a conversation bound to
  a static environment — where `Result.Handle` is deliberately `nil` — attached nothing
  at all, and every other shortfall ended as a `Warn` line in a log. Collection now
  resolves the target exactly the way an incoming upload does (sandbox `Exec`, or
  `ExecEnvironment` with `trigger.Workdir`), walks a newest-first candidate list under
  one `artifactLimits` block (200 files, 8 MiB per file, 32 MiB per turn), runs even
  when the turn itself errored, and reports whatever it could not attach as an
  `artifacts_missing` event: `skipped_over_limit`, `skipped_too_large`,
  `collection_failed`, `turn_failed`, or `claimed_no_file` when the reply announces a
  document that never appeared. The thread renders that payload as a red block with the
  file names, their sizes, the reason and a **Try this turn again** button that runs the
  regenerate above; the two bundled skills state the same rule to the model — a file is
  not done until it is among the attachments.

### Security

- `kb_reader` is verified at start-up to be unable to write, so search never
  runs with the schema owner's privileges.
