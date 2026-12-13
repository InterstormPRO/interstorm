"""Tesseract reading of a scan, page by page.

The response is the same contract the paid providers return — plain text plus
words with boxes, confidence and page number — so the API can treat this tier
as one recogniser among several instead of a special case.
"""

from __future__ import annotations

import os

import pytesseract
from pytesseract import Output

from .preprocess import load_pages, prepare

# Russian and English are both on nearly every document Interstorm PRO sees; a page in
# another language still reads, only worse, and the paid tier covers it.
LANG = os.environ.get("DOC_WORKER_OCR_LANG", "rus+eng")

# Automatic page segmentation: Tesseract's own layout analysis, which is what
# forms with tables and stamps need.
PAGE_SEGMENTATION = os.environ.get("DOC_WORKER_PSM", "3")


def recognize(data: bytes, content_type: str) -> dict:
    """Reads every page of the document and returns the OCR contract."""
    pages = load_pages(data, content_type)
    if not pages:
        raise ValueError("the document has no pages")

    words: list[dict] = []
    lines: list[str] = []
    prepared_pages: list[dict] = []
    for number, page in enumerate(pages, start=1):
        prepared, info = prepare(page)
        line_texts, page_words = _read_page(prepared, number)
        words.extend(page_words)
        lines.extend(line_texts)
        info["page"] = number
        prepared_pages.append(info)

    return {
        "engine": "tesseract",
        "language": LANG,
        "pages": len(pages),
        # Lines are joined with a newline so the text keeps the document's
        # reading order; the API stores this verbatim as the recognised text.
        "text": "\n".join(line for line in lines if line),
        "words": words,
        "preprocessing": prepared_pages,
    }


def _read_page(image, page: int) -> tuple[list[str], list[dict]]:
    """Runs Tesseract on one prepared page.

    Words are returned with their line identity so the caller can rebuild
    lines in reading order without a second pass over the layout.
    """
    data = pytesseract.image_to_data(
        image,
        lang=LANG,
        config=f"--psm {PAGE_SEGMENTATION}",
        output_type=Output.DICT,
    )

    words: list[dict] = []
    lines: dict[tuple[int, int, int], list[str]] = {}
    for index, raw in enumerate(data["text"]):
        word = (raw or "").strip()
        if not word:
            continue
        confidence = float(data["conf"][index])
        words.append(
            {
                "text": word,
                # Tesseract reports 0..100, or -1 when it has no opinion;
                # the contract uses -1 for "unknown" like the other engines.
                "confidence": round(confidence / 100, 4) if confidence >= 0 else -1.0,
                "x": float(data["left"][index]),
                "y": float(data["top"][index]),
                "w": float(data["width"][index]),
                "h": float(data["height"][index]),
                "page": page,
            }
        )
        key = (data["block_num"][index], data["par_num"][index], data["line_num"][index])
        lines.setdefault(key, []).append(word)

    return [" ".join(parts) for parts in lines.values()], words


def tesseract_version() -> str:
    """Returns the installed Tesseract version for the health check."""
    try:
        return str(pytesseract.get_tesseract_version())
    except Exception:  # pragma: no cover - only when the binary is missing
        return "unavailable"
