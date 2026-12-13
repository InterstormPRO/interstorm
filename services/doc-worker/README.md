# doc-worker

The cheap first reading tier of document automation. It takes a scan (PDF or
image), levels it, and reads the text **locally**: no provider account, no
per-page charge. The Go API calls it before any paid engine and only escalates
when the answer is empty, so a good scan never costs anything.

Two endpoints, both `multipart/form-data` with the document in a part named
`file`:

| Endpoint | What it does | Route |
| --- | --- | --- |
| `POST /ocr` | Rasterises a PDF (or reads an image), deskews, normalises contrast, runs Tesseract | Go: `Recognize` |
| `POST /pdf-text` | Returns the words of the PDF's own text layer, with boxes | Go: `PDFWords` |
| `GET /health` | Liveness plus the installed Tesseract version | probes |

Both answer the same JSON contract, which is exactly
`platform/docauto.OCRResult` on the Go side:

```json
{
  "engine": "tesseract",
  "language": "rus+eng",
  "pages": 2,
  "text": "АКТ № 12 ...",
  "words": [
    { "text": "АКТ", "confidence": 0.93, "x": 120, "y": 240, "w": 64, "h": 28, "page": 1 }
  ],
  "preprocessing": [{ "angle": -1.5, "scale": 1.0, "width": 2480, "height": 3508 }]
}
```

`confidence` is `-1` when the engine does not report one (the text layer never
does). Boxes are in pixels of the **prepared** page, which is also what
`preprocessing` describes; the markup editor and the anchor extraction use them
to line template blocks up with what the reader saw.

## Why a separate service

The Go API keeps everything that decides *what the text means*: masks, rules,
anchors, field extraction, the provider chain and the escalation decision.
This service only turns bytes into text and boxes. That split is what lets the
expensive providers be optional rather than baked into the pipeline: swapping the
reader out never touches validation.

## Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `DOC_WORKER_TOKEN` | *(empty)* | Bearer token the API must present. Empty means no auth — only for a dev compose network. |
| `DOC_WORKER_OCR_LANG` | `rus+eng` | Tesseract language packs. The image installs `rus` and `eng`. |
| `DOC_WORKER_PSM` | `3` | Tesseract page segmentation mode. |
| `DOC_WORKER_MAX_BYTES` | `60MiB` | Largest document accepted; must stay at or below the API's own scan cap. |

## Development

```bash
docker build -t interstorm-doc-worker:latest services/doc-worker
docker run --rm -p 8080:8080 -e DOC_WORKER_TOKEN=dev interstorm-doc-worker:latest

# Read a scan:
curl -s -H 'Authorization: Bearer dev' -F file=@scan.pdf http://localhost:8080/ocr | jq '.text'
```

`DOC_WORKER_URL` empty on the API side skips this service entirely and starts
the chain at the paid engine, which is how an installation can run without it.

## Tests

```bash
docker run --rm -v "$PWD/services/doc-worker:/app" -w /app python:3.12-slim \
  sh -c 'pip install -q -r requirements.txt -r requirements-dev.txt && python -m pytest -q'
```

The suite does not need the Tesseract binary: the geometry (deskew, scaling,
contrast) is exercised for real on synthetic images and the engine call is
stubbed, so a CI job without the apt packages still covers the contract.

## Layout

- `app/preprocess.py` — rasterising, deskew by row-projection variance, contrast.
- `app/ocr.py` — Tesseract via `pytesseract`, words with boxes and pages.
- `app/pdftext.py` — text layer via `pdfminer.six`, words split by gaps.
- `app/main.py` — the HTTP surface, upload size cap, token check.
