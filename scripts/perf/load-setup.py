#!/usr/bin/env python3
"""Creates the load stand for scripts/perf/chat-load.go.

One project with N `agent_type=chat` agents, every one of them pointed at the
mock model from `deploy/docker-compose.e2e.yml` (`mock-llm`, an
OpenAI-compatible stub) and given the widest parallelism the API allows, so
that C parallel conversations can actually run at once instead of queueing
behind a single agent.

    python3 scripts/perf/load-setup.py --base http://localhost

Writes {"project": …, "agents": […]}, which is exactly what chat-load.go's
`-project` and `-agent` want; see docs/perf/chat-tab.md.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.error
import urllib.request
from http.cookiejar import CookieJar

DEFAULT_PROJECT = "PERF_CHAT_LOAD"
# The cap the API enforces on agents.parallelism_limit.
MAX_PARALLELISM = 10


def main() -> int:
    args = parse_args()
    api = Api(args.base + "/api/v1")
    status, _ = api.call(
        "POST",
        "/auth/login",
        {
            "username": args.user,
            "password": args.password,
            "rememberMe": False,
        },
    )
    if status != 200:
        sys.exit(f"login as {args.user}: http {status}")

    pid = create_project(api, args.project)
    agents = create_agents(api, pid, args)

    stand = {"project": pid, "agents": agents}
    with open(args.out, "w", encoding="utf-8") as fh:
        json.dump(stand, fh)
        fh.write("\n")
    print(f"stand: project {pid}, {len(agents)} agent(s) -> {args.out}")
    return 0


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", default="http://localhost", help="gateway URL")
    parser.add_argument("--user", default="admin")
    parser.add_argument(
        "--password",
        default=os.environ.get("INTERSTORM_PASSWORD") or "e2e-admin-password",
    )
    parser.add_argument("--project", default=DEFAULT_PROJECT, help="project name to (re)create")
    parser.add_argument("--agents", type=int, default=5, help="how many chat agents")
    parser.add_argument(
        "--parallelism",
        type=int,
        default=MAX_PARALLELISM,
        help=f"agents.parallelism_limit, at most {MAX_PARALLELISM}",
    )
    parser.add_argument(
        "--model-base-url",
        default="http://mock-llm:8000/v1",
        help="OpenAI-compatible endpoint the agents talk to",
    )
    parser.add_argument("--model", default="mock", help="llm_model")
    parser.add_argument("--out", default="/tmp/interstorm-load.json")
    return parser.parse_args()


def create_project(api: "Api", name: str) -> str:
    # A fresh stand every run: conversations left by an earlier run would keep
    # answering in the background and land in the new measurement.
    status, body = api.call("GET", f"/projects?search={name}&page_size=50")
    if status == 200:
        for project in body["data"]["items"]:
            if project["name"] != name:
                continue
            code, _ = api.call("DELETE", f"/projects/{project['id']}")
            print(f"deleted the previous stand {project['id']} (http {code})")

    status, body = api.call("POST", "/projects", {"name": name})
    if status != 201:
        sys.exit(f"create project: http {status} {body}")
    return body["data"]["id"]


def create_agents(api: "Api", pid: str, args: argparse.Namespace) -> list[str]:
    limit = min(args.parallelism, MAX_PARALLELISM)
    status, body = api.call("GET", f"/projects/{pid}/roles?page_size=100&search=Admin")
    if status != 200:
        sys.exit(f"list roles: http {status} {body}")
    role = next((r for r in body["data"]["items"] if r["name"] == "Admin"), None)
    if role is None:
        sys.exit("the new project has no Admin role")

    agents = []
    for i in range(1, args.agents + 1):
        status, body = api.call(
            "POST",
            f"/projects/{pid}/agents",
            {
                "name": f"load-chat-{i}",
                "handle": f"load-chat-{i}",
                "role_ids": [role["id"]],
                "agent_type": "chat",
                "llm_provider": "openai",
                "llm_model": args.model,
                "llm_api_key": "load-stand",
                "llm_base_url": args.model_base_url,
                "parallelism_limit": limit,
            },
        )
        if status != 201:
            sys.exit(f"create agent {i}: http {status} {body}")
        agent = body["data"]
        print(f"agent {i}: {agent['id']} limit {agent.get('parallelism_limit')}")
        agents.append(agent["id"])
    return agents


class Api:
    """Cookie-authenticated JSON client: the same session the web app holds."""

    def __init__(self, base: str) -> None:
        self.base = base
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(CookieJar())
        )

    def call(self, method: str, path: str, payload: dict | None = None):
        data = None if payload is None else json.dumps(payload).encode()
        request = urllib.request.Request(self.base + path, data=data, method=method)
        if data is not None:
            request.add_header("content-type", "application/json")
        try:
            with self.opener.open(request, timeout=30) as response:
                raw = response.read()
                return response.status, (json.loads(raw) if raw else None)
        except urllib.error.HTTPError as err:
            raw = err.read().decode("utf-8", "replace")
            try:
                return err.code, json.loads(raw)
            except json.JSONDecodeError:
                return err.code, raw


if __name__ == "__main__":
    sys.exit(main())