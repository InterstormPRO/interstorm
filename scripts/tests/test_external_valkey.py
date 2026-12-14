"""Exercise real install/upgrade scripts and Compose parsing without a daemon.

Run from any directory: python3 scripts/tests/test_external_valkey.py
Docker Compose v2 is required. Container operations and release downloads are
stubbed; config parsing uses the real Compose CLI and this checkout's assets.
"""

import json
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
EXTERNAL_URL = "rediss://ci:literal$PASSWORD%23suffix@cache.example.test:6380/2"

DOCKER_STUB = r"""#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$DOCKER_CALLS"
case "$1" in
  info|pull|rmi) exit 0 ;;
  # `docker image inspect` / `docker manifest inspect` are how install.sh and
  # upgrade.sh decide whether the document worker's image exists here.
  image|manifest)
    if [[ "${DOCKER_IMAGE_EXISTS:-0}" == "1" ]]; then exit 0; fi
    exit 1
    ;;
  compose)
    shift
    [[ "${1:-}" != "--env-file" ]] || shift 2
    case "$1" in
      version|pull) exit 0 ;;
      ps) printf '%s\n' web postgres valkey ;;
      images) exit 0 ;;
      up)
        "$REAL_DOCKER" compose --env-file .env config --format json > "$COMPOSE_CONFIG"
        ;;
      exec)
        shift
        [[ "${1:-}" != "-T" ]] || shift
        case "${*: -1}" in
          *pg_roles*) printf '2\n' ;;
          SELECT*) printf '0.8.0\n' ;;
        esac
        ;;
      run) exit 0 ;;
      *) echo "unexpected compose operation: $1" >&2; exit 1 ;;
    esac
    ;;
  *) echo "unexpected docker operation: $1" >&2; exit 1 ;;
esac
"""

SOURCE_DOCKER_STUB = r"""#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  info|pull|rmi) exit 0 ;;
  image|manifest)
    if [[ "${DOCKER_IMAGE_EXISTS:-0}" == "1" ]]; then exit 0; fi
    exit 1
    ;;
  compose)
    shift
    [[ "${1:-}" != "--env-file" ]] || shift 2
    case "$1" in
      version|pull|up) exit 0 ;;
      ps) printf '%s\n' web postgres valkey ;;
      images) exit 0 ;;
      exec)
        shift
        [[ "${1:-}" != "-T" ]] || shift
        case "${*: -1}" in
          *pg_roles*) printf '2\n' ;;
          SELECT*) printf '0.8.0\n' ;;
        esac
        ;;
      run) exit 0 ;;
      *) echo "unexpected compose operation: $1" >&2; exit 1 ;;
    esac
    ;;
  *) echo "unexpected docker operation: $1" >&2; exit 1 ;;
esac
"""

CURL_STUB = r"""#!/usr/bin/env bash
set -euo pipefail
url=""; dest=""
while (($#)); do
  case "$1" in
    -o) dest="$2"; shift 2 ;;
    --retry) shift 2 ;;
    https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
printf '%s\n' "$url" >> "$CURL_CALLS"
case "$url" in
  */docker-compose.yml|*/deploy/docker-compose.prod.yml) cp "$INTERSTORM_SOURCE/deploy/docker-compose.prod.yml" "$dest" ;;
  */Caddyfile) cp "$INTERSTORM_SOURCE/deploy/caddy/Caddyfile" "$dest" ;;
  */livekit.yaml|*/deploy/livekit/livekit.yaml) cp "$INTERSTORM_SOURCE/deploy/livekit/livekit.yaml" "$dest" ;;
  */init-kb-db.sh|*/deploy/kb/init-kb-db.sh) cp "$INTERSTORM_SOURCE/deploy/kb/init-kb-db.sh" "$dest" ;;
  *) echo "unexpected download" >&2; exit 1 ;;
esac
"""


class ExternalValkeyTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.real_docker = shutil.which("docker")
        if not cls.real_docker:
            raise RuntimeError("Docker Compose v2 is required (no daemon needed)")
        subprocess.run(
            [cls.real_docker, "compose", "version"],
            check=True,
            capture_output=True,
            text=True,
        )

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="interstorm-valkey-")
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)
        self.install_dir = self.work / "install"
        (self.install_dir / "caddy").mkdir(parents=True)
        shutil.copy(
            ROOT / "deploy/docker-compose.prod.yml",
            self.install_dir / "docker-compose.yml",
        )
        shutil.copy(
            ROOT / "deploy/caddy/Caddyfile", self.install_dir / "caddy/Caddyfile"
        )
        self.bin_dir = self.work / "bin"
        self.bin_dir.mkdir()
        for name, source in (("docker", DOCKER_STUB), ("curl", CURL_STUB)):
            script = self.bin_dir / name
            script.write_text(source)
            script.chmod(0o755)
        self.calls = self.work / "docker-calls.log"
        self.config = self.work / "compose.json"
        self.env = {
            "PATH": f"{self.bin_dir}:{os.environ['PATH']}",
            "INTERSTORM_SOURCE": str(ROOT),
            "REAL_DOCKER": self.real_docker,
            "DOCKER_CALLS": str(self.calls),
            "COMPOSE_CONFIG": str(self.config),
            "CURL_CALLS": str(self.work / "curl-calls.log"),
            "INTERSTORM_DIR": str(self.install_dir),
            "INTERSTORM_YES": "1",
            "INTERSTORM_START": "yes",
            "INTERSTORM_AGENT_RUNNER": "no",
            "INTERSTORM_PRUNE_IMAGES": "no",
            "ADMIN_PASSWORD": "fixture-password",
            "ENCRYPTION_KEY": "0" * 64,
        }
        # Preserve runtime configuration for the real CLI, but no deployment
        # settings from the developer's environment may steer these fixtures.
        for key in ("HOME", "DOCKER_CONFIG", "TMPDIR"):
            if key in os.environ:
                self.env[key] = os.environ[key]

    def run_script(self, name, **overrides):
        self.calls.write_text("")
        result = subprocess.run(
            ["bash", str(ROOT / "scripts" / name)],
            env={**self.env, **overrides},
            capture_output=True,
            text=True,
            timeout=30,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return result.stdout + result.stderr

    def assert_config(self, url, external):
        services = json.loads(self.config.read_text())["services"]
        persisted = json.loads(
            subprocess.run(
                [
                    self.real_docker,
                    "compose",
                    "--env-file",
                    ".env",
                    "config",
                    "--format",
                    "json",
                ],
                cwd=self.install_dir,
                env=self.env,
                check=True,
                capture_output=True,
                text=True,
                timeout=30,
            ).stdout
        )["services"]
        password = next(
            line.split("=", 1)[1]
            for line in (self.install_dir / ".env").read_text().splitlines()
            if line.startswith("VALKEY_PASSWORD=")
        )
        actual = url if external else f"redis://:{password}@valkey:6379/0"
        for service, key in (
            ("api", "REDIS_URL"),
            ("realtime", "REDIS_URL"),
            ("agent-runner", "VALKEY_URL"),
        ):
            # `compose config` escapes dollars so its output can itself be
            # used as a Compose file. Decode that representation once.
            self.assertEqual(
                services[service]["environment"][key].replace("$$", "$"), actual
            )
            self.assertEqual(
                persisted[service]["environment"][key].replace("$$", "$"), actual
            )
            self.assertFalse(services[service]["depends_on"]["valkey"]["required"])
        up = next(
            line
            for line in self.calls.read_text().splitlines()
            if line.startswith("compose ") and " up " in line
        )
        self.assertEqual("--scale valkey=0" in up, external, up)

    def test_bundled_default_still_uses_valkey(self):
        self.run_script("install.sh")
        self.assert_config("", external=False)

    def test_external_urls_are_preserved_and_not_printed(self):
        for url in (
            "redis://cache.example.test:6379/1",
            EXTERNAL_URL,
            "redis://ci:p'a%23ss@cache.example.test:6379/0",
        ):
            with self.subTest(url=url):
                env_file = self.install_dir / ".env"
                if env_file.exists():
                    env_file.unlink()
                output = self.run_script("install.sh", REDIS_URL=url)
                self.assertNotIn(url, output)
                self.assert_config(url, external=True)

    def test_no_start_command_includes_valkey_scaling(self):
        output = self.run_script("install.sh", REDIS_URL=EXTERNAL_URL, INTERSTORM_START="no")
        self.assertIn("--scale valkey=0", output)
        self.assertNotIn(EXTERNAL_URL, output)
        self.assertNotIn(" up ", self.calls.read_text())

    def test_invalid_url_is_rejected_without_printing_it(self):
        for url in (
            "https://ci:private@cache.example.test",
            "redis://",
            "redis://bad\nOTHER=value",
        ):
            with self.subTest(url=url):
                result = subprocess.run(
                    ["bash", str(ROOT / "scripts/install.sh")],
                    env={**self.env, "REDIS_URL": url},
                    capture_output=True,
                    text=True,
                    timeout=30,
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("External Redis/Valkey requires", result.stderr)
                if "@" in url or "\n" in url:
                    self.assertNotIn(url, result.stdout + result.stderr)
                self.assertFalse((self.install_dir / ".env").exists())
                self.assertNotIn(" up ", self.calls.read_text())

    def test_kept_env_controls_startup_and_ignores_new_url(self):
        self.run_script("install.sh", REDIS_URL=EXTERNAL_URL)
        before = (self.install_dir / ".env").read_text()
        self.run_script("install.sh", REDIS_URL="redis://other.example.test:6379/0")
        self.assertEqual((self.install_dir / ".env").read_text(), before)
        self.assert_config(EXTERNAL_URL, external=True)

    def test_kept_bundled_env_does_not_scale_valkey_down(self):
        self.run_script("install.sh")
        self.run_script("install.sh", REDIS_URL=EXTERNAL_URL)
        self.assert_config("", external=False)

    def test_upgrade_keeps_external_url_and_scaling_on_repeat_runs(self):
        self.run_script("install.sh", REDIS_URL=EXTERNAL_URL)
        for _ in range(2):
            output = self.run_script("upgrade.sh")
            self.assertNotIn(EXTERNAL_URL, output)
            self.assert_config(EXTERNAL_URL, external=True)

    def test_upgrade_accepts_an_existing_unquoted_url(self):
        self.run_script("install.sh")
        url = "redis://cache.example.test:6379/3"
        env_file = self.install_dir / ".env"
        env_file.write_text(
            env_file.read_text().replace("REDIS_URL=\n", f"REDIS_URL={url}\n")
        )
        self.run_script("upgrade.sh", REDIS_URL="redis://ignored.example.test:6379/0")
        self.assert_config(url, external=True)

    def test_upgrade_bundled_blank_quoted_blank_and_missing_url(self):
        self.run_script("install.sh")
        env_file = self.install_dir / ".env"
        base = (
            "\n".join(
                line
                for line in env_file.read_text().splitlines()
                if not line.startswith("REDIS_URL=")
            )
            + "\n"
        )
        for value in (None, "", "''", '""'):
            with self.subTest(value=value):
                env_file.write_text(
                    base + (f"REDIS_URL={value}\n" if value is not None else "")
                )
                self.run_script("upgrade.sh")
                self.assert_config("", external=False)

    def env_value(self, name):
        for line in (self.install_dir / ".env").read_text().splitlines():
            if line.startswith(f"{name}="):
                return line.split("=", 1)[1]
        return None

    def test_install_honors_a_preset_valkey_password(self):
        self.run_script("install.sh", VALKEY_PASSWORD="preset-pass_1.2~3")
        self.assertEqual(self.env_value("VALKEY_PASSWORD"), "preset-pass_1.2~3")

    def test_install_rejects_a_url_unsafe_valkey_password(self):
        result = subprocess.run(
            ["bash", str(ROOT / "scripts/install.sh")],
            env={**self.env, "VALKEY_PASSWORD": "bad@pass/word"},
            capture_output=True,
            text=True,
            timeout=30,
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.install_dir / ".env").exists())

    def test_install_adds_a_password_to_a_kept_env_without_one(self):
        self.run_script("install.sh")
        env_file = self.install_dir / ".env"
        env_file.write_text(
            "".join(
                line
                for line in env_file.read_text().splitlines(keepends=True)
                if not line.startswith("VALKEY_PASSWORD=")
            )
        )
        self.run_script("install.sh")
        self.assertRegex(self.env_value("VALKEY_PASSWORD"), r"^[a-f0-9]{32}$")
        self.assert_config("", external=False)

    def test_upgrade_backfills_a_missing_valkey_password_once(self):
        self.run_script("install.sh")
        env_file = self.install_dir / ".env"
        env_file.write_text(
            "".join(
                line
                for line in env_file.read_text().splitlines(keepends=True)
                if not line.startswith("VALKEY_PASSWORD=")
            )
        )
        self.run_script("upgrade.sh")
        password = self.env_value("VALKEY_PASSWORD")
        self.assertRegex(password, r"^[a-f0-9]{32}$")
        self.assert_config("", external=False)
        self.run_script("upgrade.sh")
        self.assertEqual(self.env_value("VALKEY_PASSWORD"), password)


class DownloadSourceTests(unittest.TestCase):
    """Cover release, fork-branch, and custom image repository selection."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="interstorm-source-")
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)
        self.install_dir = self.work / "install"
        (self.install_dir / "caddy").mkdir(parents=True)
        self.bin_dir = self.work / "bin"
        self.bin_dir.mkdir()
        for name, source in (
            ("docker", SOURCE_DOCKER_STUB),
            ("curl", CURL_STUB),
        ):
            script = self.bin_dir / name
            script.write_text(source)
            script.chmod(0o755)
        self.calls = self.work / "curl-calls.log"
        self.env = {
            "PATH": f"{self.bin_dir}:{os.environ['PATH']}",
            "INTERSTORM_SOURCE": str(ROOT),
            "CURL_CALLS": str(self.calls),
            "INTERSTORM_DIR": str(self.install_dir),
            "INTERSTORM_YES": "1",
            "INTERSTORM_START": "no",
            "INTERSTORM_AGENT_RUNNER": "no",
            "INTERSTORM_PRUNE_IMAGES": "no",
            "ADMIN_PASSWORD": "fixture-password",
            "ENCRYPTION_KEY": "0" * 64,
        }

    def run_script(self, name, **overrides):
        self.calls.write_text("")
        result = subprocess.run(
            ["bash", str(ROOT / "scripts" / name)],
            env={**self.env, **overrides},
            capture_output=True,
            text=True,
            timeout=30,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return result.stdout + result.stderr

    def downloaded_urls(self):
        return self.calls.read_text().splitlines()

    def env_value(self, name):
        for line in (self.install_dir / ".env").read_text().splitlines():
            if line.startswith(f"{name}="):
                return line.split("=", 1)[1]
        return None

    def test_default_release_urls_and_images_are_unchanged(self):
        self.run_script("install.sh")
        self.assertEqual(
            self.downloaded_urls(),
            [
                "https://github.com/InterstormPRO/interstorm/releases/latest/download/docker-compose.yml",
                "https://github.com/InterstormPRO/interstorm/releases/latest/download/Caddyfile",
                "https://github.com/InterstormPRO/interstorm/releases/latest/download/livekit.yaml",
                "https://github.com/InterstormPRO/interstorm/releases/latest/download/init-kb-db.sh",
            ],
        )
        self.assertEqual(self.env_value("INTERSTORM_API_IMAGE"), "ghcr.io/interstormpro/interstorm-api:latest")
        self.assertEqual(
            self.env_value("AGENT_SERVER_IMAGE"),
            "ghcr.io/interstormpro/interstorm-agent-server-goose:latest",
        )

    def test_custom_repository_release_urls(self):
        self.run_script(
            "install.sh",
            INTERSTORM_SOURCE_REPO="InterstormPRO/interstorm",
            INTERSTORM_VERSION="v1.2.3",
        )
        self.assertEqual(
            self.downloaded_urls(),
            [
                "https://github.com/InterstormPRO/interstorm/releases/download/v1.2.3/docker-compose.yml",
                "https://github.com/InterstormPRO/interstorm/releases/download/v1.2.3/Caddyfile",
                "https://github.com/InterstormPRO/interstorm/releases/download/v1.2.3/livekit.yaml",
                "https://github.com/InterstormPRO/interstorm/releases/download/v1.2.3/init-kb-db.sh",
            ],
        )
        self.assertEqual(self.env_value("INTERSTORM_API_IMAGE"), "ghcr.io/interstormpro/interstorm-api:1.2.3")

    def test_fork_branch_uses_raw_deploy_paths_and_custom_images(self):
        self.run_script(
            "install.sh",
            INTERSTORM_SOURCE_REPO="InterstormPRO/interstorm",
            INTERSTORM_SOURCE_REF="master",
            INTERSTORM_IMAGE_PREFIX="ghcr.io/example-fork/interstorm",
            INTERSTORM_AGENT_SERVER_IMAGE_PREFIX="ghcr.io/example-fork/interstorm",
        )
        self.assertEqual(
            self.downloaded_urls(),
            [
                "https://raw.githubusercontent.com/InterstormPRO/interstorm/master/deploy/docker-compose.prod.yml",
                "https://raw.githubusercontent.com/InterstormPRO/interstorm/master/deploy/caddy/Caddyfile",
                "https://raw.githubusercontent.com/InterstormPRO/interstorm/master/deploy/livekit/livekit.yaml",
                "https://raw.githubusercontent.com/InterstormPRO/interstorm/master/deploy/kb/init-kb-db.sh",
            ],
        )
        self.assertEqual(
            self.env_value("INTERSTORM_API_IMAGE"), "ghcr.io/example-fork/interstorm-api:latest"
        )
        self.assertEqual(
            self.env_value("INTERSTORM_AGENT_RUNNER_IMAGE"),
            "ghcr.io/example-fork/interstorm-agent-runner:latest",
        )
        self.assertEqual(
            self.env_value("AGENT_SERVER_IMAGE"),
            "ghcr.io/example-fork/interstorm-agent-server-goose:latest",
        )
        # The sixth image follows the same prefix, and stays unpulled: the stub
        # reports no image here, so the profile must not be switched on.
        self.assertEqual(
            self.env_value("INTERSTORM_DOC_WORKER_IMAGE"),
            "ghcr.io/example-fork/interstorm-doc-worker:latest",
        )
        self.assertEqual(self.env_value("COMPOSE_PROFILES"), "")
        self.assertEqual(self.env_value("DOC_WORKER_URL"), "")
        self.assertEqual(self.env_value("INTERSTORM_SOURCE_REPO"), "InterstormPRO/interstorm")
        self.assertEqual(self.env_value("INTERSTORM_SOURCE_REF"), "master")

    def test_upgrade_reuses_the_installers_persisted_branch(self):
        self.run_script(
            "install.sh",
            INTERSTORM_SOURCE_REPO="InterstormPRO/interstorm",
            INTERSTORM_SOURCE_REF="master",
        )
        self.run_script("upgrade.sh")
        self.assertEqual(
            self.downloaded_urls(),
            [
                "https://raw.githubusercontent.com/InterstormPRO/interstorm/master/deploy/docker-compose.prod.yml",
                "https://raw.githubusercontent.com/InterstormPRO/interstorm/master/deploy/caddy/Caddyfile",
                "https://raw.githubusercontent.com/InterstormPRO/interstorm/master/deploy/kb/init-kb-db.sh",
            ],
        )

    def test_empty_ref_switches_to_releases_and_preserves_fork_images(self):
        self.run_script(
            "install.sh",
            INTERSTORM_SOURCE_REPO="InterstormPRO/interstorm",
            INTERSTORM_SOURCE_REF="master",
            INTERSTORM_IMAGE_PREFIX="ghcr.io/example-fork/interstorm",
            INTERSTORM_AGENT_SERVER_IMAGE_PREFIX="ghcr.io/example-fork/interstorm",
        )
        self.run_script("upgrade.sh", INTERSTORM_SOURCE_REF="", INTERSTORM_VERSION="v2.0.0")
        self.assertEqual(
            self.downloaded_urls(),
            [
                "https://github.com/InterstormPRO/interstorm/releases/download/v2.0.0/docker-compose.yml",
                "https://github.com/InterstormPRO/interstorm/releases/download/v2.0.0/Caddyfile",
                "https://github.com/InterstormPRO/interstorm/releases/download/v2.0.0/init-kb-db.sh",
            ],
        )
        self.assertEqual(
            self.env_value("INTERSTORM_API_IMAGE"), "ghcr.io/example-fork/interstorm-api:2.0.0"
        )
        self.assertEqual(
            self.env_value("AGENT_SERVER_IMAGE"),
            "ghcr.io/example-fork/interstorm-agent-server-goose:2.0.0",
        )

    def test_explicit_prefixes_switch_an_existing_install_when_pinning(self):
        self.run_script("install.sh")
        self.run_script(
            "upgrade.sh",
            INTERSTORM_VERSION="v3.0.0",
            INTERSTORM_IMAGE_PREFIX="ghcr.io/example-fork/interstorm",
            INTERSTORM_AGENT_SERVER_IMAGE_PREFIX="ghcr.io/example-fork/interstorm",
        )
        self.assertEqual(
            self.env_value("INTERSTORM_API_IMAGE"), "ghcr.io/example-fork/interstorm-api:3.0.0"
        )
        self.assertEqual(
            self.env_value("INTERSTORM_WEB_IMAGE"), "ghcr.io/example-fork/interstorm-web:3.0.0"
        )
        self.assertEqual(
            self.env_value("AGENT_SERVER_IMAGE"),
            "ghcr.io/example-fork/interstorm-agent-server-goose:3.0.0",
        )

    def test_upgrade_points_a_plain_install_at_the_forks_own_images(self):
        self.run_script("install.sh")
        self.assertEqual(self.env_value("INTERSTORM_API_IMAGE"), "ghcr.io/interstormpro/interstorm-api:latest")
        output = self.run_script(
            "upgrade.sh",
            INTERSTORM_SOURCE_REPO="InterstormPRO/interstorm",
            INTERSTORM_SOURCE_REF="master",
        )
        self.assertIn("Fork images", output)
        for name, expected in (
            ("INTERSTORM_API_IMAGE", "ghcr.io/example-fork/interstorm-api:latest"),
            ("INTERSTORM_WEB_IMAGE", "ghcr.io/example-fork/interstorm-web:latest"),
            ("INTERSTORM_REALTIME_IMAGE", "ghcr.io/example-fork/interstorm-realtime:latest"),
            ("INTERSTORM_AGENT_RUNNER_IMAGE", "ghcr.io/example-fork/interstorm-agent-runner:latest"),
            ("AGENT_SERVER_IMAGE", "ghcr.io/example-fork/interstorm-agent-server-goose:latest"),
            ("INTERSTORM_DOC_WORKER_IMAGE", "ghcr.io/example-fork/interstorm-doc-worker:latest"),
            ("INTERSTORM_IMAGE_PREFIX", "ghcr.io/example-fork/interstorm"),
            ("INTERSTORM_AGENT_SERVER_IMAGE_PREFIX", "ghcr.io/example-fork/interstorm"),
        ):
            with self.subTest(name=name):
                self.assertEqual(self.env_value(name), expected)
        self.assertEqual(self.env_value("INTERSTORM_SOURCE_REPO"), "InterstormPRO/interstorm")
        self.assertEqual(self.env_value("INTERSTORM_SOURCE_REF"), "master")

        # The recorded source keeps a later plain run on the fork's images.
        self.run_script("upgrade.sh")
        self.assertEqual(
            self.env_value("INTERSTORM_API_IMAGE"), "ghcr.io/example-fork/interstorm-api:latest"
        )

    def test_invalid_source_configuration_fails_before_downloading(self):
        for overrides in (
            {"INTERSTORM_SOURCE_REPO": "https://github.com/InterstormPRO/interstorm"},
            {"INTERSTORM_SOURCE_REF": "master?download=1"},
            {"INTERSTORM_IMAGE_PREFIX": "../invalid"},
            {"INTERSTORM_IMAGE_PREFIX": "ghcr.io/interstormpro/interstorm:latest"},
        ):
            with self.subTest(overrides=overrides):
                self.calls.write_text("")
                result = subprocess.run(
                    ["bash", str(ROOT / "scripts" / "install.sh")],
                    env={**self.env, **overrides},
                    capture_output=True,
                    text=True,
                    timeout=30,
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(self.downloaded_urls(), [])


class DocWorkerTests(unittest.TestCase):
    """The local reading tier: enabled only where its image actually exists."""

    def setUp(self):
        self.real_docker = shutil.which("docker")
        if not self.real_docker:
            raise RuntimeError("Docker Compose v2 is required (no daemon needed)")
        self.tmp = tempfile.TemporaryDirectory(prefix="interstorm-doc-worker-")
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)
        self.install_dir = self.work / "install"
        (self.install_dir / "caddy").mkdir(parents=True)
        shutil.copy(
            ROOT / "deploy/docker-compose.prod.yml",
            self.install_dir / "docker-compose.yml",
        )
        shutil.copy(
            ROOT / "deploy/caddy/Caddyfile", self.install_dir / "caddy/Caddyfile"
        )
        self.bin_dir = self.work / "bin"
        self.bin_dir.mkdir()
        for name, source in (("docker", DOCKER_STUB), ("curl", CURL_STUB)):
            script = self.bin_dir / name
            script.write_text(source)
            script.chmod(0o755)
        self.config = self.work / "compose.json"
        self.env = {
            "PATH": f"{self.bin_dir}:{os.environ['PATH']}",
            "INTERSTORM_SOURCE": str(ROOT),
            "REAL_DOCKER": self.real_docker,
            "DOCKER_CALLS": str(self.work / "docker-calls.log"),
            "COMPOSE_CONFIG": str(self.config),
            "CURL_CALLS": str(self.work / "curl-calls.log"),
            "INTERSTORM_DIR": str(self.install_dir),
            "INTERSTORM_YES": "1",
            "INTERSTORM_START": "yes",
            "INTERSTORM_AGENT_RUNNER": "no",
            "INTERSTORM_PRUNE_IMAGES": "no",
            "ADMIN_PASSWORD": "fixture-password",
            "ENCRYPTION_KEY": "0" * 64,
        }
        for key in ("HOME", "DOCKER_CONFIG", "TMPDIR"):
            if key in os.environ:
                self.env[key] = os.environ[key]

    def run_script(self, name, **overrides):
        result = subprocess.run(
            ["bash", str(ROOT / "scripts" / name)],
            env={**self.env, **overrides},
            capture_output=True,
            text=True,
            timeout=60,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return result.stdout + result.stderr

    def env_value(self, name):
        for line in (self.install_dir / ".env").read_text().splitlines():
            if line.startswith(f"{name}="):
                return line.split("=", 1)[1]
        return None

    def compose_services(self):
        return json.loads(self.config.read_text())["services"]

    def test_image_present_enables_the_tier_end_to_end(self):
        self.run_script("install.sh", DOCKER_IMAGE_EXISTS="1")
        self.assertEqual(self.env_value("COMPOSE_PROFILES"), "doc-worker")
        self.assertEqual(self.env_value("DOC_WORKER_URL"), "http://doc-worker:8080")
        self.assertRegex(self.env_value("DOC_WORKER_TOKEN"), r"^[A-Za-z0-9]{32}$")
        services = self.compose_services()
        self.assertIn("doc-worker", services)
        self.assertEqual(
            services["doc-worker"]["image"], "ghcr.io/interstormpro/interstorm-doc-worker:latest"
        )
        # The api only asks the worker anything if the URL reached its env.
        self.assertEqual(
            services["api"]["environment"]["DOC_WORKER_URL"], "http://doc-worker:8080"
        )

    def test_image_absent_keeps_the_tier_off(self):
        output = self.run_script("install.sh", DOCKER_IMAGE_EXISTS="0")
        self.assertIn("stays off", output)
        self.assertEqual(self.env_value("COMPOSE_PROFILES"), "")
        self.assertEqual(self.env_value("DOC_WORKER_URL"), "")
        self.assertNotIn("doc-worker", self.compose_services())
        # The key is still recorded, so the next publish can be found by
        # upgrade.sh without anyone naming the image again.
        self.assertEqual(
            self.env_value("INTERSTORM_DOC_WORKER_IMAGE"), "ghcr.io/interstormpro/interstorm-doc-worker:latest"
        )

    def test_interstorm_doc_worker_no_refuses_even_when_the_image_exists(self):
        self.run_script("install.sh", DOCKER_IMAGE_EXISTS="1", INTERSTORM_DOC_WORKER="no")
        self.assertEqual(self.env_value("COMPOSE_PROFILES"), "")
        self.assertNotIn("doc-worker", self.compose_services())

    def test_upgrade_backfills_an_install_that_predates_the_tier(self):
        self.run_script("install.sh", DOCKER_IMAGE_EXISTS="0")
        env_file = self.install_dir / ".env"
        # Exactly the shape of an .env written before these keys existed.
        env_file.write_text(
            "".join(
                line
                for line in env_file.read_text().splitlines(keepends=True)
                if not line.startswith(
                    ("INTERSTORM_DOC_WORKER_IMAGE=", "COMPOSE_PROFILES=", "DOC_WORKER_")
                )
            )
        )
        self.assertIsNone(self.env_value("INTERSTORM_DOC_WORKER_IMAGE"))
        output = self.run_script("upgrade.sh", DOCKER_IMAGE_EXISTS="1")
        self.assertIn("turning the local reading tier on", output)
        self.assertEqual(self.env_value("COMPOSE_PROFILES"), "doc-worker")
        self.assertEqual(self.env_value("DOC_WORKER_URL"), "http://doc-worker:8080")
        self.assertRegex(self.env_value("DOC_WORKER_TOKEN"), r"^[A-Za-z0-9]{32}$")

    def test_upgrade_appends_to_a_profile_the_operator_set(self):
        self.run_script("install.sh", DOCKER_IMAGE_EXISTS="0")
        env_file = self.install_dir / ".env"
        env_file.write_text(
            env_file.read_text().replace(
                "COMPOSE_PROFILES=\n", "COMPOSE_PROFILES=somewhere-else\n"
            )
        )
        self.run_script("upgrade.sh", DOCKER_IMAGE_EXISTS="1")
        self.assertEqual(
            self.env_value("COMPOSE_PROFILES"), "somewhere-else,doc-worker"
        )

    def test_upgrade_never_switches_a_running_worker_off(self):
        # A registry that stops answering an anonymous manifest request must not
        # be a reason to drop a tier this install is already running on.
        self.run_script("install.sh", DOCKER_IMAGE_EXISTS="1")
        token = self.env_value("DOC_WORKER_TOKEN")
        self.run_script("upgrade.sh", DOCKER_IMAGE_EXISTS="0")
        self.assertEqual(self.env_value("COMPOSE_PROFILES"), "doc-worker")
        self.assertEqual(self.env_value("DOC_WORKER_TOKEN"), token)

    def test_upgrade_keeps_a_refused_worker_that_is_already_on(self):
        self.run_script("install.sh", DOCKER_IMAGE_EXISTS="1")
        output = self.run_script("upgrade.sh", DOCKER_IMAGE_EXISTS="1", INTERSTORM_DOC_WORKER="no")
        self.assertIn("leaving it as it is", output)
        self.assertEqual(self.env_value("COMPOSE_PROFILES"), "doc-worker")


if __name__ == "__main__":
    unittest.main(verbosity=2)
