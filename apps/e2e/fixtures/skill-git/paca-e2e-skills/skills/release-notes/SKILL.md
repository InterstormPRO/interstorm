---
name: release-notes
description: Draft release notes from merged changes using the team template.
version: 1.4.0
---

# Release notes

Turn a list of merged changes into a release-notes draft the team can
publish as-is.

## Steps

1. Collect the merged changes since the last tag, grouped by type
   (feature, fix, internal).
2. Write one bullet per user-visible change; drop internal-only churn.
3. Fill in `templates/notes.md`, keeping its headings and order.
4. Render the draft with `scripts/render.py` so the date and version come
   out formatted the same way every time.

## Marker

Fixture marker: MARKER-E2E-RELEASE-NOTES.
