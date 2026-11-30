# Cheap first OCR tier of document automation.
#
# Tesseract and its Russian traineddata are system packages: pytesseract only
# shells out to the binary, so the language files must be in the image. The
# apt lists are dropped in the same layer to keep the image small.
FROM python:3.12-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    DOC_WORKER_OCR_LANG=rus+eng

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        tesseract-ocr \
        tesseract-ocr-rus \
        tesseract-ocr-eng \
        libgomp1 \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt

COPY app ./app

# The worker needs no write access anywhere: it renders, reads and answers.
RUN useradd --system --create-home --uid 10001 worker \
    && chown -R worker:worker /app
USER worker

EXPOSE 8080

CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8080"]
