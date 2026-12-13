#!/usr/bin/env bash
# Interstorm PRO – build the application images from a local checkout
#
# The production compose file never builds anything: it pulls INTERSTORM_API_IMAGE,
# INTERSTORM_WEB_IMAGE, INTERSTORM_REALTIME_IMAGE, INTERSTORM_AGENT_RUNNER_IMAGE,
# INTERSTORM_DOC_WORKER_IMAGE and AGENT_SERVER_IMAGE from a registry. An install
# created from a fork therefore runs the upstream images unless the fork's own
# images are built and pinned — this script does both, from a checkout of that
# fork.
#
# ── Usage ────────────────────────────────────────────────────────────────────
#   scripts/build-images.sh                          # api web realtime agent-runner
#   scripts/build-images.sh --env-file /srv/interstorm     # ... and pin them in .env
#   scripts/build-images.sh web api                  # only these
#   scripts/build-images.sh --prefix interstorm-fork --tag local-$(git rev-parse --short HEAD)
#
# ── Options ──────────────────────────────────────────────────────────────────
#   --prefix <repo>        Repository prefix for the built tags   (default: interstorm-fork)
#   --tag <tag>            Tag for every built image              (default: local-<short rev>)
#                          Keep the "local-" prefix: install.sh and upgrade.sh
#                          treat such tags as host-only images and never try to
#                          pull or re-pin them to a release version.
#   --env-file <dir>       Directory holding the installation's docker-compose.yml
#                          and .env; INTERSTORM_*_IMAGE values are written there.
#   --no-cache             Pass --no-cache to docker build.
#   -h, --help             This text.
#
# ── Images ───────────────────────────────────────────────────────────────────
#   api           services/api/Dockerfile            → INTERSTORM_API_IMAGE
#   web           apps/web/Dockerfile                → INTERSTORM_WEB_IMAGE
#   realtime      services/realtime/Dockerfile       → INTERSTORM_REALTIME_IMAGE
#   agent-runner  services/agent-runner/Dockerfile   → INTERSTORM_AGENT_RUNNER_IMAGE
#   agent-server  services/agent-server/Dockerfile   → AGENT_SERVER_IMAGE
#                 (pulled lazily by agent-runner; not built by default)
#   doc-worker    services/doc-worker/Dockerfile     → INTERSTORM_DOC_WORKER_IMAGE
#                 (behind the `doc-worker` compose profile, so install.sh and
#                 upgrade.sh only turn the tier on once the image exists; not
#                 built by default — pass `doc-worker` explicitly)
#
# After pinning, restart the stack (install.sh records --pull always, so a
# locally built install is restarted without it):
#   docker compose --env-file .env up -d --force-recreate
# upgrade.sh detects the "local-" tags and skips the registry pull instead of
# replacing them with release images.

set -euo pipefail

BOLD='\033[1m'; DIM='\033[2m'; RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; RESET='\033[0m'
info()  { echo -e "${GREEN}✔${RESET}  $*"; }
warn()  { echo -e "${YELLOW}!${RESET}  $*"; }
die()   { echo -e "${RED}✖${RESET}  $*" >&2; exit 1; }

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

PREFIX="interstorm-fork"
TAG=""
ENV_DIR=""
NO_CACHE=()
SERVICES=()

usage() { sed -n '2,42p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }

while (( $# )); do
    case "$1" in
        --prefix)   PREFIX="${2:?--prefix needs a value}"; shift 2 ;;
        --tag)      TAG="${2:?--tag needs a value}"; shift 2 ;;
        --env-file) ENV_DIR="${2:?--env-file needs the installation directory}"; shift 2 ;;
        --no-cache) NO_CACHE=(--no-cache); shift ;;
        -h|--help)  usage; exit 0 ;;
        -*)         die "Unknown option: $1 (see --help)" ;;
        *)          SERVICES+=("$1"); shift ;;
    esac
done

dockerfile_for() {
    case "$1" in
        api)          echo "services/api/Dockerfile" ;;
        web)          echo "apps/web/Dockerfile" ;;
        realtime)     echo "services/realtime/Dockerfile" ;;
        agent-runner) echo "services/agent-runner/Dockerfile" ;;
        agent-server) echo "services/agent-server/Dockerfile" ;;
        doc-worker)   echo "services/doc-worker/Dockerfile" ;;
        *)            echo "" ;;
    esac
}

# The repository name each image gets, matching the names INTERSTORM_IMAGE_PREFIX
# produces in install.sh: <prefix>-agent-server-goose is what
# AGENT_SERVER_IMAGE points at, not <prefix>-agent-server.
image_name_for() {
    case "$1" in
        agent-server) echo "agent-server-goose" ;;
        *)            echo "$1" ;;
    esac
}

env_var_for() {
    case "$1" in
        api)          echo "INTERSTORM_API_IMAGE" ;;
        web)          echo "INTERSTORM_WEB_IMAGE" ;;
        realtime)     echo "INTERSTORM_REALTIME_IMAGE" ;;
        agent-runner) echo "INTERSTORM_AGENT_RUNNER_IMAGE" ;;
        agent-server) echo "AGENT_SERVER_IMAGE" ;;
        doc-worker)   echo "INTERSTORM_DOC_WORKER_IMAGE" ;;
    esac
}

command -v docker >/dev/null 2>&1 || die "Docker is not installed. Get it at https://docs.docker.com/get-docker/"
docker info >/dev/null 2>&1 || die "Docker daemon is not running. Start Docker Desktop (or the daemon) and retry."

[[ "$PREFIX" =~ ^[a-z0-9][a-z0-9._/:-]*$ && "${PREFIX##*/}" != *:* ]] \
    || die "Invalid --prefix: expected a lowercase Docker repository prefix without a tag (for example interstorm-fork)."

if [[ -z "$TAG" ]]; then
    _rev="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || true)"
    TAG="local-${_rev:-manual}"
fi
[[ "$TAG" =~ ^[a-z0-9][a-z0-9._-]*$ ]] \
    || die "Invalid --tag: lowercase letters, digits, dots, dashes and underscores only (got '${TAG}')."
if [[ "$TAG" != local-* ]]; then
    warn "Tag '${TAG}' does not start with 'local-': install.sh and upgrade.sh only treat 'local-*' tags as host-only images, so they may try to pull this tag from a registry."
fi

if (( ${#SERVICES[@]} == 0 )); then
    SERVICES=(api web realtime agent-runner)
fi

BUILT=()
for _service in "${SERVICES[@]}"; do
    _dockerfile="$(dockerfile_for "$_service")"
    [[ -n "$_dockerfile" ]] \
        || die "Unknown image '${_service}'. Known: api, web, realtime, agent-runner, agent-server, doc-worker."
    [[ -f "$ROOT/$_dockerfile" ]] \
        || die "Missing ${_dockerfile} — run this script from inside an Interstorm PRO checkout."

    _image="${PREFIX}-$(image_name_for "$_service"):${TAG}"
    info "Building ${_image} from ${_dockerfile}..."
    docker build -f "$ROOT/$_dockerfile" -t "$_image" ${NO_CACHE[@]+"${NO_CACHE[@]}"} "$ROOT/$(dirname "$_dockerfile")"
    BUILT+=("$(env_var_for "$_service")=${_image}")
done

# Replace the first line starting with KEY= in place, otherwise append. awk is
# used instead of sed so values containing /, & or \ need no escaping.
upsert_env() {
    local file="$1" key="$2" value="$3" tmp
    tmp="$(mktemp "${file}.XXXXXX")"
    awk -v k="$key" -v v="$value" '
        !done && index($0, k "=") == 1 { print k "=" v; done = 1; next }
        { print }
        END { if (!done) print k "=" v }
    ' "$file" >"$tmp"
    chmod "$(stat -c '%a' "$file")" "$tmp"
    mv "$tmp" "$file"
}

echo ""
info "Built ${#BUILT[@]} image(s):"
for _line in "${BUILT[@]}"; do
    echo -e "    ${BOLD}${_line}${RESET}"
done

if [[ -z "$ENV_DIR" ]]; then
    echo ""
    echo "  Add these to the installation's .env (or pass them to install.sh), then restart:"
    echo -e "  ${DIM}docker compose --env-file .env up -d --force-recreate${RESET}"
    exit 0
fi

[[ -f "$ENV_DIR/.env" ]] \
    || die "${ENV_DIR}/.env does not exist — run install.sh there first, or pass the directory that holds docker-compose.yml and .env."
cp "$ENV_DIR/.env" "$ENV_DIR/.env.bak.$(date +%s)"
for _line in "${BUILT[@]}"; do
    upsert_env "$ENV_DIR/.env" "${_line%%=*}" "${_line#*=}"
done
info "Pinned the images in ${ENV_DIR}/.env (previous file backed up)."

PROFILE=""
if grep -q '^MEETINGS_ENABLED=true' "$ENV_DIR/.env"; then
    PROFILE=" --profile meetings"
fi
# A worker image built here is new to this host, so install.sh could not have
# found it when it wrote .env and left the profile off. Without the flag the
# restart below recreates everything except the worker, quietly keeping the tier
# off; the profile in .env is what makes it stick past this command.
if printf '%s\n' "${BUILT[@]}" | grep -q '^INTERSTORM_DOC_WORKER_IMAGE=' &&
    ! grep -E '^COMPOSE_PROFILES=.*doc-worker' "$ENV_DIR/.env" >/dev/null; then
    PROFILE="${PROFILE} --profile doc-worker"
    warn "Add COMPOSE_PROFILES=doc-worker to ${ENV_DIR}/.env so later restarts keep the document worker running."
fi

echo ""
echo "  Restart the stack so it picks up the new images:"
echo -e "    ${BOLD}cd ${ENV_DIR}${RESET}"
echo -e "    ${BOLD}docker compose --env-file .env${PROFILE} up -d --force-recreate${RESET}"
echo ""
echo -e "  ${DIM}No --pull always here: these tags exist only on this host.${RESET}"
