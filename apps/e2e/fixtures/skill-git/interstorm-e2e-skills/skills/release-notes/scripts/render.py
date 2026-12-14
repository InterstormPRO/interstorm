"""Fill the release-notes template for one release."""

import sys
from datetime import date


def render(version: str, changes: list[str]) -> str:
    bullets = "\n".join(f"- {change}" for change in changes)
    return (
        f"# Release {version}\n\n"
        f"Released on {date.today().isoformat()}.\n\n"
        f"## Changes\n\n{bullets}\n"
    )


if __name__ == "__main__":
    version = sys.argv[1] if len(sys.argv) > 1 else "0.0.0"
    print(render(version, sys.stdin.read().splitlines()))
