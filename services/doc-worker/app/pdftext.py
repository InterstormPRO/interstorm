"""Word boxes from a PDF's own text layer.

Used when the API needs the geometry of a document it did not read itself —
for example the rendered template behind the markup editor, where a click has
to be turned back into a paragraph. A scan has no text layer, so an empty
result is a normal answer, not an error: it means the caller has to fall back
to OCR.
"""

from __future__ import annotations

import io

from pdfminer.high_level import extract_pages
from pdfminer.layout import LAParams, LTChar, LTTextContainer, LTTextLine

# A gap wider than this fraction of the character height starts a new word;
# pdfminer gives characters, not words, so the split is ours to make.
WORD_GAP_FACTOR = 0.25


def extract_words(data: bytes) -> dict:
    """Returns pages, words with boxes and the joined text of a PDF."""
    words: list[dict] = []
    pages = 0
    for number, page in enumerate(
        extract_pages(io.BytesIO(data), laparams=LAParams(detect_vertical=False)),
        start=1,
    ):
        pages = number
        for element in page:
            if not isinstance(element, LTTextContainer):
                continue
            for line in element:
                if isinstance(line, LTTextLine):
                    words.extend(_line_words(line, number))

    return {
        "engine": "pdf-text",
        "pages": pages,
        "words": words,
        "text": "\n".join(_page_lines(words)),
    }


def _line_words(line: LTTextLine, page: int) -> list[dict]:
    """Splits one text line into words with their bounding boxes."""
    words: list[dict] = []
    current: list[LTChar] = []

    def flush() -> None:
        if not current:
            return
        text = "".join(char.get_text() for char in current).strip()
        if text:
            words.append(
                {
                    "text": text,
                    # A text layer carries no confidence: the glyphs were
                    # placed by the producer, they were not recognised.
                    "confidence": -1.0,
                    "x": min(char.x0 for char in current),
                    "y": min(char.y0 for char in current),
                    "w": max(char.x1 for char in current) - min(char.x0 for char in current),
                    "h": max(char.y1 for char in current) - min(char.y0 for char in current),
                    "page": page,
                }
            )
        current.clear()

    previous: LTChar | None = None
    for element in line:
        if not isinstance(element, LTChar) or not element.get_text().strip():
            continue
        if previous is not None:
            gap = element.x0 - previous.x1
            if gap > previous.height * WORD_GAP_FACTOR:
                flush()
        current.append(element)
        previous = element
    flush()
    return words


def _page_lines(words: list[dict]) -> list[str]:
    """Rebuilds reading order: page, then top to bottom, then left to right."""
    order: dict[tuple[int, int], list[dict]] = {}
    for word in words:
        # Rounding the top edge groups words of the same visual line without
        # depending on pdfminer's internal line objects.
        order.setdefault((word["page"], round(word["y"])), []).append(word)

    lines = []
    for key in sorted(order, key=lambda item: (item[0], -item[1])):
        line = sorted(order[key], key=lambda word: word["x"])
        lines.append(" ".join(word["text"] for word in line))
    return lines
