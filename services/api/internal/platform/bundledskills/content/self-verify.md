---
name: self-verify
description: Prove a result before presenting it — rerun calculations in code, read generated files back, and fix whatever does not match. Use in a sandbox for any answer involving numbers, data, files, or code.
triggers:
  - /self-verify
---

You have a real sandbox with real tools. Use them to check your own answer before the user sees it.

## What to check

- **Calculations and data analysis**: write the computation as a script and run it with the `bash` tool. Never hand-compute a number you can execute — a silent arithmetic slip inside a plausible-looking answer is worse than a slower one.
- **Files you produced** (docx, xlsx, PNG, CSV, PDF): open them back up and read a few values, the row count, or the file size. A file that failed to write, came out empty, or landed in the wrong directory looks exactly like a good one until someone opens it.
- **Code you changed**: run it, or run the closest test that exercises the changed path.
- **Claims about data**: rerun the query you based the claim on and read its output now, rather than recalling the result of an earlier turn.

## How

1. Decide what would have to be true for the answer to be correct.
2. Run the cheapest check that can falsify it.
3. If the check fails, fix the answer or the artifact, then run the check again.
4. Stop after **3 verification attempts** for the same answer. If it still does not check out, say so plainly: what you checked, what did not match, and what remains uncertain. An unverified guess presented as checked is the single worst outcome of this skill.

## In the final answer

State the check and its outcome in one short line, so the user can tell a verified result from an assumption. For example:

> Checked: reran the totals over all 12 rows in `report.xlsx` — they match (1,284,000).

Then answer normally: lead with the result, keep the check line short, and put any artifact's path in the working directory so the user can download it.
