#!/usr/bin/env bash
# Interstorm PRO – rehearse a real install's database upgrade
#
# The api applies pending migrations at boot, so a migration that only breaks on
# rows an existing install already has passes every test that starts from an
# empty database. That is how 000142_site_interstorm_hosting.sql shipped: it
# rewrote sites.hosting_mode before dropping the CHECK constraint that still
# rejected the new value, so every install holding a hosted site came back from
# upgrade.sh in a restart loop while CI stayed green. This script is that missing
# test.
#
# It starts postgres and valkey, builds the schema of the *previous* release from
# that release's own migration files, records each filename in the ledger so the
# api treats it as already applied, inserts the rows such an install really
# holds, then boots the api image under test and waits for it to finish
# migrating. Anything that only fails on existing data fails here.
#
# ── Usage ────────────────────────────────────────────────────────────────────
#   scripts/upgrade-rehearsal.sh <api-image-ref>
#   scripts/upgrade-rehearsal.sh ghcr.io/interstormpro/interstorm-api:sha-1a2b3c4
#   REHEARSAL_BASE_TAG=v1.0.1 scripts/upgrade-rehearsal.sh api:rc1
#
# ── Environment ──────────────────────────────────────────────────────────────
#   REHEARSAL_BASE_TAG        ref whose services/api/migrations form the starting
#                             schema (default: v1.0.1) — deliberately not "the
#                             newest tag": the newest release already carries the
#                             schema the upgrade is supposed to start FROM, and
#                             its constraints would refuse the seeded rows.
#   REHEARSAL_TIMEOUT         seconds to wait for the api to migrate (default: 240)
#   REHEARSAL_KEEP            1 leaves the three containers, the network and the
#                             work directory behind for inspection
#   REHEARSAL_RUN_ID          name suffix for this run (default: pid + epoch)
#   REHEARSAL_POSTGRES_IMAGE  default postgres:16-alpine
#   REHEARSAL_VALKEY_IMAGE    default valkey/valkey:8-alpine
#
# ── Pass criteria ─────────────────────────────────────────────────────────────
#   1. the api logs "schema migrations applied" before it exits (so: it cannot be
#      stopped by the later storage or provider dependencies, which are absent),
#   2. every migration newer than the baseline is recorded in the ledger,
#   3. after the upgrade the data still has the shape the release promises.
#
# Nothing is published: the script only reads an image. Point it at whatever ref
# a release or a `latest` tag is about to move onto — that is what the
# fork-images and cd workflows do before they retag.
#
# ── Requirements ─────────────────────────────────────────────────────────────
#   a running Docker daemon (the api image must be pullable: log in to the
#   registry first) and git (the baseline migration files are read from the tag,
#   so a shallow CI checkout is enough).

set -euo pipefail

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; BOLD='\033[1m'; RESET='\033[0m'
info()  { echo -e "${GREEN}✔${RESET}  $*"; }
warn()  { echo -e "${YELLOW}!${RESET}  $*"; }
die()   { echo -e "${RED}✖${RESET}  $*" >&2; exit 1; }
step()  { echo -e "${BOLD}->$*${RESET}"; }

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MIGRATED_MARKER='schema migrations applied'
SEED_FILE="$ROOT/scripts/upgrade-rehearsal-seed.sql"

usage() { sed -n '2,49p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }

case "${1:-}" in
    -h|--help) usage; exit 0 ;;
    '')        die "usage: scripts/upgrade-rehearsal.sh <api-image-ref> (see --help)" ;;
esac
IMAGE="$1"
shift
[[ $# -eq 0 ]] || die "unexpected extra argument: ${1:-}"

BASE_TAG="${REHEARSAL_BASE_TAG:-v1.0.1}"
TIMEOUT="${REHEARSAL_TIMEOUT:-240}"
KEEP="${REHEARSAL_KEEP:-0}"
POSTGRES_IMAGE="${REHEARSAL_POSTGRES_IMAGE:-postgres:16-alpine}"
VALKEY_IMAGE="${REHEARSAL_VALKEY_IMAGE:-valkey/valkey:8-alpine}"
[[ "$TIMEOUT" =~ ^[0-9]+$ ]] || die "REHEARSAL_TIMEOUT must be a number of seconds (got '${TIMEOUT}')."

# Throwaway credentials: nothing here outlives the run and nothing is exposed on
# a port, but the api refuses to start without them.
PG_USER=interstorm
PG_DB=interstorm
PG_PASS=rehearsal-pw
VK_PASS=rehearsal-valkey-pw

RUN="${REHEARSAL_RUN_ID:-$$.$(date +%s)}"
NET="upgrade-rehearsal-${RUN}"
PG_C="${NET}-postgres"
VK_C="${NET}-valkey"
API_C="${NET}-api"

command -v docker >/dev/null 2>&1 || die "Docker is not installed. Get it at https://docs.docker.com/get-docker/"
docker info >/dev/null 2>&1 || die "Docker daemon is not running. Start Docker Desktop (or the daemon) and retry."
command -v git >/dev/null 2>&1 || die "git is required to read the baseline release's migration files."
[[ -f "$SEED_FILE" ]] || die "missing ${SEED_FILE#"$ROOT"/}"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/interstorm-rehearsal.XXXXXX")"

cleanup() {
    if [[ "$KEEP" == "1" ]]; then
        warn "REHEARSAL_KEEP=1 — left behind: $PG_C $VK_C $API_C, network $NET, $WORK"
        return 0
    fi
    docker rm -f "$API_C" "$PG_C" "$VK_C" >/dev/null 2>&1 || true
    docker network rm "$NET" >/dev/null 2>&1 || true
    rm -rf "$WORK"
    return 0
}
trap cleanup EXIT

run_psql() {
    # client_min_messages drops the re-run guards' NOTICE spam (a hundred-odd
    # "constraint ... does not exist, skipping" lines) that would otherwise bury
    # the real psql error in the CI log.
    docker exec -i -e PGOPTIONS="-c client_min_messages=warning" \
        "$PG_C" psql -h 127.0.0.1 -U "$PG_USER" -d "$PG_DB" -v ON_ERROR_STOP=1 -q "$@"
}

# ── 1. baseline schema, from the previous release's own files ────────────────
BASE="$WORK/baseline"
mkdir -p "$BASE"
if ! git -C "$ROOT" rev-parse -q --verify "${BASE_TAG}^{commit}" >/dev/null; then
    git -C "$ROOT" fetch --quiet --depth=1 origin "refs/tags/${BASE_TAG}:refs/tags/${BASE_TAG}" \
        || die "cannot resolve REHEARSAL_BASE_TAG='${BASE_TAG}': it is neither in this checkout nor a tag on origin."
fi
git -C "$ROOT" archive --format=tar "${BASE_TAG}" services/api/migrations | tar -x -C "$BASE" \
    || die "could not extract services/api/migrations from '${BASE_TAG}'."
MIG_DIR="$BASE/services/api/migrations"
[[ -d "$MIG_DIR" ]] || die "'${BASE_TAG}' has no services/api/migrations directory."

BASE_FILES=()
for f in "$MIG_DIR"/*.sql; do
    [[ -e "$f" ]] || continue
    BASE_FILES+=("$(basename "$f")")
done
(( ${#BASE_FILES[@]} )) || die "no *.sql migration files in '${BASE_TAG}'."

HEAD_FILES=()
for f in "$ROOT/services/api/migrations"/*.sql; do
    [[ -e "$f" ]] || continue
    HEAD_FILES+=("$f")
done
if (( ${#HEAD_FILES[@]} <= ${#BASE_FILES[@]} )); then
    warn "this checkout adds no migration files beyond ${BASE_TAG}: the rehearsal degrades to a data check."
fi

step "starting ${POSTGRES_IMAGE} and ${VALKEY_IMAGE}"
docker network create "$NET" >/dev/null
docker run -d --name "$PG_C" --network "$NET" \
    -e POSTGRES_USER="$PG_USER" -e POSTGRES_PASSWORD="$PG_PASS" -e POSTGRES_DB="$PG_DB" \
    "$POSTGRES_IMAGE" >/dev/null
docker run -d --name "$VK_C" --network "$NET" \
    -e VALKEY_PASSWORD="$VK_PASS" \
    "$VALKEY_IMAGE" sh -c 'exec valkey-server --requirepass "$VALKEY_PASSWORD"' >/dev/null

# The postgres entrypoint runs a temporary server that listens on the unix
# socket only while it initialises the cluster. pg_isready over that socket
# answers early and the next query then dies with "the database system is
# shutting down", so readiness is probed on the TCP port the real server opens.
pg_ready=0
for (( i = 0; i < 90; i++ )); do
    if docker exec "$PG_C" pg_isready -h 127.0.0.1 -U "$PG_USER" -d "$PG_DB" -q >/dev/null 2>&1; then
        pg_ready=1
        break
    fi
    sleep 1
done
if (( ! pg_ready )); then
    docker logs --tail 40 "$PG_C" 2>&1 || true
    die "postgres never accepted TCP connections inside 90s"
fi

step "applying the ${BASE_TAG} schema (${#BASE_FILES[@]} files) and recording it as already migrated"
run_psql -c 'CREATE TABLE IF NOT EXISTS schema_migrations (
                 filename   text PRIMARY KEY,
                 applied_at timestamptz NOT NULL DEFAULT now()
             )' >/dev/null
for name in "${BASE_FILES[@]}"; do
    run_psql -f - < "$MIG_DIR/$name" >/dev/null || die "baseline migration ${name} failed to apply"
    run_psql -c "INSERT INTO schema_migrations (filename) VALUES ('$name')" >/dev/null
done
recorded="$(run_psql -Atc 'SELECT count(*) FROM schema_migrations')"
[[ "$recorded" == "${#BASE_FILES[@]}" ]] \
    || die "the ledger holds ${recorded} of ${#BASE_FILES[@]} baseline migrations"

# ── 2. the data a live install carries ───────────────────────────────────────
step "seeding the rows a live install has"
run_psql -f - < "$SEED_FILE" >/dev/null \
    || die "scripts/upgrade-rehearsal-seed.sql does not apply to the ${BASE_TAG} schema"
seeded="$(run_psql -Atc 'SELECT count(*) FROM sites')"
[[ "$seeded" == "6" ]] || die "expected 6 seeded sites rows, found ${seeded}"

# ── 3. boot the image under test and let it migrate ─────────────────────────
step "booting ${IMAGE} against it"
# Re-resolve the ref first: a floating tag like `latest` would otherwise be
# rehearsed from whatever copy this host cached weeks ago, not what an install
# pulls. A tag that exists only locally has nothing to pull, which is fine.
docker pull --quiet "$IMAGE" >/dev/null 2>&1 || warn "could not pull ${IMAGE} — rehearsing the local copy"
docker run -d --name "$API_C" --network "$NET" \
    -e ENV=rehearsal \
    -e PORT=8080 \
    -e DATABASE_URL="postgres://${PG_USER}:${PG_PASS}@${PG_C}:5432/${PG_DB}?sslmode=disable" \
    -e REDIS_URL="redis://:${VK_PASS}@${VK_C}:6379/0" \
    -e JWT_SECRET=rehearsal-jwt-secret \
    -e ADMIN_USERNAME=rehearsal \
    -e ADMIN_PASSWORD=rehearsal-admin-pw \
    -e STORAGE_ACCESS_KEY_ID=rehearsal \
    -e STORAGE_SECRET_ACCESS_KEY=rehearsal-storage-secret \
    -e AI_AGENT_INTERNAL_KEY=rehearsal-agent-key \
    -e KB_APP_DSN= -e KB_READER_DSN= \
    -e MEETINGS_ENABLED=false \
    -e INTERSTORM_SITES_BASE_DOMAIN=sites.rehearsal.test \
    "$IMAGE" >/dev/null

deadline=$(( $(date +%s) + TIMEOUT ))
migrated=0
exited=0
while (( $(date +%s) < deadline )); do
    # The log is matched in shell rather than through `| grep -q`: grep exiting on
    # the first match closes the pipe, and under pipefail docker's own SIGPIPE
    # status would then decide the result of the test.
    if [[ "$(docker logs "$API_C" 2>&1 || true)" == *"$MIGRATED_MARKER"* ]]; then
        migrated=1
        break
    fi
    [[ "$(docker inspect -f '{{.State.Running}}' "$API_C" 2>/dev/null || echo false)" == "true" ]] \
        || { exited=1; break; }
    sleep 2
done

if (( ! migrated )); then
    echo
    docker logs --tail 120 "$API_C" 2>&1 || true
    echo
    if (( exited )); then
        die "${IMAGE} exited before the migrations finished — the log above is the reason"
    fi
    die "no \"${MIGRATED_MARKER}\" from ${IMAGE} within ${TIMEOUT}s — the log above is the reason"
fi
info "the image migrated a ${BASE_TAG} database without failing"

# ── 4. the upgrade actually landed ──────────────────────────────────────────
after="$(run_psql -Atc 'SELECT count(*) FROM schema_migrations')"
(( after > ${#BASE_FILES[@]} )) \
    || die "the api recorded no migration beyond ${BASE_TAG} (${after} ledger rows)"

CHECK_SQL=$(
    cat <<'SQL'
SELECT 'hosting_mode still uses the retired spelling on ' || id FROM sites WHERE hosting_mode = 'paca'
UNION ALL
SELECT 'ck_sites_hosting_mode is missing' WHERE NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'sites'::regclass AND conname = 'ck_sites_hosting_mode')
UNION ALL
SELECT 'ck_sites_hosting_mode is not the rebuilt set: ' || pg_get_constraintdef(oid)
FROM pg_constraint
WHERE conrelid = 'sites'::regclass AND conname = 'ck_sites_hosting_mode'
  AND pg_get_constraintdef(oid) NOT LIKE '%interstorm%'
UNION ALL
SELECT 'uq_sites_project_slug survived the upgrade' WHERE EXISTS (
    SELECT 1 FROM pg_indexes WHERE tablename = 'sites' AND indexname = 'uq_sites_project_slug')
UNION ALL
SELECT 'uq_sites_slug_live was never created' WHERE NOT EXISTS (
    SELECT 1 FROM pg_indexes WHERE tablename = 'sites' AND indexname = 'uq_sites_slug_live')
UNION ALL
SELECT 'two live sites still share ' || lower(slug) FROM sites
WHERE deleted_at IS NULL GROUP BY lower(slug) HAVING count(*) > 1
UNION ALL
SELECT 'the oldest live "acme" lost its slug: ' || slug FROM sites
WHERE id = 'b0000000-0000-4000-8000-000000000001' AND slug <> 'acme'
UNION ALL
SELECT 'a colliding site was left on the shared slug: ' || id FROM sites
WHERE id IN ('b0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000003')
  AND lower(slug) = 'acme'
UNION ALL
SELECT 'a slug nobody collided with was renamed: ' || slug FROM sites
WHERE id = 'b0000000-0000-4000-8000-000000000004' AND slug <> 'beta'
UNION ALL
SELECT 'the soft-deleted row did not follow the hosting_mode rewrite' FROM sites
WHERE id = 'b0000000-0000-4000-8000-000000000005'
  AND (slug <> 'archive' OR hosting_mode <> 'interstorm')
UNION ALL
SELECT 'the reused live slug moved or changed hosting' FROM sites
WHERE id = 'b0000000-0000-4000-8000-000000000006'
  AND (slug <> 'archive' OR hosting_mode <> 'external')
SQL
)
problems="$(run_psql -Atc "$CHECK_SQL")" || die "the post-upgrade checks could not run"
if [[ -n "$problems" ]]; then
    printf '%s\n' "$problems" >&2
    die "${IMAGE} upgraded the schema but left the data in the wrong shape"
fi

info "upgrade rehearsal passed: ${BASE_TAG} -> ${IMAGE}, ${after} migrations in the ledger, data checks clean"
