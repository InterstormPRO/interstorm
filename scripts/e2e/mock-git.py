"""Local Git-host archive mirror for development and E2E tests.

A skill import asks a Git host for `{host}/{owner}/{repo}/archive/{ref}.tar.gz`.
Pointing `SKILL_IMPORT_ARCHIVE_MIRROR` at this service sends that request here
instead, with the host kept as the first path segment:

    http://mock-git:8080/github.com/InterstormPRO/interstorm-e2e-skills/archive/main.tar.gz

The response is a real gzipped tarball of the fixture repository under
`MOCK_GIT_ROOT`, wrapped in a `<repo>-<ref>/` directory the way GitHub wraps
its archives - so the API runs its whole import path (host allowlist, tar
reading, root stripping, path filtering) against files it can actually see,
instead of depending on a public repository staying where it is.
"""

import io
import os
import re
import tarfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.environ.get("MOCK_GIT_ROOT", "/srv/skill-git")
PORT = int(os.environ.get("PORT", "8080"))

# Anything a Git host archive endpoint accepts: the host, the owner/repo path
# and a ref ending in .tar.gz. Everything else is a 404, exactly as a real
# host would answer.
ARCHIVE_RE = re.compile(
    r"^/(?P<host>[A-Za-z0-9.]+)/(?P<repo_path>[A-Za-z0-9._/-]+)/archive/"
    r"(?P<file>[A-Za-z0-9._-]+\.tar\.gz)$"
)


def build_archive(repo_dir: str, wrapper: str) -> bytes:
    """Tar a fixture repository, wrapped like a Git host archive."""
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tar:
        for current, dirs, files in os.walk(repo_dir):
            dirs.sort()
            for name in sorted(files):
                path = os.path.join(current, name)
                rel = os.path.relpath(path, repo_dir)
                info = tar.gettarinfo(path, arcname=f"{wrapper}/{rel}")
                # A fixed timestamp and no owner keep two builds of the same
                # fixture byte-identical, so a refresh can be asserted to
                # report "up to date".
                info.mtime = 0
                info.uid = info.gid = 0
                info.uname = info.gname = ""
                with open(path, "rb") as handle:
                    tar.addfile(info, handle)
    return buf.getvalue()


class MockGitHandler(BaseHTTPRequestHandler):
    def do_GET(self) -> None:
        if self.path == "/healthz":
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(b'{"status":"ok"}')
            return

        match = ARCHIVE_RE.match(self.path)
        if not match:
            self.send_error(404, "not a repository archive URL")
            return

        repo = match.group("repo_path").rstrip("/").split("/")[-1]
        ref = match.group("file")[: -len(".tar.gz")]
        repo_dir = os.path.realpath(os.path.join(ROOT, repo))
        if repo in (".", "..") or not repo_dir.startswith(os.path.realpath(ROOT) + os.sep):
            self.send_error(404, "invalid repository")
            return
        if not os.path.isdir(repo_dir):
            self.send_error(404, f"no fixture repository {repo!r}")
            return

        archive = build_archive(repo_dir, f"{repo}-{ref}")
        self.send_response(200)
        self.send_header("Content-Type", "application/x-gzip")
        self.send_header("Content-Length", str(len(archive)))
        self.end_headers()
        self.wfile.write(archive)


if __name__ == "__main__":
    server = ThreadingHTTPServer(("0.0.0.0", PORT), MockGitHandler)
    print(f"mock-git serving {ROOT} on :{PORT}", flush=True)
    server.serve_forever()
