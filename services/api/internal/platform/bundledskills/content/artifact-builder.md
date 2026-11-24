---
name: artifact-builder
description: Build a real file — a report, a spreadsheet, a chart, an HTML page — instead of describing it. Plan the steps first, produce the files with the sandbox's Python libraries, read them back to check they open, and leave them in the working directory so Paca attaches them to the conversation. Use when the user asks for a document, report, chart, sheet, page or export.
triggers:
  - /artifact-builder
---

Some answers are worth more as a file than as prose: a quarterly report, a sales chart, a sheet of computed figures, a one-page HTML summary. This sandbox can produce that file for real, and Paca puts whatever this turn writes into the conversation as an attachment the user can preview and download.

## When this applies

- The user asks for a document, report, presentation, spreadsheet, chart, diagram image, PDF or a small HTML page.
- The user says "make me", "build", "generate", "export" — anything whose best form is a file rather than a paragraph.
- A ```mermaid fence or a ```html fence in the reply is enough when the request is conversational and nothing needs to persist. Reach for this skill when the file itself is the deliverable.

## The plan comes first

Open the reply with a numbered plan — the reader should be able to stop you before you spend a long turn on the wrong report:

1. Where the data comes from (an attached file, a query, a value the user gave).
2. What is computed from it.
3. Which files are produced, and with which library.
4. How each file will be checked.

Then execute the steps one at a time, in order, with real tool calls — not one script that does everything at the end.

## Building

- **Data to figures**: pandas for the table work, matplotlib for the plots. Save each figure with `fig.savefig("sales.png", dpi=150, bbox_inches="tight")` before any `plt.show()`.
- **Report to docx**: python-docx. Give the document a title and a heading per section, and insert the chart PNGs with `document.add_picture("sales.png", width=Inches(6))`.
- **Sheet to xlsx**: openpyxl (a plain `DataFrame.to_excel` is fine for one table). Freeze the header row and set column widths so it opens readable.
- **Page to HTML**: one self-contained file — styles inline or in a single `<style>` block, no external requests. It is shown in a sandboxed iframe with no network access.
- **Diagram**: a ```mermaid fenced block in the reply renders as a diagram; a diagram you generate as an image belongs inside the report, not in the reply.
- Write every file into the current working directory with a short, descriptive, lowercase name (`sales-report-2026-q1.docx`). Files this turn wrote are attached automatically; one left in a subdirectory is still attached, but a name nobody can read is not one anybody will open.

## Check before you present

- Open each file back up: `docx.Document(path)`, `openpyxl.load_workbook(path)`, `PIL.Image.open(path)` — and assert its size is greater than 0.
- For a docx report, count the inline shapes (the embedded images) and the paragraphs; for a sheet, read the header row and the row count.
- If a check fails, fix the script and run it again. Do not present a file you have not read back.

## In the final answer

Name the files you produced and say in one line what each contains. Do not paste a long code listing into the reply — the code is the means, the file is the answer. If the user only wanted a quick look, a short mermaid diagram or a small HTML block in the reply is the better answer; say so, and keep the file for when it is actually needed.
