"""HTTP surface of the document worker.

Two endpoints, one contract each: `/ocr` reads a scan locally, `/pdf-text`
returns the text layer of a PDF that already has one. Both answer exactly what
the paid providers answer, so the API picks a tier without a special case.

The worker is internal: it sits on the compose network and is called only by
the API service, with a shared token when one is configured.
"""

from __future__ import annotations

import os
import re

from fastapi import Depends, FastAPI, File, Header, HTTPException, UploadFile

from .ocr import recognize, tesseract_version
from .pdftext import extract_words

# Requests above this size are rejected before touching the PDF engine; the
# API's own attachment limit is lower, so this is only a safety net.
DEFAULT_MAX_BYTES = 60 << 20

# The deployment spells limits the way its other services do ("60MiB"), so the
# ceiling is parsed rather than int()-ed: a bare number stays plain bytes, and a
# value nobody can read falls back to the default instead of refusing to boot.
_SIZE_RE = re.compile(r"^(\d+(?:\.\d+)?)\s*([a-z]*)$")
_SIZE_UNITS = {
    "": 1,
    "b": 1,
    "k": 1 << 10,
    "kb": 1 << 10,
    "kib": 1 << 10,
    "m": 1 << 20,
    "mb": 1 << 20,
    "mib": 1 << 20,
    "g": 1 << 30,
    "gb": 1 << 30,
    "gib": 1 << 30,
}


def parse_size(value: str, default: int) -> int:
    """Parses a byte ceiling written as digits or with a unit suffix."""
    match = _SIZE_RE.match((value or "").strip().lower())
    if not match:
        return default
    scale = _SIZE_UNITS.get(match.group(2))
    if scale is None:
        return default
    return int(float(match.group(1)) * scale)


MAX_BYTES = parse_size(os.environ.get("DOC_WORKER_MAX_BYTES", ""), DEFAULT_MAX_BYTES)

# Shared secret with the API. Empty disables the check, which is what local
# development over the compose network uses; production sets it.
TOKEN = os.environ.get("DOC_WORKER_TOKEN", "")

app = FastAPI(title="interstorm-doc-worker", version="0.1.0")


def require_token(authorization: str | None = Header(default=None)) -> None:
    """Accepts only the API service when a token is configured."""
    if not TOKEN:
        return
    if authorization != f"Bearer {TOKEN}":
        raise HTTPException(status_code=401, detail="invalid worker token")


async def _upload(file: UploadFile) -> tuple[bytes, str]:
    """Reads the upload once and enforces the size ceiling."""
    data = await file.read()
    if not data:
        raise HTTPException(status_code=400, detail="the file is empty")
    if len(data) > MAX_BYTES:
        raise HTTPException(
            status_code=413,
            detail=f"the file exceeds {MAX_BYTES} bytes",
        )
    return data, file.content_type or ""


@app.get("/health")
def health() -> dict:
    """Reports readiness and the Tesseract build the image carries."""
    return {"status": "ok", "engine": "tesseract", "version": tesseract_version()}


@app.post("/ocr", dependencies=[Depends(require_token)])
async def ocr(file: UploadFile = File(...)) -> dict:
    """Reads a scan with Tesseract and returns the OCR contract."""
    data, content_type = await _upload(file)
    try:
        return recognize(data, content_type)
    except ValueError as err:
        raise HTTPException(status_code=400, detail=str(err)) from err
    except Exception as err:  # pragma: no cover - engine failures
        raise HTTPException(status_code=500, detail=f"ocr failed: {err}") from err


@app.post("/pdf-text", dependencies=[Depends(require_token)])
async def pdf_text(file: UploadFile = File(...)) -> dict:
    """Returns the text layer's words with boxes; empty for a scan."""
    data, _ = await _upload(file)
    try:
        return extract_words(data)
    except Exception as err:  # pragma: no cover - malformed PDFs
        raise HTTPException(status_code=400, detail=f"not a readable PDF: {err}") from err
