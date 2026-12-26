"""Exercise the port-forward autoconfiguration helpers of install.sh/upgrade.sh.

Run from any directory: python3 scripts/tests/test_port_forward_config.py

The four helpers are lifted verbatim out of each script — both ship standalone, so
the same source-level test runs against both copies — and called in a bare bash
with `ss`/`docker` stubbed on PATH. No installer run, no daemon, no Compose.
"""

import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]

# derive_bare_host is a dependency of derive_port_forward_host, and the three
# helpers introduced together make up the port-forward decision.
HELPERS = (
    "derive_bare_host",
    "detect_busy_host_ports",
    "range_avoids_conflicts",
    "pick_port_forward_range",
    "derive_port_forward_host",
)

PRELUDE = """
set -euo pipefail
die() { printf 'DIE: %s\\n' "$*" >&2; exit 9; }
warn() { printf 'WARN: %s\\n' "$*" >&2; }
info() { printf 'INFO: %s\\n' "$*" >&2; }
"""


def load_helpers(script):
    """Return the source of HELPERS as written into scripts/<script>."""
    text = (ROOT / "scripts" / script).read_text()
    bodies = []
    for name in HELPERS:
        start = re.search(rf"^{name}\(\) \{{$", text, re.M)
        if start is None:
            raise AssertionError(f"{script}: helper {name}() not found")
        end = text.index("\n}\n", start.start()) + len("\n}\n")
        bodies.append(text[start.start() : end])
    return "\n".join(bodies)


class PortForwardHelperTests(unittest.TestCase):
    """Behaviour of the range/host decision, run for both scripts."""

    @classmethod
    def setUpClass(cls):
        cls.sources = {name: load_helpers(name) for name in ("install.sh", "upgrade.sh")}

    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="interstorm-portforward-")
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.helpers = self.work / "helpers.sh"
        self.bin = self.work / "bin"
        self.bin.mkdir()

    def run_bash(self, script, body, stub_ports=None, stub_docker_ports=None, **env):
        """Run `body` with the helpers sourced; returns (returncode, stdout, stderr)."""
        ss = self.bin / "ss"
        ss.write_text(
            "#!/usr/bin/env bash\n"
            'if [[ "${1:-}" == "-H" ]]; then\n'
            + "".join(
                f"  printf 'LISTEN 0 128 0.0.0.0:{p} 0.0.0.0:*\\n'\n"
                for p in (stub_ports or [])
            )
            + "fi\n"
        )
        ss.chmod(0o755)
        docker = self.bin / "docker"
        docker.write_text(
            "#!/usr/bin/env bash\n"
            + "".join(
                f"printf '%s\\n' '{line}'\n"
                for line in (stub_docker_ports or [])
            )
        )
        docker.chmod(0o755)
        # The other two probes get an explicit "nothing listening" so a real
        # netstat/lsof on the machine running the tests cannot leak its own
        # ports into a fixture's expectations.
        for other in ("netstat", "lsof"):
            stub = self.bin / other
            stub.write_text("#!/usr/bin/env bash\nexit 0\n")
            stub.chmod(0o755)
        self.helpers.write_text(PRELUDE + self.sources[self.script])
        result = subprocess.run(
            ["bash", "-c", f'source "{self.helpers}"\n{body}'],
            capture_output=True,
            text=True,
            timeout=30,
            env={
                **os.environ,
                "PATH": f"{self.bin}:/usr/bin:/bin",
                # Nothing from the developer's environment may steer a fixture.
                "INTERSTORM_PORT_FORWARD_HOST": "",
                "INTERSTORM_PORT_FORWARD_RANGE_START": "",
                "INTERSTORM_PORT_FORWARD_RANGE_END": "",
                "PORT_FORWARD_HOST": "",
                "PORT_FORWARD_RANGE_START": "",
                "PORT_FORWARD_RANGE_END": "",
                **env,
            },
        )
        return result.returncode, result.stdout.strip(), result.stderr

    def pick(self, busy="", ssh_start="", ssh_end=""):
        body = f'pick_port_forward_range "{busy}" "{ssh_start}" "{ssh_end}"'
        code, out, err = self.run_bash(self.script, body)
        self.assertEqual(code, 0, err)
        return out

    def test_clean_host_keeps_the_default_window(self):
        for self.script in self.sources:
            with self.subTest(script=self.script):
                self.assertEqual(self.pick(), "2300 2399")

    def test_busy_port_shifts_the_whole_window(self):
        for self.script in self.sources:
            with self.subTest(script=self.script):
                # One occupied port inside 2300-2399 skips the whole window: a
                # range with a hole in it is what agent-runner would hit again
                # and again as it assigns ports.
                self.assertEqual(self.pick(busy="2350"), "2400 2499")
                self.assertEqual(self.pick(busy="2350 2401"), "2500 2599")

    def test_ssh_bastion_range_stays_disjoint(self):
        for self.script in self.sources:
            with self.subTest(script=self.script):
                self.assertEqual(self.pick(ssh_start="2300", ssh_end="2399"), "2400 2499")
                # A bastion range nested in the candidate window collides too.
                self.assertEqual(self.pick(ssh_start="2320", ssh_end="2330"), "2400 2499")
                # An unset bastion range (SSH off) excludes nothing.
                self.assertEqual(self.pick(ssh_start="", ssh_end=""), "2300 2399")

    def test_explicit_range_overrides_the_search(self):
        for self.script in self.sources:
            with self.subTest(script=self.script):
                # Only a start given: the same 100-port span the search would use.
                code, out, err = self.run_bash(
                    self.script, 'pick_port_forward_range "2300" "" ""',
                    PORT_FORWARD_RANGE_START="3100",
                )
                self.assertEqual(code, 0, err)
                self.assertEqual(out, "3100 3199")
                code, out, err = self.run_bash(
                    self.script, 'pick_port_forward_range "" "" ""',
                    INTERSTORM_PORT_FORWARD_RANGE_START="8000",
                    INTERSTORM_PORT_FORWARD_RANGE_END="8019",
                )
                self.assertEqual(code, 0, err)
                self.assertEqual(out, "8000 8019")

    def test_invalid_explicit_range_is_fatal(self):
        for self.script in self.sources:
            for start, end in (("nope", ""), ("3100", "3000"), ("0", ""), ("70000", "")):
                with self.subTest(script=self.script, start=start, end=end):
                    code, _, err = self.run_bash(
                        self.script,
                        'pick_port_forward_range "" "" ""',
                        PORT_FORWARD_RANGE_START=start,
                        PORT_FORWARD_RANGE_END=end,
                    )
                    self.assertEqual(code, 9, err)
                    self.assertIn("DIE:", err)

    def test_no_clean_window_falls_back_with_a_warning(self):
        for self.script in self.sources:
            with self.subTest(script=self.script):
                busy = " ".join(str(p) for w in range(23, 100) for p in (w * 100,))
                code, out, err = self.run_bash(
                    self.script, f'pick_port_forward_range "{busy}" "" ""'
                )
                self.assertEqual(code, 0, err)
                self.assertEqual(out, "2300 2399")
                self.assertIn("WARN:", err)

    def test_busy_ports_come_from_listeners_and_published_container_ports(self):
        for self.script in self.sources:
            with self.subTest(script=self.script):
                code, out, err = self.run_bash(
                    self.script,
                    "detect_busy_host_ports | sort -n | tr '\\n' ' '",
                    stub_ports=["22", "8080", "[::1]:9090"],
                    stub_docker_ports=["0.0.0.0:2300->8080/tcp, [::]:2300->8080/tcp", "80/tcp"],
                )
                self.assertEqual(code, 0, err)
                self.assertEqual(out.split(), ["22", "2300", "8080", "9090"])

    def test_host_comes_from_site_address_then_public_url(self):
        for self.script in self.sources:
            for site, public, expected in (
                # An HTTPS install puts the real hostname in SITE_ADDRESS.
                ("interstorm.example.com", "https://interstorm.example.com", "interstorm.example.com"),
                # A plain-HTTP install has only the literal ":80" there.
                (":80", "http://192.168.1.20:8080", "192.168.1.20"),
                # Loopback stays: http://localhost:2300 is right on such an install.
                (":80", "http://localhost", "localhost"),
            ):
                with self.subTest(script=self.script, site=site, public=public):
                    code, out, err = self.run_bash(
                        self.script,
                        f'derive_port_forward_host "{site}" "{public}"',
                    )
                    self.assertEqual(code, 0, err)
                    self.assertEqual(out, expected)

    def test_host_override_wins(self):
        for self.script in self.sources:
            with self.subTest(script=self.script):
                code, out, err = self.run_bash(
                    self.script,
                    'derive_port_forward_host "interstorm.example.com" "https://interstorm.example.com"',
                    INTERSTORM_PORT_FORWARD_HOST="preview.internal",
                )
                self.assertEqual(code, 0, err)
                self.assertEqual(out, "preview.internal")


class PortForwardWiringTests(unittest.TestCase):
    """The helpers are actually reachable from each script's own flow."""

    def read(self, name):
        return (ROOT / "scripts" / name).read_text()

    def test_install_writes_the_keys_and_documents_them(self):
        text = self.read("install.sh")
        self.assertIn("PORT_FORWARD_RANGE_START=${PORT_FORWARD_RANGE_START}", text)
        self.assertIn("PORT_FORWARD_RANGE_END=${PORT_FORWARD_RANGE_END}", text)
        self.assertIn("PORT_FORWARD_HOST=${PORT_FORWARD_HOST}", text)
        # The decision runs before .env is written, and only when agent-runner is
        # part of the stack.
        guard = text.index('_pf_busy="$(detect_busy_host_ports')
        self.assertLess(guard, text.index("cat >.env <<EOF"))
        self.assertIn("#   Environment port forwarding", text)

    def test_upgrade_backfills_without_touching_an_explicit_off(self):
        text = self.read("upgrade.sh")
        self.assertIn("if ! has_env_var .env PORT_FORWARD_RANGE_START; then", text)
        self.assertIn("backup_env_once", text)
        self.assertIn('elif [[ -n "$_pf_start" && -z "$_pf_end" ]]; then', text)
        self.assertIn('if [[ -n "$_pf_start" && -z "$(get_env_var .env PORT_FORWARD_HOST)" ]]; then', text)
        # The block runs under the same agent-runner condition as the SSH one.
        self.assertIn(
            'if [[ "$(get_env_var .env INTERSTORM_AGENT_RUNNER)" != "no" ]]; then\n    _pf_start',
            text,
        )

    def test_compose_consumes_the_keys(self):
        compose = (ROOT / "deploy/docker-compose.prod.yml").read_text()
        for key in ("PORT_FORWARD_RANGE_START", "PORT_FORWARD_RANGE_END", "PORT_FORWARD_HOST"):
            self.assertIn(f"${{{key}:-}}", compose)


if __name__ == "__main__":
    unittest.main(verbosity=2)
