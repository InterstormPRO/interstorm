"""Image preparation before OCR.

The worker exists because the paid providers must only see pages the local
tier could not read, so this tier has to be as good as it gets for free:
scans are rotated back to level, stretched to a comfortable resolution and
their contrast is normalised before Tesseract sees them.

Everything here works on Pillow images and numpy arrays only — no system
library beyond the ones the Dockerfile installs.
"""

from __future__ import annotations

import io

import numpy as np
from PIL import Image, ImageOps

# Tesseract is trained on roughly 300 dpi text and loses accuracy on small
# rasters, so a page rendered smaller than this is upscaled before reading.
TARGET_DPI = 300
MIN_OCR_WIDTH = 1200

# Scans are rarely rotated by more than a few degrees; a wider search would
# start "straightening" deliberately slanted stamp text.
MAX_DESKEW_DEGREES = 8.0
DESKEW_STEP_DEGREES = 0.5
DESKEW_MIN_ANGLE = 0.3

# Ink threshold used both for the skew estimate and for the contrast pass.
INK_THRESHOLD = 160

PDF_MAGIC = b"%PDF"


def is_pdf(data: bytes, content_type: str) -> bool:
    """Reports whether the upload is a PDF, by type or by magic bytes.

    The content type is what the caller says; the magic is what the file is.
    A provider that sends "application/octet-stream" must not turn a PDF into
    an unreadable image, so both are checked.
    """
    if content_type == "application/pdf":
        return True
    return data[:4] == PDF_MAGIC


def load_pages(data: bytes, content_type: str) -> list[Image.Image]:
    """Renders the document into one RGB image per page.

    PDF pages are rasterised with pypdfium2, which ships its own PDF engine —
    no poppler, no ghostscript, nothing to install on the host.
    """
    if is_pdf(data, content_type):
        return _render_pdf(data)
    image = Image.open(io.BytesIO(data))
    frames = getattr(image, "n_frames", 1)
    if frames > 1:
        # A multi-page TIFF is still one scan; OCR every frame.
        pages = []
        for index in range(frames):
            image.seek(index)
            pages.append(image.convert("RGB"))
        return pages
    return [image.convert("RGB")]


def _render_pdf(data: bytes) -> list[Image.Image]:
    import pypdfium2 as pdfium

    document = pdfium.PdfDocument(data)
    try:
        pages = []
        for index in range(len(document)):
            page = document[index]
            bitmap = page.render(scale=TARGET_DPI / 72)
            pages.append(bitmap.to_pil().convert("RGB"))
        return pages
    finally:
        document.close()


def estimate_skew(image: Image.Image) -> float:
    """Returns the rotation, in degrees, that levels the page.

    The page is projected onto the horizontal axis at a series of candidate
    angles; text lines produce sharp row-sum peaks only when they are truly
    horizontal, so the angle with the strongest peak is the deskew angle.
    Pillow's rotate() turns counter-clockwise, hence the sign.
    """
    sample = image.convert("L")
    if sample.width > 800:
        ratio = 800 / sample.width
        sample = sample.resize((800, max(1, int(sample.height * ratio))))

    ink = np.asarray(sample, dtype=np.uint8) < INK_THRESHOLD
    if ink.sum() < 50:
        return 0.0

    best_angle = 0.0
    best_score = -1.0
    angle = -MAX_DESKEW_DEGREES
    while angle <= MAX_DESKEW_DEGREES:
        rotated = np.asarray(
            sample.rotate(angle, resample=Image.BILINEAR, expand=False, fillcolor=255)
        )
        rows = (rotated < INK_THRESHOLD).sum(axis=1).astype(np.float64)
        score = float((rows * rows).sum())
        if score > best_score:
            best_score = score
            best_angle = angle
        angle += DESKEW_STEP_DEGREES
    return best_angle


def prepare(image: Image.Image) -> tuple[Image.Image, dict]:
    """Levels, scales and normalises one page for OCR.

    Returns the prepared page and what was done to it, so the caller can
    report the geometry it actually OCR'd and a human can tell a rotated scan
    from a straight one.
    """
    angle = estimate_skew(image)
    prepared = image
    if abs(angle) >= DESKEW_MIN_ANGLE:
        prepared = image.rotate(
            angle, resample=Image.BICUBIC, expand=True, fillcolor=(255, 255, 255)
        )

    scale = 1.0
    if prepared.width < MIN_OCR_WIDTH:
        scale = MIN_OCR_WIDTH / prepared.width
        prepared = prepared.resize(
            (MIN_OCR_WIDTH, max(1, int(prepared.height * scale))),
            Image.LANCZOS,
        )

    # Autocontrast handles the common grey-ish phone photo and light scanner
    # output without the artefacts that full binarisation introduces on
    # stamps and handwriting.
    grey = ImageOps.autocontrast(prepared.convert("L"), cutoff=1)
    return grey, {
        "angle": round(angle, 2),
        "scale": round(scale, 3),
        "width": grey.width,
        "height": grey.height,
    }
