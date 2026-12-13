#!/usr/bin/env bash
# Boots the dedicated E2E docker stack (deploy/docker-compose.e2e.yml).
#
# Two things are built before the stack comes up:
# - the agent-server sandbox image (interstorm-agent-server-goose:e2e), which
#   docker-compose.e2e.yml does not build itself — see the AGENT_SERVER_IMAGE
#   comment in that file;
# - apps/mcp, which the compose file mounts into agent-runner as
#   INTERSTORM_MCP_DEV_SOURCE_DIR, so a chat turn runs this checkout's MCP tools
#   instead of the npm package pinned into the image (build/ is gitignored).
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
COMPOSE_FILE="$ROOT_DIR/deploy/docker-compose.e2e.yml"

echo "==> Building interstorm-agent-server-goose:e2e"
docker build \
  -f "$ROOT_DIR/services/agent-server/Dockerfile" \
  -t interstorm-agent-server-goose:e2e \
  "$ROOT_DIR/services/agent-server"

echo "==> Building apps/mcp"
# bun is what the lockfile is for; hosts without it fall back to npm.
if command -v bun >/dev/null 2>&1; then
  (cd "$ROOT_DIR/apps/mcp" && bun install --frozen-lockfile && bun run build)
else
  (cd "$ROOT_DIR/apps/mcp" && npm install --no-audit --no-fund && npm run build)
fi

echo "==> Starting E2E stack"
docker compose -f "$COMPOSE_FILE" up -d --build --wait

echo "==> Stack is up. Base URL: http://localhost"
