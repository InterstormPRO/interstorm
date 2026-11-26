#!/usr/bin/env python3
"""A tiny OpenAI-compatible chat-completions stub, for the chat load test.

It exists so `scripts/perf/chat-load.go` can be measured against a *model*
rather than against a provider's queue: the answer is fixed, the token cadence
is fixed, and nothing leaves the machine. Point a chat agent at it with
`llm_provider=openai`, `llm_base_url=http://<host>:8000/v1` (any `llm_api_key`,
it is ignored) and run the load script.

    python3 scripts/perf/mock-llm.py            # port 8000

Environment:
    MOCK_LLM_PORT       listen port (default 8000)
    MOCK_LLM_TOKEN_MS   delay before each streamed token (default 15)
    MOCK_LLM_PARAGRAPH  the reply text (default: a two-paragraph answer)

A user message carrying ECHO_MARKER is answered with the request's own system
message instead of PARAGRAPH: the e2e chat journeys use it to assert what the
platform put in front of the model (a recalled memory, a retrieved passage),
which a fixed answer cannot show. No load test sends the marker.

Only what a chat turn needs is implemented: POST /v1/chat/completions, both
streaming and non-streaming, plus GET /v1/models for clients that probe it.
Tool calls are never emitted — the point of the stand is a bare model turn.
A message carrying ECHO_TOOLS_MARKER is answered with the names of the tools
the turn was offered, which is how the journey spec proves a bound connection
or plugin reaches the model without the stub having to call anything.
"""

from __future__ import annotations

import json
import os
import re
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(os.environ.get("MOCK_LLM_PORT", "8000"))
TOKEN_MS = int(os.environ.get("MOCK_LLM_TOKEN_MS", "15"))
PARAGRAPH = os.environ.get(
    "MOCK_LLM_PARAGRAPH",
    "The project is on schedule.\n\n"
    "Three tasks moved to review this week and nothing is blocked.",
)
# "Answer with your instructions": see the module docstring.
ECHO_MARKER = "[[paca-echo-context]]"
# [[paca-echo-context:<needle>]] answers with the prompt section holding that
# text instead of the whole prompt: the platform's system prompt is over a
# hundred kilobytes once every bundled skill is in it, and a journey asserting
# on one section does not need the rest of it in a chat bubble.
ECHO_NEEDLE_RE = re.compile(r"\[\[paca-echo-context:([^\]]{1,200})\]\]")
# "Which tools were you offered?": the reply is one name per line.
ECHO_TOOLS_MARKER = "[[paca-echo-tools]]"
# Characters of context kept on each side of the needle.
ECHO_WINDOW = 2000
# The echoed prompt is shown in a chat bubble, so it is trimmed to something a
# browser can render without a scroll fight. The platform's own prompt is a few
# kilobytes before the per-turn sections begin (persona, then every bundled
# skill), and a journey asserts on the recalled-memory and retrieved-source
# sections that follow, so the cap has to clear the base prompt.
ECHO_LIMIT = int(os.environ.get("MOCK_LLM_ECHO_LIMIT", "24000"))
# See the stream loop: echo mode streams whole paragraphs, not tokens.
ECHO_SLICE = 2000


def _excerpt(prompt: str, needle: str) -> str:
    """The prompt's section around needle, or a marker saying it is absent."""
    index = prompt.find(needle)
    if index < 0:
        return f"[[paca-echo-miss:{needle}]]"
    header_at = prompt.rfind("\n## ", 0, index)
    header = ""
    if header_at >= 0:
        end = prompt.find("\n", header_at + 1)
        header = prompt[header_at + 1 : end if end >= 0 else None].strip()
    low = max(header_at + 1 if header_at >= 0 else 0, index - ECHO_WINDOW)
    high = min(len(prompt), index + ECHO_WINDOW)
    body = prompt[low:high].strip()
    return f"{header}\n\n{body}" if header else body


def chunks(text: str, size: int = 8) -> list[str]:
    """Splits the reply into small pieces, the way a real provider streams."""
    return [text[i : i + size] for i in range(0, len(text), size)] or [""]


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    # Keep the log quiet: the load test prints its own numbers, and one line
    # per request would drown them.
    def log_message(self, fmt: str, *args) -> None:  # noqa: A003
        pass

    def do_GET(self) -> None:  # noqa: N802
        if self.path.rstrip("/") in ("/v1/models", "/models"):
            self._json(
                {
                    "object": "list",
                    "data": [{"id": "mock", "object": "model", "owned_by": "paca"}],
                }
            )
            return
        if self.path in ("/healthz", "/"):
            self._json({"status": "ok"})
            return
        self._json({"error": {"message": "not found"}}, status=404)

    def do_POST(self) -> None:  # noqa: N802
        if not self.path.rstrip("/").endswith("/chat/completions"):
            self._json({"error": {"message": "not found"}}, status=404)
            return
        length = int(self.headers.get("content-length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        try:
            request = json.loads(raw or b"{}")
        except json.JSONDecodeError:
            self._json({"error": {"message": "invalid json"}}, status=400)
            return

        model = request.get("model") or "mock"
        reply, echo = self._reply_for(request)
        if request.get("stream"):
            self._stream(model, reply, echo)
        else:
            self._json(self._completion(model, reply))

    def _reply_for(self, request: dict) -> tuple[str, bool]:
        """PARAGRAPH, unless the turn asks to see its own instructions."""
        messages = request.get("messages") or []
        last_user = next(
            (m for m in reversed(messages) if m.get("role") == "user"), None
        )
        asked = str((last_user or {}).get("content") or "")
        if ECHO_TOOLS_MARKER in asked:
            names = sorted(
                str((tool.get("function") or {}).get("name") or "")
                for tool in request.get("tools") or []
            )
            names = [name for name in names if name]
            return ("\n".join(names) if names else "[[paca-echo-tools:none]]"), True
        needle = ECHO_NEEDLE_RE.search(asked)
        if needle is None and ECHO_MARKER not in asked:
            return PARAGRAPH, False
        system = "\n\n".join(
            str(m.get("content") or "") for m in messages if m.get("role") == "system"
        ).strip()
        if not system:
            return PARAGRAPH, True
        if needle is not None:
            return _excerpt(system, needle.group(1).strip()), True
        return system[:ECHO_LIMIT], True

    # ------------------------------------------------------------------

    def _completion(self, model: str, reply: str) -> dict:
        return {
            "id": "chatcmpl-mock",
            "object": "chat.completion",
            "created": int(time.time()),
            "model": model,
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": reply},
                    "finish_reason": "stop",
                }
            ],
            "usage": {
                "prompt_tokens": 32,
                "completion_tokens": len(reply.split()),
                "total_tokens": 32 + len(reply.split()),
            },
        }

    def _stream(self, model: str, reply: str, echo: bool = False) -> None:
        self.send_response(200)
        self.send_header("content-type", "text/event-stream")
        self.send_header("cache-control", "no-cache")
        # No content-length and no chunked encoding: the body ends when
        # the connection does, so this response must not be kept alive.
        self.send_header("connection", "close")
        self.end_headers()
        self.close_connection = True

        created = int(time.time())

        def event(payload: dict) -> None:
            self.wfile.write(b"data: " + json.dumps(payload).encode() + b"\n\n")
            self.wfile.flush()

        # The role chunk first, exactly like the real API: chatloop's parser
        # keys on `choices[0].delta`, so this is also what proves the stream
        # opened before the first token exists.
        event(
            {
                "id": "chatcmpl-mock",
                "object": "chat.completion.chunk",
                "created": created,
                "model": model,
                "choices": [{"index": 0, "delta": {"role": "assistant"}, "finish_reason": None}],
            }
        )
        # ECHO_SLICE: an echoed prompt is one long block of text, and the
        # turn persists one event per streamed piece.
        for piece in chunks(reply, ECHO_SLICE if echo else 8):
            if TOKEN_MS > 0:
                time.sleep(TOKEN_MS / 1000.0)
            event(
                {
                    "id": "chatcmpl-mock",
                    "object": "chat.completion.chunk",
                    "created": created,
                    "model": model,
                    "choices": [{"index": 0, "delta": {"content": piece}, "finish_reason": None}],
                }
            )
        event(
            {
                "id": "chatcmpl-mock",
                "object": "chat.completion.chunk",
                "created": created,
                "model": model,
                "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
            }
        )
        event(
            {
                "id": "chatcmpl-mock",
                "object": "chat.completion.chunk",
                "created": created,
                "model": model,
                "choices": [],
                "usage": {"prompt_tokens": 32, "completion_tokens": 20, "total_tokens": 52},
            }
        )
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

    def _json(self, payload: dict, status: int = 200) -> None:
        raw = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)


class Server(ThreadingHTTPServer):
    """A stub that must survive the load test's connection burst.

    socketserver's default accept queue is 5, so anything past the
    fifth simultaneous connection is reset by the kernel -- 50 parallel
    conversations would lose most of their requests.
    """

    daemon_threads = True
    request_queue_size = 128


def main() -> int:
    server = Server(("0.0.0.0", PORT), Handler)
    print(
        f"mock-llm listening on :{PORT} ({TOKEN_MS} ms/token, "
        f"{len(chunks(PARAGRAPH))} chunks)",
        file=sys.stderr,
        flush=True,
    )
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
