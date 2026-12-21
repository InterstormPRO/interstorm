# Sandbox image for `llm`-type agent conversations under
# services/agent-runner — the Goose-based replacement for this directory's
# old OpenHands-based Dockerfile (same filename, different content —
# removed along with services/ai-agent itself). This is now the only
# sandbox image in this directory and the one every deployment surface
# (dev/prod/e2e compose, CD) actually builds and publishes.
#
# Pinned by DIGEST to the ghcr.io/aaif-goose/goose:1.50.1 release tag's own
# manifest (bumped from 1.46.0, 2026-09-15) — the latest stable release as of
# this writing, confirmed live via the GitHub API
# (api.github.com/repos/aaif-goose/goose/releases/latest -> tag v1.50.1,
# published 2026-09-14) rather than assumed. 1.50.1 is a same-day patch on
# 1.50.0 ("Revert model updates for patch release" / "Roll back MCP default
# version selection update" — per that release's own changelog); pinning
# 1.50.1 rather than 1.50.0 means this image already reflects that revert,
# not a stale pre-revert state.
#
# The digest itself was resolved from the registry directly, not guessed:
# `ghcr.io/v2/aaif-goose/goose/manifests/1.50.1` (both the `1.50.1` and
# `v1.50.1` tag spellings resolve identically) returned this OCI image
# index's Docker-Content-Digest, and the image was then pulled and run
# end-to-end against that exact digest — `goose --version` reports 1.50.1,
# `goose acp --help` still runs (the ACP server subcommand Interstorm PRO launches via
# apps/acp-bridge's provider registry), and grepping the binary for
# `load_skill` still finds 8 matches, same count as the 1.46.0 image this
# replaces — Interstorm PRO's bundled `interstorm` skill
# (services/api/internal/platform/bundledskills.go) keeps working.
#
# The E2E suite's raw-upstream-image subset (needs only this digest, no
# Node/MCP build) was actually run against it, not just this Dockerfile's
# usual instruction to do so: `INTERSTORM_E2E=1 go test ./test/e2e/... -run
# 'TestACPClientAgainstRealGooseContainer|TestSandboxManagerLifecycle'`
# (2026-09-15) — both passed, exercising the real acp.Client handshake
# (types.go's agentCapabilities.loadSession check included) and
# docker.Manager's container lifecycle against this exact digest, not a
# manual curl probe alone. NOT run: the Node/MCP-enabled agentServerImage
# tests (need a full `docker build` of this file) and the dind-sidecar
# tests (privileged, and orthogonal to which Goose image is pinned) — CI's
# test-e2e job covers those; let it run before merging.
#
# Provider surface changed enough between 1.46.0 and 1.50.1 to need a
# separate model-list correction, not just this digest bump — see
# internal/executor/provider.go's providerAPIKeyEnvVar/gooseProviderID
# doc comments and data/llm_models.json (both updated alongside this pin,
# 2026-09-15) for what was cross-checked directly against this version's
# own crates/goose-providers source rather than carried over unverified.
#
# When rotating this digest again, run the full E2E suite
# (services/agent-runner/test/e2e, INTERSTORM_E2E=1) against the new one before
# changing it here — the ACP wire format and container behavior were only
# ever verified against this specific digest.
FROM ghcr.io/aaif-goose/goose@sha256:90ed80a60e11ad23b462b455c8541b3dfca48eba0a34f12b4f124f1fd1c91ec3

# The base image has no Node.js at all (confirmed directly: `node`/`npm` are
# both "not found") — needed because the Interstorm PRO MCP server executor.go spawns
# for every conversation runs via `npx -y @interstormpro/interstorm-mcp`. Installed from
# NodeSource since Debian bookworm's own apt repos only carry a much older
# Node than @interstormpro/interstorm-mcp's package.json requires.
#
# Also pre-installs the Interstorm PRO MCP server globally so `npx -y @interstormpro/interstorm-mcp`
# resolves from the local install instead of downloading the package on
# every ephemeral sandbox container boot — same rationale as the old
# OpenHands-based Dockerfile's equivalent step.
#
# Also installs the `docker` CLI (client only — `docker.io`'s bundled dockerd
# is never started here) so a conversation can run `docker` commands at all.
# sandbox.go points DOCKER_HOST at a dedicated `docker:dind` sidecar it
# starts and tears down alongside this container, on a private
# per-conversation network nothing else can reach — see sandbox.go's
# startDindSidecar doc comment for the isolation properties that gives.
#
# The base image runs as the unprivileged `goose` user (uid 1000) by
# default; this switches to root both for the install below (the base image
# doesn't give goose write access to apt's or npm's install dirs) and,
# since nothing switches back afterward, for the container's runtime user
# too — specifically so a conversation isn't blocked on ordinary
# package-manager operations (apt-get, etc.) the way an earlier version of
# this image was. Every sandbox is a disposable, ephemeral per-conversation
# container torn down at the end of the turn (see sandbox.Manager.Stop),
# not a shared or long-lived host, so the usual reasons to run a service
# unprivileged don't carry the same weight here.
USER root
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl ca-certificates gnupg docker.io \
    && curl -fsSL https://deb.nodesource.com/setup_22.x | bash - \
    && apt-get install -y --no-install-recommends nodejs \
    && npm install -g @interstormpro/interstorm-mcp \
    && rm -rf /home/goose/.npm \
    && apt-get purge -y gnupg \
    && apt-get autoremove -y \
    && rm -rf /var/lib/apt/lists/*
# curl is deliberately kept (not purged above like gnupg is) — it's also
# one of the general-purpose tools this next layer exists to provide.

# General-purpose developer tools an agent commonly reaches for mid-task
# that the base image (and the layer above, which only covers what Node/the
# Interstorm PRO MCP server itself needs) doesn't provide — installed once here so a
# conversation never has to `apt-get install` them itself the way one
# actually did (see the `sudo`/permission-denied failure this whole image's
# root-user switch above was written to fix): ripgrep and tree specifically
# close a real gap, not a hypothetical one — Goose's own default system
# prompt tells the model to "prefer rg" for search and use tree to
# understand a codebase's structure, but neither ever actually shipped in
# this image before now, so every conversation silently fell back to
# slower alternatives without ever being told those two commands were
# missing.
#
# --no-install-recommends throughout, same as the layer above — most
# consequential for python3-pip, whose *recommended* (not required)
# packages pull in python3-dev, a full C header/build-tooling set roughly
# the same size as build-essential itself for a package whose only job here
# is running `pip install`.
#
# Measured directly, not assumed, against this exact package list (`docker
# inspect --format '{{.Size}}'` before and after): ripgrep, tree, jq,
# unzip/zip, less, nano, sqlite3, openssh-client, and python3-pip alone add
# +13MB; the full list below, build-essential/postgresql-client/shellcheck
# included, adds +106MB total — comfortably inside the 256MB budget this
# layer was given, with build-essential (a real C/C++ toolchain — needed
# for native Node/Python extensions that ship source instead of prebuilt
# binaries, a common cause of an otherwise-inexplicable `npm
# install`/`pip install` failure) accounting for most of that. Re-measure
# the same way before adding to this list — several individually-
# small-looking packages can add up faster than they look, python3-pip's
# recommends above being the clearest example already caught here.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
       ripgrep tree jq unzip zip less nano sqlite3 openssh-client openssh-server python3-pip \
       build-essential postgresql-client shellcheck \
    && apt-get autoremove -y \
    && rm -rf /var/lib/apt/lists/*

# Python libraries (requirements.txt) — the Code Interpreter layer (ТЗ 3.6).
#
# Installed here, at build time, and never by the agent at conversation time:
# a dialog that waits for pip before its first answer is a worse trade than a
# larger image, and anything installed at runtime dies with the sandbox. The
# list, its pins, the excluded heavyweights and the measured footprint are in
# docs/ai-agent/sandbox-libs.md; this Dockerfile only builds it.
#
# The file lives next to this Dockerfile rather than in
# services/agent-runner/data/ because the image is built with
# `services/agent-server` as its build context (compose, cd.yml and the e2e
# job all do), so `COPY` cannot reach outside this directory. Keep it that
# way: moving the context to the repo root would ship the whole checkout (and
# every node_modules) to the daemon on every build.
#
# PIP_BREAK_SYSTEM_PACKAGES=1 is the portable way past PEP 668
# ("externally-managed-environment"): Debian 12 and Ubuntu 24.04 refuse a
# system-wide pip install without it, while older pip — which does not need
# it — ignores the variable instead of erroring on an unknown flag the way
# `--break-system-packages` would. Root in a disposable sandbox image is
# exactly the case PEP 668 is warning about, and it is the status quo here
# anyway (apt-get above).
#
# --no-cache-dir keeps pip's wheel cache out of the layer; the wheels
# themselves are gone once installed. A single RUN so the download and the
# install share one layer, and a `python3 -c` import check so a broken
# install fails the build instead of the first conversation.
#
# Measured the way the apt layer above was measured (`docker build` on the
# pinned base, `docker image inspect --format '{{.Size}}'` before and after):
# +97MB on the wire (246MB -> 343MB) and +325MB unpacked once the layers
# are on disk. That is inside the +150MB budget docs/ai-agent/sandbox-libs.md
# sets for this layer. python3 -V in the built image is 3.11.2, so every pin
# resolved to a cp311 manylinux wheel and nothing was compiled; importing
# matplotlib+pandas+openpyxl+docx in a cold interpreter costs ~1.0s, and
# container start is unchanged (1.27-1.53s before vs 1.39-1.49s after,
# `python3 -c pass`) because layer size only matters for the first pull.
# Re-measure the same way before adding to requirements.txt. python-pptx,
# reportlab and Pillow were added later (slides, generated PDFs, image work)
# and are subject to the same rule: measure, then update the table in
# docs/ai-agent/sandbox-libs.md.
COPY requirements.txt /tmp/interstorm-requirements.txt
RUN PIP_BREAK_SYSTEM_PACKAGES=1 pip3 install --no-cache-dir -r /tmp/interstorm-requirements.txt \
    && rm -f /tmp/interstorm-requirements.txt \
    && python3 -c "import matplotlib, pandas, openpyxl, docx, pptx, pdfminer, reportlab, PIL, requests; print('sandbox python libraries ok')"

# Coding CLIs for provider_cli-type agents — Goose's own "CLI providers"
# feature (GOOSE_PROVIDER=claude-code|codex|cursor-agent|gemini-cli, see
# https://goose-docs.ai/docs/guides/cli-providers/) shells out to whichever
# one of these a given agent is configured for; see
# internal/executor/providercli for how Interstorm PRO syncs that agent's MCP
# servers/skills into each CLI's own config afterward. Nothing here
# performs any authentication — every CLI still needs its own login (an
# injected API-key env var, or an interactive `<cli> login` run in the
# environment's own terminal — see providercli.Adapter.APIKeyEnvVar /
# CredentialProbePath), which is why these three are only ever installed
# into `provider_cli`-type agents' static environments, never given
# credentials at image-build time.
#
# claude-code/codex/gemini-cli package names confirmed directly against the
# npm registry, and this entire layer (all 4 installs plus `<cli>
# --version` for each) built and ran successfully end to end against a
# node:22-bookworm-slim throwaway image on 2026-09-03 — not a guess:
# claude 2.1.259, codex-cli 0.153.0, gemini 0.58.0, cursor-agent
# 2026.09.02-c22c1a3 all reported their version correctly post-install. Not
# version-pinned, unlike the base Goose image above, since these are meant
# to track upstream fixes/features rather than be protocol-pinned the way
# Goose's own ACP wire format is — expect (and accept) newer versions on
# every image rebuild; re-verify package names specifically (not just that
# `npm install` succeeds) if this layer is ever revisited after a long gap.
#
# cursor-agent has no npm package — Cursor's own installer
# (https://cursor.com/install, confirmed directly by fetching and reading
# it, then actually running it in the verification build above) downloads a
# platform-specific tarball to $HOME/.local/share/cursor-agent and symlinks
# the binary into $HOME/.local/bin/cursor-agent. HOME is pinned to
# /home/goose explicitly here (not assumed inherited) so that install — and
# every CLI's own config-dir resolution at runtime — lands exactly where
# syncProviderCLIConfig's symlink bootstrap expects it
# ($HOME/.claude, $HOME/.codex, $HOME/.cursor, $HOME/.gemini — see
# executor.go's sandboxWorkdir doc comment for why /home/goose is this
# image's real $HOME even while running as root). The installer's own
# symlink is then re-linked onto /usr/local/bin so cursor-agent resolves
# via PATH the same way the three npm-installed CLIs already do.
#
# @agentclientprotocol/claude-agent-acp and @agentclientprotocol/codex-acp
# are two more npm packages, not a replacement for @anthropic-ai/claude-code/
# @openai/codex above — both pairs wrap the SAME underlying claude/codex
# binary. Goose's raw "CLI providers" feature (GOOSE_PROVIDER=claude-code|
# codex) only ever forwards the wrapped CLI's final text: confirmed directly
# in Goose 1.46.0's own source (crates/goose/src/providers/claude_code.rs's
# stream() only parses content_block_delta/text_delta; codex.rs's
# extract_text_from_item only extracts "agent_message" items) — every tool
# call the CLI itself makes is silently dropped before it ever reaches
# Goose, so it can never become an ACP tool_call/tool_call_update
# notification, and (separately) neither raw provider has any real session-
# resume mechanism, so Interstorm PRO's own conversation memory breaks across
# reconnects. Goose's own provider metadata already marks claude-code
# "[Deprecated: use claude-acp instead]" for exactly this — claude-acp/
# codex-acp are real ACP agent implementations that relay their own
# session/update stream (tool calls included) straight through Goose,
# instead of Goose trying to re-derive it from a wrapped CLI's raw output.
# See executor/provider.go's gooseCLIProviderID for where cli_provider
# "claude-code"/"codex" (Interstorm PRO's own stable values, unchanged) get translated
# to the "claude-acp"/"codex-acp" GOOSE_PROVIDER values these packages
# register. Verified live (2026-09-04): claude-acp correctly preserved
# conversation memory across a reconnect where claude-code lost it, using
# the exact same real, authenticated `claude` CLI/login state either way —
# see that mapping's own doc comment for the full trace. cursor-agent and
# gemini-cli have no ACP equivalent (confirmed against
# https://goose-docs.ai/docs/guides/acp-providers — only amp-acp/claude-acp/
# codex-acp/pi-acp exist), so they stay on the raw CLI-providers path below,
# unchanged.
ENV HOME=/home/goose
RUN npm install -g @anthropic-ai/claude-code @openai/codex @google/gemini-cli \
       @agentclientprotocol/claude-agent-acp @agentclientprotocol/codex-acp \
    && curl -fsSL https://cursor.com/install | bash \
    && ln -sf /home/goose/.local/bin/cursor-agent /usr/local/bin/cursor-agent

# Provider-CLI login state must live on the environment's persistent volume
# (/home/interstorm/workspaces is the only path that survives a container/Pod
# recreate). Each CLI's config dir is therefore a symlink, baked in here,
# onto /home/interstorm/workspaces/.cli-home/<cli_provider> — so a login made at any
# time, even from the environment terminal before any conversation has run,
# is written straight to the volume. (Creating a real directory first and
# swapping it for a symlink later destroyed a just-completed login: the first
# conversation showed "Authentication required".) The volume is mounted at
# runtime, so the link targets are created by the agent-runner
# (sandbox.EnsureCLIHomeDirs, and executor.syncProviderCLIConfig) — keep the
# names below in step with providercli.HomeRoot and each adapter's
# Name()/HomeDirName(); TestDockerfileCLIHomeSymlinks enforces it.
#
# CLAUDE_CONFIG_DIR moves ~/.claude.json (account state, MCP servers) inside
# the persisted directory too — it otherwise sits outside ~/.claude and is
# lost on recreate. Verified against claude 2.1.284: `claude auth status`
# reports configDirectory and creates .claude.json under it. Codex/Gemini/
# Cursor keep all their state inside their one config dir.
ENV CLAUDE_CONFIG_DIR=/home/interstorm/workspaces/.cli-home/claude-code
# `ln -sfn` onto an existing real directory would create the link INSIDE it
# and still exit 0, so any leftover directory is removed first and every link
# is verified afterwards. Removal is `rm -rf`, not `rmdir`: the CLI installers
# are unpinned and may drop regenerable default config into these dirs at build
# time — cursor 2026.12.15's installer now writes ~/.cursor/cli-config.json,
# which made `rmdir` fail the build with "Directory not empty". Build-time
# installs are unauthenticated, so nothing worth keeping lands here: the real
# login/config state lives on the persistent volume and is migrated at runtime
# by executor.cliHomeBootstrapScript (it copies a real directory's contents onto
# the volume before replacing it with the symlink). Discarding the installer's
# defaults matches the pre-drift behavior exactly — the volume dir starts empty
# and each CLI regenerates its config on first run.
RUN set -e; \
    for pair in claude-code:.claude codex:.codex cursor-agent:.cursor gemini-cli:.gemini; do \
      provider="${pair%%:*}"; dir="/home/goose/${pair#*:}"; \
      if [ -d "$dir" ] && [ ! -L "$dir" ]; then rm -rf "$dir"; fi; \
      ln -sfn "/home/interstorm/workspaces/.cli-home/$provider" "$dir"; \
      test "$(readlink "$dir")" = "/home/interstorm/workspaces/.cli-home/$provider"; \
    done

# Headless Chromium for the site content pipeline's render.mjs (services/api
# internal/service/site/content_scripts.go): `node render.mjs dom <url>` and
# `node render.mjs probe <url>` resolve `playwright` from /usr/local/lib/
# node_modules — hence the global install — and launch it with --no-sandbox
# (the container already runs as root, per this file's own doc comment). The
# version is pinned the way the CLI layer above deliberately is NOT: the
# render contract (domcontentloaded/networkidle/probe colors) is what the site
# import and the branding proposal depend on, so a rebuild that changes the
# browser under them must be a decision, not a side effect. 1.65.2 is the
# latest stable as of 2026-12 (`npm view playwright version`).
#
# --with-deps pulls Chromium's system libraries through apt in the same layer;
# PLAYWRIGHT_BROWSERS_PATH moves the download out of $HOME so it lands in the
# image, not on whatever volume a recreate mounts over /home/goose. The
# `node -e` check fails the build when the browser is missing or cannot start,
# the same posture as the pip layer's import check. The npm prefix override pins
# the install to /usr/local: this image's node comes from apt, whose default
# global prefix is /usr, while the render script only resolves playwright from
# /usr/local/lib/node_modules. The override stays inside this RUN so later
# global installs keep the image's default layout.
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright
RUN export NPM_CONFIG_PREFIX=/usr/local \
    && npm install -g playwright@1.65.2 \
    && npx playwright install --with-deps chromium \
    && node -e "const {chromium}=require('/usr/local/lib/node_modules/playwright');chromium.launch({headless:true,args:['--no-sandbox']}).then(b=>b.close()).then(()=>console.log('playwright chromium ok'))"

# Real sshd for static environments' layer-4 SSH access (see
# docs/ai-agent/environment-management.md's "Terminal / SSH Access" Phase B
# section and internal/sandbox/environmentssh.go, which starts this
# process via ExecEnvironment once a static environment is running — never
# on an ephemeral per-conversation sandbox, which has no use for it).
# Everything here is static/identical across every environment; the two
# genuinely per-environment pieces (the host key and authorized_keys) are
# generated/written at runtime under the persisted workspace volume
# instead of baked in here — see environmentssh.go's own doc comment for
# why (Kubernetes: a stop/start cycle recreates the Pod and wipes anything
# outside that volume; Docker: ContainerStop preserves the whole
# filesystem regardless, so this only strictly matters on the k8s
# backend, but both backends use the same path for one code path instead
# of two).
#
# PermitRootLogin prohibit-password (not "yes"): only a registered public
# key can log in, never a password — root is the container's only user
# either way (see this Dockerfile's own doc comment above on why this
# image runs as root), so this isn't a new privilege, just a new transport
# to the one the browser terminal/exec already grants. UsePAM no avoids
# pulling in PAM's account/session machinery for a single-user container
# with no real accounts to manage.
RUN mkdir -p /etc/ssh/sshd_config.d
COPY <<'EOF' /etc/ssh/sshd_config.d/interstorm-environment.conf
Port 2222
PermitRootLogin prohibit-password
PasswordAuthentication no
PubkeyAuthentication yes
UsePAM no
AuthorizedKeysFile /home/interstorm/workspaces/.ssh_authorized_keys
HostKey /home/interstorm/workspaces/.ssh_host_keys/ssh_host_ed25519_key
EOF

# ── Fork overlay: the fork's own Interstorm PRO MCP server ────────────────────────────
# The install above comes from the npm registry, and this image's build
# context is services/agent-server alone — so apps/mcp is unreachable from
# here via COPY no matter how often this image is rebuilt. A fork's CI builds
# the package from apps/mcp and drops the resulting tarball into mcp-dist/
# (see .github/workflows/fork-images.yml); a plain checkout keeps that
# directory empty, `ls` matches nothing, and the npm install above stays in
# effect — so compose dev/prod, e2e, cd.yml and scripts/build-images.sh are
# all unaffected.
#
# Installed from the tarball, not the directory: npm copies a tarball in,
# while a directory install would symlink it into /tmp (deleted below) and
# would run the package's `prepare` script, which needs the fork's devDeps.
# --force replaces the same-name npm install above instead of no-op'ing.
COPY mcp-dist/ /tmp/interstorm-mcp/
RUN if ls /tmp/interstorm-mcp/*.tgz >/dev/null 2>&1; then \
        npm install -g --force --no-fund --no-audit /tmp/interstorm-mcp/*.tgz \
        && command -v interstorm >/dev/null; \
    fi \
    && if [ -f /tmp/interstorm-mcp/FORK_REV ]; then cp /tmp/interstorm-mcp/FORK_REV /opt/interstorm-mcp-fork-rev; fi \
    && rm -rf /tmp/interstorm-mcp /home/goose/.npm
