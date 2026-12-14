---
name: artifact-builder
description: Build a real file — a Word report, a spreadsheet, a slide deck, a PDF, a chart or picture, an HTML page — instead of describing it. Plan the steps first, produce the files with the sandbox's Python libraries, read them back to check they open, and leave them in the working directory so Interstorm PRO attaches them to the conversation (and to the task, when the conversation belongs to one). Use when the user asks for a document, report, presentation, chart, sheet, image, page or export.
triggers:
  - /artifact-builder
---

Some answers are worth more as a file than as prose: a quarterly report, a sales chart, a sheet of computed figures, a slide deck, a one-page PDF. Interstorm PRO can produce that file for real, and puts it into the conversation as an attachment the user can preview and download.

## Two ways to produce the file

**Without the sandbox (the fast path).** `create_document` (Word `.docx` or `.pdf`), `create_spreadsheet` (`.xlsx` or `.csv`) and `create_presentation` (`.pptx`) build the file inside the chat process and attach it to the conversation. No filesystem and no code execution are involved, so they work in every conversation, including the ones where the sandbox toggle is off. Content is passed as structured blocks/sheets/slides — not as a script. Use them for a report, a letter, an instruction, a price list, a budget, a table or a deck built from what you already know or were told.

**In the sandbox.** When the file needs real computation — data from an attached file or a query, charts, images, a deck that embeds plots — escalate to the sandbox (Code Interpreter toggle) and follow this skill: plan, script the file with the Python libraries below, read it back, refine. The `create_*` tools stay available there too, so a first draft from the fast path can be improved with computed numbers or pictures.

Do not answer either request with an Interstorm PRO doc (`write_doc`) or a Markdown file: the person asked for a file, so the deliverable is the file.

## When this applies

- The user asks for a document, report, presentation, spreadsheet, chart, diagram image, picture, PDF or a small HTML page.
- The user says "make me", "build", "generate", "export" — anything whose best form is a file rather than a paragraph.
- A ```mermaid fence or a ```html fence in the reply is enough when the request is conversational and nothing needs to persist. Reach for this skill when the file itself is the deliverable.

## Pick the format and its library

| The user wants | Produce | Library |
| --- | --- | --- |
| Word document, report | `.docx` | `docx` (python-docx) |
| Spreadsheet, table of figures | `.xlsx` | `openpyxl` (or `pandas` + `to_excel`) |
| Slides, deck, presentation | `.pptx` | `pptx` (python-pptx) |
| Printable document, signed-off export | `.pdf` | `reportlab` |
| Chart, plot, diagram | `.png` | `matplotlib` |
| Edited/cropped/converted image, thumbnail | `.png`/`.jpg` | `PIL` (Pillow) |
| Data for a tool the reader will feed elsewhere | `.csv` | `pandas`/`csv` |
| One-page summary shown in the app | `.html` | hand-written, self-contained |

Do not generate `.doc`/`.xls`/`.ppt` (the pre-2007 binary formats): no library here writes them, and neither does anything that opens this conversation.

## The plan comes first

Open the reply with a numbered plan — the reader should be able to stop you before you spend a long turn on the wrong report:

1. Where the data comes from (an attached file, a query, a value the user gave).
2. What is computed from it.
3. Which files are produced, and with which library.
4. How each file will be checked.

Then execute the steps one at a time, in order, with real tool calls — not one script that does everything at the end.

## Building

- **Data to figures**: pandas for the table work, matplotlib for the plots. Save each figure with `fig.savefig("sales.png", dpi=150, bbox_inches="tight")` before any `plt.show()`. One figure per file; a deck or a report embeds them, it does not re-plot.
- **Report to docx**: python-docx. Give the document a title and a heading per section, and insert the chart PNGs with `document.add_picture("sales.png", width=Inches(6))`.
- **Sheet to xlsx**: openpyxl (a plain `DataFrame.to_excel` is fine for one table). Freeze the header row and set column widths so it opens readable.
- **Deck to pptx**: python-pptx. Start from the default template (`Presentation()`), one idea per slide, a real title placeholder, and charts as full-width pictures: `slide.shapes.add_picture("sales.png", Inches(0.8), Inches(1.6), width=Inches(8.4))`. Set `slide.shapes.title.text` rather than adding a bare textbox where a placeholder exists, so the outline view stays sane. Write speaker notes with `slide.notes_slide.notes_text_frame.text` when the reader needs the argument, not just the numbers.
- **PDF with reportlab**: build it from a `platypus` document (`SimpleDocTemplate` + `Paragraph`/`Table`/`Image`) rather than raw canvas coordinates — it paginates itself. Register a Unicode TTF (`pdfmetrics.registerFont(TTFont(...))`) before writing Cyrillic or any non-Latin text, otherwise the glyphs come out as black boxes. Keep images at `width=15*cm` inside the frame width.
- **Images with Pillow**: `Image.open`/`Image.new`, then `save` with an explicit format (`format="PNG"`); for a JPEG always convert to `RGB` first, since alpha cannot be saved. Downscale photos to a sane width (1600 px) instead of shipping a 12 MP file.
- **Page to HTML**: one self-contained file — styles inline or in a single `<style>` block, no external requests. It is shown in a sandboxed iframe with no network access.
- **Diagram**: a ```mermaid fenced block in the reply renders as a diagram; a diagram you generate as an image belongs inside the report, not in the reply.
- **Files the person attached** are already on disk, in `.attachments/` of the working directory — the `.goosehints` block named "Attached files" lists each one by its exact path, size and type, so take the name from there instead of guessing it: a delivered name is the upload's base name plus a short id suffix (`sales-3f2a1c9d.csv`). Read them with the same libraries (`pandas.read_csv(".attachments/sales-3f2a1c9d.csv")`, `docx.Document(".attachments/brief-77aa10ef.docx")`) instead of asking for their contents. Never write output in there: that directory holds their input, and a file placed in it is not collected as one of this turn's artifacts.
- Write every file into the current working directory with a short, descriptive, lowercase name (`sales-report-2026-q1.docx`, `q1-deck.pptx`, `q1-chart.png`). Files this turn wrote are attached automatically; one left in a subdirectory is still attached, but a name nobody can read is not one anybody will open.
- The automatic attachment has limits: at most 12 files per turn and 8 MB per file. Everything above is attached to the conversation; when the conversation belongs to a task, the same files are also attached to that task, so the reader finds them there too. Do not upload anything yourself — leaving the file in the working directory is the whole mechanism.

## Check before you present

- Open each file back up: `docx.Document(path)`, `openpyxl.load_workbook(path)`, `pptx.Presentation(path)`, `PIL.Image.open(path)` — and assert its size is greater than 0.
- For a PDF, read the text out of it again (`pdfminer.high_level.extract_text`) and assert a known heading is present; a PDF that opens but says nothing is the classic reportlab failure.
- For a docx report, count the inline shapes (the embedded images) and the paragraphs; for a sheet, read the header row and the row count; for a deck, assert `len(prs.slides)` and that every slide has a title.
- If a check fails, fix the script and run it again. Do not present a file you have not read back.

## In the final answer

Name the files you produced and say in one line what each contains. Announce a file as delivered only once it has actually appeared among the conversation's attachments — the ones written into the working directory are attached after the turn's last tool call, and a `create_*` tool that returned no attachment produced no file. When a file did not arrive, say plainly which one and why (too large for one turn to carry, the workspace could not be read, the turn failed) rather than leaving the reader waiting for a document that never comes. Do not paste a long code listing into the reply — the code is the means, the file is the answer. If the user only wanted a quick look, a short mermaid diagram or a small HTML block in the reply is the better answer; say so, and keep the file for when it is actually needed.
