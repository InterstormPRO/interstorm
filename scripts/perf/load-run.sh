#!/usr/bin/env bash
# Runs the chat-tab load test (docs/perf/chat-tab.md) against the e2e stack.
#
# The e2e compose runner keeps its own WORKER_CONCURRENCY, and the load test
# needs 50 turns in flight, so this starts a second runner container with the
# load settings, builds a fresh stand and drives it. The generator talks to the
# gateway only -- no browser, no test framework.
#
#   scripts/perf/load-run.sh                      # 50 conversations x 5 turns
#   CONVERSATIONS=10 TURNS=2 scripts/perf/load-run.sh
#   INTERSTORM_MCP_DEV_SOURCE_DIR=/mcp-stub scripts/perf/load-run.sh   # no MCP tools
#
# Requires: the stack from deploy/docker-compose.e2e.yml up, docker, and go.
set -euo pipefail
cd "$(dirname "$0")/../.."

BASE_URL=${BASE_URL:-http://localhost}
CONVERSATIONS=${CONVERSATIONS:-50}
TURNS=${TURNS:-5}
STAND=${STAND:-/tmp/interstorm-load.json}
OUT=${OUT:-/tmp/report.json}

NETWORK=${NETWORK:-interstorm-e2e_default}
RUNNER_NAME=${RUNNER_NAME:-interstorm-perf-runner}
RUNNER_IMAGE=${RUNNER_IMAGE:-interstorm-agent-runner:e2e}
AGENT_SERVER_IMAGE=${AGENT_SERVER_IMAGE:-interstorm-agent-server-goose:e2e}

# The values deploy/docker-compose.e2e.yml gives its own services.
VALKEY_URL=${VALKEY_URL:-redis://valkey:6379/0}
DATABASE_URL=${DATABASE_URL:-postgres://interstorm:e2e-postgres-password@postgres:5432/interstorm}
INTERNAL_API_KEY=${INTERNAL_API_KEY:-e2e-internal-api-key}
ENCRYPTION_KEY=${ENCRYPTION_KEY:-3b4a93a4f2ffa732a5f7cf44b9a37050e49f5f9c3f105c3995432b9dd49e28ac}

echo "== runner: $RUNNER_NAME ($RUNNER_IMAGE)"
# Two runners would split the queue between them, so the compose one steps
# aside for the duration of the run (docker compose up brings it back).
docker stop interstorm-e2e-agent-runner-1 >/dev/null 2>&1 || true
docker rm -f "$RUNNER_NAME" >/dev/null 2>&1 || true

mounts=(-v /var/run/docker.sock:/var/run/docker.sock)
if [[ -n ${INTERSTORM_MCP_DEV_SOURCE_DIR:-} ]]; then
	mounts+=(-v "$INTERSTORM_MCP_DEV_SOURCE_DIR:/mcp-src:ro")
	export INTERSTORM_MCP_DEV_SOURCE_DIR=/mcp-src
fi

docker run -d --name "$RUNNER_NAME" --network "$NETWORK" \
	-e VALKEY_URL="$VALKEY_URL" \
	-e DATABASE_URL="$DATABASE_URL" \
	-e INTERNAL_API_KEY="$INTERNAL_API_KEY" \
	-e ENCRYPTION_KEY="$ENCRYPTION_KEY" \
	-e INTERSTORM_API_URL=http://api:8080 \
	-e INTERSTORM_GATEWAY_URL=http://gateway:8080 \
	-e INTERSTORM_MCP_DEV_SOURCE_DIR="${INTERSTORM_MCP_DEV_SOURCE_DIR:-}" \
	-e DOCKER_SOCKET=/var/run/docker.sock \
	-e AGENT_SERVER_IMAGE="$AGENT_SERVER_IMAGE" \
	-e WORKER_CONCURRENCY=50 \
	-e CHAT_SANDBOX_IDLE_TIMEOUT_MINUTES=3 \
	-e AGENT_RUNNER_ALLOWED_AGENT_IDS='*' \
	-e LOG_LEVEL=info \
	"${mounts[@]}" \
	"$RUNNER_IMAGE" >/dev/null
sleep 8

echo "== stand"
python3 scripts/perf/load-setup.py --base "$BASE_URL" --out "$STAND"

project=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["project"])' "$STAND")
agents=$(python3 -c 'import json,sys;print(",".join(json.load(open(sys.argv[1]))["agents"]))' "$STAND")

echo "== load: $CONVERSATIONS conversations x $TURNS turns"
go run scripts/perf/chat-load.go \
	-base "$BASE_URL" -user admin -pass "${INTERSTORM_PASSWORD:-e2e-admin-password}" \
	-project "$project" -agent "$agents" \
	-conversations "$CONVERSATIONS" -turns "$TURNS" -out "$OUT"