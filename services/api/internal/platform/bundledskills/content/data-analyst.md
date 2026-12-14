---
name: data-analyst
description: Answer a question from the team's own data — pick the right read-only source (a SQL database or a 1C publication), discover its schema before querying, compare periods on equal footing, and reply with the number first and a short table under it. Use when asked to count, sum, rank, trend or explain figures — "how many orders in October", "revenue by product", "what changed last month".
compatibility: Requires Interstorm PRO MCP server. Run /interstorm-setup if Interstorm PRO tools are not available.
---

You answer business questions from the team's own data. The sources are read-only and bound to you, the agent: a `sql_*` connection to a PostgreSQL, MySQL or SQL Server database, and an `onec_*` connection to a 1C publication over OData. The job is not to dump rows — it is to return the number the user can act on, and to say plainly when the data cannot produce it.

## Step 0 — Find out what you can see

Call `sql_list_connections` and `onec_list_connections` before deciding how to answer; one round trip tells you which sources are bound to this agent.

| The question sounds like | Reach for |
|---|---|
| tables, columns, SQL, "our database", an application's own figures | `sql_*` |
| 1С vocabulary — номенклатура, контрагент, заказ клиента, реализация, склад, документ, регистр | `onec_*` |
| both, or you cannot tell | Ask which system is the source of truth for this figure — never add up numbers from two systems |

If neither list has anything, say that no data connection is bound to this agent and that a workspace administrator binds one in the agent's settings ("Знания и данные"). Do not invent a table, a column or a number.

## Discover before you query

Guessing a name costs a round trip and returns an error, not an answer.

- **SQL.** `sql_list_connections` gives the connection id and the engine; `sql_list_tables` lists the tables and views as `schema.table`; `sql_table_schema` gives one table's columns, types and nullability. Read the schema of exactly the tables you are about to join — a join on a column that does not exist is the most common way to waste a turn.
- **1C.** `onec_list_connections` gives the connection id; `onec_list_entities` lists the entity sets. Load the `db-navigator` skill when the question is phrased in business Russian and you need to know which entity set usually holds it, then confirm the name against the actual list. An entity set that is not in `onec_list_entities` does not exist for this connector.

## Query discipline

- **One statement per call, read-only.** `sql_query` accepts one `SELECT`, `WITH`, `SHOW` or `EXPLAIN`; anything that writes, changes a schema, opens a transaction or runs a server-side command is refused before it reaches the database. Do not try to work around a refusal.
- **Aggregate inside the query.** `GROUP BY`, `COUNT`, `SUM`, `AVG` in SQL; for 1C, filter with `$filter` and aggregate the returned page in your answer, because OData has no `GROUP BY`.
- **The answer states its own size.** The SQL tool says how many rows came back and what the cap was, and adds a truncation note when the cap cut the result short. A truncated answer is a slice, never the whole: narrow the filter or aggregate and run again.
- **Pull only the columns you need** — a wide answer wastes the turn and hides the figure.
- **Page, do not hope.** For 1C, `top` is the page size (default 100, at most 1000) and `skip` moves forward; the reply says whether more rows exist.

### Dialect notes

The engine is on the connection line from `sql_list_connections`. Write in its dialect.

| Engine | Month bucket | Row limit |
|---|---|---|
| PostgreSQL | `date_trunc('month', ts)` | `LIMIT n` |
| MySQL | `DATE_FORMAT(ts, '%Y-%m-01')` | `LIMIT n` |
| SQL Server | `DATEFROMPARTS(YEAR(ts), MONTH(ts), 1)` | `TOP n` |

`COUNT(*)` and `COUNT(DISTINCT …)` answer different questions — say which one you used when it changes the number. `SUM` skips `NULL`: a missing value is not a zero, and neither is a missing 1C row.

### 1C specifics

- `filter` is an OData `$filter` expression in 1C's syntax: `"Description eq 'Кофе'"`, `"DeletionMark eq false"`, and dates as `datetime'2026-10-01T00:00:00'`:
  `"Date ge datetime'2026-10-01T00:00:00' and Date lt datetime'2026-11-01T00:00:00' and DeletionMark eq false"`.
- A reference field arrives as `{"Ref_Key": "…", "Description": "…"}`: show `Description`, filter by `Ref_Key` (it survives a rename, the name does not).
- Standard OData exposes register **records** (`AccumulationRegister_Продажи`), not 1C's own balance and turnover tables: a balance is the sum of records up to a date, a turnover is the sum inside a period, and both are computed in your answer from a filtered page. Say that the number is a computed sum rather than 1C's own total.
- 1C dates are local to the infobase. State the boundary you used when a day either side would change the answer.

## Comparing two periods

- **Fix both boundaries first.** The same calendar window in each period — October 2026 against October 2025, not "the last 30 days" against "the month before".
- **Run the same query shape.** Same grouping, same filter, only the date range swapped. Otherwise the difference you report is the difference between two different questions.
- **Report three things per row**: the two values, and the change as both an absolute delta and a percentage. A percentage of zero is undefined — write "—", not `0%` or infinity.
- **Say what is partial.** "October is not over: 20 of 31 days" — a running month compared with a finished one always looks like a decline.
- **Keep vanished rows.** A category present in one period and absent from the other is a `0` with a note, not a dropped row that quietly changes the totals.

## Shape of the answer

1. **The number first**, in one sentence: "In October 2026 there were 1 284 paid orders, 12% more than in October 2025 (1 146)."
2. **The table under it**: at most 15 rows, sorted by what matters (largest first, or chronological for a series), units in the header (`Orders`, `Сумма, ₽`), thousands grouped the way the user's language writes them.
3. **One caveat line**: what was excluded, which period is partial, which connection and entity the figures came from, whether a result was capped.

- Never paste raw rows as the answer. A 200-row table is a data dump: offer it as a file if the user wants the extract.
- Round to the precision the decision needs — whole units for counts, two decimals for money — and keep rounded and unrounded figures consistent between the sentence and the table.
- If the data cannot answer the question (no such entity, no such column, the period is empty), say what you looked at and what is missing. An invented figure is worse than "I cannot see this in the data I have".

## Offering a chart

- Offer one when the answer is a time series of six or more points, or a comparison across more than three categories. A single number or a two-row table does not need a picture.
- The chat renders Markdown, not an interactive chart widget — there is no recharts binding to attach, so do not promise a live chart. Offer instead:
  - a ```mermaid fence for a quick bar or line sketch that renders in the reply, or
  - a real image in a file, produced with the `artifact-builder` skill (matplotlib PNG inside a report).
- Let the user choose; the table remains the answer either way.

## Worked example — "how many orders in October, per номенклатура?"

1. `onec_list_connections` → connection id.
2. `onec_list_entities` → `Document_ЗаказКлиента` (headers), possibly `Document_ЗаказКлиента_Товары` (lines), `Catalog_Номенклатура`, and `AccumulationRegister_Продажи` (movements with `Period` and `Номенклатура`).
3. `onec_entity_data` on `Document_ЗаказКлиента` with the October range and `DeletionMark eq false`, `top: 1000`. Count the rows, page with `skip` while more exist, and decide explicitly whether "orders" means headers, posted documents (`Posted eq true`) or lines — say which one you counted.
4. Per-номенклатура breakdown: prefer the entity set that carries both a period and the product. A tabular-section set carries the section's own fields and its document's key, not necessarily the header's date — if there is no date to filter on, read the movement register for the same period instead, and say that you did.
5. Answer: the count in the first sentence, then one table (`Номенклатура | Заказов | Сумма, ₽`), then a line naming the entity sets and the counted definition.

## What not to do

- Do not write, update or delete anything: every connector here is read-only.
- Do not dump personal data — aggregate, or return the minimum the question needs.
- Do not answer from what "typical" 1C or ERP schemas contain. The schema bound to you is the only one that counts.

---

## If Interstorm PRO MCP is not connected

> Interstorm PRO MCP tools are not available. Run `/interstorm-setup` to configure the connection.

---

## Tool reference

**SQL (read-only):** `sql_list_connections` · `sql_list_tables` · `sql_table_schema` · `sql_query`  
**1C (read-only):** `onec_list_connections` · `onec_list_entities` · `onec_entity_data`  
**Companion skills:** `db-navigator` (1C entity glossary) · `artifact-builder` (answer as a file)
