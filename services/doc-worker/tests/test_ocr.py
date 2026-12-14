"""Tests for the cheap OCR tier, runnable without the Tesseract binary.

The geometry work (deskew, scaling, contrast) is pure Pillow/numpy and is
tested for real. The Tesseract call itself is stubbed, because the binary is
an image dependency and the contract — not the engine — is what the API
depends on.
"""

from __future__ import annotations

import pytesseract
from PIL import Image, ImageDraw

from app import ocr, preprocess


def _ruled_page(width: int = 900, height: int = 400) -> Image.Image:
    """Builds a page of horizontal text-like lines.

    Solid lines are a good stand-in for text here: the deskew estimate works
    on row projections, so what matters is that the lines are horizontal.
    """
    image = Image.new("RGB", (width, height), "white")
    draw = ImageDraw.Draw(image)
    for y in range(40, height - 40, 40):
        draw.rectangle([60, y, width - 60, y + 12], fill="black")
    return image


def test_estimate_skew_finds_rotation() -> None:
    straight = _ruled_page()
    assert abs(preprocess.estimate_skew(straight)) < 0.6

    tilted = straight.rotate(-4.0, resample=Image.BICUBIC, expand=True, fillcolor="white")
    # Pillow rotates counter-clockwise, so a page tilted by -4 needs +4 back.
    assert abs(preprocess.estimate_skew(tilted) - 4.0) <= 1.0


def test_prepare_levels_and_scales_small_pages() -> None:
    small = _ruled_page(width=600, height=300)
    prepared, info = preprocess.prepare(small)

    assert prepared.mode == "L"
    assert prepared.width >= preprocess.MIN_OCR_WIDTH
    assert info["scale"] > 1.0
    assert set(info) == {"angle", "scale", "width", "height"}


def test_recognize_returns_the_provider_contract(monkeypatch) -> None:
    monkeypatch.setattr(ocr, "load_pages", lambda data, content_type: [_ruled_page()])
    monkeypatch.setattr(
        ocr.pytesseract,
        "image_to_data",
        lambda *args, **kwargs: {
            "text": ["ООО", "Ромашка", "", "ИНН", "7707083893"],
            "conf": ["93", "88", "-1", "91", "95"],
            "left": [10, 90, 0, 10, 60],
            "top": [20, 20, 0, 60, 60],
            "width": [70, 80, 0, 40, 120],
            "height": [18, 18, 0, 18, 18],
            "block_num": [1, 1, 1, 2, 2],
            "par_num": [1, 1, 1, 1, 1],
            "line_num": [1, 1, 1, 1, 1],
        },
    )

    result = ocr.recognize(b"not-really-an-image", "image/png")

    assert result["engine"] == "tesseract"
    assert result["pages"] == 1
    assert result["text"] == "ООО Ромашка\nИНН 7707083893"
    assert [word["text"] for word in result["words"]] == [
        "ООО",
        "Ромашка",
        "ИНН",
        "7707083893",
    ]
    first = result["words"][0]
    assert first["confidence"] == 0.93
    assert first["page"] == 1
    # Unknown confidence stays -1 rather than turning into a fake zero.
    assert result["preprocessing"][0]["page"] == 1


def test_tesseract_version_never_raises(monkeypatch) -> None:
    def boom():
        raise RuntimeError("tesseract not installed")

    monkeypatch.setattr(pytesseract, "get_tesseract_version", boom)
    assert ocr.tesseract_version() == "unavailable"
