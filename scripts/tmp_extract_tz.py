import sys

try:
    from pypdf import PdfReader
except ImportError:  # pragma: no cover
    try:
        from PyPDF2 import PdfReader
    except ImportError:
        print("NO_PYPDF")
        sys.exit(1)

path = "/mnt/c/Users/89267/Downloads/ТЗ_Paca_чат-RAG_агенты Copy часть 2.pdf"
reader = PdfReader(path)
print("PAGES", len(reader.pages))
out = []
for i, page in enumerate(reader.pages):
    out.append(f"\n=== page {i + 1} ===\n" + (page.extract_text() or ""))
text = "".join(out)
with open("/tmp/tz_part2.txt", "w", encoding="utf-8") as fh:
    fh.write(text)
print("WROTE", len(text))
