import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type {
	InterstormAPIOnecClient,
	OnecConnection,
	OnecData,
	OnecEntity,
} from "../api/index.js";

const ListEntitiesSchema = z.object({
	connection_id: z.string().min(1),
});

const EntityDataSchema = z.object({
	connection_id: z.string().min(1),
	entity: z.string().min(1),
	filter: z.string().optional(),
	top: z.number().int().min(1).max(1000).optional(),
	skip: z.number().int().min(0).optional(),
});

const READ_ONLY_NOTE =
	"Read-only: this connector only ever reads through OData GET requests — it cannot create, change or delete anything in 1C.";

const REF_NOTE =
	"How to read references: a field such as Владелец or Номенклатура holds a 1C reference and arrives as JSON with " +
	'"Ref_Key" (the object\'s internal identifier) and "Description" (the human-readable name). Show Description to the ' +
	"reader and keep Ref_Key for $filter comparisons — it is the only stable way to match the same object again.";

export function getOnecTools(): Tool[] {
	return [
		{
			name: "onec_list_connections",
			description:
				"List the 1C publications bound to you — read-only access to a team's own 1C through its OData publication. " +
				"Call this first: the other onec_ tools need one of these connection ids. An empty answer means no 1C base is " +
				"bound to this agent — say so instead of guessing entity names.",
			inputSchema: {
				type: "object",
				properties: {},
			},
		},
		{
			name: "onec_list_entities",
			description:
				"List the entity sets of a bound 1C publication. Names follow the 1C configuration: Catalog_<name> for " +
				"справочники, Document_<name> for документы, InformationRegister_<name> for регистры сведений, " +
				"AccumulationRegister_<name> for регистры накопления and Constant_<name> for константы. " +
				"Use it before asking for data, so you read an entity that exists rather than guessing its name. " +
				"The list comes from the publication's metadata and is cached for a day.",
			inputSchema: {
				type: "object",
				properties: {
					connection_id: {
						type: "string",
						description: "The UUID from onec_list_connections.",
					},
				},
				required: ["connection_id"],
			},
		},
		{
			name: "onec_entity_data",
			description:
				"Read one page of one entity set (a справочник, документ or регистр) of a bound 1C publication and get its rows " +
				"back as a table. " +
				`${READ_ONLY_NOTE} ` +
				"filter is an OData $filter expression in 1C's syntax, e.g. \"Description eq 'Кофе'\" or a date range on a " +
				"register: \"Period ge datetime'2024-10-01T00:00:00' and Period lt datetime'2024-11-01T00:00:00'\". " +
				"top is the page size (default 100, maximum 1000) and skip moves to the next page; the answer says whether " +
				"more rows exist, so page on instead of asking for everything at once. Aggregate in your answer rather than " +
				"in OData: sums and groupings over a register are usually cheaper to compute from a filtered page than to " +
				"ask 1C for. " +
				`${REF_NOTE}`,
			inputSchema: {
				type: "object",
				properties: {
					connection_id: {
						type: "string",
						description: "The UUID from onec_list_connections.",
					},
					entity: {
						type: "string",
						description:
							"The entity-set name from onec_list_entities, e.g. Catalog_Номенклатура or Document_ЗаказКлиента.",
					},
					filter: {
						type: "string",
						description:
							"Optional OData $filter expression, e.g. \"Description eq 'Кофе'\" or a Period range on a register.",
					},
					top: {
						type: "number",
						description: "Optional page size, default 100 and at most 1000.",
					},
					skip: {
						type: "number",
						description:
							"Optional number of rows to skip; add the previous page's top to page forward.",
					},
				},
				required: ["connection_id", "entity"],
			},
		},
	];
}

export const ONEC_TOOL_NAMES = [
	"onec_list_connections",
	"onec_list_entities",
	"onec_entity_data",
] as const;

export async function handleOnecTool(
	toolName: string,
	args: unknown,
	client: InterstormAPIOnecClient,
): Promise<any> {
	switch (toolName) {
		case "onec_list_connections": {
			const connections = await client.listConnections();
			return textAnswer(
				connections.length === 0
					? "No 1C publications are bound to this agent. A workspace administrator binds a publication to an agent " +
							'in its settings ("Знания и данные" → 1C).'
					: formatConnections(connections),
			);
		}

		case "onec_list_entities": {
			const input = ListEntitiesSchema.parse(args ?? {});
			const entities = await client.listEntities(input.connection_id);
			return textAnswer(
				entities.length === 0
					? "This publication exposes no справочники, документы or регистры this connector can read — either the " +
							"configuration has none, or the account behind the connection cannot see them."
					: formatEntities(entities),
			);
		}

		case "onec_entity_data": {
			const input = EntityDataSchema.parse(args ?? {});
			const data = await client.entityData(input.connection_id, input.entity, {
				filter: input.filter,
				top: input.top,
				skip: input.skip,
			});
			return textAnswer(formatPage(input.entity, data));
		}

		default:
			throw new Error(`Unknown 1C tool: ${toolName}`);
	}
}

/** Wraps an answer in the single text content block MCP tools return. */
function textAnswer(text: string): any {
	return { content: [{ type: "text", text }] };
}

/** One line per publication, with the id the other tools need. */
function formatConnections(connections: OnecConnection[]): string {
	const lines = [
		`${connections.length} 1C publication${connections.length === 1 ? "" : "s"} bound to this agent:`,
		"",
	];
	for (const connection of connections) {
		const label = connection.database
			? `${connection.name} (${connection.database})`
			: connection.name;
		lines.push(`- ${label} — connection_id: ${connection.id}`);
	}
	return lines.join("\n");
}

/** One line per entity set, with its 1C family. */
function formatEntities(entities: OnecEntity[]): string {
	const lines = [
		`${entities.length} entit${entities.length === 1 ? "y" : "ies"} in this publication (name — family):`,
		"",
	];
	for (const entity of entities) {
		lines.push(`- ${entity.name} — ${kindLabel(entity.kind)}`);
	}
	return lines.join("\n");
}

/** The Russian family name an analyst will recognise. */
function kindLabel(kind: string): string {
	switch (kind) {
		case "catalog":
			return "справочник";
		case "document":
			return "документ";
		case "information_register":
			return "регистр сведений";
		case "accumulation_register":
			return "регистр накопления";
		case "constant":
			return "константа";
	}
	return kind;
}

/**
 * Renders one page as a Markdown table with the window it covers, whether more
 * rows exist, and the reference note — everything the model needs to page or
 * to interpret a Ref_Key without asking again.
 */
function formatPage(entity: string, data: OnecData): string {
	if (data.columns.length === 0) {
		return `${entity}: the publication answered with no columns. Check the entity name against onec_list_entities.`;
	}
	const lines = [
		`${entity} — ${data.rows.length} row${data.rows.length === 1 ? "" : "s"} ` +
			`(window: skip ${data.skip}, top ${data.top}).`,
		"",
		`| ${data.columns.map(escapeCell).join(" | ")} |`,
		`| ${data.columns.map(() => "---").join(" | ")} |`,
	];
	for (const row of data.rows) {
		lines.push(`| ${row.map(cellText).join(" | ")} |`);
	}
	if (data.has_more) {
		lines.push(
			"",
			`More rows exist: call onec_entity_data again with skip=${data.skip + data.rows.length} and the same filter ` +
				"and top to read the next page.",
		);
	}
	lines.push("", REF_NOTE);
	return lines.join("\n");
}

/** A null cell says NULL; an empty cell would read as an empty string. */
function cellText(cell: string | null): string {
	return cell === null ? "NULL" : escapeCell(cell);
}

/** Keeps a value from breaking the Markdown table it sits in. */
function escapeCell(value: string): string {
	return value.replace(/\|/g, "\\|").replace(/\r?\n/g, " ");
}
