# Deploy

This directory contains deployment assets for three distinct use cases:

- contributor-friendly local development;
- production container deployment for self-hosters (Docker Compose);
- production deployment on Kubernetes — see [helm/README.md](helm/README.md).

## Contents

| File | Description |
|---|---|
| `docker-compose.dev.yml` | Local development stack: PostgreSQL, pgvector (knowledge base), Valkey, RustFS, and optional app containers |
| `docker-compose.prod.yml` | Production stack: pulls pre-built images from GHCR (`ghcr.io/interstormpro/interstorm-*`), no source checkout required |
| `docker-compose.e2e.yml` | End-to-end test stack mirroring production topology with fixed test credentials |
| `.env.dev.example` | Optional environment file for `docker-compose.dev.yml` (tunnel / custom domain) |
| `.env.production.example` | Example environment file for manual production deployments |
| `caddy/` | Gateway container: `Caddyfile` (stock `caddy:2-alpine` image, no custom build needed) |
| `kb/` | `init-kb-db.sh` — first-boot script of the bundled pgvector container: creates the `kb_app`/`kb_reader` roles and the `vector`/`pg_trgm` extensions (they are superuser-only and per-database, so the API cannot do this itself) |
| `helm/` | Kubernetes Helm chart — same stack, deployed via `helm install` instead of `docker compose up` |

Service container definitions live with each service:
- [`services/api/Dockerfile`](../services/api/Dockerfile)
- [`apps/web/Dockerfile`](../apps/web/Dockerfile)

## Production Deployment

### Recommended: install script

The easiest way to run Interstorm PRO without cloning the repository is via the install script
published with each release. It downloads the compose file and Caddyfile, walks you
through configuration interactively (database, storage, networking/HTTPS, AI agent),
generates a `.env` with strong random secrets, and starts the stack.

```bash
curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/install.sh -o install.sh
bash install.sh
```

#### Install from a fork branch

Set `INTERSTORM_SOURCE_REPO` and `INTERSTORM_SOURCE_REF` to download the installer and deployment
assets from a Git branch instead of GitHub Releases. For example, from
`InterstormPRO/interstorm`'s `master` branch:

```bash
curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/install.sh | \
  INTERSTORM_SOURCE_REPO=InterstormPRO/interstorm INTERSTORM_SOURCE_REF=master bash
```

Branch mode reads `deploy/docker-compose.prod.yml` and `deploy/caddy/Caddyfile`
from the selected ref. The source is recorded in `.env`, so subsequent upgrades
reuse it. `INTERSTORM_VERSION` still selects the Docker image tag; leave it unset to use
`:latest`.

By default the containers are the official `ghcr.io/interstormpro/interstorm-*` and
`ghcr.io/interstormpro/interstorm-agent-server-goose` images. If the fork publishes its own
images, point the installer at them as well:

```bash
curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/install.sh | \
  INTERSTORM_SOURCE_REPO=InterstormPRO/interstorm INTERSTORM_SOURCE_REF=master \
  INTERSTORM_IMAGE_PREFIX=ghcr.io/example-fork/interstorm \
  INTERSTORM_AGENT_SERVER_IMAGE_PREFIX=ghcr.io/example-fork/interstorm bash
```

Fetching files from a branch does not build or publish container images; the
selected image tags must already exist in the configured registries. To run the
fork's own code instead of the upstream images, see
[Building images from your own fork](#building-images-from-your-own-fork).

The installer supports:

| Option | Description |
|---|---|
| Bundled PostgreSQL | Starts a postgres container (default) |
| External PostgreSQL | Supply a `DATABASE_URL`; postgres container is suppressed |
| Bundled Valkey | Starts a Valkey container for cache and event streams (default) |
| External Redis/Valkey | Supply a `REDIS_URL`; valkey container is suppressed |
| Bundled knowledge base | Starts a `pgvector/pgvector:pg17` container for RAG document chunks and embeddings (default) |
| External knowledge base | Supply both `KB_APP_DSN` and `KB_READER_DSN`; the kb container is suppressed |
| Self-hosted RustFS | Starts a RustFS container for S3-compatible file storage (default) |
| AWS S3 | Supply AWS credentials; RustFS container is suppressed |
| HTTPS | Enabled by default — Let's Encrypt for a real domain, Caddy's local CA otherwise; can be disabled for plain HTTP |
| Agent Runner | Enabled by default; can be skipped to reduce resource usage. See [docs/ai-agent/api-design.md](../docs/ai-agent/api-design.md) for the agent REST API once it's running. |
| Video meetings | Disabled by default; when enabled, adds the LiveKit server, its audio recorder, and the `meetings` profile. See [Video meetings](#video-meetings-optional). |

#### Building images from your own fork

`docker-compose.prod.yml` only pulls images — it never builds from source. An
install created from a fork therefore runs the upstream images unless the fork's
own images are built and pinned. From a checkout of the fork:

```bash
git clone https://github.com/InterstormPRO/interstorm.git && cd interstorm
bash scripts/build-images.sh --env-file /srv/interstorm
```

`--env-file` is the directory holding the installation's `docker-compose.yml` and
`.env` (the `INTERSTORM_DIR` you gave `install.sh`). The script builds `api`, `web`,
`realtime`, and `agent-runner` — name services to narrow that down, or add
`agent-server` to rebuild the sandbox image too — tags each one
`<prefix>-<name>:local-<rev>` (default prefix `interstorm-fork`), and rewrites
`INTERSTORM_API_IMAGE` / `INTERSTORM_WEB_IMAGE` / `INTERSTORM_REALTIME_IMAGE` /
`INTERSTORM_AGENT_RUNNER_IMAGE` in place, keeping a `.env.bak.<epoch>` copy. Then
restart without `--pull always`, since those tags exist only on this host:

```bash
cd /srv/interstorm
docker compose --env-file .env up -d --force-recreate
```

- `local-*` tags are treated as host-only by both scripts: `install.sh` omits
  `--pull always`, and `upgrade.sh` skips the registry pull and keeps the pins
  instead of re-pointing `.env` at release versions. Re-run `build-images.sh`
  after pulling new commits; `upgrade.sh` still refreshes the compose file,
  Caddyfile, and any new `.env` keys.
- A fresh install takes the same values as inputs —
  `INTERSTORM_YES=1 INTERSTORM_API_IMAGE=... INTERSTORM_WEB_IMAGE=... bash install.sh`; the build
  script prints the exact lines when run without `--env-file`.
- Builds run on the host: budget roughly 5-10 minutes for `api`, 2-3 for `web`
  on a small VPS, and leave room for the build cache plus the resulting images.

#### Non-interactive install (CI, scripts, AI coding agents)

Set `INTERSTORM_YES=1` to skip every prompt. This is **required**, not just convenient,
for unattended use: without it, the script will eventually hit a `read` and block
waiting for terminal input — harmless for a human at a keyboard, but a hang for
anything driving the script programmatically. `INTERSTORM_YES=1` alone guarantees a
complete, silent run: every field not given a value below falls back to a sane
default, generating fresh random secrets as needed.

```bash
INTERSTORM_YES=1 bash install.sh
# or, without a local copy of the script at all:
INTERSTORM_YES=1 bash <(curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/install.sh)
```

> **AI agents:** prefer this script over hand-rolling `docker-compose.yml` / `.env`
> from the [manual setup](#manual-setup) instructions below. It pins compatible
> image tags, generates every secret in the format the services expect, and stays
> in sync with what each release actually needs — a hand-built `.env` is much more
> likely to drift and fail in a way that's hard to diagnose from outside the repo.

Every other prompt can be steered with an environment variable instead of
accepting its default — set `INTERSTORM_YES=1` plus whichever of these you care about.
Variables named after an actual `.env` key are written there verbatim; variables
prefixed `INTERSTORM_` are installer-only choices with no direct `.env` equivalent.

| Variable | Purpose | Default |
|---|---|---|
| `INTERSTORM_DIR` | Installation directory | `./interstorm` |
| `INTERSTORM_VERSION` | Release tag or Docker image tag to install | `latest` |
| `INTERSTORM_SOURCE_REPO` | GitHub `owner/repository` for deployment assets | `InterstormPRO/interstorm` |
| `INTERSTORM_SOURCE_REF` | Git branch or tag; reads raw `deploy/` assets instead of release assets | unset → GitHub Releases |
| `INTERSTORM_IMAGE_PREFIX` | Docker repository prefix for API, web, realtime, and agent-runner images | `ghcr.io/interstormpro/interstorm` |
| `INTERSTORM_AGENT_SERVER_IMAGE_PREFIX` | Docker repository prefix for the Goose agent-server image | `ghcr.io/interstormpro/interstorm` |
| `INTERSTORM_START` | Pull images and start immediately after writing config (`yes`/`no`) | `yes` |
| `ADMIN_USERNAME` | Admin login (min 3 chars) | `admin` |
| `ADMIN_PASSWORD` | Admin login (min 8 chars) | auto-generated |
| `ENCRYPTION_KEY` | 64-char lowercase hex; **must match** the original if reconnecting to an existing DB | auto-generated |
| `DATABASE_URL` | Setting this selects external/managed PostgreSQL and suppresses the bundled container. Recommended managed option: [Neon](https://neon.com) (free tier available) | unset → bundled PostgreSQL |
| `POSTGRES_PASSWORD` | Bundled PostgreSQL only | auto-generated |
| `REDIS_URL` | External Redis/Valkey connection URL (`redis://` or `rediss://`); suppresses bundled Valkey | unset/empty → bundled Valkey |
| `BACKUP_ENABLED` | `true`/`false` (bundled PostgreSQL only) | `true` |
| `BACKUP_DIR` | Host directory for backup dumps | `./backups` |
| `BACKUP_CRON` | 5-field cron, UTC | `0 2 * * *` |
| `BACKUP_RETENTION_DAYS` | Days of backups to keep | `7` |
| `STORAGE_PROVIDER` | `rustfs`/`s3` | `rustfs` |
| `STORAGE_REGION` | | `us-east-1` |
| `STORAGE_BUCKET` | Required if `STORAGE_PROVIDER=s3` | `interstorm` (rustfs only) |
| `STORAGE_ACCESS_KEY_ID` | Required if `STORAGE_PROVIDER=s3` | auto-generated (rustfs only) |
| `STORAGE_SECRET_ACCESS_KEY` | Required if `STORAGE_PROVIDER=s3` | auto-generated (rustfs only) |
| `INTERSTORM_ADDRESS` | Domain or IP Interstorm PRO is reachable at | `localhost` |
| `INTERSTORM_HTTPS` | `yes`/`no`; ignored when `INTERSTORM_ADDRESS=localhost` | `yes` |
| `GATEWAY_PORT` | Only used when serving plain HTTP | `80` |
| `PUBLIC_URL` | Full public URL, no trailing slash | derived from the above |
| `GIT_WEBHOOK_PUBLIC_URL` | Optional origin Git providers deliver webhooks to, when it differs from `PUBLIC_URL`. Existing hooks retain their URL: update each GitHub App's webhook URL or unlink and relink each repository, and remove any stale hooks | `PUBLIC_URL` |
| `PASSKEY_RP_ID` | Optional WebAuthn relying-party ID for passkeys; override only to share passkeys across subdomains (use a parent domain of `PUBLIC_URL`'s host). Passkeys are off when `PUBLIC_URL` is unset, and changing this invalidates every registered passkey | host of `PUBLIC_URL` |
| `INTERSTORM_WEB` | `bundled`/`external` | `bundled` |
| `INTERSTORM_AGENT_RUNNER` | Include the Agent Runner service (`yes`/`no`) | `yes` |
| `INTERSTORM_MEETINGS` | Enable in-project video meetings (`yes`/`no`); adds LiveKit and its recorder behind the `meetings` profile. Re-running the installer with it also turns meetings on in a kept `.env` | `no`; a pre-set `MEETINGS_ENABLED=true` also selects yes |
| `LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET` | LiveKit key pair the server, API, and recorder share | auto-generated when meetings are enabled |
| `LIVEKIT_PUBLIC_URL` | Browser-facing LiveKit URL; must end in `/livekit` | `wss://<PUBLIC_URL host>/livekit` |
| `LIVEKIT_NODE_IP` | IP LiveKit advertises for UDP media | blank → auto-detect |
| `MEETING_STT_BASE_URL` | Optional fallback for the transcription endpoint; the admin settings take precedence | `https://api.openai.com/v1` |
| `MEETING_STT_API_KEY` | Optional — the transcription provider is configured in the admin settings; blank leaves transcription off | unset |
| `MEETING_STT_MODEL` | Transcription model | `whisper-1` |
| `MEETING_STT_LANGUAGE` | Optional ISO language code | blank → auto-detect |
| `MEETING_LLM_BASE_URL` | Optional fallback for the protocol endpoint; the admin settings take precedence | unset |
| `MEETING_LLM_API_KEY` | Optional — the protocol provider is configured in the admin settings; blank makes protocols fall back to the built-in base | unset |
| `MEETING_LLM_MODEL` | Protocol model | unset |
| `IMAGE_PROVIDER_BASE_URL` / `_API_KEY` / `_MODEL` / `_SIZE` / `_TIMEOUT` | Optional fallback for the image generation provider that agents' `generate_image` tool uses; configure it in **Admin → Settings → Image generation**, the page takes precedence | unset |
| `DOCAUTO_OCR_ENDPOINT` / `_API_KEY` / `_FOLDER_ID` / `_MODEL` / `_TIMEOUT` | OCR engine for the docauto *Parse scan into a form* block (Yandex Vision's `recognizeText` today) | unset — the block reports provider not configured |
| `DOCAUTO_LLM_BASE_URL` / `_API_KEY` / `_MODEL` / `_TIMEOUT` | OpenAI-compatible endpoint that extracts a form's fields from the recognised text; also the vision fallback for images | unset — parsing is unavailable until set |
| `DOCAUTO_VISION_MODEL` / `_TIMEOUT` | Vision model used to transcribe an image the OCR engine could not read | unset |
| `INTERNAL_API_KEY` | API → Agent Runner pre-shared key | auto-generated |
| `VALKEY_PASSWORD` | Password (`requirepass`) of the bundled Valkey; URL-safe, embedded in the default `REDIS_URL`. Not needed with an external `REDIS_URL` | auto-generated (a preset value is used as-is) |
| `KB_DATABASE` | Database name inside the bundled kb container | `interstorm_kb` |
| `KB_POSTGRES_PASSWORD` | Superuser password of the bundled kb container. Required by the compose file even with external KB DSNs | auto-generated |
| `KB_APP_PASSWORD` | Password of `kb_app` (schema owner; migrations and writes) | auto-generated |
| `KB_READER_PASSWORD` | Password of `kb_reader` (SELECT only; search and `rag_*` tools) | auto-generated |
| `KB_APP_DSN` / `KB_READER_DSN` | Both set → external pgvector database, bundled container suppressed. Leave both blank for the bundled one; setting only one fails the API at start-up | unset/empty → bundled kb |
| `JWT_SECRET` | | auto-generated |

Fully unattended example — custom domain, S3, no Agent Runner:

```bash
INTERSTORM_YES=1 \
INTERSTORM_ADDRESS=interstorm.example.com \
STORAGE_PROVIDER=s3 STORAGE_BUCKET=my-bucket \
STORAGE_ACCESS_KEY_ID=AKIA... STORAGE_SECRET_ACCESS_KEY=... \
INTERSTORM_AGENT_RUNNER=no \
ADMIN_PASSWORD='a-strong-password' \
bash install.sh
```

Auto-generated secrets are printed at the end of a successful run and saved in
`.env` — nothing is silently left blank. If `INTERSTORM_DIR` already has a `.env` from
a previous run, the script keeps it by default (`y` on "Keep existing .env?")
rather than regenerating from your new variables; delete it first if you want a
clean re-run to pick up new values. See the comment header at the top of
[`scripts/install.sh`](../scripts/install.sh) for this same reference inline
with the script.

### Video meetings (optional)

Project meetings use a bundled LiveKit server plus its audio recorder, and
post-meeting transcription through any OpenAI-compatible
`/audio/transcriptions` endpoint. They are off by default: the `livekit` and
`livekit-egress` services sit under `profiles: [meetings]` and are skipped
unless that profile is activated.

The transcription (STT) and protocol (LLM) providers are not environment
settings any more: an administrator sets them in **Admin → Settings → Meeting
providers**, where each has a base URL, key and model and a "test connection"
button. The `MEETING_STT_*` and `MEETING_LLM_*` variables still work as a
fallback that is read only while the matching field in that page is left blank,
so an existing `.env` keeps working after the upgrade.

`install.sh` sets this up when you answer "Enable video meetings?" or run with
`INTERSTORM_MEETINGS=1`: it generates the LiveKit key pair, derives
`LIVEKIT_PUBLIC_URL` from `PUBLIC_URL` (`wss://<host>/livekit`) and writes
`MEETINGS_ENABLED=true`, after which both `install.sh` and `upgrade.sh` add
`--profile meetings` on every start. Unattended example:

```bash
INTERSTORM_YES=1 INTERSTORM_MEETINGS=1 bash install.sh
```

Transcription and protocols stay off until the providers are filled in on the
admin settings page. To fall back to `.env` instead, pass the optional values
up front:

```bash
INTERSTORM_YES=1 INTERSTORM_MEETINGS=1 \
MEETING_STT_BASE_URL=https://api.openai.com/v1 \
MEETING_STT_API_KEY=sk-... MEETING_STT_MODEL=whisper-1 \
bash install.sh
```

To turn meetings on for an installation that already exists, re-run the
installer from its directory — it keeps `.env`, flips `MEETINGS_ENABLED` to
`true`, and fills in only the LiveKit/STT keys that are still empty, so
credentials, URLs and models already in `.env` are left alone:

```bash
cd /srv/interstorm          # the directory holding docker-compose.yml and .env
INTERSTORM_YES=1 INTERSTORM_DIR=. INTERSTORM_MEETINGS=1 bash install.sh
```

Equivalently, write the values into `.env` yourself — the block in
[`meetings.env.example`](meetings.env.example) lists them all, and
`LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET` just need to be a non-empty
pair the server, API, and recorder can share, for example
`LIVEKIT_API_KEY=API$(openssl rand -hex 6)` and
`LIVEKIT_API_SECRET=$(openssl rand -hex 32)` — then:

```bash
docker compose --env-file .env --profile meetings up -d
```

Requirements and gotchas:

- Media is direct UDP, not HTTP: allow `50000-60000/UDP` and `7881/TCP` from your
  users' networks to the host, in the firewall and any cloud security group.
  Only `/livekit/*` (signalling) is proxied by Caddy, so `LIVEKIT_PUBLIC_URL`
  must end in `/livekit`.
- `LIVEKIT_UDP_PORT_RANGE` overrides that range for both the published ports
  and the range livekit advertises. Set it when the default is unavailable on
  the host — most often Docker Desktop on Windows, where Hyper-V reserves
  parts of `50000-60000` and the container fails to start with `ports are not
  available ... bind: An attempt was made to access a socket in a way
  forbidden by its access permissions`. Check what is reserved with
  `netsh int ipv4 show excludedportrange protocol=udp` and pick a free range of
  the same size, for example `LIVEKIT_UDP_PORT_RANGE=50100-50200`. One port
  carries one media stream, so the range size caps how many participants can
  publish at once.
- `LIVEKIT_NODE_IP` matters only when the host is behind NAT and LiveKit's
  auto-detection advertises the wrong address; `use_external_ip` handles the
  normal case.
- The API refuses to start when meetings are enabled and any of `LIVEKIT_URL`,
  `LIVEKIT_PUBLIC_URL`, `LIVEKIT_API_KEY`, or `LIVEKIT_API_SECRET` is empty;
  `install.sh` and `upgrade.sh` check the same four before starting or
  replacing a stack. The STT/LLM providers are not part of that check — the
  API boots without them and the pages that need one say so.
- `LIVEKIT_API_KEY` must be alphanumeric. LiveKit does not expand `${...}` in
  its config file, so the container copies `livekit.yaml` and substitutes the
  key into `webhook.api_key` itself; a key outside `[A-Za-z0-9]` (or a config
  written by an older release that left the variable name there) makes it
  print `api_key is required to use webhooks` and exit with status 0 — a
  restart loop every ~70 s rather than an error, so `docker logs livekit` is
  where it shows. `install.sh` and `upgrade.sh` reject a bad key up front.
  Re-running `upgrade.sh` rewrites the container command and fixes the loop.
- Recordings go to the object store (`STORAGE_*`) and are deleted after
  `MEETING_AUDIO_RETENTION` (default `720h`); the transcript text stays in the
  database. The recorder is CPU-hungry while a meeting is being recorded
  (`livekit-egress` is capped at 2 vCPU / 2 GB in the compose file).
- `MEETING_MAX_DURATION_MINUTES` (default 480) and `MEETING_TOKEN_TTL` (default
  `10m`) bound meeting length and per-join token lifetime.

### Manual setup

Download the two required files from the latest release:

```bash
mkdir -p interstorm/caddy && cd interstorm
curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/docker-compose.yml -o docker-compose.yml
curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/Caddyfile         -o caddy/Caddyfile
```

Download the example environment file and edit it:

```bash
curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/docker-compose.yml -o docker-compose.yml
# Or use the .env.production.example from the repo as a reference:
# https://github.com/InterstormPRO/interstorm/blob/master/deploy/.env.production.example
```

Create a `.env` with the required variables:

```bash
# Required: generate with 'openssl rand -hex 32'
JWT_SECRET=<strong-random-secret>
ADMIN_PASSWORD=<strong-password>
POSTGRES_PASSWORD=<strong-random-password>
# Required even if you don't plan to use Agent Runner (--scale agent-runner=0) —
# the api service itself refuses to start without this set, since it's also
# used to authenticate the api → agent-runner internal status/control calls.
# Generate with: openssl rand -hex 32
INTERNAL_API_KEY=<strong-random-secret>
# Required to encrypt LLM-type agents' API keys and plugin secrets at rest.
# Not enforced at startup, but leaving it empty stores those values in
# plaintext instead of failing — set it unless you're certain you don't need
# it (e.g. ACP-only agents, no plugins with stored secrets).
# Generate with: openssl rand -hex 32
ENCRYPTION_KEY=<64-char-hex>
PUBLIC_URL=http://your-domain-or-ip
```

Start the full stack (bundled PostgreSQL + RustFS):

```bash
docker compose --env-file .env up -d
```

**With HTTPS** — set `SITE_ADDRESS` to any concrete domain or IP address and Caddy
handles certificates automatically, choosing the right kind for what you give it:

```bash
# In .env: set SITE_ADDRESS to your domain/IP, and PUBLIC_URL/COOKIE_SECURE to match.
SITE_ADDRESS=interstorm.example.com
PUBLIC_URL=https://interstorm.example.com
COOKIE_SECURE=true
```

```bash
docker compose --env-file .env up -d
```

- A real domain name with DNS already pointed here gets a trusted Let's Encrypt
  certificate, renewed automatically. Ports 80 and 443 must both be reachable from the
  internet for the ACME challenge to succeed.
- An IP address, `localhost`, `*.localhost`, or anything else that isn't a publicly
  resolvable domain gets a certificate from Caddy's own local certificate authority
  instead — traffic is still encrypted, but browsers will show a trust warning since
  that CA isn't publicly trusted.

Either way, certificates persist in the `caddy_data` volume across restarts.

Without `SITE_ADDRESS` (or set to a bare port like `:80`), the gateway serves plain
HTTP — the simplest option, and the right one when another proxy or load balancer in
front of this server already terminates TLS.

**With SSH access** (optional, off by default): lets a user `ssh` directly
into a running static environment's own real sshd for pair programming —
see
[`docs/ai-agent/environment-management.md`](../docs/ai-agent/environment-management.md)'s
"Terminal / SSH Access" section and
[`deploy/helm/README.md`'s own "SSH access" section](helm/README.md#ssh-access)
for the Kubernetes/Helm equivalent (same feature, same underlying Go code
in `agent-runner`, on both deployment targets). Each environment's SSH
port is published as a native Docker `-p` binding straight onto this
host — `agent-runner` decides which host port to assign, but nothing
relays traffic through its own process, so a real `ssh` client's full
feature set (agent forwarding, SFTP, further port-forwards) all just
work. Enabling it is setting a port range:

```bash
SSH_BASTION_PORT_RANGE_START=2200
SSH_BASTION_PORT_RANGE_END=2299
```

A user connects with `ssh -p <port> root@<this-host>` once an environment
is `running` — its own Connect page shows the exact port once one's
assigned. Authentication is a public key they've already registered there,
pushed straight into that environment's own `authorized_keys`. Each
environment's sshd host key lives on that environment's own persisted
workspace volume, so it survives restarts the same way its files do — no
separate bastion-wide volume to lose. Leaving
`SSH_BASTION_PORT_RANGE_START`/`_END` unset (the default) means no
environment is ever assigned a port and nothing is ever published for it.

**With port forwarding** (on by default when Agent Runner is installed): lets a
user expose any container port inside a running static environment (their own dev
server, most commonly) at `<this-host>:<host_port>` — the exact same
native-publish mechanism as SSH access above, just for a user-managed,
one-to-many set of forwards a user adds from the environment's Connect
page instead of a single auto-created port. See
[`docs/ai-agent/environment-management.md`](../docs/ai-agent/environment-management.md)'s
"Port Forwarding" section. `install.sh` and `upgrade.sh` pick the range for you —
the first free 100-port window from 2300 up, skipping ports that already have a
listener on the host (including Docker's published ports) and the SSH bastion
range — and write it into `.env`, so nothing needs to be set here. To pin a range
yourself (a router that only forwards fixed ports, say), set them beforehand or
edit `.env` afterwards:

```bash
PORT_FORWARD_RANGE_START=2300
PORT_FORWARD_RANGE_END=2399
```

An existing `.env` whose range key is present but empty is left alone: empty
means "off", the same convention as the SSH range above. Turning it off also
turns off the studio's built-in site preview, which is served from the
environment's forwarded port.

Adding or removing a forward on a running environment requires clicking
"Restart" on its Connect page to apply — Docker has no way to add or
remove a `-p` binding on an already-running container, so the environment
is stopped, recreated from its same persisted volume (no data lost), and
started again with the updated set of published ports.

`PORT_FORWARD_HOST` (the api service's own `${PUBLIC_HOSTNAME:-localhost}`
in `docker-compose.dev.yml`, or the host `install.sh` derived from
`SITE_ADDRESS`/`PUBLIC_URL` in production) is passed to the
`agent-runner` service too, not just `api`: the agent itself is told each
forward's real `<host>:<host_port>` address in-conversation, so if it
starts a dev server on a forwarded port it can hand the user a working URL
directly instead of the user having to look it up on the Connect page.
Over an HTTPS install the site preview does not use this host:port address at
all — it is proxied through the gateway on a `pv-<id>.<sites base domain>`
host, so the forwarded ports never have to be exposed to the internet (see
[Sites hosting](#sites-hosting)).

#### Sites hosting

Publishing a site and opening the studio's preview over HTTPS are the same
mechanism: the API writes files or registers a route against the gateway
container's Caddy admin API, and the gateway serves both. Nothing has to be set
for a normal install: the base domain is read from `PUBLIC_URL` when
`INTERSTORM_SITES_BASE_DOMAIN` is empty, and the admin URL and hosting directory
already default to what this compose file provides:

| Variable | Meaning |
|---|---|
| `INTERSTORM_SITES_BASE_DOMAIN` | Domain `{slug}.<base>` site addresses and `pv-<id>.<base>` preview hosts are minted under. Left empty it falls back to `PUBLIC_URL`'s host; a bare IP or `localhost` yields no base domain, and both features stay off |
| `INTERSTORM_SITES_CADDY_ADMIN_URL` | Where the API pushes those routes; defaults to `http://gateway:2019`, the admin listener of the `gateway` service here. On Kubernetes the chart points it at a separate ClusterIP so a public LoadBalancer never exposes config writes |
| `INTERSTORM_SITES_HOSTING_DIR` | Shared directory the API writes published files into and the gateway reads them from; defaults to `/var/www/sites`, the path of the `sites_hosting` volume both containers mount |

`*.<base domain>` must resolve to this host and the certificate the gateway
serves must cover the wildcard, or published sites and previews resolve but fail
the TLS handshake. With `gateway.autoHttps` on, Caddy asks for the wildcard
itself once the A/AAAA record exists; a manual setup needs a wildcard
certificate in `deploy/caddy/`. Nothing has to be port-forwarded on the router:
preview traffic arrives over the gateway's existing 443.

**With external PostgreSQL** (suppress the bundled container):

```bash
# Set DATABASE_URL in .env to your managed connection string.
docker compose --env-file .env up -d --scale postgres=0
```

> **💡 Looking for a managed PostgreSQL?** [Neon](https://neon.com) is a serverless Postgres platform with a generous free tier, instant branching, and autoscaling — a great fit for Interstorm PRO. Create a database, copy the connection string, and set it as `DATABASE_URL` in `.env`.


**With external Redis/Valkey** (suppress the bundled container):

```bash
# Fresh install: records the connection and skips the bundled container.
INTERSTORM_YES=1 REDIS_URL='rediss://user:password@cache.example.com:6380/0' bash install.sh

# Manual setup: set REDIS_URL in .env, then start with:
docker compose --env-file .env up -d --scale valkey=0
```

The connection must be reachable from the API, realtime, and agent-runner
containers; `localhost` inside a container is not the Docker host. Use a
Redis-compatible service that supports Interstorm PRO's cache, pub/sub, and streams
operations (`GETDEL`, so Redis 6.2+ or Valkey, is required for passkey
ceremonies). Percent-encode reserved characters in credentials. The installer
single-quotes the dotenv value to preserve literal `$` characters and does not
print the connection URL. Keep that quoting when editing `.env` manually.

An unset/empty `REDIS_URL` keeps bundled Valkey. The saved `.env` is the source of
truth for Valkey scaling when re-running the installer or upgrading; to change
an existing installation, edit that file rather than exporting a temporary
`REDIS_URL` override to either script. The installer does not migrate existing
cache or stream data between servers; use the external service's migration
procedure if existing queued work must be preserved.

**With an external knowledge base** (suppress the bundled pgvector container):

```bash
# Fresh install: records both DSNs and skips the bundled kb container.
INTERSTORM_YES=1 \
  KB_APP_DSN='postgres://kb_app:...@vectors.example.com:5432/interstorm_kb?sslmode=require' \
  KB_READER_DSN='postgres://kb_reader:...@vectors.example.com:5432/interstorm_kb?sslmode=require' \
  bash install.sh

# Manual setup: set both in .env, then start with:
docker compose --env-file .env up -d --scale kb=0
```

The database must have the `vector` and `pg_trgm` extensions plus the
`kb_app` (schema owner, writes) and `kb_reader` (SELECT only, search) roles —
`deploy/kb/init-kb-db.sh` provisions exactly that against a superuser connection.
Both DSNs are required together: a half-configured pair fails the API at
start-up instead of silently disabling search. Leave both blank for the bundled
container. See [docs/architecture/knowledge-base.md](../docs/architecture/knowledge-base.md).

**With AWS S3** (suppress RustFS):

```bash
# Set STORAGE_PROVIDER=s3 and real AWS credentials in .env.
docker compose --env-file .env up -d --scale rustfs=0
```

**Without Agent Runner**:

```bash
docker compose --env-file .env up -d --scale agent-runner=0
```

`INTERNAL_API_KEY` must still be set in `.env` even with Agent Runner scaled
to 0 — the api service requires it unconditionally at startup regardless of
whether agent-runner is actually running (see above).

Flags can be combined:

```bash
docker compose --env-file .env up -d --scale postgres=0 --scale rustfs=0
```

### Self-hosted services on a private network

Plugins can't reach private addresses by default. To connect one to a service on your LAN or VPN, such as a self-hosted GitLab, set `PLUGIN_FETCH_PRIVATE_HOSTS` in `.env` to a comma-separated list of exact hostnames and add the same host to the plugin's `allowedOutboundDomains`. On Helm, set `api.plugins.fetchPrivateHosts`. The service must use `https` with a certificate the API container trusts. Loopback and link-local addresses, including cloud metadata endpoints, stay blocked. Read the requirements and security notes in [`docs/plugins/backend-plugin-system.md`](../docs/plugins/backend-plugin-system.md#hosts-on-a-private-network) first.

### Upgrading to a new version

**Recommended: upgrade script.** From the directory where your `docker-compose.yml` and
`.env` live, run the same upgrade script published with each release. It backs up
`docker-compose.yml`, `caddy/Caddyfile`, and `.env` before overwriting them, refreshes
the compose file and Caddyfile, re-pins image versions when you request a specific
release, then pulls and restarts the stack:

```bash
curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/upgrade.sh -o upgrade.sh
bash upgrade.sh
```

#### Upgrade from a fork branch

From the directory containing `docker-compose.yml` and `.env`:

```bash
curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/upgrade.sh -o upgrade.sh
INTERSTORM_SOURCE_REPO=InterstormPRO/interstorm INTERSTORM_SOURCE_REF=master bash upgrade.sh
```

For an installation created by the fork-aware installer, the source variables are
already stored in `.env`, so plain `bash upgrade.sh` also works. Explicit
variables override the saved source. To switch an existing installation to
fork-published images, pass both image prefixes together with `INTERSTORM_VERSION`;
this changes their repositories while pinning the requested tag. To switch back
to upstream releases:

```bash
INTERSTORM_SOURCE_REPO=InterstormPRO/interstorm INTERSTORM_SOURCE_REF= bash upgrade.sh
```

Pin to a specific release instead of `latest`:

```bash
INTERSTORM_VERSION=v1.2.3 bash upgrade.sh
```

Common `--scale` choices from install time are detected and re-applied automatically —
external PostgreSQL (`DATABASE_URL` set), external Redis/Valkey (`REDIS_URL` set),
external knowledge base (both `KB_APP_DSN` and `KB_READER_DSN` set),
AWS S3 (`STORAGE_PROVIDER=s3`), an externally
hosted web app, and a disabled AI agent all stay scaled to 0 without you passing
anything. (Installs from before this was tracked get a one-time best-effort guess for
the web app / AI agent, based on whether a container for that service currently exists,
and the guess is then recorded in `.env` so it isn't re-guessed on the next upgrade —
check the printed messages and override with e.g. `--scale web=1` if a guess is wrong.)
Only pass `--scale` yourself for scaling that isn't one of these, e.g. a custom
replica count:

```bash
bash upgrade.sh --scale web=0 --scale rustfs=0
```

> **Still running the bundled MinIO container from before this release?** `upgrade.sh`
> detects it and refuses to proceed until you say which way you want it — migrate its
> data (see [Migrating from MinIO to RustFS](../docs/deployment/README.md#migrating-from-minio-to-rustfs))
> or keep MinIO running for now with `INTERSTORM_KEEP_MINIO=1` (see
> [that section's follow-up](../docs/deployment/README.md#prefer-to-keep-running-your-existing-minio-container-for-now)).

**Non-interactive (CI, scripts, AI coding agents):** set `INTERSTORM_YES=1` — required for
unattended use, for the same reason as `install.sh`: without it, the script can block
on a prompt with nobody there to answer it. `INTERSTORM_YES=1` proceeds with the upgrade and
takes the default (yes) on any conditional `.env` migration prompt (e.g. switching
`AGENT_SERVER_IMAGE` off the old upstream default). Override with `INTERSTORM_UPDATE_AGENT_IMAGE=no`
if you want to keep that value as-is. `INTERSTORM_PROCEED=no` gives a lightweight,
non-destructive version check — it prints current vs. target version and exits without
touching any files:

```bash
cd /path/to/your/interstorm/install
INTERSTORM_YES=1 bash upgrade.sh
# check what would change without upgrading:
INTERSTORM_YES=1 INTERSTORM_PROCEED=no bash upgrade.sh
```

> **AI agents:** prefer this script over a manual `docker compose pull && up`. It backs
> up `docker-compose.yml`/`Caddyfile`/`.env` first, only re-pins image tags when a
> specific version was requested, and backfills any `.env` variables introduced since
> the install was created — a manual pull+restart skips all of that.

**Manual:** pull the latest images and restart the stack — this is enough when
`docker-compose.yml` and the Caddyfile haven't changed shape since your last upgrade:

```bash
docker compose pull
docker compose --env-file .env up -d
```

Database migrations run automatically on API startup — no manual steps are required.

#### The knowledge-base database on upgrade

The knowledge base is a **second** PostgreSQL database (the *With an external
knowledge base* block above), so an upgrade has to bring its roles and
extensions along too. Both
`install.sh` and `upgrade.sh` do that, and end with a **Verifying databases**
step that reports, per database: reachable, roles present, `vector` installed.
On a failure the message names the exact command to run.

The reason it is not "just run migrations": `kb_app`/`kb_reader` and the
`vector`/`pg_trgm` extensions need superuser rights the API does not have, and
the postgres image only runs `kb/init-kb-db.sh` on the **first** boot of an
empty volume. An installation whose volume already existed therefore never
got them. `upgrade.sh` downloads a fresh `kb/init-kb-db.sh` and re-applies it
— the script is idempotent (`CREATE` only when missing, `ALTER ROLE`
otherwise) — which is also how a changed `KB_APP_PASSWORD`/
`KB_READER_PASSWORD` reaches the roles. To do it by hand:

```bash
cd /path/to/your/interstorm/install
docker compose --env-file .env exec kb sh /docker-entrypoint-initdb.d/10-kb-roles.sh
```

On Helm, the same script runs as the `interstorm-kb-init` Job on every
install/upgrade (`knowledgeBase.initJob.enabled`, on by default);
`kubectl logs -l app.kubernetes.io/component=kb` shows its output if a release
hangs on it.

**Changing the embedding dimension.** `kb_chunks.embedding` is
`vector(N)`, where `N` comes from the configured embedding model
(`embedding_settings.dimension`). PostgreSQL cannot widen or narrow a vector
column that already holds vectors, and similarity scores across two widths are
meaningless — so the API refuses to start instead of silently mixing them
(`kb_chunks.embedding is vector(768) but the configured embedding provider
produces vector(1024)`). Switching models means re-ingesting, not migrating:

```bash
# 1. Nothing may write while the schema is rebuilt.
docker compose --env-file .env stop api

# 2. Drop the knowledge-base schema (chunks, documents, kb_meta) and let the
#    API's own kb migrations recreate it at the new width on the next start.
docker compose --env-file .env exec kb psql -U kb_app -d interstorm_kb \
  -c 'DROP SCHEMA public CASCADE; CREATE SCHEMA public;'

# 3. Dropping the schema also dropped the extensions; recreate them (and the
#    roles, which are untouched but harmless to re-assert).
docker compose --env-file .env exec kb sh /docker-entrypoint-initdb.d/10-kb-roles.sh

# 4. Start the API again; migrations run at the new dimension.
docker compose --env-file .env up -d api
```

Then re-ingest: the document *rows* are gone, but the uploaded files are still
in object storage, so reprocess each document from the KB tab (the document
row's **Reprocess** action, `POST /projects/{id}/knowledge-bases/{kbId}/documents/{docId}/reprocess`)
or upload them again. Chunks that exist without an embedding stay findable
through the ILIKE fallback in the meantime. With an external pgvector database,
run the same `DROP SCHEMA`/init-script steps against it with its own superuser
and re-run `upgrade.sh` to verify.

---

### Upgrading from an earlier installation

The compose project was renamed from `interstorm-prod` to `interstorm` in this release.
Docker Compose namespaces volumes by project name, so existing volumes
(`interstorm-prod_postgres_data`, `interstorm-prod_minio_data`, etc.) are **not** automatically
attached to the new stack. To migrate:

```bash
# 1. Stop the old stack (volumes are preserved on disk).
docker compose -p interstorm-prod --env-file .env down

# 2. Rename each volume you want to keep.
docker volume create interstorm_postgres_data
docker run --rm \
  -v interstorm-prod_postgres_data:/from \
  -v interstorm_postgres_data:/to \
  alpine sh -c "cp -av /from/. /to/"
docker volume rm interstorm-prod_postgres_data

# Repeat for valkey_data and plugin volumes as needed the same way — a raw
# volume copy works for them since their on-disk format didn't change.
#
# The object-storage volume is a special case if you're also still on the
# bundled MinIO: it's named minio_data here, not rustfs_data — this release
# renamed the service, but MinIO's and RustFS's on-disk formats aren't
# compatible, so a raw copy like the postgres one above would just produce a
# rustfs_data volume full of files RustFS can't read. Use the dedicated
# mc-based migration in docs/deployment/README.md's "Migrating from MinIO to
# RustFS" section instead, before starting the new stack below.

# 3. Start the new stack.
docker compose --env-file .env up -d
```

If you are doing a fresh install (no data to keep), no migration is needed.

### Pinning a release version

Set the image variables in `.env` to lock to a specific release:

```bash
INTERSTORM_API_IMAGE=ghcr.io/interstormpro/interstorm-api:1.2.3
INTERSTORM_WEB_IMAGE=ghcr.io/interstormpro/interstorm-web:1.2.3
INTERSTORM_REALTIME_IMAGE=ghcr.io/interstormpro/interstorm-realtime:1.2.3
INTERSTORM_AGENT_RUNNER_IMAGE=ghcr.io/interstormpro/interstorm-agent-runner:1.2.3
```

### Database backups

A `db-backup` container runs alongside the stack and writes a gzip-compressed
`pg_dump` on a cron schedule you control, pruning dumps older than the
configured retention period. It works against the bundled `postgres` container
or an external `DATABASE_URL`.

Configure it in `.env`:

```bash
BACKUP_ENABLED=true             # set to false to turn off backups permanently
BACKUP_DIR=./backups            # host directory dumps are written to
BACKUP_CRON=0 2 * * *           # standard 5-field cron syntax, default 02:00 daily
BACKUP_RETENTION_DAYS=7         # dumps older than this are deleted
# TZ=America/New_York           # interpret BACKUP_CRON in this zone instead of UTC
```

`BACKUP_DIR` is bind-mounted into the container, so it must be a path (relative
to wherever you run `docker compose`, or absolute) — not a bare name.
`BACKUP_CRON` accepts any standard cron expression, e.g. `*/30 * * * *` (every
30 minutes) or `0 2 * * 0` (weekly, Sunday at 02:00). The install script prompts
for all four; existing installs get them backfilled by `upgrade.sh` with these
same defaults.

`BACKUP_ENABLED` is the persisted record of whether the service should run at
all — `--scale db-backup=0` only suppresses it for a single `up` invocation,
so `upgrade.sh` reads `BACKUP_ENABLED` back on every upgrade to decide whether
to re-apply that scale flag automatically, rather than guessing from
`DATABASE_URL` alone. Set it (not just the scale flag) if you want a "no" to
backups during install to stay a "no" on every future upgrade.

Scheduling is handled by `crond` inside the container, which blocks until the
next due minute rather than polling, and the container is capped at 0.5 CPU /
256MB (see `deploy.resources.limits` on the service) — so it stays effectively
idle (well under 1MB RSS, 0% CPU observed) between runs and can't compete for
host resources during the brief dump window either. Raise the memory limit in
`docker-compose.yml` directly if you have an unusually large database.

Dumps are written by the container's root user, so deleting or moving them
directly on the host may require `sudo`.

**Restore** (bundled PostgreSQL container):

```bash
gunzip -c backups/interstorm-<timestamp>.sql.gz | docker compose exec -T postgres psql -U ${POSTGRES_USER:-interstorm} -d ${POSTGRES_DB:-interstorm}
```

**Restore** (external PostgreSQL, using `DATABASE_URL`):

```bash
gunzip -c backups/interstorm-<timestamp>.sql.gz | psql "$DATABASE_URL"
```

Disable automated backups (e.g. if a managed database already handles this):

```bash
docker compose --env-file .env up -d --scale db-backup=0
```

To keep it disabled across future `upgrade.sh` runs as well, also set
`BACKUP_ENABLED=false` in `.env` — otherwise `upgrade.sh` has no record of the
choice and may re-enable it on the next upgrade.

## Development Compose

Use [`docker-compose.dev.yml`](./docker-compose.dev.yml) for local development and contributor onboarding.

When exposing the stack through a tunnel or reverse proxy, copy the example env file and set the public host:

```bash
cp deploy/.env.dev.example deploy/.env.dev
# Edit PUBLIC_HOST and VITE_ALLOWED_HOST in deploy/.env.dev
docker compose --env-file deploy/.env.dev -f deploy/docker-compose.dev.yml up -d
```

Start the full local stack in containers (no tunnel, plain localhost):

```bash
docker compose -f deploy/docker-compose.dev.yml up -d
```

Open `http://localhost:3000` once all services are healthy.

Start only shared dependencies:

```bash
docker compose -f deploy/docker-compose.dev.yml up -d postgres valkey
```

For day-to-day coding, contributors can run the application services directly on the host
and use Docker Compose only for PostgreSQL and Valkey.

### Development service ports

| Service | Port | Notes |
|---|---|---|
| Gateway (Caddy) | **3000** | Main entry point — `http://localhost:3000` |
| PostgreSQL | 5432 | Local database for development |
| Valkey | 6379 | Local cache / event streams |
| API | 8080 (internal) | Routed via gateway at `/api/` |
| Web | 3000 (internal) | Routed via gateway at `/` |
| RustFS S3 API | 9000 | Local object store (S3-compatible) |
| RustFS Console | 9001 | RustFS web UI (credentials: `rustfsadmin` / `rustfsadmin`) |
| Static environment SSH | 2200-2299 | One port per running environment, on by default in dev — see the warning below |
| Static environment port forwards | 2300-2399 | One port per user-added forward, on by default in dev — see the warning below |

Unlike `docker-compose.prod.yml` (opt-in, empty by default), the two ranges
above are **on by default** in dev for convenience. Docker publishes them
on `0.0.0.0`, so any environment you create against this dev stack is
reachable from your whole LAN, not just `localhost`, for as long as it's
running — fine on a trusted network, but worth knowing. Set
`SSH_BASTION_PORT_RANGE_START`/`_END` and `PORT_FORWARD_RANGE_START`/`_END`
empty in a local `.env` override if that's not your situation.

### Database backups (dev)

`docker-compose.dev.yml` includes the same `db-backup` service as production
(see [Database backups](#database-backups) above), pointed at the local
`postgres` container by default. It starts automatically with the rest of the
stack and writes dumps to `deploy/backups/`.

To test it without waiting for the cron schedule, trigger a dump on demand:

```bash
docker compose -f deploy/docker-compose.dev.yml exec db-backup run-backup.sh
ls deploy/backups/
```

To test retention pruning, backdate a dummy file past the retention window
and re-run the script:

```bash
docker compose -f deploy/docker-compose.dev.yml exec db-backup \
  sh -c 'touch -t "$(date -d "@$(($(date +%s)-10*86400))" +%Y%m%d%H%M)" /backups/interstorm-fake.sql.gz'
docker compose -f deploy/docker-compose.dev.yml exec db-backup run-backup.sh
ls deploy/backups/   # interstorm-fake.sql.gz should be gone
```

To watch the cron schedule itself fire, override `BACKUP_CRON` in
`deploy/.env.dev` (e.g. `*/2 * * * *` for every 2 minutes) and tail the logs:

```bash
docker compose --env-file deploy/.env.dev -f deploy/docker-compose.dev.yml up -d db-backup
docker compose -f deploy/docker-compose.dev.yml logs -f db-backup
```

Restore a dump into the local dev database:

```bash
gunzip -c deploy/backups/interstorm-<timestamp>.sql.gz | docker compose -f deploy/docker-compose.dev.yml exec -T postgres psql -U interstorm -d interstorm
```

Stop the development stack:

```bash
docker compose -f deploy/docker-compose.dev.yml down
```

Remove the Postgres volume as well:

```bash
docker compose -f deploy/docker-compose.dev.yml down -v
```

## E2E Compose

Use [`docker-compose.e2e.yml`](./docker-compose.e2e.yml) to spin up a full production-like
stack with fixed, test-safe credentials for running end-to-end tests:

```bash
docker compose -f deploy/docker-compose.e2e.yml up -d --build --wait
docker compose -f deploy/docker-compose.e2e.yml down -v
```

All secrets are intentionally weak and public — never use them outside a local E2E environment.
