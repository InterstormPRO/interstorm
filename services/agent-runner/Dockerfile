# syntax=docker/dockerfile:1

# ── Build stage ──────────────────────────────────────────────────────────────
# --platform=$BUILDPLATFORM: see services/api/Dockerfile's identical comment —
# cross-compiles via GOOS/GOARCH instead of running the Go compiler under
# QEMU emulation for a non-native TARGETPLATFORM.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
ARG GOMAXPROCS=1
ARG GOMEMLIMIT=768MiB
ARG GOBUILD_P=1
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOMAXPROCS=$GOMAXPROCS GOMEMLIMIT=$GOMEMLIMIT \
	go build -p=$GOBUILD_P -ldflags="-s -w" -o agent-runner ./cmd/agent-runner

# ── Runtime stage ─────────────────────────────────────────────────────────────
FROM alpine:3.21

# nodejs/npm + @interstormpro/interstorm-mcp: a chat-type turn (internal/chatloop)
# spawns the Interstorm PRO MCP server as a plain local subprocess, resolving the
# `interstorm` bin off PATH (chatloop.interstormMCPBinName) — it has no sandbox
# container to run it in, unlike an llm/provider_cli turn. Without this the
# agent still answers, but with no Interstorm PRO tools at all, which is exactly what
# a chat agent exists to use.
RUN apk add --no-cache ca-certificates tzdata nodejs npm \
	&& npm install -g --no-fund --no-audit @interstormpro/interstorm-mcp \
	&& npm cache clean --force

WORKDIR /app
COPY --from=builder /build/agent-runner .
# data/llm_models.json — served at GET /llm/models (internal/acpbridge.Server,
# LLMModelsPath default "./data/llm_models.json", relative to this WORKDIR).
# Missed on the first pass of this Dockerfile: only the binary was copied,
# so /llm/models would have 404'd in any real deployment. Caught wiring up
# the dev compose entry, not by any test — this directory has no other
# reason to be exercised by anything that runs in CI.
COPY --from=builder /build/data ./data

# ── Fork overlay: the fork's own Interstorm PRO MCP server ──────────────────────────────
# Same reason as services/agent-server/Dockerfile's identical block: this
# image's npm install above comes from the registry, and mcp-dist/ is the only
# way a fork's apps/mcp source can reach this build context. Empty in a plain
# checkout (a .gitkeep-only directory), populated by
# .github/workflows/fork-images.yml before the build — so every other build
# path keeps the npm-installed server untouched.
COPY mcp-dist/ /tmp/interstorm-mcp/
RUN if ls /tmp/interstorm-mcp/*.tgz >/dev/null 2>&1; then \
        npm install -g --force --no-fund --no-audit /tmp/interstorm-mcp/*.tgz \
        && command -v interstorm >/dev/null; \
    fi \
    && if [ -f /tmp/interstorm-mcp/FORK_REV ]; then cp /tmp/interstorm-mcp/FORK_REV /opt/interstorm-mcp-fork-rev; fi \
    && rm -rf /tmp/interstorm-mcp \
    && npm cache clean --force

# Runs as root, unlike services/api's runtime image — this process needs
# read/write access to the mounted Docker socket (/var/run/docker.sock) to
# spawn/stop sandbox containers, and there's no non-root group-membership
# dance that reliably grants that across host Docker configurations. Same
# choice services/ai-agent's own (now-removed) Dockerfile already made for
# the identical need.
CMD ["./agent-runner"]
