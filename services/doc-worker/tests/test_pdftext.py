"""Tests for the text-layer reader.

pdfminer objects are not constructed here: the two helpers take the objects
pdfminer produces, so the tests drive the public entry point with a tiny real
PDF built by reportlab-free means — a hand-written minimal PDF.
"""

from __future__ import annotations

from app.pdftext import _page_lines, extract_words

# A minimal single-page PDF with the text "ИНН 7707083893" is impractical to
# hand-encode, so the reader is exercised on an empty page: the interesting
# property is that a document with no text layer answers empty instead of
# failing, which is exactly what the markup editor relies on to fall back to
# the structural view.
MINIMAL_PDF = b"""%PDF-1.4
1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj
2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj
3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj
trailer<</Root 1 0 R>>
%%EOF
"""


def test_pdf_without_text_layer_answers_empty() -> None:
    result = extract_words(MINIMAL_PDF)
    assert result["pages"] == 1
    assert result["words"] == []
    assert result["text"] == ""


def test_page_lines_sorts_by_page_then_top_down() -> None:
    words = [
        {"text": "второй", "page": 1, "x": 10, "y": 100},
        {"text": "первый", "page": 1, "x": 10, "y": 200},
        {"text": "рядом", "page": 1, "x": 60, "y": 200},
        {"text": "оборот", "page": 2, "x": 10, "y": 200},
    ]
    assert _page_lines(words) == ["первый рядом", "второй", "оборот"]
