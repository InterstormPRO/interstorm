"""Local OpenAI-compatible transcription stub for development and E2E tests."""

import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class MockSTTHandler(BaseHTTPRequestHandler):
    def do_GET(self) -> None:
        if self.path == "/healthz":
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(b'{"status":"ok"}')
            return
        self.send_error(404)

    def do_POST(self) -> None:
        if self.path != "/v1/audio/transcriptions":
            self.send_error(404)
            return
        if not self.headers.get("Authorization", "").startswith("Bearer "):
            self.send_error(401)
            return

        length = int(self.headers.get("Content-Length", "0"))
        remaining = length
        while remaining > 0:
            chunk = self.rfile.read(min(remaining, 64 * 1024))
            if not chunk:
                break
            remaining -= len(chunk)

        payload = json.dumps(
            {
                "text": "Mock meeting transcript.",
                "language": "en",
                "duration": 1.0,
                "segments": [
                    {"start": 0.0, "end": 1.0, "text": "Mock meeting transcript."}
                ],
            }
        ).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, format: str, *args: object) -> None:
        return


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", 8000), MockSTTHandler).serve_forever()
