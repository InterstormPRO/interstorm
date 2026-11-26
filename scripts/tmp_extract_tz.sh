#!/usr/bin/env bash
# Temporary helper (phase 3 implementation): extract the customer ТЗ text
# from its PDF so it can be quoted in docs and matched against the code.
set -euo pipefail

src="/mnt/c/Users/89267/Downloads/ТЗ_Paca_чат-RAG_агенты Copy часть 2.pdf"
dst_dir="/home/aleksey/paca/.tmp-tz"
mkdir -p "$dst_dir"
cp "$src" "$dst_dir/tz2.pdf"

docker run --rm \
  -v "$dst_dir":/pdf:ro \
  -v /home/aleksey/paca/.tmp-tz:/out \
  python:3.12-slim \
  bash -c 'pip install --quiet pypdf && python - <<PY
from pypdf import PdfReader

reader = PdfReader("/pdf/tz2.pdf")
parts = []
for i, page in enumerate(reader.pages):
    parts.append("\n=== page %d ===\n" % (i + 1))
    parts.append(page.extract_text() or "")
text = "".join(parts)
with open("/out/tz2.txt", "w", encoding="utf-8") as fh:
    fh.write(text)
print("pages", len(reader.pages), "chars", len(text))
PY'
