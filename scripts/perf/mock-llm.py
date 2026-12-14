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
By default no tool call is emitted — the point of the stand is a bare model
turn. A message carrying ECHO_TOOLS_MARKER is answered with the names of the
tools the turn was offered, which is how the journey spec proves a bound
connection or plugin reaches the model without the stub having to call
anything.

A message carrying `[[interstorm-tool:<preset>]]` is the exception: the reply is a
real tool_calls response for one of TOOL_PRESETS, which the loop then executes
(Interstorm PRO's own MCP server runs it - the office presets really render and attach
the file). The preset is only used when the turn was offered that tool, and
only until the tool result comes back: the follow-up request, the one whose
messages end with the tool's output, is answered with the preset's `reply`.
That is what the artifact journey asserts a downloaded file against.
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
ECHO_MARKER = "[[interstorm-echo-context]]"
# [[interstorm-echo-context:<needle>]] answers with the prompt section holding that
# text instead of the whole prompt: the platform's system prompt is over a
# hundred kilobytes once every bundled skill is in it, and a journey asserting
# on one section does not need the rest of it in a chat bubble.
ECHO_NEEDLE_RE = re.compile(r"\[\[interstorm-echo-context:([^\]]{1,200})\]\]")
# "Which tools were you offered?": the reply is one name per line.
ECHO_TOOLS_MARKER = "[[interstorm-echo-tools]]"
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
# "Answer by calling a tool": [[interstorm-tool:<preset>]], see TOOL_PRESETS.
TOOL_MARKER_RE = re.compile(r"\[\[interstorm-tool:([a-z0-9_-]{1,40})\]\]")
# One entry per tool call a journey can ask for. `tool` is the name the model
# calls; `arguments` is what it passes; `reply` is the answer once the call has
# run. The office presets are the artifact journey's: the loop hands them to
# Interstorm PRO's MCP server, which renders the file and attaches it, so the test ends
# up downloading bytes this stub never saw.
TOOL_PRESETS = {
    "release-notes": {
        "tool": "create_document",
        "arguments": {
            "fileName": "release-notes",
            "title": "Release notes — 2026.11",
            "blocks": [
                {"type": "heading", "level": 2, "text": "What shipped"},
                {
                    "type": "bullets",
                    "items": [
                        "The sandbox switch is off by default in a dialog.",
                        "Agents build Word, PDF, Excel and PowerPoint files on the fast path.",
                    ],
                },
                {
                    "type": "paragraph",
                    "text": "Nothing is blocked; the freeze window opens on Friday.",
                },
            ],
        },
        "reply": "The release notes are ready: release-notes.docx is in this dialog.",
    },
    "quarterly-deck": {
        "tool": "create_presentation",
        "arguments": {
            "fileName": "quarterly-review",
            "title": "Quarterly review",
            "subtitle": "Q3 2026",
            "slides": [
                {"layout": "section", "title": "Where we are", "notes": "Two slides."},
                {
                    "title": "Revenue",
                    "bullets": ["ARR grew 18%", "Churn held at 1.2%"],
                },
                {"title": "What is next", "bullets": ["Ship the fast-path artifacts"]},
            ],
        },
        "reply": "The deck is ready: quarterly-review.pptx is in this dialog.",
    },
    "budget-sheet": {
        "tool": "create_spreadsheet",
        "arguments": {
            "fileName": "budget-2026",
            "sheets": [
                {
                    "name": "Budget",
                    "header": ["Line", "Plan", "Actual"],
                    "rows": [
                        ["Infrastructure", 1200, 1180],
                        ["Salaries", 9000, 9050],
                    ],
                }
            ],
        },
        "reply": "The budget is ready: budget-2026.xlsx is in this dialog.",
    },
}


def _excerpt(prompt: str, needle: str) -> str:
    """The prompt's section around needle, or a marker saying it is absent."""
    index = prompt.find(needle)
    if index < 0:
        return f"[[interstorm-echo-miss:{needle}]]"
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


def _marker_turn(messages: list) -> tuple[int, dict | None]:
    """The last user message carrying a tool marker, and its preset.

    The preset is None for an unknown name: a typo in a spec's marker should
    read as an ordinary turn, not as a call to a tool nobody defined.
    """
    marker_at, preset = -1, None
    for index, message in enumerate(messages):
        if message.get("role") != "user":
            continue
        found = TOOL_MARKER_RE.search(str(message.get("content") or ""))
        if found is not None:
            marker_at, preset = index, TOOL_PRESETS.get(found.group(1))
    return marker_at, preset


def _has_tool_result(messages: list, marker_at: int) -> bool:
    """Whether the loop has already run a tool for the marked turn."""
    return any(m.get("role") == "tool" for m in messages[marker_at + 1 :])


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
                    "data": [{"id": "mock", "object": "model", "owned_by": "interstorm"}],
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
        tool = self._tool_request(request)
        if tool is not None:
            arguments = json.dumps(tool["arguments"])
            if request.get("stream"):
                self._stream_tool_call(model, tool["tool"], arguments)
            else:
                self._json(self._tool_completion(model, tool["tool"], arguments))
            return
        reply, echo = self._reply_for(request)
        if request.get("stream"):
            self._stream(model, reply, echo)
        else:
            self._json(self._completion(model, reply))

    def _tool_request(self, request: dict) -> dict | None:
        """The preset whose call this turn should make, or None for a text reply."""
        messages = request.get("messages") or []
        marker_at, preset = _marker_turn(messages)
        if preset is None:
            return None
        # The loop re-asks after running the call, with the tool's output
        # appended. Answering that with the same call again would burn through
        # the loop's iteration cap, so the second round is text (see
        # _reply_for).
        if _has_tool_result(messages, marker_at):
            return None
        # Never invent a tool: a preset is only used when the platform
        # advertised that tool for this turn.
        offered = {
            str((tool.get("function") or {}).get("name") or "")
            for tool in request.get("tools") or []
        }
        return preset if preset["tool"] in offered else None

    def _reply_for(self, request: dict) -> tuple[str, bool]:
        """PARAGRAPH, unless the turn asks to see its own instructions."""
        messages = request.get("messages") or []
        marker_at, preset = _marker_turn(messages)
        if preset is not None and _has_tool_result(messages, marker_at):
            # The call the marker asked for has run: its result is the last
            # message and the preset's reply is the answer a person reads.
            return preset["reply"], False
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
            return ("\n".join(names) if names else "[[interstorm-echo-tools:none]]"), True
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
        event = self._open_sse()

        created = int(time.time())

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

    def _tool_completion(self, model: str, name: str, arguments: str) -> dict:
        """The tool_calls answer of a non-streaming turn (see TOOL_PRESETS)."""
        return {
            "id": "chatcmpl-mock",
            "object": "chat.completion",
            "created": int(time.time()),
            "model": model,
            "choices": [
                {
                    "index": 0,
                    "message": {
                        "role": "assistant",
                        "content": None,
                        "tool_calls": [
                            {
                                "id": "call_mock_1",
                                "type": "function",
                                "function": {"name": name, "arguments": arguments},
                            }
                        ],
                    },
                    "finish_reason": "tool_calls",
                }
            ],
            "usage": {"prompt_tokens": 32, "completion_tokens": 0, "total_tokens": 32},
        }

    def _stream_tool_call(self, model: str, name: str, arguments: str) -> None:
        """Streams one tool call the way a provider splits its arguments.

        chatloop assembles a call by index and concatenates `function.name` and
        `function.arguments`, so the name is sent exactly once and the JSON is
        cut into pieces with no token delay: a tool call is not something a
        person reads, and the e2e journey should not wait 15 ms per fragment.
        """
        event = self._open_sse()
        created = int(time.time())

        def chunk(delta: dict, finish_reason: str | None = None) -> None:
            event(
                {
                    "id": "chatcmpl-mock",
                    "object": "chat.completion.chunk",
                    "created": created,
                    "model": model,
                    "choices": [
                        {"index": 0, "delta": delta, "finish_reason": finish_reason}
                    ],
                }
            )

        chunk({"role": "assistant"})
        chunk(
            {
                "tool_calls": [
                    {
                        "index": 0,
                        "id": "call_mock_1",
                        "type": "function",
                        "function": {"name": name, "arguments": ""},
                    }
                ]
            }
        )
        for piece in chunks(arguments, 64):
            chunk({"tool_calls": [{"index": 0, "function": {"arguments": piece}}]})
        chunk({}, "tool_calls")
        event(
            {
                "id": "chatcmpl-mock",
                "object": "chat.completion.chunk",
                "created": created,
                "model": model,
                "choices": [],
                "usage": {"prompt_tokens": 32, "completion_tokens": 0, "total_tokens": 32},
            }
        )
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

    def _open_sse(self):
        """Opens a text/event-stream response; returns its event writer."""
        self.send_response(200)
        self.send_header("content-type", "text/event-stream")
        self.send_header("cache-control", "no-cache")
        # No content-length and no chunked encoding: the body ends when
        # the connection does, so this response must not be kept alive.
        self.send_header("connection", "close")
        self.end_headers()
        self.close_connection = True

        def event(payload: dict) -> None:
            self.wfile.write(b"data: " + json.dumps(payload).encode() + b"\n\n")
            self.wfile.flush()

        return event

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
