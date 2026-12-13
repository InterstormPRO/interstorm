---
name: db-navigator
description: A glossary of what a typical Russian 1C publication exposes over OData — which справочник holds номенклатура or контрагенты, which документ holds orders and shipments, how регистры store movements, and what Ref_Key, DeletionMark and Period actually mean — so a question in business Russian maps to the right entity set before you query it. Use with the onec_ tools when you need to know where the data lives.
compatibility: Requires Interstorm PRO MCP server. Run /interstorm-setup if Interstorm PRO tools are not available.
---

`onec_list_entities` is the only authority on what a publication exposes: configurations differ, entity sets are renamed, and a publication may be trimmed to a few of them. This skill maps the names you will usually see to the business meaning, so you can pick a candidate — then confirm it against the actual list. **Never query an entity set you have not seen in `onec_list_entities`.**

## Reading the prefix

| Prefix | Family | One row is |
|---|---|---|
| `Catalog_` | справочник | one object — a product, a counterparty, a warehouse |
| `Document_` | документ | one document header |
| `Document_<Name>_<ТабличнаяЧасть>` | табличная часть документа | one line of that document |
| `InformationRegister_` | регистр сведений | one record — a fact that holds for a period, e.g. a price |
| `AccumulationRegister_` | регистр накопления | one movement (приход / расход) |
| `Constant_` | константа | the single row holding one value |

The prefix is always Latin; the object name inside it is the configuration's own name, usually Russian. A UI synonym ("Заказы покупателей") is not the entity-set name — `Document_ЗаказКлиента` is.

## Справочники

| Entity set | Holds | Useful fields |
|---|---|---|
| `Catalog_Номенклатура` | товары и услуги | `Description`, `Code`, `IsFolder`, `Parent_Key`, `Артикул`, `ЕдиницаИзмерения` (ref), `СтавкаНДС` |
| `Catalog_Контрагенты` | клиенты и поставщики | `Description`, `ИНН`, `КПП`, `Parent_Key` (группа) |
| `Catalog_ДоговорыКонтрагентов` | договоры | `Description`, `Владелец` (контрагент, ref), `Организация` (ref) |
| `Catalog_Склады` | склады и кладовые | `Description`, `ТипСклада` |
| `Catalog_Организации` | свои юридические лица | `Description`, `ИНН`, `Префикс` |
| `Catalog_Валюты` | валюты | `Description`, `Код`, `НаименованиеПолное` |

Справочники are often hierarchical: `IsFolder eq false` drops group nodes and leaves real objects; `DeletionMark eq false` drops objects marked for deletion. Almost every question about "which product / which client" wants both filters.

## Документы

| Entity set | Means |
|---|---|
| `Document_ЗаказКлиента` | заказ покупателя |
| `Document_СчетНаОплатуКлиенту` | счёт на оплату |
| `Document_РеализацияТоваровУслуг` | отгрузка, продажа |
| `Document_ПоступлениеТоваровУслуг` | закупка, приход |
| `Document_ПлатежноеПоручениеИсходящее` / `…Входящее` | оплата |
| `Document_ПеремещениеТоваров` | перемещение между складами |
| `Document_ИнвентаризацияТоваровНаСкладе` | инвентаризация |

Header fields worth knowing: `Number`, `Date`, `Posted` (проведён — only a posted document affects registers), `DeletionMark`, `СуммаДокумента`, and the refs `Организация`, `Контрагент`, `Склад`. Lines live in a tabular section, published as its own entity set (`Document_ЗаказКлиента_Товары`) with `Номенклатура`, `Количество`, `Цена`, `Сумма`, `LineNumber`.

"Сколько заказов" is ambiguous and you must choose: **headers** in a date range, **posted** headers (`Posted eq true`), or **lines** per product. Say which one you counted.

## Регистры

| Entity set | Holds |
|---|---|
| `AccumulationRegister_Продажи` | продажи по номенклатуре |
| `AccumulationRegister_ТоварыНаСкладах` | остатки и движения товаров по складам |
| `AccumulationRegister_ВзаиморасчетыСКонтрагентами` | расчёты с контрагентами |
| `InformationRegister_ЦеныНоменклатуры` | цены на дату |
| `InformationRegister_КурсыВалют` | курсы на дату |

A register row carries `Period` (the moment), `Recorder` (the document that wrote it, a ref), `Recorder_Type`, `LineNumber`, `Активность`, plus its dimensions (`Номенклатура`, `Склад`, `Контрагент`) and resources (`Количество`, `Сумма`). For a register with a receipt/expense split, the direction is its own field (`ВидДвижения` or `RecordType`, depending on the configuration) — check the columns before you filter on it.

**Standard OData has no virtual tables.** `AccumulationRegister_ТоварыНаСкладах` returns movements, not `…Остатки` or `…Обороты`, so:

- оборот за период = the movements with `Period` inside the range, summed in your answer;
- остаток на дату = everything with `Period` before that date, summed — a full scan, so ask for a period instead of "всё время";
- always say the number is computed from records rather than taken from 1C's own balance.

## Field glossary

| Field | Meaning | How to use it |
|---|---|---|
| `Ref_Key` | the object's UUID | the only stable identity: filter by it, join by it |
| `Description` | the display name | show it to the reader |
| `Code` | код объекта | alternative to `Description` in tables |
| `DeletionMark` | помечен на удаление | almost always `eq false` |
| `IsFolder` | группа справочника | `eq false` for leaf objects |
| `Parent_Key` | parent group or owner | filter a subtree |
| `Date` / `Period` | date of the document / the record | `datetime'2026-10-01T00:00:00'` |
| `Posted` | проведён | `eq true` = affects registers |
| `Recorder`, `Recorder_Type` | the document behind a register row | trace a movement back |
| `LineNumber` | line order in a register or tabular section | sort by it to keep the document's order |

A reference field in the JSON is `{"Ref_Key": "…", "Description": "…"}` — sometimes with more, e.g. `{"Ref_Key": "…", "Description": "Кофе", "Code": "000123"}`. Show `Description`; keep `Ref_Key` for comparisons, because the same object can be renamed.

## Before you conclude the data is missing

| Situation | What it usually means |
|---|---|
| Entity set not in `onec_list_entities` | the object is not published, or this account cannot see it — say so; do not guess a similar spelling |
| A column you expected is absent | the publication is trimmed or the configuration renamed it — read the actual columns with one page of data |
| A period returns nothing | check the boundary syntax first (`datetime'…'`, single quotes), then whether documents are posted |
| Sums all zero | you are reading a header `СуммаДокумента` on unposted documents, or a register without the right resource field |

Report which entity set and which filters produced the answer — the user can then check it in 1C themselves.

---

## If Interstorm PRO MCP is not connected

> Interstorm PRO MCP tools are not available. Run `/interstorm-setup` to configure the connection.

---

## Tool reference

**1C (read-only):** `onec_list_connections` · `onec_list_entities` · `onec_entity_data`  
**Companion skills:** `data-analyst` (question → query → table)
