"""Exercise the meetings install path and the local image builder without a daemon.

Run from any directory: python3 scripts/tests/test_meetings_install.py
Docker Compose v2 is required. Container operations, image builds, and release
downloads are stubbed; compose config parsing uses the real Compose CLI and this
checkout's assets.
"""

import json
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]

DOCKER_STUB = r"""#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$DOCKER_CALLS"
case "$1" in
  info|pull|rmi|build) exit 0 ;;
  image) exit 1 ;;
  compose)
    shift
    [[ "${1:-}" != "--env-file" ]] || shift 2
    while [[ "${1:-}" == "--profile" ]]; do shift 2; done
    case "$1" in
      version|pull) exit 0 ;;
      ps) printf '%s\n' web postgres valkey ;;
      images) exit 0 ;;
      up)
        [[ -z "${FAIL_UP:-}" ]] || exit 1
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


class MeetingsInstallTests(unittest.TestCase):
    """install.sh/upgrade.sh must keep the meetings profile in sync with .env."""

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
        self.tmp = tempfile.TemporaryDirectory(prefix="interstorm-meetings-")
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
            "INTERSTORM_ADDRESS": "localhost",
            "INTERSTORM_AGENT_RUNNER": "no",
            "INTERSTORM_PRUNE_IMAGES": "no",
            "ADMIN_PASSWORD": "fixture-password",
            "ENCRYPTION_KEY": "0" * 64,
        }
        for key in ("HOME", "DOCKER_CONFIG", "TMPDIR"):
            if key in os.environ:
                self.env[key] = os.environ[key]

    # ── helpers ──────────────────────────────────────────────────────────────

    def run_script(self, name, **overrides):
        self.calls.write_text("")
        result = subprocess.run(
            ["bash", str(ROOT / "scripts" / name)],
            env={**self.env, **overrides},
            capture_output=True,
            text=True,
            timeout=60,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return result.stdout + result.stderr

    def run_failing(self, name, **overrides):
        self.calls.write_text("")
        return subprocess.run(
            ["bash", str(ROOT / "scripts" / name)],
            env={**self.env, **overrides},
            capture_output=True,
            text=True,
            timeout=60,
        )

    def env_value(self, name):
        for line in (self.install_dir / ".env").read_text().splitlines():
            if line.startswith(f"{name}="):
                return line.split("=", 1)[1]
        return None

    def assert_env(self, name, expected):
        self.assertEqual(self.env_value(name), expected)

    def set_env(self, name, value):
        """Rewrite one key in the kept .env, the way an operator's edit would."""
        path = self.install_dir / ".env"
        lines = [
            f"{name}={value}" if line.startswith(f"{name}=") else line
            for line in path.read_text().splitlines()
        ]
        path.write_text("\n".join(lines) + "\n")

    def up_call(self):
        for line in self.calls.read_text().splitlines():
            if line.startswith("compose ") and " up " in line:
                return line
        self.fail("no compose up call was made")

    def compose_services(self, *profiles):
        command = [self.real_docker, "compose", "--env-file", ".env"]
        for profile in profiles:
            command += ["--profile", profile]
        command += ["config", "--format", "json"]
        result = subprocess.run(
            command,
            cwd=self.install_dir,
            env=self.env,
            check=True,
            capture_output=True,
            text=True,
            timeout=60,
        )
        return json.loads(result.stdout)["services"]

    def install_with_meetings(self, **overrides):
        return self.run_script(
            "install.sh",
            INTERSTORM_MEETINGS="1",
            MEETING_STT_API_KEY="sk-fixture",
            **overrides,
        )

    # ── install ──────────────────────────────────────────────────────────────

    def test_install_generates_credentials_and_starts_the_profile(self):
        output = self.install_with_meetings()
        self.assert_env("MEETINGS_ENABLED", "true")
        self.assertRegex(self.env_value("LIVEKIT_API_KEY"), r"^API[A-Za-z0-9]{12}$")
        self.assertRegex(self.env_value("LIVEKIT_API_SECRET"), r"^[A-Za-z0-9]{43}$")
        self.assert_env("LIVEKIT_URL", "http://livekit:7880")
        self.assert_env("LIVEKIT_PUBLIC_URL", "ws://localhost/livekit")
        self.assert_env("LIVEKIT_NODE_IP", "")
        self.assert_env("MEETING_STT_BASE_URL", "https://api.openai.com/v1")
        self.assert_env("MEETING_STT_API_KEY", "sk-fixture")
        self.assert_env("MEETING_STT_MODEL", "whisper-1")
        self.assert_env("MEETING_STT_LANGUAGE", "")
        self.assertNotIn("sk-fixture", output)

        up = self.up_call()
        self.assertIn("--profile meetings", up)
        self.assertIn("--pull always", up)

        self.assertIn("livekit", self.compose_services("meetings"))
        self.assertIn("livekit-egress", self.compose_services("meetings"))
        self.assertNotIn("livekit", self.compose_services())

    def test_livekit_expands_the_api_key_into_its_config(self):
        """livekit does not expand env vars inside its config file.

        A single-quoted sed therefore writes the variable name itself into
        webhook.api_key, and livekit-server then refuses to start the webhook
        and exits - with status 0, so compose only sees a silent restart loop.
        """
        self.install_with_meetings()
        # compose re-escapes $ as $$ in its own output; the quote character is
        # what tells an expanding sed from a literal one.
        command = "".join(self.compose_services("meetings")["livekit"]["command"])
        self.assertIn('sed -i "s|__LIVEKIT_API_KEY__|$${LIVEKIT_API_KEY}|g"', command)
        self.assertNotIn("sed -i 's|__LIVEKIT_API_KEY__", command)
        self.assertIn("LIVEKIT_API_KEY is empty", command)

    def test_a_broken_livekit_does_not_block_the_rest_of_the_stack(self):
        """compose skips every later dependency level when a required
        dependency never becomes healthy, so livekit-egress waiting on livekit
        must stay optional: otherwise one crash-looping meetings service leaves
        api/web/realtime created but never started."""
        self.install_with_meetings()
        egress = self.compose_services("meetings")["livekit-egress"]
        self.assertEqual(egress["depends_on"]["livekit"]["condition"], "service_healthy")
        self.assertFalse(egress["depends_on"]["livekit"]["required"])

    def test_upgrade_fails_loudly_when_the_stack_does_not_start(self):
        """A crash-looping optional service must not end with the "upgraded"
        banner: the script retries once (the manual `compose up -d`), then
        prints the containers and exits non-zero."""
        self.install_with_meetings()
        result = self.run_failing("upgrade.sh", FAIL_UP="1")
        self.assertNotEqual(result.returncode, 0)
        output = result.stdout + result.stderr
        self.assertIn("retrying once", output)
        self.assertIn("The stack did not start", output)
        self.assertNotIn("Interstorm PRO has been upgraded!", output)

    def test_install_leaves_meetings_off_by_default(self):
        output = self.run_script("install.sh")
        self.assert_env("MEETINGS_ENABLED", "false")
        self.assert_env("LIVEKIT_API_KEY", "")
        self.assert_env("MEETING_STT_API_KEY", "")
        self.assertNotIn("--profile", self.up_call())
        self.assertNotIn("livekit", self.compose_services())
        self.assertIn("Meetings", output)

    def test_https_install_derives_a_wss_url(self):
        self.install_with_meetings(INTERSTORM_ADDRESS="interstorm.example.com")
        self.assert_env("LIVEKIT_PUBLIC_URL", "wss://interstorm.example.com/livekit")

    def test_rerunning_install_adds_meetings_to_a_kept_env(self):
        self.run_script("install.sh")
        key = self.env_value("VALKEY_PASSWORD")
        output = self.install_with_meetings()
        self.assertIn("video-meetings setting(s) to the kept .env", output)
        self.assert_env("MEETINGS_ENABLED", "true")
        self.assertRegex(self.env_value("LIVEKIT_API_KEY"), r"^API[A-Za-z0-9]{12}$")
        self.assert_env("MEETING_STT_API_KEY", "sk-fixture")
        self.assert_env("VALKEY_PASSWORD", key)
        self.assertIn("--profile meetings", self.up_call())

    def test_rerunning_install_does_not_flip_an_explicit_false(self):
        self.run_script("install.sh")
        self.assert_env("MEETINGS_ENABLED", "false")
        output = self.run_script("install.sh")
        self.assert_env("MEETINGS_ENABLED", "false")
        self.assert_env("MEETING_STT_API_KEY", "")
        self.assertNotIn("--profile", self.up_call())
        self.assertNotIn("video-meetings setting", output)

    def test_rerunning_install_keeps_the_existing_livekit_credentials(self):
        self.install_with_meetings()
        key = self.env_value("LIVEKIT_API_KEY")
        secret = self.env_value("LIVEKIT_API_SECRET")
        self.install_with_meetings(LIVEKIT_API_KEY="APIshouldnotwin", LIVEKIT_API_SECRET="Y" * 43)
        self.assert_env("LIVEKIT_API_KEY", key)
        self.assert_env("LIVEKIT_API_SECRET", secret)

    def test_rerunning_install_refuses_a_kept_env_with_empty_livekit_secret(self):
        self.install_with_meetings()
        env_path = self.install_dir / ".env"
        lines = [
            "LIVEKIT_API_SECRET=" if line.startswith("LIVEKIT_API_SECRET=") else line
            for line in env_path.read_text().splitlines()
        ]
        env_path.write_text("\n".join(lines) + "\n")
        result = self.run_failing("install.sh")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("LIVEKIT_API_SECRET", result.stderr)
        self.assertNotIn(" up ", self.calls.read_text())

    def test_install_enables_meetings_without_an_stt_key(self):
        output = self.run_script("install.sh", INTERSTORM_MEETINGS="1")
        self.assert_env("MEETINGS_ENABLED", "true")
        self.assert_env("MEETING_STT_API_KEY", "")
        self.assertIn("admin settings", output)
        self.assertIn("--profile meetings", self.up_call())

    def test_install_rejects_a_public_url_outside_the_gateway_route(self):
        result = self.run_failing(
            "install.sh",
            INTERSTORM_MEETINGS="1",
            MEETING_STT_API_KEY="sk-fixture",
            LIVEKIT_PUBLIC_URL="wss://interstorm.example.com/rtc",
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("must end in /livekit", result.stderr)
        self.assertFalse((self.install_dir / ".env").exists())

    def test_install_repairs_a_loopback_livekit_url_for_a_public_site(self):
        """A ws://localhost/livekit value passes every format check the API
        makes, yet no browser outside this host can open it: the meeting page
        never connects while LiveKit keeps creating empty rooms. The site's own
        address is the only value that can work."""
        output = self.install_with_meetings(
            INTERSTORM_ADDRESS="interstorm.example.com",
            LIVEKIT_PUBLIC_URL="ws://localhost/livekit",
        )
        self.assert_env("LIVEKIT_PUBLIC_URL", "wss://interstorm.example.com/livekit")
        self.assertIn("only works on this machine", output)

    def test_install_keeps_a_loopback_livekit_url_on_a_localhost_site(self):
        self.install_with_meetings(LIVEKIT_PUBLIC_URL="ws://localhost/livekit")
        self.assert_env("LIVEKIT_PUBLIC_URL", "ws://localhost/livekit")

    def test_install_drops_pull_for_locally_built_images(self):
        self.run_script("install.sh", INTERSTORM_API_IMAGE="interstorm-fork-api:local-abc1234")
        self.assertNotIn("--pull always", self.up_call())

    def test_install_keeps_pull_for_registry_images(self):
        self.run_script("install.sh")
        self.assertIn("--pull always", self.up_call())

    # ── upgrade ──────────────────────────────────────────────────────────────

    def test_upgrade_keeps_the_profile_and_the_credentials(self):
        self.install_with_meetings()
        key = self.env_value("LIVEKIT_API_KEY")
        secret = self.env_value("LIVEKIT_API_SECRET")
        output = self.run_script("upgrade.sh")
        self.assertIn("Meetings enabled", output)
        self.assert_env("LIVEKIT_API_KEY", key)
        self.assert_env("LIVEKIT_API_SECRET", secret)
        self.assert_env("MEETINGS_ENABLED", "true")
        self.assertIn("--profile meetings", self.up_call())

    def test_upgrade_does_not_add_the_profile_when_meetings_are_off(self):
        self.run_script("install.sh")
        self.run_script("upgrade.sh")
        self.assertNotIn("--profile", self.up_call())

    def test_upgrade_refuses_enabled_meetings_with_empty_secrets(self):
        self.install_with_meetings()
        env_file = self.install_dir / ".env"
        env_file.write_text(
            "".join(
                line
                for line in env_file.read_text().splitlines(keepends=True)
                if not line.startswith("LIVEKIT_API_KEY=")
            )
        )
        result = self.run_failing("upgrade.sh")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("LIVEKIT_API_KEY", result.stderr)
        self.assertNotIn(" up ", self.calls.read_text())

    def test_upgrade_keeps_meetings_on_without_an_stt_key(self):
        self.install_with_meetings()
        env_file = self.install_dir / ".env"
        env_file.write_text(
            "".join(
                line
                for line in env_file.read_text().splitlines(keepends=True)
                if not line.startswith("MEETING_STT_API_KEY=")
            )
            + "MEETING_STT_API_KEY=\n"
        )
        output = self.run_script("upgrade.sh")
        self.assertIn("Meetings enabled", output)
        self.assertIn("admin settings", output)
        self.assertIn("--profile meetings", self.up_call())

    def test_upgrade_repairs_a_loopback_livekit_url(self):
        """The install that shipped the broken value only ever checked it was
        non-empty, so upgrading has to fix it in place: a loopback URL means an
        empty room and a page that never connects, never an error."""
        self.install_with_meetings(INTERSTORM_ADDRESS="interstorm.example.com")
        self.set_env("LIVEKIT_PUBLIC_URL", "ws://localhost/livekit")
        output = self.run_script("upgrade.sh")
        self.assert_env("LIVEKIT_PUBLIC_URL", "wss://interstorm.example.com/livekit")
        self.assertIn("no browser outside this host can reach that", output)

    def test_upgrade_derives_the_livekit_url_from_site_address(self):
        """An install first set up on localhost and later pointed at a domain
        keeps PUBLIC_URL=http://localhost, so SITE_ADDRESS — the address Caddy
        actually serves — is the only usable source of a host name."""
        self.install_with_meetings()
        self.set_env("SITE_ADDRESS", "agent.interstorm.site")
        self.run_script("upgrade.sh")
        self.assert_env(
            "LIVEKIT_PUBLIC_URL", "wss://agent.interstorm.site/livekit"
        )

    def test_upgrade_keeps_an_explicit_livekit_host(self):
        """A media server on its own host is a supported setup, so a value that
        is already reachable must survive untouched."""
        self.install_with_meetings(INTERSTORM_ADDRESS="interstorm.example.com")
        self.set_env("LIVEKIT_PUBLIC_URL", "wss://meet.example.net/livekit")
        self.run_script("upgrade.sh")
        self.assert_env("LIVEKIT_PUBLIC_URL", "wss://meet.example.net/livekit")

    def test_upgrade_skips_pull_and_repin_for_local_images(self):
        self.run_script("install.sh")
        env_file = self.install_dir / ".env"
        env_file.write_text(
            env_file.read_text().replace(
                "INTERSTORM_API_IMAGE=", "INTERSTORM_API_IMAGE=interstorm-fork-api:local-abc1234\n#"
            )
        )
        self.run_script("upgrade.sh", INTERSTORM_VERSION="v9.9.9")
        self.assert_env("INTERSTORM_API_IMAGE", "interstorm-fork-api:local-abc1234")
        calls = self.calls.read_text()
        self.assertFalse(
            [line for line in calls.splitlines() if line.endswith(" pull")],
            calls,
        )
        self.assertIn(" up ", calls)


class BuildImagesTests(unittest.TestCase):
    """scripts/build-images.sh builds from the checkout and pins .env."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="interstorm-build-")
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)
        self.install_dir = self.work / "install"
        self.install_dir.mkdir()
        self.env_file = self.install_dir / ".env"
        self.env_file.write_text(
            "INTERSTORM_API_IMAGE=ghcr.io/interstormpro/interstorm-api:latest\n"
            "INTERSTORM_WEB_IMAGE=ghcr.io/interstormpro/interstorm-web:latest\n"
            "MEETINGS_ENABLED=false\n"
        )
        self.bin_dir = self.work / "bin"
        self.bin_dir.mkdir()
        docker = self.bin_dir / "docker"
        docker.write_text(
            '#!/usr/bin/env bash\nprintf \'%s\\n\' "$*" >> "$DOCKER_CALLS"\nexit 0\n'
        )
        docker.chmod(0o755)
        self.calls = self.work / "docker-calls.log"
        self.env = {
            "PATH": f"{self.bin_dir}:{os.environ['PATH']}",
            "DOCKER_CALLS": str(self.calls),
        }
        self.calls.write_text("")

    def run_build(self, *args, env=None):
        result = subprocess.run(
            ["bash", str(ROOT / "scripts/build-images.sh"), *args],
            env={**self.env, **(env or {})},
            capture_output=True,
            text=True,
            timeout=60,
        )
        return result

    def assert_ok(self, result):
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return result.stdout + result.stderr

    def test_builds_the_requested_services_and_pins_env(self):
        output = self.assert_ok(
            self.run_build(
                "api",
                "web",
                "--prefix",
                "interstorm-fork",
                "--tag",
                "local-abc1234",
                "--env-file",
                str(self.install_dir),
            )
        )
        calls = self.calls.read_text()
        self.assertIn(f"-f {ROOT}/services/api/Dockerfile", calls)
        self.assertIn(f"-f {ROOT}/apps/web/Dockerfile", calls)
        self.assertIn("interstorm-fork-api:local-abc1234", calls)
        self.assertIn("interstorm-fork-web:local-abc1234", calls)
        text = self.env_file.read_text()
        self.assertIn("INTERSTORM_API_IMAGE=interstorm-fork-api:local-abc1234\n", text)
        self.assertIn("INTERSTORM_WEB_IMAGE=interstorm-fork-web:local-abc1234\n", text)
        self.assertEqual(text.count("INTERSTORM_API_IMAGE="), 1)
        self.assertIn("--force-recreate", output)
        self.assertTrue(list(self.install_dir.glob(".env.bak.*")))

    def test_mentions_the_meetings_profile_when_enabled(self):
        self.env_file.write_text(
            "INTERSTORM_API_IMAGE=a\nMEETINGS_ENABLED=true\n"
        )
        output = self.assert_ok(
            self.run_build(
                "api", "--tag", "local-abc1234", "--env-file", str(self.install_dir)
            )
        )
        self.assertIn("--profile meetings", output)

    def test_prints_the_env_lines_without_an_install_dir(self):
        output = self.assert_ok(self.run_build("api", "--tag", "local-abc1234"))
        self.assertIn("INTERSTORM_API_IMAGE=interstorm-fork-api:local-abc1234", output)

    def test_agent_server_uses_the_goose_repository_name(self):
        self.assert_ok(
            self.run_build(
                "agent-server",
                "--prefix",
                "interstorm-fork",
                "--tag",
                "local-abc1234",
                "--env-file",
                str(self.install_dir),
            )
        )
        self.assertIn(
            "AGENT_SERVER_IMAGE=interstorm-fork-agent-server-goose:local-abc1234",
            self.env_file.read_text(),
        )

    def test_unknown_service_and_missing_env_fail(self):
        result = self.run_build("nope")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Unknown image", result.stderr)

        empty = self.work / "empty"
        empty.mkdir()
        result = self.run_build("api", "--tag", "local-abc1234", "--env-file", str(empty))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(".env does not exist", result.stderr)

    def test_rejects_a_tag_that_is_not_host_only(self):
        result = self.run_build("api", "--tag", "v1.0.0")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("does not start with 'local-'", result.stdout + result.stderr)

    def test_rejects_an_invalid_prefix(self):
        result = self.run_build("api", "--prefix", "Interstorm PRO/Upper", "--tag", "local-x")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Invalid --prefix", result.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
