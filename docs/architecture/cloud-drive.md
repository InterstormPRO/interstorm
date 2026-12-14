# Cloud Drives

One automation block, **Files from a folder** (`drive_folder_files`), reads a
folder on a cloud drive and attaches the files it has not seen before to the
task the automation runs on. It works for a folder that is fully public, for a
folder an account of the installation can see, and for a folder shared with one
person — the block says which. Yandex Disk is the first provider; everything
above `internal/platform/drive` speaks to the `Provider` interface, so Google
Drive or a self-hosted WebDAV store is a client, not a rewrite.

Everything else about automations (triggers, conditions, graph, runs) is
described in [automation-workflows.md](automation-workflows.md); this page
covers the cloud-drive slice only.

## Core model

- **Connector** — a drive account a project or the whole workspace reads with:
  workspace-wide when `project_id` is null, owned by that project otherwise. Its
  name is unique per scope (case-insensitive) and its credential is stored
  encrypted, never returned by the API.
- **Member account** — the same thing for one person (`/account/drive`). A
  block that reads a folder "as me" uses it, and only its owner can see or
  delete it, so a folder shared with one person stays that person's business.
- **Credential kind** — `oauth` (a refresh token obtained through the consent
  screen; the service renews the access token by itself) or `token` (an access
  token pasted by a person, used as is until the provider expires it).
- **Access mode** — how one block reaches its folder, chosen by a single
  selector:
  - `public` — a share link; no credential at all, the folder's own path is
    empty because the link addresses it.
  - `connection` — a connector (project or shared); for an inbox every
    automation should see.
  - `personal` — the member the block is bound to. The block records
    `owner_user_id` and reads "от имени X"; if that access is revoked the node
    pauses with the reason instead of silently reading as somebody else.
- **Ledger** — one row per file a block has ever seen, keyed by
  (`node_id`, provider file id, checksum). A changed file is a new row, which
  is what makes "only files added or changed since the last run" work: the
  identity is the provider's path plus its md5.

## The block

```json
{
  "drive": {
    "access": { "mode": "connection", "connection_id": "…", "owner_user_id": null },
    "path": "disk:/Inbox",
    "recursive": false,
    "extensions": ["pdf", "docx"],
    "backfill": false,
    "portion": 10,
    "max_file_mb": 50
  }
}
```

| Key | Meaning |
| --- | --- |
| `access` | The three modes above. `public` carries `public_key` (the link, or a bare key), `connection` carries `connection_id`, `personal` carries `user_account_id` and records `owner_user_id`. |
| `path` | The folder inside the owner's disk (`disk:/Documents/Inbox`); inside a published tree it is the path relative to the link. Empty means the root. |
| `recursive` | Walk subfolders too, up to five levels. Without it only the named folder is read. |
| `extensions` | Keep only these file types (`pdf`, `docx`; dots and case are ignored). Empty keeps every file. |
| `backfill` | Process the files that were already in the folder when the block first ran. See below. |
| `portion` | Files one run downloads and attaches (default 10, cap 50). The rest follow in later runs, oldest first. |
| `max_file_mb` | Per-file size cap (default 50 MB). A bigger file is skipped and counted, never retried forever. |

### The first run

A block switched on over a folder with years of history must not fire a run per
file. Without `backfill` the first run only records what is there — those rows
are `skipped` — and attaches nothing. From then on only new and changed files
are queued. With `backfill` the same run treats them as new and starts
attaching immediately.

### One run

1. The folder is walked (paged, 100 entries at a time, capped at 2000 files per
   run) and every file that passes the extension filter is inserted into the
   ledger.
2. Rows of the folder that are no longer in the listing are parked as skipped —
   a deleted or renamed file is not an error.
3. If the queue grew past 500 rows the node pauses with the reason; the panel
   offers a retry once the backlog is dealt with.
4. Up to `portion` rows are claimed (oldest first, `queued` and still-retryable
   `failed`) and each one is downloaded, attached to the task under the
   `drive/` namespace, and marked `processed`. A failed download counts an
   attempt: three attempts later the row is `failed` and the panel offers a
   retry.
5. Rows the run did not finish go back to the queue, so two replicas never
   process the same file.

A file above the size cap, or one that disappeared between listing and
download, is `skipped` with a reason. A revoked credential or a missing folder
**pauses the node** — repeating that request every tick cannot start working —
and the step fails with the pause reason so the run's history says why.

## The consent round trip

With no OAuth application configured the block still works: public links and
pasted tokens need nothing. Set `DRIVE_OAUTH_CLIENT_*` and the "sign in" button
appears.

- `POST /api/v1/drive/accounts/oauth` (or `…/drive/connections/{id}/oauth`)
  answers `{url, state}`; the browser goes to `url`.
- The provider returns the browser to the registered redirect URL (the web page
  `/drive/setup/callback`) with `code` and `state`.
- The page posts both to `POST /api/v1/drive/oauth/finish`, which verifies the
  HMAC state (10-minute lifetime, signed with a key derived from the
  application secret — no extra environment variable), exchanges the code and
  stores the refresh token on the row the state names.

The state is self-authenticating: any browser that comes back with a valid one
may finish the exchange, which is what makes the plain web page a safe landing
spot.

## Limits

| Limit | Value | Where |
| --- | --- | --- |
| Name | 100 chars | connector and account |
| Folder path | 1024 chars | block |
| Public link | 2048 chars | block |
| Recursion depth | 5 | block |
| Files per walk | 2000 | one run |
| Files per run | 10 default, 50 max | block |
| Queue before pause | 500 | node |
| Attempts per file | 3 | ledger |
| File size | 50 MB default | block |
| Browse page | 200 entries | panel |

## API surface

Workspace connectors live under `/api/v1/drive/connections` (writes gated by
`settings:write`), the caller's own accounts under `/api/v1/drive/accounts`
(any signed-in member), and a project's view under
`/api/v1/projects/{projectId}/drive-connections` (reads need
`connections:read`, writes `connections:write`; the list is the workspace's plus
the project's own). The folder picker is `GET …/drive/browse?access_mode=…`,
answering one page of entries for the same access choice the block will save.
`POST /api/v1/drive/oauth/finish` is the one route the browser hits without a
session cookie path of its own — the signed state is the authorization.

## Storage

Migration `000115_drive.sql`:

- `drive_connections` — project/workspace connectors, unique name per scope.
- `drive_user_accounts` — one row per member account.
- `automation_drive_files` — the ledger, unique on
  (`node_id`, `provider_file_id`, `checksum`), with a queue index on
  (`node_id`, `status`, `first_seen_at`).
- `automation_drive_states` — last poll and the pause reason.

## Configuration

Every variable is optional.

| Variable | Meaning |
| --- | --- |
| `DRIVE_API_BASE_URL` | Override the provider's REST root (e2e points it at a stub). |
| `DRIVE_OAUTH_CLIENT_ID`, `DRIVE_OAUTH_CLIENT_SECRET` | The application registered at the provider. |
| `DRIVE_OAUTH_REDIRECT_URL` | The web page the provider sends the browser back to. |
| `DRIVE_OAUTH_AUTHORIZE_URL`, `DRIVE_OAUTH_TOKEN_URL` | Override the consent and token endpoints. |

## In the interface

- **Admin → Settings → Data → Cloud drives** — the workspace and project
  connectors: add (sign in or paste a token), test, rename, delete. A connector
  created with the oauth kind has no credential yet and the row says "нужно
  войти" until somebody signs in.
- **Account → Drives** — the member's own accounts.
- **The block's panel** — the access selector, the folder picker (browsing the
  same folder the block will read), recursion, file types, backfill, portion and
  the size cap.
