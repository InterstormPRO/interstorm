#!/usr/bin/env bash
# Interstorm PRO – upgrade script
#
# Updates an existing Interstorm PRO installation (created by install.sh, or set up
# manually per deploy/README.md) to a new release: refreshes
# docker-compose.yml and the Caddyfile, re-pins image versions in .env when a
# specific version is requested, backfills any .env variables introduced
# since the install was created, then pulls and restarts the stack.
#
# Service scaling from install time (external Postgres, external Redis/Valkey, S3, an
# externally hosted web app, a disabled Agent Runner) is detected from .env
# and re-applied automatically — no need to re-pass the same --scale flags on
# every upgrade. See "Extra arguments" below for scaling that isn't one of
# these.
#
# Upgrading an install that predates Agent Runner (the Go/Goose service that
# replaced the old Python "ai-agent" service)? See "Agent Runner migration"
# below — INTERSTORM_AI_AGENT/INTERSTORM_AI_AGENT_IMAGE and an AGENT_SERVER_IMAGE pointed
# at the old OpenHands-based sandbox are migrated forward automatically,
# preserving whatever enable/disable choice was already made.
#
# Run this from the directory that holds your docker-compose.yml and .env
# (the directory install.sh created, or wherever you set things up manually).
#
# ── Recommended (interactive) ────────────────────────────────────────────────
#   cd /path/to/your/interstorm/install
#   curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/upgrade.sh -o upgrade.sh
#   bash upgrade.sh
#
# ── Fork branch ───────────────────────────────────────────────────────────────
#   Fetch the script and deployment assets from a Git branch instead of a release:
#   curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/upgrade.sh -o upgrade.sh
#   INTERSTORM_SOURCE_REPO=InterstormPRO/interstorm INTERSTORM_SOURCE_REF=master bash upgrade.sh
#
#   install.sh records the source in .env, so later upgrades can omit the two
#   source variables unless you want to switch repositories or branches.
#
#   Branch mode only changes which deployment files are downloaded; images come
#   from the repositories recorded in .env. To run a fork's own code, build it
#   with scripts/build-images.sh --env-file . (from a checkout) first — this
#   script then keeps those "local-*" tags and skips the registry pull instead
#   of replacing them with release images. See deploy/README.md, "Building
#   images from your own fork".
#
# ── Non-interactive (CI, scripts, AI coding agents) ──────────────────────────
#   Set INTERSTORM_YES=1. This is REQUIRED for unattended use — without it, any
#   prompt this script reaches will block on a `read`, and in a sandbox that
#   provides a pty but no human to type into it, that read never returns.
#   INTERSTORM_YES=1 alone is enough to guarantee zero prompts: it proceeds with
#   the upgrade and takes the default (yes) on any conditional .env
#   migration prompt.
#
#   cd /path/to/your/interstorm/install
#   INTERSTORM_YES=1 bash upgrade.sh
#   # or, without a local copy of the script at all:
#   INTERSTORM_YES=1 bash <(curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/upgrade.sh)
#
# ── AI agents: use this script, not a manual `docker compose pull && up` ────
#   This script backs up docker-compose.yml / Caddyfile / .env before
#   overwriting them, only re-pins image tags when you actually asked for a
#   specific version, and backfills any .env variables introduced since the
#   install was created (gateway migration, db-backup service, etc.). A
#   manual pull + restart skips all of that and can leave an installation
#   half-migrated in a way that's hard to diagnose from outside the repo.
#
# ── Environment variable reference ───────────────────────────────────────────
#   INTERSTORM_DIR                    Installation directory to upgrade       (default: .)
#   INTERSTORM_VERSION                Release tag / image tag to upgrade to   (default: the release this
#                                script shipped with, or latest when run from a checkout)
#   INTERSTORM_SOURCE_REPO            GitHub owner/repository for assets     (default: .env, then InterstormPRO/interstorm)
#   INTERSTORM_SOURCE_REF             Git branch or tag for raw assets;      (default: .env, then releases)
#                                when set, deploy/ paths are read from raw.githubusercontent.com
#   INTERSTORM_IMAGE_PREFIX           Docker repository prefix for pinned   (default: .env, then ghcr.io/interstormpro/interstorm)
#                                API, web, realtime, agent-runner and
#                                doc-worker images
#   INTERSTORM_AGENT_SERVER_IMAGE_PREFIX  Agent-server repository prefix     (default: .env, then
#                                ghcr.io/interstormpro/interstorm)
#   INTERSTORM_DOC_WORKER             Switch the local document-reading tier on for   (default: yes)
#                                installs that don't run it yet (yes/no). It is
#                                only ever added, never removed: a worker already
#                                enabled in .env stays enabled whatever this says,
#                                and a "no" won't turn off a tier the install runs.
#                                "yes" still needs the image to be reachable.
#   Both image prefixes follow a fork's branch: with INTERSTORM_SOURCE_REF set and
#   INTERSTORM_SOURCE_REPO other than InterstormPRO/interstorm they default to
#   ghcr.io/<owner>/interstorm, so the images match the deployment files this run
#   downloads from that branch (see "Fork images" below).
#   INTERSTORM_YES                    Skip prompts, use defaults              (set to 1)
#   INTERSTORM_PROCEED                Actually run the upgrade (yes/no).      (default: yes)
#                                "no" prints the current vs. target
#                                version and exits without changing
#                                anything — a lightweight version check.
#   INTERSTORM_UPDATE_AGENT_IMAGE     Switch AGENT_SERVER_IMAGE off the old   (default: yes)
#                                upstream default when found (yes/no).
#                                Only asked for installs that predate
#                                Interstorm PRO's own agent-server image.
#   INTERSTORM_SSH_BASTION            Enable SSH access to environments       (default: no)
#                                (yes/no). Only asked once, for installs
#                                that predate this option.
#   INTERSTORM_SSH_BASTION_PORT_RANGE_START / _END   Only used when enabling  (default: 2200 / 2299)
#                                SSH access as above.
#   INTERSTORM_SSH_BASTION_HOST       Only used when enabling SSH access      (default: derived from
#                                as above.                                the existing PUBLIC_URL)
#   PORT_FORWARD_HOST                 Filled in for installs that predate it,   (default: derived from
#                                from the existing SITE_ADDRESS/PUBLIC_URL   SITE_ADDRESS then PUBLIC_URL)
#                                whenever a port-forward range is set.
#   PORT_FORWARD_RANGE_START / _END   The host window environment ports get     (default: the first free
#                                published in; backfilled when .env has no   100-port window from 2300,
#                                START at all, never touched when START is   skipping ports in use here
#                                present but empty (that is "off").         and the SSH bastion range)
#   INTERSTORM_ACKNOWLEDGE_STORAGE_MIGRATION   Proceed even though a real     (default: unset)
#                                bundled MinIO container still exists (see
#                                "Storage backend migration" below) — set to
#                                1 only after migrating its data to RustFS
#                                by hand (docs/deployment/README.md).
#   INTERSTORM_PRUNE_IMAGES           Remove the images the stack ran on      (default: yes)
#                                before this upgrade once they're no
#                                longer used (yes/no), so repeated
#                                upgrades don't slowly fill the disk.
#   INTERSTORM_KEEP_MINIO              Keep STORAGE_PROVIDER=minio instead of   (default: unset)
#                                migrating to rustfs (see "Storage
#                                backend migration" below) — a stopgap,
#                                not a long-term choice.
#
# Upgrading an install still running the bundled MinIO container? MinIO
# removed its own images from Docker Hub, so this release replaces it with
# RustFS — see "Storage backend migration" further down in this script and
# docs/deployment/README.md's "Migrating from MinIO to RustFS" section. This
# script refuses to proceed until you say which way you want it: migrate the
# data (INTERSTORM_ACKNOWLEDGE_STORAGE_MIGRATION=1, after following the guide
# above) or keep the existing MinIO container running for now
# (INTERSTORM_KEEP_MINIO=1) — it will never silently swap your storage backend out
# from under real attachment data, or silently decide for you which of the
# two you meant.
#
# Extra arguments are passed through to the final `docker compose up -d`,
# for any --scale (or other compose flag) beyond what's already inferred
# from .env above, e.g.:
#   bash upgrade.sh --scale <service>=<n>
#   INTERSTORM_YES=1 bash upgrade.sh --scale <service>=<n>

set -euo pipefail

# ── Colours ───────────────────────────────────────────────────────────────────

BOLD='\033[1m'; DIM='\033[2m'
RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; CYAN='\033[0;36m'
RESET='\033[0m'

info()    { echo -e "${GREEN}✔${RESET}  $*"; }
warn()    { echo -e "${YELLOW}!${RESET}  $*"; }
error()   { echo -e "${RED}✖${RESET}  $*" >&2; }
die()     { error "$*"; exit 1; }
heading() { echo -e "\n${BOLD}${CYAN}── $* ${RESET}${DIM}$(printf '─%.0s' {1..40})${RESET}"; }
bold()    { echo -e "${BOLD}$*${RESET}"; }

# ── Helpers ───────────────────────────────────────────────────────────────────

# has_ctty
# /dev/tty is a device node that exists on disk regardless of whether this
# process actually has a controlling terminal to open — `[[ -e /dev/tty ]]`
# is therefore always true on Linux and doesn't tell us anything. Actually
# attempting to open it is the only reliable test, and it must be the
# condition of an if/elif so a failure (no ctty: ENXIO) doesn't trip
# `set -e` and kill the whole script.
has_ctty() { { : </dev/tty; } 2>/dev/null; }

# ask VAR "Question" "default"
# Reads from /dev/tty when stdin is a pipe (curl | bash).
ask() {
    local _var="$1"
    local question="$2"
    local default="${3:-}"
    local prompt

    if [[ -n "$default" ]]; then
        prompt="${BOLD}→${RESET} ${question} ${DIM}[${default}]${RESET}: "
    else
        prompt="${BOLD}→${RESET} ${question}: "
    fi

    local _input=""
    if [[ "${INTERSTORM_YES:-0}" == "1" ]]; then
        printf -v "$_var" %s "${default}"
        return
    fi
    if [[ -t 0 ]]; then
        read -r -p "$(echo -e "$prompt")" _input
    elif has_ctty; then
        read -r -p "$(echo -e "$prompt")" _input </dev/tty
    else
        printf -v "$_var" %s "${default}"
        return
    fi
    printf -v "$_var" %s "${_input:-$default}"
}

# yes_no VAR "Question" "y|n"
yes_no() {
    local _var="$1"
    local question="$2"
    local default="${3:-y}"
    local answer=""
    ask answer "$question" "$default"
    local answer_lower
    answer_lower="$(printf '%s' "$answer" | tr '[:upper:]' '[:lower:]')"
    case "$answer_lower" in
        y|yes) printf -v "$_var" %s "yes" ;;
        *)     printf -v "$_var" %s "no"  ;;
    esac
}

# download URL DEST
download() {
    local url="$1" dest="$2"
    if command -v curl &>/dev/null; then
        curl -fsSL --retry 3 "$url" -o "$dest"
    elif command -v wget &>/dev/null; then
        wget -q --tries=3 -O "$dest" "$url"
    else
        die "Neither curl nor wget found. Install one and retry."
    fi
}

# set_env_var FILE VAR VALUE
# Replaces an existing "VAR=..." line in FILE, or appends it if absent.
# Goes through a temp file rather than `sed -i` to avoid GNU/BSD differences.
set_env_var() {
    local file="$1" var="$2" value="$3" tmp
    tmp="$(mktemp)"
    if grep -q "^${var}=" "$file" 2>/dev/null; then
        awk -v var="$var" -v val="$value" -F= '
            $1 == var { print var "=" val; next }
            { print }
        ' "$file" > "$tmp"
    else
        cp "$file" "$tmp"
        printf '%s=%s\n' "$var" "$value" >> "$tmp"
    fi
    mv "$tmp" "$file"
}

# rand_hex [LEN]
# LEN random lowercase hex characters (default 32). Same helper as install.sh.
rand_hex() { ( set +o pipefail; LC_ALL=C tr -dc 'a-f0-9' </dev/urandom | head -c "${1:-32}"; ); }

# rand_alnum [LEN]
# LEN random alphanumeric characters (default 24). Same helper as install.sh;
# used for tokens whose consumers only require a matching opaque string.
rand_alnum() { ( set +o pipefail; LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c "${1:-24}"; ); }

# image_is_reachable IMAGE
# True when this host can actually obtain IMAGE: it is already in the local
# image store (scripts/build-images.sh tags its builds `local-<rev>`, and no
# registry has those) or a registry answers a manifest request for it. Nothing
# is downloaded — pulling a multi-gigabyte image to learn whether a service can
# start is not a cheap probe — and a registry that doesn't answer at all is
# cut off after a few seconds rather than stalling the upgrade.
image_is_reachable() {
    local _image="$1" _timeout=()
    [[ -n "$_image" ]] || return 1
    docker image inspect "$_image" >/dev/null 2>&1 && return 0
    command -v timeout >/dev/null 2>&1 && _timeout=(timeout 25)
    ${_timeout[@]+"${_timeout[@]}"} docker manifest inspect "$_image" >/dev/null 2>&1
}

# has_env_var FILE VAR
has_env_var() {
    grep -q "^${2}=" "$1" 2>/dev/null
}

# service_has_container SERVICE
# True if this compose project currently has a container for SERVICE, in any
# state (running, stopped, created) — i.e. some previous `up` actually
# created one, as opposed to it having been scaled to 0.
service_has_container() {
    $COMPOSE_CMD --env-file .env ps -a --services 2>/dev/null | grep -qx "$1"
}

# get_env_var FILE VAR
# Prints VAR's value, or nothing when VAR is absent. A missing variable is a
# normal case (e.g. an .env that predates it), not an error: under
# `set -euo pipefail` a bare `grep` miss would fail the pipeline and silently
# kill any `X="$(get_env_var ...)"` assignment, so the miss is swallowed here.
get_env_var() {
    { grep "^${2}=" "$1" 2>/dev/null || true; } | head -1 | cut -d= -f2-
}

# derive_bare_host URL
# Strips scheme (http(s) and ws(s), so a browser-facing LiveKit URL can be
# checked the same way), path, and port from a URL, leaving just the bare
# hostname/IP. Used wherever a plain host is needed as a default to show the
# user (SITE_ADDRESS's own backfill below, the SSH bastion host prompt) —
# PUBLIC_URL is the one place the real reachable address survives even on a
# plain-HTTP install, since SITE_ADDRESS itself is just the literal string
# ":80" in that case (see install.sh's USE_HTTPS=no branch), with no host
# information left in it at all.
derive_bare_host() {
    local host="$1"
    host="${host#http://}"
    host="${host#https://}"
    host="${host#ws://}"
    host="${host#wss://}"
    host="${host%%/*}"
    host="${host%%:*}"
    echo "$host"
}

# is_loopback_host HOST
# True for names that only resolve on the machine asking for them. A browser on
# any other host can never reach these, so a URL built on one is silently
# unusable rather than visibly wrong — and a private/LAN address is NOT among
# them: a single-network install behind ws://192.168.x.x/livekit is legitimate.
is_loopback_host() {
    case "$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')" in
        localhost|localhost.*|127.*|0.0.0.0|::1|\[::1\]) return 0 ;;
        *) return 1 ;;
    esac
}

# detect_busy_host_ports
# Prints, one per line, every TCP port that already has a listener on this
# host — the ports an environment port-forward could not be published on. Every
# tool that can answer is asked and the answers unioned: `ss` on Linux,
# `netstat` where it is the only one present (macOS reports `*.8080` there,
# hence the `[.:]` in the pattern), `lsof` where neither of the others is, and
# the published ports of running containers — a DNAT rule can hold a port
# without a local listener. A host with none of them prints nothing, which the
# caller reads as "no known conflicts". Best effort: this only steers a default.
# Same helper as install.sh's; these two scripts ship standalone.
detect_busy_host_ports() {
    {
        command -v ss >/dev/null 2>&1 \
            && ss -H -ltn 2>/dev/null | awk '{ print $4 }'
        command -v netstat >/dev/null 2>&1 \
            && netstat -ltn 2>/dev/null | awk '$1 ~ /^tcp/ { print $4 }'
        command -v lsof >/dev/null 2>&1 \
            && lsof -nP -iTCP -sTCP:LISTEN 2>/dev/null | awk 'NR>1 { print $9 }'
        # "0.0.0.0:8080->80/tcp, [::]:8080->80/tcp" -> the host side, in the
        # same `anything:PORT` shape the other probes produce.
        command -v docker >/dev/null 2>&1 \
            && docker ps --format '{{.Ports}}' 2>/dev/null | tr ',' '\n' \
            | awk -F'->' 'NF > 1 { sub(/^.*:/, "", $1); print "published:" $1 }'
    } 2>/dev/null | sed -n 's/.*[.:]\([0-9]\{1,5\}\)$/\1/p' | sort -un
}

# range_avoids_conflicts START END BUSY SSH_START SSH_END
# True when no port of [START,END] is already held: neither by a listener on
# this host (BUSY, space-separated) nor by the SSH bastion range, whose ports
# agent-runner publishes the same way and which must therefore stay disjoint.
# An unset SSH range (bastion disabled) excludes nothing.
range_avoids_conflicts() {
    local _start="$1" _end="$2" _busy="$3" _ssh_start="$4" _ssh_end="$5" _port
    if [[ "$_ssh_start" =~ ^[0-9]+$ && "$_ssh_end" =~ ^[0-9]+$ ]]; then
        (( _start > _ssh_end || _end < _ssh_start )) || return 1
    fi
    # BUSY is a list of ports, deliberately word-split.
    # shellcheck disable=SC2086
    for _port in $_busy; do
        (( _port >= _start && _port <= _end )) && return 1
    done
    return 0
}

# pick_port_forward_range BUSY SSH_START SSH_END
# Prints the "<start> <end>" agent-runner should assign environment port
# forwards from: the first free 100-port window from 2300 upwards, shifted a
# whole window at a time past anything detect_busy_host_ports found or past the
# SSH bastion range, up to 9900–9999 (windows stop there, so PORT_POOL_START's
# 10000+ range can never be reached and needs no check). No clean window means
# the default one plus a warning — an occupied port is a startup failure the
# operator can fix, a featureless upgrade is not. PORT_FORWARD_RANGE_START/_END
# (either spelling) override the search and are only validated.
pick_port_forward_range() {
    local _busy="${1:-}" _ssh_start="${2:-}" _ssh_end="${3:-}"
    local _window=100

    local _override_start="${INTERSTORM_PORT_FORWARD_RANGE_START:-${PORT_FORWARD_RANGE_START:-}}"
    local _override_end="${INTERSTORM_PORT_FORWARD_RANGE_END:-${PORT_FORWARD_RANGE_END:-}}"
    if [[ -n "$_override_start" || -n "$_override_end" ]]; then
        local _start="$_override_start" _end="$_override_end"
        [[ "$_start" =~ ^[0-9]+$ ]] \
            || die "PORT_FORWARD_RANGE_START must be numeric (got '${_start}')."
        _end="${_end:-$(( 10#$_start + _window - 1 ))}"
        [[ "$_end" =~ ^[0-9]+$ ]] \
            || die "PORT_FORWARD_RANGE_END must be numeric (got '${_end}')."
        (( 10#$_start >= 1 && 10#$_end <= 65535 )) \
            || die "Port-forward range must sit inside 1-65535 (got '${_start}'-'${_end}')."
        (( 10#$_end >= 10#$_start )) \
            || die "Port-forward range end (${_end}) must be >= start (${_start})."
        if [[ "$_ssh_start" =~ ^[0-9]+$ && "$_ssh_end" =~ ^[0-9]+$ ]] \
            && (( 10#$_start <= 10#$_ssh_end && 10#$_end >= 10#$_ssh_start )); then
            warn "Port-forward range ${_start}-${_end} overlaps the SSH bastion range ${_ssh_start}-${_ssh_end}; the two must stay disjoint, expect collisions."
        fi
        printf '%s %s\n' "$_start" "$_end"
        return
    fi

    local _candidate=2300
    while (( _candidate + _window - 1 <= 9999 )); do
        if range_avoids_conflicts "$_candidate" "$(( _candidate + _window - 1 ))" "$_busy" "$_ssh_start" "$_ssh_end"; then
            printf '%d %d\n' "$_candidate" "$(( _candidate + _window - 1 ))"
            return
        fi
        _candidate=$(( _candidate + _window ))
    done
    warn "Every 100-port window from 2300 to 9999 has a conflict on this host; keeping the default range. Free the ports or set PORT_FORWARD_RANGE_START/_END in .env."
    printf '%d %d\n' 2300 2399
}

# derive_port_forward_host SITE_ADDRESS PUBLIC_URL
# The bare host a port-forward address (and the site preview URL) is built
# from: SITE_ADDRESS when it carries one — an HTTPS install sets a real
# hostname there — else PUBLIC_URL. A loopback result is kept rather than
# dropped: on a plain-HTTP localhost install http://localhost:2300 is exactly
# the right address, the browser runs on the same machine.
derive_port_forward_host() {
    local _site="${1:-}" _public="${2:-}" _host=""
    case "$_site" in
        "" | ":80" | ":443") ;;
        *) _host="$(derive_bare_host "$_site")" ;;
    esac
    [[ -n "$_host" ]] || _host="$(derive_bare_host "$_public")"
    printf '%s' "${INTERSTORM_PORT_FORWARD_HOST:-${PORT_FORWARD_HOST:-$_host}}"
}

# derive_livekit_public_url URL
# The browser-facing LiveKit signalling URL for a site URL: same origin and
# scheme, plus the /livekit path the gateway proxies to the media server (see
# deploy/caddy/Caddyfile). Prints nothing when URL is not http(s).
derive_livekit_public_url() {
    local url="${1%/}"
    case "$url" in
        https://*) printf 'wss://%s/livekit\n' "${url#https://}" ;;
        http://*)  printf 'ws://%s/livekit\n' "${url#http://}" ;;
        *)         return 0 ;;
    esac
}

# ── Preflight ─────────────────────────────────────────────────────────────────

echo ""
bold "╔══════════════════════════════════════════════════════════╗"
bold "║         Interstorm PRO  –  upgrade an existing installation        ║"
bold "╚══════════════════════════════════════════════════════════╝"
echo ""

if ! command -v docker &>/dev/null; then
    die "Docker is not installed. Get it at https://docs.docker.com/get-docker/"
fi
if ! docker info &>/dev/null 2>&1; then
    die "Docker daemon is not running. Start Docker Desktop (or the daemon) and retry."
fi

COMPOSE_CMD=""
if docker compose version &>/dev/null 2>&1; then
    COMPOSE_CMD="docker compose"
elif command -v docker-compose &>/dev/null; then
    COMPOSE_CMD="docker-compose"
else
    die "Docker Compose not found. Install it from https://docs.docker.com/compose/install/"
fi

info "Docker OK  (compose: $COMPOSE_CMD)"

INTERSTORM_DIR="${INTERSTORM_DIR:-.}"
cd "${INTERSTORM_DIR}"
info "Installation directory: $(pwd)"

if [[ ! -f docker-compose.yml || ! -f .env ]]; then
    die "No existing Interstorm PRO installation found here (missing docker-compose.yml and/or .env). Use install.sh for a fresh install, or set INTERSTORM_DIR to point at your install directory."
fi

# ── Version / URL resolution ──────────────────────────────────────────────────

# CD stamps this to the exact tag of the release upgrade.sh ships with (see
# the "Prepare assets" step in .github/workflows/cd.yml), so a plain
# `bash upgrade.sh` upgrades to a version that's guaranteed to exist instead
# of whatever :latest happens to resolve to. The source tree keeps "latest"
# so a checkout run directly still behaves sensibly. Keep this a standalone
# `NAME="value"` assignment — CD's sed matches on that exact shape.
INTERSTORM_DEFAULT_VERSION="latest"

INTERSTORM_VERSION="${INTERSTORM_VERSION:-$INTERSTORM_DEFAULT_VERSION}"

# An install from a fork records its source and image prefixes in .env. Explicit
# environment values win, including an empty INTERSTORM_SOURCE_REF that switches back
# from raw branch assets to GitHub releases.
if [[ -z "${INTERSTORM_SOURCE_REPO+x}" ]]; then
    INTERSTORM_SOURCE_REPO="$(get_env_var .env INTERSTORM_SOURCE_REPO)"
fi
if [[ -z "${INTERSTORM_SOURCE_REF+x}" ]]; then
    INTERSTORM_SOURCE_REF="$(get_env_var .env INTERSTORM_SOURCE_REF)"
fi
INTERSTORM_IMAGE_PREFIX_EXPLICIT=0
if [[ -n "${INTERSTORM_IMAGE_PREFIX+x}" ]]; then
    INTERSTORM_IMAGE_PREFIX_EXPLICIT=1
else
    INTERSTORM_IMAGE_PREFIX="$(get_env_var .env INTERSTORM_IMAGE_PREFIX)"
fi
INTERSTORM_AGENT_SERVER_IMAGE_PREFIX_EXPLICIT=0
if [[ -n "${INTERSTORM_AGENT_SERVER_IMAGE_PREFIX+x}" ]]; then
    INTERSTORM_AGENT_SERVER_IMAGE_PREFIX_EXPLICIT=1
else
    INTERSTORM_AGENT_SERVER_IMAGE_PREFIX="$(get_env_var .env INTERSTORM_AGENT_SERVER_IMAGE_PREFIX)"
fi

INTERSTORM_SOURCE_REPO="${INTERSTORM_SOURCE_REPO:-InterstormPRO/interstorm}"
INTERSTORM_SOURCE_REF="${INTERSTORM_SOURCE_REF:-}"
INTERSTORM_IMAGE_PREFIX="${INTERSTORM_IMAGE_PREFIX:-ghcr.io/interstormpro/interstorm}"
INTERSTORM_IMAGE_PREFIX="${INTERSTORM_IMAGE_PREFIX%/}"
INTERSTORM_AGENT_SERVER_IMAGE_PREFIX="${INTERSTORM_AGENT_SERVER_IMAGE_PREFIX:-ghcr.io/interstormpro/interstorm}"
INTERSTORM_AGENT_SERVER_IMAGE_PREFIX="${INTERSTORM_AGENT_SERVER_IMAGE_PREFIX%/}"

if [[ ! "$INTERSTORM_SOURCE_REPO" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
    die "Invalid INTERSTORM_SOURCE_REPO: expected GitHub owner/repository (for example InterstormPRO/interstorm)."
fi
if [[ -n "$INTERSTORM_SOURCE_REF" && ! "$INTERSTORM_SOURCE_REF" =~ ^[A-Za-z0-9._/+@-]+$ ]]; then
    die "Invalid INTERSTORM_SOURCE_REF: use a Git branch or tag without spaces, URL query characters, or backslashes."
fi
if [[ ! "$INTERSTORM_IMAGE_PREFIX" =~ ^[a-z0-9][a-z0-9._/:-]*$ || "${INTERSTORM_IMAGE_PREFIX##*/}" == *:* ]]; then
    die "Invalid INTERSTORM_IMAGE_PREFIX: expected a lowercase Docker repository prefix without a tag."
fi
if [[ ! "$INTERSTORM_AGENT_SERVER_IMAGE_PREFIX" =~ ^[a-z0-9][a-z0-9._/:-]*$ || "${INTERSTORM_AGENT_SERVER_IMAGE_PREFIX##*/}" == *:* ]]; then
    die "Invalid INTERSTORM_AGENT_SERVER_IMAGE_PREFIX: expected a lowercase Docker repository prefix without a tag."
fi

if [[ -n "$INTERSTORM_SOURCE_REF" ]]; then
    RELEASE_BASE="https://raw.githubusercontent.com/${INTERSTORM_SOURCE_REPO}/${INTERSTORM_SOURCE_REF}"
    COMPOSE_ASSET="deploy/docker-compose.prod.yml"
    CADDY_ASSET="deploy/caddy/Caddyfile"
    LIVEKIT_ASSET="deploy/livekit/livekit.yaml"
    KB_INIT_ASSET="deploy/kb/init-kb-db.sh"
    SOURCE_DESCRIPTION="${INTERSTORM_SOURCE_REPO}@${INTERSTORM_SOURCE_REF}"
elif [[ "$INTERSTORM_VERSION" == "latest" ]]; then
    RELEASE_BASE="https://github.com/${INTERSTORM_SOURCE_REPO}/releases/latest/download"
    COMPOSE_ASSET="docker-compose.yml"
    CADDY_ASSET="Caddyfile"
    LIVEKIT_ASSET="livekit.yaml"
    KB_INIT_ASSET="init-kb-db.sh"
    SOURCE_DESCRIPTION="${INTERSTORM_SOURCE_REPO} releases/latest"
else
    RELEASE_BASE="https://github.com/${INTERSTORM_SOURCE_REPO}/releases/download/${INTERSTORM_VERSION}"
    COMPOSE_ASSET="docker-compose.yml"
    CADDY_ASSET="Caddyfile"
    LIVEKIT_ASSET="livekit.yaml"
    KB_INIT_ASSET="init-kb-db.sh"
    SOURCE_DESCRIPTION="${INTERSTORM_SOURCE_REPO} releases/${INTERSTORM_VERSION}"
fi

# Strip leading 'v' for Docker image tags (v1.2.3 → 1.2.3).
IMAGE_TAG="${INTERSTORM_VERSION#v}"

# ── Current vs target version ─────────────────────────────────────────────────

heading "Version"

CURRENT_TAG="unknown"
if grep -q "^INTERSTORM_API_IMAGE=" .env; then
    CURRENT_TAG="$(grep "^INTERSTORM_API_IMAGE=" .env | head -1 | sed -e 's/^INTERSTORM_API_IMAGE=//' -e 's/.*://')"
fi

info "Current version: ${CURRENT_TAG}"
info "Source:         ${SOURCE_DESCRIPTION}"
info "Target version:  ${IMAGE_TAG}"

if [[ -f nginx/gateway.conf ]]; then
    heading "Gateway migration"
    warn "This installation predates the nginx → Caddy gateway migration."
    info "caddy/Caddyfile will be downloaded; nginx/ is no longer referenced by docker-compose.yml."
    info "SITE_ADDRESS and GATEWAY_HTTPS_PORT will be added to .env so Caddy can serve HTTPS automatically."
    info "Once you've confirmed the upgraded stack works, the nginx/ directory can be removed."
fi

PROCEED="yes"
yes_no PROCEED "Proceed with upgrade?" "${INTERSTORM_PROCEED:-y}"
if [[ "$PROCEED" != "yes" ]]; then
    warn "Upgrade cancelled."
    exit 0
fi

# ── Video meetings ──────────────────────────────────────
# The livekit services sit behind `profiles: [meetings]` in the compose file:
# without the profile compose ignores them, so the profile has to follow the
# saved .env on every run — otherwise an upgrade silently drops live meetings
# and the gateway's /livekit route starts failing.

PROFILE_OPTS=()
if [[ "$(get_env_var .env MEETINGS_ENABLED)" == "true" ]]; then
    heading "Video meetings"
    PROFILE_OPTS=(--profile meetings)

    # The API refuses to start with any of these empty when meetings are
    # enabled, and a crash-looping API takes the whole install down. Checked
    # before anything is downloaded, re-pinned, or replaced. The STT/LLM
    # providers live in the admin settings, so their keys may stay empty here
    # and the API still boots.
    _meetings_missing=""
    for _var in LIVEKIT_URL LIVEKIT_PUBLIC_URL LIVEKIT_API_KEY LIVEKIT_API_SECRET; do
        if [[ -z "$(get_env_var .env "$_var")" ]]; then
            _meetings_missing="${_meetings_missing} ${_var}"
        fi
    done
    if [[ -n "$_meetings_missing" ]]; then
        die "MEETINGS_ENABLED=true but these are empty in .env:${_meetings_missing} — the API refuses to start that way. Fill them in (see deploy/meetings.env.example), or set MEETINGS_ENABLED=false."
    fi
    # The livekit container writes this key into webhook.api_key, and
    # livekit-server rejects anything outside [A-Za-z0-9]. install.sh enforces
    # the same rule; this catches .env files written by older releases.
    if [[ ! "$(get_env_var .env LIVEKIT_API_KEY)" =~ ^[A-Za-z0-9]{3,}$ ]]; then
        die "LIVEKIT_API_KEY in .env must be alphanumeric — LiveKit rejects anything else, and the livekit container writes it into its config file."
    fi
    # A signalling URL on loopback is unreachable from every browser that is
    # not on this host, and nothing else complains: the API accepts any ws(s)
    # URL, LiveKit still creates the room over the compose network, and the
    # only symptom is a meeting page that never connects. Installs set up
    # before their domain existed keep such a value, so repair it from the
    # site's own origin instead of shipping a stack that cannot hold a meeting.
    _livekit_public="$(get_env_var .env LIVEKIT_PUBLIC_URL)"
    if is_loopback_host "$(derive_bare_host "$_livekit_public")"; then
        _livekit_derived="$(derive_livekit_public_url "$(get_env_var .env PUBLIC_URL)")"
        if [[ -z "$_livekit_derived" ]] || is_loopback_host "$(derive_bare_host "$_livekit_derived")"; then
            # PUBLIC_URL may still say localhost on an install that was later
            # pointed at a domain: SITE_ADDRESS is what Caddy actually serves,
            # and a bare address (anything but ":<port>") gets HTTPS by itself.
            _livekit_site_address="$(get_env_var .env SITE_ADDRESS)"
            case "$_livekit_site_address" in
                ""|:*) _livekit_derived="" ;;
                *)     _livekit_derived="wss://${_livekit_site_address}/livekit" ;;
            esac
            unset _livekit_site_address
        fi
        if [[ -n "$_livekit_derived" ]] && ! is_loopback_host "$(derive_bare_host "$_livekit_derived")"; then
            set_env_var .env LIVEKIT_PUBLIC_URL "$_livekit_derived"
            warn "LIVEKIT_PUBLIC_URL was ${_livekit_public} — no browser outside this host can reach that. Replaced with ${_livekit_derived} in .env."
        else
            warn "LIVEKIT_PUBLIC_URL is ${_livekit_public}, which only works on this machine, and neither PUBLIC_URL nor SITE_ADDRESS names a reachable host. Set it to wss://<your domain>/livekit or meetings will never connect."
        fi
        unset _livekit_derived
    fi
    unset _livekit_public
    if [[ -z "$(get_env_var .env MEETING_STT_API_KEY)" ]]; then
        info "No STT key in .env — the transcription provider is configured in the admin settings."
    fi
    info "Meetings enabled — the meetings profile will be started."
else
    info "Meetings disabled."
fi

# Images built by scripts/build-images.sh carry a "local-<rev>" tag and exist
# only on this host: pulling would fail on them, and re-pinning would point
# .env at a tag no registry has.
LOCAL_IMAGES="no"
for _image_var in INTERSTORM_API_IMAGE INTERSTORM_WEB_IMAGE INTERSTORM_REALTIME_IMAGE INTERSTORM_AGENT_RUNNER_IMAGE INTERSTORM_DOC_WORKER_IMAGE; do
    case "$(get_env_var .env "$_image_var")" in
        *:local-*) LOCAL_IMAGES="yes" ;;
    esac
done
unset _image_var

# ── Storage backend migration ──────────────────────────────────────────────────
# MinIO pulled its own images from Docker Hub and archived its open-source
# repo (see docs/deployment/README.md) — this release's docker-compose.yml
# replaces the bundled "minio" service with "rustfs". An install that still
# has a real minio container from before this release has attachment data
# sitting in its minio_data volume that this script does not migrate
# automatically: downloading the new docker-compose.yml and restarting below
# would, by default, leave the api container pointed at a brand-new, empty
# rustfs container while that data sits inert in the now-orphaned minio_data
# volume — unless told otherwise below.
#
# The same question applies, for a different reason, to an install whose
# .env already stale-points at minio (STORAGE_PROVIDER=minio,
# STORAGE_ENDPOINT=minio:9000) with no minio container left to serve it at
# all — some earlier, unprotected upgrade already removed the container
# without updating .env (see "Recovery" further below for how that happens).
# There's no live connection to protect by waiting in that case, but this
# script still won't guess whether you'd rather patch STORAGE_ENDPOINT at a
# minio setup you manage yourself or move to rustfs, so the same three-way
# choice below covers it too — unless a rustfs container already exists,
# which "Recovery" below repoints to on its own since there's nothing left
# to decide by then.
#
# Three ways forward, in order of preference:
#   1. Migrate the data to RustFS by hand first (docs/deployment/README.md's
#      "Migrating from MinIO to RustFS" section), then re-run with
#      INTERSTORM_ACKNOWLEDGE_STORAGE_MIGRATION=1.
#   2. Keep STORAGE_PROVIDER=minio instead — nothing to migrate, nothing
#      removed: STORAGE_PROVIDER/STORAGE_ENDPOINT in .env are left exactly
#      as they are, and (when a minio container is actually still running)
#      this run skips --remove-orphans so it keeps running completely
#      undisturbed alongside the rest of the upgraded stack. A stopgap, not
#      a long-term choice — MinIO's own repo is archived and gets no more
#      security patches, so migrate when you get the chance. Opt in with
#      INTERSTORM_KEEP_MINIO=1, or answer the interactive prompt below.
#   3. Do neither: this script refuses to proceed. The default when neither
#      of the above is set, and the only outcome possible under INTERSTORM_YES=1
#      unless INTERSTORM_ACKNOWLEDGE_STORAGE_MIGRATION or INTERSTORM_KEEP_MINIO is also
#      set — an unattended run should never silently guess between "already
#      migrated" and "keep the old one running" on your behalf.
#
# Gated on a real minio container existing, OR on .env still literally
# pointed at the bundled minio endpoint with neither a minio nor a rustfs
# container behind it (STORAGE_MIGRATION_UNRESOLVED below) — not just
# STORAGE_PROVIDER's value, so an install that already moved to AWS S3 (and
# just never removed the old, unused minio container), or one deliberately
# pointed STORAGE_PROVIDER at a self-managed MinIO living outside this
# compose project (a custom STORAGE_ENDPOINT, not the bundled minio:9000),
# isn't blocked for no reason.
#
# These are read/derived once here and reused everywhere below (through
# "Storage backend migration, continued" and "Recovery" further down)
# instead of re-querying .env / `docker compose ps` in every branch —
# container state doesn't change out from under this script between here
# and there.
STORAGE_PROVIDER_AT_START="$(get_env_var .env STORAGE_PROVIDER)"
# Read before the version re-pin and the OpenHands migration below rewrite
# it, so "Clean up old images" removes the image the stack actually ran on,
# not the one it's being upgraded to.
AGENT_SERVER_IMAGE_AT_START="$(get_env_var .env AGENT_SERVER_IMAGE)"
HAD_MINIO_CONTAINER="no"
service_has_container minio && HAD_MINIO_CONTAINER="yes"
HAD_RUSTFS_CONTAINER="no"
service_has_container rustfs && HAD_RUSTFS_CONTAINER="yes"

STORAGE_MIGRATION_UNRESOLVED="no"
if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
    STORAGE_MIGRATION_UNRESOLVED="yes"
elif [[ "$STORAGE_PROVIDER_AT_START" == "minio" ]] \
    && [[ "$HAD_RUSTFS_CONTAINER" == "no" ]] \
    && [[ "$(get_env_var .env STORAGE_ENDPOINT)" == "minio:9000" ]]; then
    STORAGE_MIGRATION_UNRESOLVED="yes"
fi

KEEP_MINIO="no"
if [[ "$STORAGE_PROVIDER_AT_START" != "s3" ]] && [[ "$STORAGE_MIGRATION_UNRESOLVED" == "yes" ]] \
    && [[ "${INTERSTORM_ACKNOWLEDGE_STORAGE_MIGRATION:-}" != "1" ]]; then
    if [[ "${INTERSTORM_KEEP_MINIO:-}" == "1" ]]; then
        KEEP_MINIO="yes"
    elif [[ "${INTERSTORM_YES:-0}" != "1" ]]; then
        if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
            warn "This install still has a bundled MinIO container with real attachment data."
        else
            warn "This install's .env still points STORAGE_PROVIDER at minio, but no minio container is left here to serve it (and no rustfs container either)."
        fi
        warn "This release switches the bundled object store to RustFS (MinIO removed its own images from Docker Hub — see docs/deployment/README.md)."
        yes_no KEEP_MINIO "Keep STORAGE_PROVIDER=minio for now instead of migrating to rustfs? (not recommended long-term — MinIO's upstream project is archived and gets no more security patches)" "n"
    fi

    if [[ "$KEEP_MINIO" != "yes" ]]; then
        if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
            error "This install still has a bundled MinIO container with real attachment data. Nothing has been changed yet."
        else
            error "This install's .env still points STORAGE_PROVIDER at minio, with no minio container left to serve it. Nothing has been changed yet."
        fi
        error "Either migrate first — docs/deployment/README.md's \"Migrating from MinIO to RustFS\" section — then re-run with INTERSTORM_ACKNOWLEDGE_STORAGE_MIGRATION=1,"
        error "or re-run with INTERSTORM_KEEP_MINIO=1 to keep STORAGE_PROVIDER=minio for now instead (not recommended long-term)."
        exit 1
    fi

    if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
        warn "Keeping your existing MinIO container: STORAGE_PROVIDER/STORAGE_ENDPOINT in .env stay pointed at it, unchanged, and this run skips --remove-orphans so it keeps running undisturbed. Migrate to RustFS whenever you're ready — docs/deployment/README.md's \"Migrating from MinIO to RustFS\" section."
    else
        warn "Keeping STORAGE_PROVIDER=minio in .env, unchanged. No minio container exists for this compose project any more, so the api service will keep failing to start until STORAGE_ENDPOINT points at a real, reachable object store you manage yourself — set it by hand."
    fi
fi

mkdir -p caddy

# ── Backup and refresh infrastructure files ───────────────────────────────────

heading "Backing up and refreshing infrastructure files"

TS="$(date +%s)"

cp docker-compose.yml "docker-compose.yml.bak.${TS}"
info "Backed up docker-compose.yml → docker-compose.yml.bak.${TS}"
download "${RELEASE_BASE}/${COMPOSE_ASSET}" docker-compose.yml
info "Downloaded the latest docker-compose.yml."

if [[ -f caddy/Caddyfile ]]; then
    cp caddy/Caddyfile "caddy/Caddyfile.bak.${TS}"
    info "Backed up caddy/Caddyfile → caddy/Caddyfile.bak.${TS}"
fi
download "${RELEASE_BASE}/${CADDY_ASSET}" caddy/Caddyfile
info "Downloaded the latest caddy/Caddyfile."

mkdir -p livekit
if [[ -f livekit/livekit.yaml ]]; then
    info "livekit/livekit.yaml already exists — preserving it."
else
    download "${RELEASE_BASE}/${LIVEKIT_ASSET}" livekit/livekit.yaml
    info "Downloaded livekit/livekit.yaml."
fi

# The bundled kb container mounts this file at /docker-entrypoint-initdb.d.
# An install created from a release that did not ship it mounts a missing path
# and comes up with no kb_app/kb_reader roles, so it is refreshed here (not
# preserved like livekit.yaml above: it is code, not user configuration) and
# re-applied after the restart below — its statements are idempotent, which is
# how a pre-existing kb volume gets the roles its first boot never created.
mkdir -p kb
if [[ -f kb/init-kb-db.sh ]]; then
    cp kb/init-kb-db.sh "kb/init-kb-db.sh.bak.${TS}"
    info "Backed up kb/init-kb-db.sh → kb/init-kb-db.sh.bak.${TS}"
fi
download "${RELEASE_BASE}/${KB_INIT_ASSET}" kb/init-kb-db.sh
info "Downloaded kb/init-kb-db.sh."

ENV_BACKED_UP=0
backup_env_once() {
    if [[ "$ENV_BACKED_UP" == "0" ]]; then
        cp .env ".env.bak.${TS}"
        info "Backed up .env → .env.bak.${TS}"
        ENV_BACKED_UP=1
    fi
}

# ── Fork images ───────────────────────────────────────────────────────────────
# A fork serves its own docker-compose.yml, Caddyfile and livekit.yaml from its
# branch, but the runtime images still come from INTERSTORM_*_IMAGE in .env. Left
# alone, `INTERSTORM_SOURCE_REPO=you/interstorm INTERSTORM_SOURCE_REF=master bash upgrade.sh` on an
# install created from upstream would download the fork's deployment files and
# pull upstream's images — reporting success while nothing the fork changed
# ever runs. The fork publishes its own images (see
# .github/workflows/fork-images.yml), so the prefix is derived from the
# repository here and written back to .env together with the source repo and
# ref, which keeps a later plain `bash upgrade.sh` on the same branch.
#
# Only fork *branch* installs are switched: release mode means upstream's
# artefact layout, and an explicitly passed prefix (or one already recorded in
# .env, e.g. a private registry) is respected as-is.
if [[ "${INTERSTORM_SOURCE_REPO,,}" != "InterstormPRO/interstorm" ]] && [[ -n "$INTERSTORM_SOURCE_REF" ]]; then
    heading "Fork images"
    _fork_prefix="ghcr.io/$(printf '%s' "${INTERSTORM_SOURCE_REPO%%/*}" | tr '[:upper:]' '[:lower:]')/interstorm"
    if [[ "$INTERSTORM_IMAGE_PREFIX_EXPLICIT" == "1" || "$INTERSTORM_IMAGE_PREFIX" != "ghcr.io/interstormpro/interstorm" ]]; then
        _fork_prefix="$INTERSTORM_IMAGE_PREFIX"
    fi

    _fork_switched=0
    for _fork_var in INTERSTORM_API_IMAGE INTERSTORM_WEB_IMAGE INTERSTORM_REALTIME_IMAGE INTERSTORM_AGENT_RUNNER_IMAGE INTERSTORM_DOC_WORKER_IMAGE; do
        case "$(get_env_var .env "$_fork_var")" in
            "${_fork_prefix}"-*)
                continue
                ;;
            *:local-*)
                # Built on this host from a checkout — no registry tag matches
                # it, so leave the pin alone (same rule as the version re-pin).
                continue
                ;;
        esac
        _fork_image_name="$(printf '%s' "$_fork_var" | sed -e 's/^INTERSTORM_//' -e 's/_IMAGE$//' | tr '[:upper:]' '[:lower:]' | sed 's/_/-/g')"
        backup_env_once
        set_env_var .env "$_fork_var" "${_fork_prefix}-${_fork_image_name}:latest"
        _fork_switched=1
    done
    _fork_agent_server="$(get_env_var .env AGENT_SERVER_IMAGE)"
    case "$_fork_agent_server" in
        "${_fork_prefix}"-*|*:local-*) ;;
        *)
            backup_env_once
            set_env_var .env AGENT_SERVER_IMAGE "${_fork_prefix}-agent-server-goose:latest"
            _fork_switched=1
            ;;
    esac

    if [[ "$_fork_switched" == "1" ]]; then
        backup_env_once
        set_env_var .env INTERSTORM_IMAGE_PREFIX "$_fork_prefix"
        set_env_var .env INTERSTORM_AGENT_SERVER_IMAGE_PREFIX "$_fork_prefix"
        info "Runtime images now come from ${_fork_prefix}-*:latest to match ${INTERSTORM_SOURCE_REPO}@${INTERSTORM_SOURCE_REF}."
        info "If that fork has not published them yet the pull below fails; restore the previous values from .env.bak.${TS} to go back."
    else
        info "Runtime images already come from ${_fork_prefix}-*."
    fi

    if [[ "$(get_env_var .env INTERSTORM_SOURCE_REPO)" != "$INTERSTORM_SOURCE_REPO" ]] \
        || [[ "$(get_env_var .env INTERSTORM_SOURCE_REF)" != "$INTERSTORM_SOURCE_REF" ]]; then
        backup_env_once
        set_env_var .env INTERSTORM_SOURCE_REPO "$INTERSTORM_SOURCE_REPO"
        set_env_var .env INTERSTORM_SOURCE_REF "$INTERSTORM_SOURCE_REF"
        info "Recorded INTERSTORM_SOURCE_REPO=${INTERSTORM_SOURCE_REPO} and INTERSTORM_SOURCE_REF=${INTERSTORM_SOURCE_REF} in .env so a plain upgrade keeps following this branch."
    fi
fi

# repoint_storage_to_rustfs
# Shared by both storage-migration cases below (acknowledged migration, and
# recovering an already-orphaned config) — same action either way, only the
# reason and how it's logged differ, which stays at each call site.
repoint_storage_to_rustfs() {
    backup_env_once
    set_env_var .env STORAGE_PROVIDER "rustfs"
    set_env_var .env STORAGE_ENDPOINT "rustfs:9000"
}

# ── Storage backend migration, continued ──────────────────────────────────────
# Acknowledging the migration (path 1 in the "Storage backend migration"
# section above) means the data has already been copied over by hand and
# this run WILL remove the now-orphaned minio container (--remove-orphans,
# default further below) — so .env must actually point at rustfs afterwards,
# or the api service is left trying to reach a hostname nothing resolves
# anymore. Gated the same way as that section (STORAGE_MIGRATION_UNRESOLVED,
# non-S3) rather than on the ack flag alone, so setting
# INTERSTORM_ACKNOWLEDGE_STORAGE_MIGRATION=1 on an install that was never blocked
# in the first place (no existing minio container, and nothing stale to
# recover either) is a harmless no-op.
if [[ "$STORAGE_PROVIDER_AT_START" != "s3" ]] && [[ "$STORAGE_MIGRATION_UNRESOLVED" == "yes" ]] \
    && [[ "${INTERSTORM_ACKNOWLEDGE_STORAGE_MIGRATION:-}" == "1" ]]; then
    repoint_storage_to_rustfs
    info "Migration acknowledged — STORAGE_PROVIDER/STORAGE_ENDPOINT in .env now point at rustfs:9000."
fi

# Recovery: an install can end up with STORAGE_PROVIDER=minio /
# STORAGE_ENDPOINT=minio:9000 in .env while no minio container exists at all
# — confirmed live: a version of the guard above once only fired when it
# could see a real minio container to protect, so a container already
# removed by some earlier, unprotected upgrade (a manual
# `docker compose up --remove-orphans`, a script version older than that
# guard, or any other path outside this script's control) left .env silently
# stale with nothing left to catch it. The symptom looks nothing like a
# storage problem at first: the api container crash-loops on "dial tcp:
# lookup minio ... server misbehaving" during its ensure-bucket bootstrap
# step, and because gateway/web/realtime/agent-runner all wait for api to
# become healthy first, the entire stack stays down, not just uploads.
#
# STORAGE_MIGRATION_UNRESOLVED above now catches that stale state too, so
# only one half of the actual recovery still lives here: when a rustfs
# container already exists, a previous run already resolved the ambiguity
# (via the guard above, an older version of this script, or by hand) and
# just never got as far as updating .env — nothing left to decide, so
# repoint at it silently rather than ask again.
#
# Scoped narrowly on purpose — both the provider AND the exact bundled
# endpoint, not just "provider isn't s3" the way the guard above checks —
# so this never touches an install that deliberately points STORAGE_PROVIDER
# at a self-managed MinIO instance living outside this compose project.
if [[ "$STORAGE_PROVIDER_AT_START" == "minio" ]] \
    && [[ "$(get_env_var .env STORAGE_ENDPOINT)" == "minio:9000" ]] \
    && [[ "$HAD_MINIO_CONTAINER" == "no" ]] \
    && [[ "$HAD_RUSTFS_CONTAINER" == "yes" ]]; then
    repoint_storage_to_rustfs
    warn "Found STORAGE_PROVIDER=minio in .env with no minio container left to serve it — repointed at the existing rustfs container instead so the api service can start."
    warn "If that old minio container's data was never migrated before it disappeared, it may still be sitting unattached in its old volume rather than actually lost — check for it (e.g. \`docker volume ls | grep minio\`) and, if found, mirror it into rustfs by hand: docs/deployment/README.md's \"Migrating from MinIO to RustFS\" section has the mc commands, run against a temporary container pointed at that old volume instead of the (now gone) live one."
fi

# ── Agent Runner migration ────────────────────────────────────────────────────
# Installs from before Agent Runner (the Go/Goose service) replaced the old
# Python "ai-agent" service still have INTERSTORM_AI_AGENT/INTERSTORM_AI_AGENT_IMAGE in
# .env, not the INTERSTORM_AGENT_RUNNER/INTERSTORM_AGENT_RUNNER_IMAGE docker-compose.yml
# now actually reads — silently ignoring the old names would forget whatever
# enable/disable choice was made at install time and reset it to "enabled".
# Backfilling once here, before anything below reads either name, means every
# later step only ever has to deal with the current names.
if has_env_var .env INTERSTORM_AI_AGENT && ! has_env_var .env INTERSTORM_AGENT_RUNNER; then
    backup_env_once
    set_env_var .env INTERSTORM_AGENT_RUNNER "$(get_env_var .env INTERSTORM_AI_AGENT)"
    info "Migrated INTERSTORM_AI_AGENT → INTERSTORM_AGENT_RUNNER=$(get_env_var .env INTERSTORM_AGENT_RUNNER) in .env (preserving your existing choice)."
fi
if has_env_var .env INTERSTORM_AI_AGENT_IMAGE && ! has_env_var .env INTERSTORM_AGENT_RUNNER_IMAGE; then
    backup_env_once
    _old_tag="$(get_env_var .env INTERSTORM_AI_AGENT_IMAGE)"
    _old_tag="${_old_tag##*:}"
    set_env_var .env INTERSTORM_AGENT_RUNNER_IMAGE "${INTERSTORM_IMAGE_PREFIX}-agent-runner:${_old_tag}"
    info "Migrated INTERSTORM_AI_AGENT_IMAGE → INTERSTORM_AGENT_RUNNER_IMAGE=${INTERSTORM_IMAGE_PREFIX}-agent-runner:${_old_tag} in .env."
fi

# Only re-pin image tags in .env when a specific version was requested.
# Installs left on the default ":latest" floating tag are already upgraded
# by the pull below — rewriting them here would silently switch a
# deliberately-pinned install onto floating tags, or vice versa.
if [[ "$INTERSTORM_VERSION" != "latest" ]]; then
    backup_env_once
    for var in INTERSTORM_API_IMAGE INTERSTORM_WEB_IMAGE INTERSTORM_REALTIME_IMAGE INTERSTORM_AGENT_RUNNER_IMAGE INTERSTORM_DOC_WORKER_IMAGE; do
        current_image="$(get_env_var .env "$var")"
        case "$current_image" in
            *:local-*)
                # Locally built from a checkout (scripts/build-images.sh) — no
                # registry tag matches it, so leave the pin alone.
                info "Keeping ${var}=${current_image} (locally built image)."
                continue
                ;;
        esac
        if [[ "$INTERSTORM_IMAGE_PREFIX_EXPLICIT" == "1" || -z "$current_image" ]]; then
            image_name="$(echo "$var" | sed -e 's/^INTERSTORM_//' -e 's/_IMAGE$//' | tr '[:upper:]' '[:lower:]' | sed 's/_/-/g')"
            image_repo="${INTERSTORM_IMAGE_PREFIX}-${image_name}"
        else
            # Keep the installation's repository (including a fork's GHCR
            # prefix or a private registry port) and change only its tag.
            image_repo="${current_image%@*}"
            image_repo="${image_repo%:*}"
        fi
        set_env_var .env "$var" "${image_repo}:${IMAGE_TAG}"
    done
    # Unless a new prefix was explicitly requested, only re-pin
    # AGENT_SERVER_IMAGE if it's already a Goose sandbox image — never overwrite
    # an unrelated custom value. Preserve its repository so a fork-published
    # agent-server follows the same version as the app images.
    current_agent_server_image="$(get_env_var .env AGENT_SERVER_IMAGE)"
    if [[ "$INTERSTORM_AGENT_SERVER_IMAGE_PREFIX_EXPLICIT" == "1" ]]; then
        set_env_var .env AGENT_SERVER_IMAGE "${INTERSTORM_AGENT_SERVER_IMAGE_PREFIX}-agent-server-goose:${IMAGE_TAG}"
    else
        case "$current_agent_server_image" in
            *-agent-server-goose:*)
                agent_server_repo="${current_agent_server_image%:*}"
                set_env_var .env AGENT_SERVER_IMAGE "${agent_server_repo}:${IMAGE_TAG}"
                ;;
        esac
    fi
    info "Pinned image versions in .env to ${IMAGE_TAG}."
else
    info "Using floating :latest images — no image version changes needed."
fi

# Migrate AGENT_SERVER_IMAGE off an old, OpenHands-based default. Agent
# Runner executes conversations through Goose over ACP, not OpenHands's
# agent-server protocol — neither the raw upstream image nor Interstorm PRO's own
# pre-Agent-Runner build of it works with Agent Runner at all, so an install
# still on either one needs this value changed for agents to work post
# upgrade, not just as a nice-to-have. Matched by repo prefix, not an
# exact-string allowlist of known tags: an earlier version of this check only
# matched "ghcr.io/interstormpro/interstorm-agent-server:latest" or the *current*
# release's own tag, so an install pinned to any other old version (e.g.
# ":0.12.2", left over from before this repo existed) sailed through
# undetected — AGENT_SERVER_IMAGE stayed on the incompatible OpenHands-based
# image while Agent Runner started fine, and every conversation failed with a
# sandbox that starts, never answers /status, and is gone (AutoRemove) by the
# time diagnostics run. A prefix match catches every tag under either old
# repo, known or not — "ghcr.io/interstormpro/interstorm-agent-server:" (no trailing
# "-goose") never matches the current good default, which is always
# "...-agent-server-goose:...". Never touches a value the user deliberately
# customized to something outside both old repos. Asked rather than applied
# silently since it's still worth a confirmation, same as the version re-pin
# above.
_current_agent_server_image="$(get_env_var .env AGENT_SERVER_IMAGE)"
_agent_server_image_is_old=0
case "$_current_agent_server_image" in
    ghcr.io/openhands/agent-server:*)   _agent_server_image_is_old=1 ;;
    ghcr.io/interstormpro/interstorm-agent-server:*) _agent_server_image_is_old=1 ;;
esac
if [[ "$_agent_server_image_is_old" == "1" ]]; then
    heading "Agent-server image"
    _agent_server_target="${INTERSTORM_AGENT_SERVER_IMAGE_PREFIX}-agent-server-goose:${IMAGE_TAG}"
    info "AGENT_SERVER_IMAGE is still set to an OpenHands-based image (${_current_agent_server_image}), which Agent Runner cannot use."
    info "Interstorm PRO now ships a Goose-based agent-server image (${_agent_server_target}) with the Interstorm PRO MCP server pre-installed."
    UPDATE_AGENT_IMAGE="yes"
    yes_no UPDATE_AGENT_IMAGE "Switch AGENT_SERVER_IMAGE to ${_agent_server_target}?" "${INTERSTORM_UPDATE_AGENT_IMAGE:-y}"
    if [[ "$UPDATE_AGENT_IMAGE" == "yes" ]]; then
        backup_env_once
        set_env_var .env AGENT_SERVER_IMAGE "$_agent_server_target"
        info "Updated AGENT_SERVER_IMAGE to ${_agent_server_target}."
    else
        warn "Keeping AGENT_SERVER_IMAGE unchanged — agent conversations will not work against it until you update this yourself."
    fi
fi

# Backfill variables introduced by the nginx → Caddy gateway migration.
# Installations from before that release have neither in .env. SITE_ADDRESS
# defaults to the hostname already in PUBLIC_URL so Caddy requests a
# certificate for the address Interstorm PRO is actually reachable at, rather than
# silently leaving the upgraded gateway on plain HTTP.
GATEWAY_VARS_ADDED=0
if ! has_env_var .env SITE_ADDRESS; then
    backup_env_once
    _SITE_ADDRESS="$(derive_bare_host "$(get_env_var .env PUBLIC_URL)")"
    _SITE_ADDRESS="${_SITE_ADDRESS:-localhost}"
    set_env_var .env SITE_ADDRESS "$_SITE_ADDRESS"
    info "Added SITE_ADDRESS=${_SITE_ADDRESS} to .env (derived from your existing PUBLIC_URL)."
    GATEWAY_VARS_ADDED=1
fi
if ! has_env_var .env GATEWAY_HTTPS_PORT; then
    backup_env_once
    set_env_var .env GATEWAY_HTTPS_PORT "443"
    info "Added GATEWAY_HTTPS_PORT=443 to .env."
    GATEWAY_VARS_ADDED=1
fi
if [[ "$GATEWAY_VARS_ADDED" == "1" ]]; then
    warn "Ports 80 and 443 must both be reachable from the internet for Let's Encrypt to succeed."
    info "Already behind another TLS terminator (a load balancer, Cloudflare, etc.)? Set SITE_ADDRESS=:80 in .env to keep this gateway on plain HTTP."
fi

# Backfill the bundled Valkey's password. Installations from before Valkey
# was password-protected have none in .env, and the compose file refuses to
# start without it (it is required even with an external REDIS_URL, where any
# value will do). Existing data is unaffected: requirepass is a runtime flag.
if [[ -z "$(get_env_var .env VALKEY_PASSWORD)" ]]; then
    backup_env_once
    set_env_var .env VALKEY_PASSWORD "$(rand_hex 32)"
    info "Added VALKEY_PASSWORD to .env (the bundled Valkey now requires a password)."
fi

# Backfill the knowledge-base secrets. Installations from before the kb
# container existed have none in .env, and the prod compose file requires all
# three even when the api talks to an external pgvector database.
for _kb_var in KB_POSTGRES_PASSWORD KB_APP_PASSWORD KB_READER_PASSWORD; do
    if [[ -z "$(get_env_var .env "$_kb_var")" ]]; then
        backup_env_once
        set_env_var .env "$_kb_var" "$(rand_hex 32)"
        info "Added ${_kb_var} to .env (required by the knowledge-base container)."
    fi
done
unset _kb_var

# Which optional services should stay scaled to 0 on this upgrade, so you
# don't have to remember and re-pass the same --scale flags you used at
# install time on every single upgrade. Anything not covered below (a custom
# scaling choice of your own) still needs to be passed through via "$@" as
# before.
SCALE_OPTS=()

# Postgres: external DB means the bundled container must never run. This is
# derived purely from DATABASE_URL — the same signal install.sh itself used
# to decide whether to start postgres in the first place — so unlike the
# services below, it needs no separate .env marker or backfill.
if [[ -n "$(get_env_var .env DATABASE_URL)" ]]; then
    SCALE_OPTS+=(--scale postgres=0)
    info "Using an external database (DATABASE_URL is set) — skipping the postgres service."
fi

# Cache: the saved connection URL is the source of truth, as in install.sh.
# Accept both bare and quoted blank dotenv values as the bundled default.
# Don't let a shell-only override disagree with the persisted scaling choice.
unset REDIS_URL
case "$(get_env_var .env REDIS_URL)" in
    ""|"''"|'""') ;;
    *)
        SCALE_OPTS+=(--scale valkey=0)
        info "Using external Redis/Valkey (REDIS_URL is set) — skipping the valkey service."
        ;;
esac

# Knowledge base: both DSNs set is the same signal install.sh uses for an
# external pgvector database, so the bundled kb container must never run.
# A half-configured pair is rejected by the api at boot and does not count.
if [[ -n "$(get_env_var .env KB_APP_DSN)" && -n "$(get_env_var .env KB_READER_DSN)" ]]; then
    SCALE_OPTS+=(--scale kb=0)
    info "Using an external knowledge base (KB_APP_DSN is set) — skipping the kb service."
fi

# Storage: S3, or keeping the existing MinIO container instead (see "Storage
# backend migration" above), both mean the bundled RustFS container must
# never run — same reasoning as postgres above, derived from STORAGE_PROVIDER
# for the S3 case and from KEEP_MINIO for the MinIO one.
if [[ "$(get_env_var .env STORAGE_PROVIDER)" == "s3" ]]; then
    SCALE_OPTS+=(--scale rustfs=0)
    info "Using AWS S3 (STORAGE_PROVIDER=s3 in .env) — skipping the rustfs service."
elif [[ "$KEEP_MINIO" == "yes" ]]; then
    SCALE_OPTS+=(--scale rustfs=0)
    if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
        info "Keeping the existing MinIO container — skipping the rustfs service."
    else
        info "STORAGE_PROVIDER=minio in .env with no bundled container behind it — skipping the rustfs service. Point STORAGE_ENDPOINT at a real, reachable object store by hand."
    fi
fi

# Backfill variables for the db-backup service introduced after this install
# was created. Installations from before that release have none of these in
# .env.
#
# BACKUP_ENABLED is the source of truth when present: it records the explicit
# choice made in install.sh (including "no, don't back up this bundled
# database"), so an upgrade must never override it. Only when it's entirely
# absent — an install that predates BACKUP_ENABLED itself — do we fall back to
# deriving a default from DATABASE_URL, mirroring the bundled-vs-external
# check in install.sh, and then record that derived choice so future upgrades
# read it back instead of re-deriving it.
if has_env_var .env BACKUP_ENABLED; then
    if [[ "$(get_env_var .env BACKUP_ENABLED)" == "false" ]]; then
        SCALE_OPTS+=(--scale db-backup=0)
        info "Database backups are disabled (BACKUP_ENABLED=false in .env) — skipping the db-backup service."
    fi
elif [[ -z "$(get_env_var .env DATABASE_URL)" ]]; then
    backup_env_once
    set_env_var .env BACKUP_ENABLED "true"
    if ! has_env_var .env BACKUP_DIR; then
        set_env_var .env BACKUP_DIR "./backups"
        info "Added BACKUP_DIR=./backups to .env."
    fi
    if ! has_env_var .env BACKUP_RETENTION_DAYS; then
        set_env_var .env BACKUP_RETENTION_DAYS "7"
        info "Added BACKUP_RETENTION_DAYS=7 to .env."
    fi
    if ! has_env_var .env BACKUP_CRON; then
        set_env_var .env BACKUP_CRON "0 2 * * *"
        info "Added BACKUP_CRON=0 2 * * * to .env (runs daily at 02:00 UTC)."
    fi
    _BACKUP_DIR="$(get_env_var .env BACKUP_DIR)"
    _BACKUP_DIR="${_BACKUP_DIR:-./backups}"
    mkdir -p "$_BACKUP_DIR"
    warn "A new db-backup service now writes a daily database dump to ${_BACKUP_DIR}. Disable with --scale db-backup=0 if you already back up this database elsewhere, or set BACKUP_ENABLED=false in .env to keep it off on future upgrades."
else
    backup_env_once
    set_env_var .env BACKUP_ENABLED "false"
    SCALE_OPTS+=(--scale db-backup=0)
    info "Using an external database (DATABASE_URL is set) — skipping the automated db-backup service."
fi

# Used by the web/agent-runner inference below: distinguishes "some services were
# intentionally scaled to 0" from "the whole stack simply isn't running right
# now" (e.g. after `docker compose down`) — in the latter case NO service has
# a container, and without this check everything would look scaled to 0 and
# an upgrade would silently bring nothing back up.
PROJECT_EVER_STARTED=0
[[ -n "$($COMPOSE_CMD --env-file .env ps -a --services 2>/dev/null)" ]] && PROJECT_EVER_STARTED=1

# Web app: INTERSTORM_WEB (written to .env by install.sh since this release) is the
# source of truth when present. Installs that predate it get a best-effort
# guess from whether a 'web' container currently exists — only attempted when
# the project has been started before at all, per PROJECT_EVER_STARTED above.
# Either way, the value is written back so future upgrades read it instead of
# re-guessing.
if has_env_var .env INTERSTORM_WEB; then
    if [[ "$(get_env_var .env INTERSTORM_WEB)" == "external" ]]; then
        SCALE_OPTS+=(--scale web=0)
        info "Web app is externally hosted (INTERSTORM_WEB=external in .env) — skipping the web service."
    fi
elif [[ "$PROJECT_EVER_STARTED" == "1" ]]; then
    backup_env_once
    if service_has_container web; then
        set_env_var .env INTERSTORM_WEB "bundled"
    else
        set_env_var .env INTERSTORM_WEB "external"
        SCALE_OPTS+=(--scale web=0)
        warn "No existing 'web' container found, and this install predates INTERSTORM_WEB being tracked in .env — assuming the web app is hosted externally and recording INTERSTORM_WEB=external. Wrong? Pass --scale web=1 on this run, then set INTERSTORM_WEB=bundled in .env so future upgrades stop guessing."
    fi
fi

# Agent Runner: same reasoning as the web app above, via INTERSTORM_AGENT_RUNNER
# (already backfilled from the legacy INTERSTORM_AI_AGENT above, if present).
if has_env_var .env INTERSTORM_AGENT_RUNNER; then
    if [[ "$(get_env_var .env INTERSTORM_AGENT_RUNNER)" == "no" ]]; then
        SCALE_OPTS+=(--scale agent-runner=0)
        info "Agent Runner is disabled (INTERSTORM_AGENT_RUNNER=no in .env) — skipping the agent-runner service."
    fi
elif [[ "$PROJECT_EVER_STARTED" == "1" ]]; then
    backup_env_once
    # Checks for a container under either name: an install old enough to
    # have neither INTERSTORM_AI_AGENT nor INTERSTORM_AGENT_RUNNER in .env may still have
    # a running 'ai-agent' container from before the migration above ran.
    if service_has_container agent-runner || service_has_container ai-agent; then
        set_env_var .env INTERSTORM_AGENT_RUNNER "yes"
    else
        set_env_var .env INTERSTORM_AGENT_RUNNER "no"
        SCALE_OPTS+=(--scale agent-runner=0)
        warn "No existing 'agent-runner' (or 'ai-agent') container found, and this install predates INTERSTORM_AGENT_RUNNER being tracked in .env — assuming Agent Runner is disabled and recording INTERSTORM_AGENT_RUNNER=no. Wrong? Pass --scale agent-runner=1 on this run, then set INTERSTORM_AGENT_RUNNER=yes in .env so future upgrades stop guessing."
    fi
fi

# Backfill SSH access. Only ever asked once per install: after this block
# runs, SSH_BASTION_PORT_RANGE_START always exists in .env (empty if
# declined), so has_env_var short-circuits every later upgrade — same
# "record the explicit choice" convention as BACKUP_ENABLED/INTERSTORM_AGENT_RUNNER
# above, needed here because these two vars have no separate boolean of their
# own (docker-compose.yml's own convention is "empty means off"). Skipped
# entirely when Agent Runner itself is disabled — there's no bastion to
# enable without it — so an agent-runner-less install is never asked and
# never gets these keys written at all.
if [[ "$(get_env_var .env INTERSTORM_AGENT_RUNNER)" != "no" ]] && ! has_env_var .env SSH_BASTION_PORT_RANGE_START; then
    backup_env_once
    heading "SSH access"
    echo "  Lets a user ssh straight into a running static environment's own sshd"
    echo "  for pair programming — a dedicated port per environment, published"
    echo "  directly on this host (no relay). Off by default."
    echo ""

    ENABLE_SSH_BASTION="no"
    yes_no ENABLE_SSH_BASTION "Enable SSH access to environments?" "${INTERSTORM_SSH_BASTION:-n}"

    if [[ "$ENABLE_SSH_BASTION" == "yes" ]]; then
        SSH_PORT_START="" SSH_PORT_END="" SSH_HOST=""
        ask SSH_PORT_START "SSH bastion port range start" "${INTERSTORM_SSH_BASTION_PORT_RANGE_START:-2200}"
        ask SSH_PORT_END "SSH bastion port range end" "${INTERSTORM_SSH_BASTION_PORT_RANGE_END:-2299}"
        # agent-runner's own validatePortRange refuses to boot on a bad
        # range — catch it here instead of at a confusing startup failure.
        if ! [[ "$SSH_PORT_START" =~ ^[0-9]+$ && "$SSH_PORT_END" =~ ^[0-9]+$ ]]; then
            die "SSH bastion port range must be numeric (got '${SSH_PORT_START}'-'${SSH_PORT_END}')."
        elif (( 10#$SSH_PORT_END < 10#$SSH_PORT_START )); then
            die "SSH bastion port range end (${SSH_PORT_END}) must be >= start (${SSH_PORT_START})."
        fi
        _SSH_HOST_DEFAULT="$(derive_bare_host "$(get_env_var .env PUBLIC_URL)")"
        ask SSH_HOST "Public host/IP to show in the ssh connect command" "${INTERSTORM_SSH_BASTION_HOST:-${_SSH_HOST_DEFAULT:-localhost}}"
        set_env_var .env SSH_BASTION_PORT_RANGE_START "$SSH_PORT_START"
        set_env_var .env SSH_BASTION_PORT_RANGE_END "$SSH_PORT_END"
        set_env_var .env SSH_BASTION_HOST "$SSH_HOST"
        info "SSH access enabled — ports ${SSH_PORT_START}-${SSH_PORT_END} on ${SSH_HOST:-<unset>}."
        warn "Make sure ports ${SSH_PORT_START}-${SSH_PORT_END} are reachable from wherever your users will ssh from (firewall/router forwarding, security group, etc.)."
    else
        set_env_var .env SSH_BASTION_PORT_RANGE_START ""
        set_env_var .env SSH_BASTION_PORT_RANGE_END ""
        info "SSH access left disabled. Enable later by setting SSH_BASTION_PORT_RANGE_START/_END (and optionally SSH_BASTION_HOST) in .env, then re-running docker compose up -d."
    fi
fi

# Backfill environment port forwarding. Unlike the SSH block above this is never
# asked about: agent-runner publishes an environment's dev-server port on this
# host, and that is what the studio site preview and the Connect page's links
# point at, so an install with no range here simply has no working preview. The
# window is therefore chosen from the ports this host actually has free, kept
# disjoint from the SSH bastion range. A key that exists but is empty is a
# deliberate "off" (the documented docker-compose convention) and is left alone.
if [[ "$(get_env_var .env INTERSTORM_AGENT_RUNNER)" != "no" ]]; then
    _pf_start="$(get_env_var .env PORT_FORWARD_RANGE_START)"
    _pf_end="$(get_env_var .env PORT_FORWARD_RANGE_END)"
    _pf_ssh_start="$(get_env_var .env SSH_BASTION_PORT_RANGE_START)"
    _pf_ssh_end="$(get_env_var .env SSH_BASTION_PORT_RANGE_END)"

    if ! has_env_var .env PORT_FORWARD_RANGE_START; then
        backup_env_once
        _pf_busy="$(detect_busy_host_ports | tr '\n' ' ')"
        _pf_range="$(pick_port_forward_range "$_pf_busy" "$_pf_ssh_start" "$_pf_ssh_end")" \
            || die "Could not pick an environment port-forward range."
        _pf_start="${_pf_range%% *}"
        _pf_end="${_pf_range##* }"
        set_env_var .env PORT_FORWARD_RANGE_START "$_pf_start"
        set_env_var .env PORT_FORWARD_RANGE_END "$_pf_end"
        info "Environment port forwarding enabled on ${_pf_start}-${_pf_end} (it was unset, and the site preview needs it)."
        [[ "$_pf_start" == "2300" ]] || info "  2300-2399 is occupied on this host or taken by the SSH bastion range, so the window was moved."
    elif [[ -n "$_pf_start" && -z "$_pf_end" ]]; then
        # A range with a start and no end makes agent-runner's own
        # validatePortRange refuse to boot; close it on the same 100-port span
        # the installer uses.
        backup_env_once
        _pf_end=$(( 10#$_pf_start + 99 ))
        (( _pf_end <= 65535 )) || _pf_end=65535
        set_env_var .env PORT_FORWARD_RANGE_END "$_pf_end"
        info "Completed the port-forward range in .env: ${_pf_start}-${_pf_end}."
    fi

    # PORT_FORWARD_HOST only matters when something can be published: it is the
    # host a browser dials, and an empty range means there is no port to dial.
    if [[ -n "$_pf_start" && -z "$(get_env_var .env PORT_FORWARD_HOST)" ]]; then
        backup_env_once
        _pf_host="$(derive_port_forward_host "$(get_env_var .env SITE_ADDRESS)" "$(get_env_var .env PUBLIC_URL)")"
        if [[ -n "$_pf_host" ]]; then
            set_env_var .env PORT_FORWARD_HOST "$_pf_host"
            info "Port-forward host set to ${_pf_host}."
        else
            warn "Could not derive PORT_FORWARD_HOST from SITE_ADDRESS/PUBLIC_URL; preview links will show a port without a host until it is set in .env."
        fi
    fi

    _pf_public="$(get_env_var .env PUBLIC_URL)"
    if [[ -n "$_pf_start" && "$_pf_public" == https://* ]]; then
        warn "Ports ${_pf_start}-${_pf_end} do not need to be reachable from outside for the site preview: it is served through the gateway over HTTPS. Direct links from the Connect page still use host:port."
    fi

    unset _pf_start _pf_end _pf_ssh_start _pf_ssh_end _pf_busy _pf_range _pf_host _pf_public
fi

# ── Document worker ───────────────────────────────────────────────────────────
# The local reading tier of document automation: it rasterises PDF pages and runs
# Tesseract over them, which is what makes a scanned PDF or photo readable at all
# without a paid cloud OCR call. Upstream publishes no image for it, so the
# service lives behind the `doc-worker` compose profile and an install written
# before the tier existed has none of these keys. This runs after the fork switch
# and the version re-pin above, so the image it probes is the one the pull below
# is actually going to use.
#
# Which tiers a run may *use* is a separate question and is answered in
# Admin → Settings → Documents; that page cannot start or stop this container.
heading "Document worker"

_dw_image="$(get_env_var .env INTERSTORM_DOC_WORKER_IMAGE)"
if [[ -z "$_dw_image" ]]; then
    # Derived from what this .env already pins rather than from the installer's
    # defaults, so a fork on its own GHCR prefix keeps looking there and a
    # version-pinned install stays on the same tag as the other images.
    _dw_prefix="$(get_env_var .env INTERSTORM_IMAGE_PREFIX)"
    [[ -n "$_dw_prefix" ]] || _dw_prefix="$INTERSTORM_IMAGE_PREFIX"
    _dw_api="$(get_env_var .env INTERSTORM_API_IMAGE)"
    _dw_tag="${_dw_api##*:}"
    if [[ -z "$_dw_tag" || "$_dw_tag" == "$_dw_api" ]]; then
        _dw_tag="$IMAGE_TAG"
    fi
    _dw_image="${_dw_prefix}-doc-worker:${_dw_tag}"
    unset _dw_prefix _dw_api _dw_tag
fi

case ",$(get_env_var .env COMPOSE_PROFILES)," in
    *,doc-worker,*) _dw_now="yes" ;;
    *) _dw_now="no" ;;
esac

case "$(printf '%s' "${INTERSTORM_DOC_WORKER:-yes}" | tr '[:upper:]' '[:lower:]')" in
    0 | n | no | false | off) _dw_refused="yes" ;;
    *) _dw_refused="no" ;;
esac

_dw_enable="no"
if [[ "$_dw_refused" == "yes" ]]; then
    # Dropping the profile is how an upgrade would switch a service off, and
    # doing that silently because of a variable in the caller's environment is
    # not this script's business: INTERSTORM_DOC_WORKER=no only refuses to *add* it.
    # Set COMPOSE_PROFILES yourself (or scale it to 0) to turn it off.
    if [[ "$_dw_now" == "yes" ]]; then
        info "INTERSTORM_DOC_WORKER=no, but the worker is already enabled in .env — leaving it as it is."
    else
        info "Document worker left off (INTERSTORM_DOC_WORKER=no)."
    fi
elif [[ "$_dw_now" == "yes" ]]; then
    # Already on: no probe. A registry refusing an anonymous manifest request
    # must not be a reason to switch a working tier off mid-upgrade.
    _dw_enable="yes"
    info "Document worker already enabled (${_dw_image})."
elif image_is_reachable "$_dw_image"; then
    _dw_enable="yes"
    info "Found ${_dw_image} — turning the local reading tier on."
else
    warn "No image ${_dw_image} on this host or in its registry, so the document worker stays off."
    warn "Documents that carry their own text still parse; a scanned PDF or photo then needs cloud OCR or a vision model."
    echo "    To get the tier, give this host an image and re-run:"
    echo "      docker build -t interstorm-doc-worker:latest services/doc-worker   (then INTERSTORM_DOC_WORKER_IMAGE=interstorm-doc-worker:latest)"
    echo "      or publish one with .github/workflows/fork-images.yml and point INTERSTORM_DOC_WORKER_IMAGE at it"
fi

if [[ "$_dw_enable" == "yes" ]]; then
    # Appended, never overwritten: COMPOSE_PROFILES is shared with the meetings
    # profile and anything else the operator turned on by hand.
    _dw_profiles="$(get_env_var .env COMPOSE_PROFILES)"
    case ",${_dw_profiles}," in
        *,doc-worker,*) ;;
        *)
            if [[ -z "$_dw_profiles" ]]; then
                _dw_profiles="doc-worker"
            else
                _dw_profiles="${_dw_profiles},doc-worker"
            fi
            ;;
    esac
    _dw_url="$(get_env_var .env DOC_WORKER_URL)"
    _dw_token="$(get_env_var .env DOC_WORKER_TOKEN)"
    if [[ "$_dw_profiles" != "$(get_env_var .env COMPOSE_PROFILES)" ]] ||
        [[ "$_dw_image" != "$(get_env_var .env INTERSTORM_DOC_WORKER_IMAGE)" ]] ||
        [[ -z "$_dw_url" ]] || [[ -z "$_dw_token" ]]; then
        backup_env_once
        set_env_var .env INTERSTORM_DOC_WORKER_IMAGE "$_dw_image"
        set_env_var .env COMPOSE_PROFILES "$_dw_profiles"
        # The container address follows the compose service name, and the token
        # only has to match on both sides of one internal hop. Existing values
        # are never replaced: DOC_WORKER_URL may point at a worker this compose
        # file does not manage, and a new token would desync an existing one.
        [[ -n "$_dw_url" ]] || set_env_var .env DOC_WORKER_URL "http://doc-worker:8080"
        [[ -n "$_dw_token" ]] || set_env_var .env DOC_WORKER_TOKEN "$(rand_alnum 32)"
        info "Document worker written to .env; the pull and restart below start it with the rest of the stack."
    fi
    if [[ -z "$_dw_url" ]]; then
        warn "DOC_WORKER_URL was empty and is now http://doc-worker:8080 — without it the API never asks the running worker anything."
    fi
    unset _dw_url _dw_token _dw_profiles
fi
unset _dw_image _dw_now _dw_refused _dw_enable

# ── Pull and restart ──────────────────────────────────────────────────────────

heading "Pulling images and restarting"

# Remember which images the stack is running on *before* pulling, so they can
# be cleaned up once the new ones are up (see "Clean up old images" below).
OLD_IMAGE_IDS=()
if [[ "${INTERSTORM_PRUNE_IMAGES:-yes}" != "no" ]]; then
    # shellcheck disable=SC2086
    while IFS= read -r _id; do
        [[ -n "$_id" ]] && OLD_IMAGE_IDS+=("$_id")
    done < <($COMPOSE_CMD --env-file .env "${PROFILE_OPTS[@]+${PROFILE_OPTS[@]}}" images -q 2>/dev/null || true)
    if [[ -n "$AGENT_SERVER_IMAGE_AT_START" ]]; then
        _id="$(docker image inspect --format '{{.Id}}' "$AGENT_SERVER_IMAGE_AT_START" 2>/dev/null || true)"
        [[ -n "$_id" ]] && OLD_IMAGE_IDS+=("$_id")
    fi
fi

# AGENT_SERVER_IMAGE isn't a docker-compose service, just an env var
# agent-runner reads and pulls for itself — lazily, the first time a
# conversation actually needs a sandbox (see
# services/agent-runner/internal/sandbox/sandbox.go's ensureImage). Left
# alone, that first conversation after every upgrade pays for a cold pull (or
# times out entirely on a slow link/large image) instead of just running.
# Pulling it here too, best-effort: ensureImage's own pull-on-first-use stays
# the real safety net, so a failure here only costs the win, not correctness.
if [[ "$(get_env_var .env INTERSTORM_AGENT_RUNNER)" != "no" ]]; then
    _agent_server_image="$(get_env_var .env AGENT_SERVER_IMAGE)"
    if [[ -n "$_agent_server_image" ]]; then
        info "Pre-pulling agent-server image (${_agent_server_image})..."
        docker pull "$_agent_server_image" || warn "Could not pre-pull ${_agent_server_image} — agent-runner will pull it on first use instead."
    fi
fi

if [[ "$LOCAL_IMAGES" == "yes" ]]; then
    warn "This install runs images built from a local checkout ('local-*' tags) — skipping the registry pull."
    warn "Rebuild them from your checkout with scripts/build-images.sh --env-file $(pwd), then re-run this script."
else
    # shellcheck disable=SC2086
    $COMPOSE_CMD --env-file .env "${PROFILE_OPTS[@]+${PROFILE_OPTS[@]}}" pull
fi

# --remove-orphans would tear down the MinIO container KEEP_MINIO is
# deliberately keeping running (it's no longer defined in the compose file
# just downloaded, so it reads as an orphan otherwise) — see "Storage
# backend migration" above.
UP_FLAGS=(-d)
if [[ "$KEEP_MINIO" != "yes" ]]; then
    UP_FLAGS+=(--remove-orphans)
fi
# compose aborts the rest of `up` as soon as a required dependency never
# becomes healthy, so one crash-looping optional service (livekit, say) leaves
# web/realtime/agent-runner created but never started while the command itself
# still returns non-zero only at the very end. Retrying once is
# exactly the manual `docker compose up -d` an operator would run; if that does
# not help, report what is down instead of printing "upgraded".
UP_FAILED="no"
up_once() {
    # shellcheck disable=SC2086
    $COMPOSE_CMD --env-file .env "${PROFILE_OPTS[@]+${PROFILE_OPTS[@]}}" up "${UP_FLAGS[@]}" ${SCALE_OPTS[@]+"${SCALE_OPTS[@]}"} "$@"
}
if ! up_once "$@"; then
    warn "docker compose up failed — retrying once for services left created but not started."
    up_once "$@" || UP_FAILED="yes"
fi

if [[ "$UP_FAILED" == "yes" ]]; then
    heading "The stack did not start"
    $COMPOSE_CMD --env-file .env "${PROFILE_OPTS[@]+${PROFILE_OPTS[@]}}" ps -a || true
    echo ""
    warn "docker compose up failed twice — the containers listed above are not running, so this upgrade is only partially applied."
    warn "Check their logs (${COMPOSE_CMD} --env-file .env ${PROFILE_OPTS[*]+${PROFILE_OPTS[*]}} logs <service>), fix the cause, then re-run this script or ${COMPOSE_CMD} --env-file .env ${PROFILE_OPTS[*]+${PROFILE_OPTS[*]}} up -d."
    exit 1
fi

# ── Verify both databases ─────────────────────────────────────────────────────
#
# Same checks install.sh ends with, run here because an upgrade is exactly when
# a kb volume created before the role script was delivered finally needs it:
# the postgres entrypoint only runs /docker-entrypoint-initdb.d/*.sh on a
# *first* boot of an empty data directory, so an idempotent re-apply is the
# only way those roles ever appear on a volume that already exists. Failures
# are warnings rather than a hard exit — the new images are already up, and
# refusing to finish would not roll anything back.

heading "Verifying databases"

compose_exec() {
    # shellcheck disable=SC2086
    $COMPOSE_CMD --env-file .env exec -T "$@"
}

# db_wait SERVICE TIMEOUT — poll pg_isready inside SERVICE until it answers.
db_wait() {
    local _service="$1" _deadline=$((SECONDS + $2))
    while (( SECONDS < _deadline )); do
        if compose_exec "$_service" pg_isready --quiet >/dev/null 2>&1; then
            return 0
        fi
        sleep 2
    done
    return 1
}

DB_CHECK_FAILED="no"

if [[ -z "$(get_env_var .env DATABASE_URL)" ]]; then
    if db_wait postgres 120; then
        info "Main database: reachable."
    else
        warn "Main database: the postgres container is not accepting connections — see ${COMPOSE_CMD} --env-file .env logs postgres"
        DB_CHECK_FAILED="yes"
    fi
fi

if [[ -z "$(get_env_var .env KB_APP_DSN)" || -z "$(get_env_var .env KB_READER_DSN)" ]]; then
    if db_wait kb 180; then
        if compose_exec kb sh /docker-entrypoint-initdb.d/10-kb-roles.sh >/dev/null; then
            info "Knowledge-base roles re-applied (kb_app, kb_reader)."
        else
            warn "Could not re-apply the knowledge-base role script — see ${COMPOSE_CMD} --env-file .env logs kb"
            DB_CHECK_FAILED="yes"
        fi
        _kb_db="$(get_env_var .env KB_DATABASE)"
        _kb_db="${_kb_db:-interstorm_kb}"
        _kb_vector="$(compose_exec kb psql -U kb_app -d "$_kb_db" -tAc "SELECT extversion FROM pg_extension WHERE extname = 'vector'" 2>/dev/null || true)"
        _kb_vector="${_kb_vector//[[:space:]]/}"
        if [[ -n "$_kb_vector" ]]; then
            info "Knowledge base: pgvector ${_kb_vector} present."
        else
            warn "Knowledge base: no pgvector extension in ${_kb_db} — RAG search cannot run. See deploy/README.md, \"Upgrading an existing installation\"."
            DB_CHECK_FAILED="yes"
        fi
    else
        warn "Knowledge base: the kb container is not accepting connections — see ${COMPOSE_CMD} --env-file .env logs kb"
        DB_CHECK_FAILED="yes"
    fi
fi

if [[ "$DB_CHECK_FAILED" == "yes" ]]; then
    warn "Some database checks failed (see above). The upgrade itself is applied — fix those, then re-run this script."
fi

# ── Clean up old images ───────────────────────────────────────────────────────
#
# Every upgrade pulls a fresh set of images but leaves the previous ones on
# disk, which eventually fills the server. Remove the images the stack was
# running on before this upgrade — only those, never unrelated images on the
# host. `docker rmi` without -f refuses anything still in use (an image the
# upgrade didn't change, a sandbox still running the old agent-server image),
# so those are simply skipped. Removing by ID also catches images left
# untagged when a pull replaced the same tag (e.g. :latest). Set
# INTERSTORM_PRUNE_IMAGES=no to keep them, e.g. to be able to roll back without
# re-pulling.

if [[ "${INTERSTORM_PRUNE_IMAGES:-yes}" != "no" && ${#OLD_IMAGE_IDS[@]} -gt 0 ]]; then
    heading "Cleaning up old images"
    _removed=0
    for _id in $(printf '%s\n' "${OLD_IMAGE_IDS[@]}" | sort -u); do
        if docker rmi "$_id" >/dev/null 2>&1; then
            _removed=$((_removed + 1))
        fi
    done
    info "Removed ${_removed} old image(s)."
fi

# ── Done ──────────────────────────────────────────────────────────────────────

echo ""
bold "╔══════════════════════════════════════════════════════════╗"
bold "║              Interstorm PRO has been upgraded!                     ║"
bold "╚══════════════════════════════════════════════════════════╝"
echo ""
info "Version: ${IMAGE_TAG}"
echo ""
echo -e "${DIM}Database migrations run automatically on API startup.${RESET}"
echo ""
echo -e "  ${BOLD}Check status:${RESET}  ${COMPOSE_CMD} --env-file .env ${PROFILE_OPTS[*]+${PROFILE_OPTS[*]}} ps"
echo -e "  ${BOLD}View logs:${RESET}     ${COMPOSE_CMD} --env-file .env ${PROFILE_OPTS[*]+${PROFILE_OPTS[*]}} logs -f"
echo ""
