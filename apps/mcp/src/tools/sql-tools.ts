import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type {
	InterstormAPISQLClient,
	SQLColumn,
	SQLConnection,
	SQLQueryResult,
	SQLTable,
} from "../api/index.js";

const ListTablesSchema = z.object({
	connection_id: z.string().min(1),
});

const TableSchemaSchema = z.object({
	connection_id: z.string().min(1),
	schema: z.string().min(1),
	table: z.string().min(1),
});

const QuerySchema = z.object({
	connection_id: z.string().min(1),
	query: z.string().min(1),
});

const READ_ONLY_NOTE =
	"Read-only: one statement per call, and only SELECT, WITH, SHOW or EXPLAIN. Anything that writes, changes a schema, opens a " +
	"transaction or runs a server-side command is refused before it reaches the database.";

export function getSQLTools(): Tool[] {
	return [
		{
			name: "sql_list_connections",
			description:
				"List the databases bound to you — a read-only connection to a team's own PostgreSQL, MySQL or SQL Server. " +
				"Call this first: every other sql_ tool needs one of these connection ids, and the engine tells you which dialect " +
				"to write in. An empty answer means no database is bound to this agent — say so instead of guessing table names.",
			inputSchema: {
				type: "object",
				properties: {},
			},
		},
		{
			name: "sql_list_tables",
			description:
				"List the tables and views of a bound database, as schema and name. " +
				"Use it to find out what data exists before writing a query, rather than assuming table names. " +
				"The list is capped, so a very large database may be cut short.",
			inputSchema: {
				type: "object",
				properties: {
					connection_id: {
						type: "string",
						description: "The UUID from sql_list_connections.",
					},
				},
				required: ["connection_id"],
			},
		},
		{
			name: "sql_table_schema",
			description:
				"List one table's columns with their data types and whether they accept NULL. " +
				"Use it before a non-trivial query: the exact column names, the units a numeric column is in, and which columns " +
				"can be empty decide whether the answer is right.",
			inputSchema: {
				type: "object",
				properties: {
					connection_id: {
						type: "string",
						description: "The UUID from sql_list_connections.",
					},
					schema: {
						type: "string",
						description:
							"The schema from sql_list_tables, e.g. 'public' on PostgreSQL or 'dbo' on SQL Server.",
					},
					table: {
						type: "string",
						description: "The table or view name from sql_list_tables.",
					},
				},
				required: ["connection_id", "schema", "table"],
			},
		},
		{
			name: "sql_query",
			description:
				"Run one read-only SQL statement against a bound database and get its rows back as a table. " +
				`${READ_ONLY_NOTE} ` +
				"The answer is capped (the result states the cap): aggregate or filter in SQL rather than pulling raw rows and counting " +
				"them yourself. A NULL cell comes back as NULL, not as an empty string. When the result is truncated, narrow the query " +
				"(WHERE, GROUP BY, ORDER BY … LIMIT) instead of asking for everything again. " +
				"Mention the queried database and the statement you ran when reporting a number, so the reader can check it.",
			inputSchema: {
				type: "object",
				properties: {
					connection_id: {
						type: "string",
						description: "The UUID from sql_list_connections.",
					},
					query: {
						type: "string",
						description:
							"The statement, in the dialect of the connection's engine. One statement, no trailing second one.",
					},
				},
				required: ["connection_id", "query"],
			},
		},
	];
}

export const SQL_TOOL_NAMES = [
	"sql_list_connections",
	"sql_list_tables",
	"sql_table_schema",
	"sql_query",
] as const;

export async function handleSQLTool(
	toolName: string,
	args: unknown,
	client: InterstormAPISQLClient,
): Promise<any> {
	switch (toolName) {
		case "sql_list_connections": {
			const connections = await client.listConnections();
			return textAnswer(
				connections.length === 0
					? "No databases are bound to this agent. A workspace administrator binds a connection to an agent in its settings (" +
							'"Знания и данные" → databases).'
					: formatConnections(connections),
			);
		}

		case "sql_list_tables": {
			const input = ListTablesSchema.parse(args ?? {});
			const tables = await client.listTables(input.connection_id);
			return textAnswer(
				tables.length === 0
					? "This connection exposes no tables or views (or the account it uses cannot see any)."
					: formatTables(tables),
			);
		}

		case "sql_table_schema": {
			const input = TableSchemaSchema.parse(args ?? {});
			const columns = await client.tableSchema(
				input.connection_id,
				input.schema,
				input.table,
			);
			return textAnswer(
				columns.length === 0
					? `No columns found for ${input.schema}.${input.table}. Check the schema and table names against sql_list_tables.`
					: formatColumns(input.schema, input.table, columns),
			);
		}

		case "sql_query": {
			const input = QuerySchema.parse(args ?? {});
			const result = await client.query(input.connection_id, input.query);
			return textAnswer(formatResultSet(result));
		}

		default:
			throw new Error(`Unknown SQL tool: ${toolName}`);
	}
}

/** Wraps an answer in the single text content block MCP tools return. */
function textAnswer(text: string): any {
	return { content: [{ type: "text", text }] };
}

/** One line per connection, with the id the other tools need. */
function formatConnections(connections: SQLConnection[]): string {
	const lines = [
		`${connections.length} database connection${connections.length === 1 ? "" : "s"} bound to this agent:`,
		"",
	];
	for (const connection of connections) {
		lines.push(
			`- ${connection.name} (${connection.engine}) — connection_id: ${connection.id}`,
		);
	}
	return lines.join("\n");
}

/** One line per table, schema-qualified so it can be pasted into a query. */
function formatTables(tables: SQLTable[]): string {
	const lines = [
		`${tables.length} table${tables.length === 1 ? "" : "s"} and views (schema.table):`,
		"",
	];
	for (const table of tables) {
		lines.push(`- ${table.schema}.${table.name}`);
	}
	return lines.join("\n");
}

/** The column list of one table, in declaration order. */
function formatColumns(
	schema: string,
	table: string,
	columns: SQLColumn[],
): string {
	const lines = [
		`${schema}.${table} — ${columns.length} column${columns.length === 1 ? "" : "s"}:`,
		"",
	];
	for (const column of columns) {
		lines.push(
			`- ${column.name}: ${column.data_type}${column.nullable ? " (nullable)" : " (NOT NULL)"}`,
		);
	}
	return lines.join("\n");
}

/**
 * Renders rows as a Markdown table. The header states how many rows arrived and
 * what the cap was, so the model can tell "the answer" from "a slice of it".
 */
function formatResultSet(result: SQLQueryResult): string {
	if (result.columns.length === 0) {
		return "The statement returned no result columns. (A statement that produces no rows still names its columns; an empty column list usually means DDL, which this connector refuses.)";
	}
	const lines = [
		`${result.rows.length} row${result.rows.length === 1 ? "" : "s"} returned` +
			(result.row_limit > 0 ? ` (cap ${result.row_limit}).` : "."),
		"",
		`| ${result.columns.map(escapeCell).join(" | ")} |`,
		`| ${result.columns.map(() => "---").join(" | ")} |`,
	];
	for (const row of result.rows) {
		lines.push(`| ${row.map(cellText).join(" | ")} |`);
	}
	if (result.truncated) {
		lines.push(
			"",
			`The result was truncated at ${result.row_limit} rows — more rows exist. Aggregate or filter in SQL ` +
				"and re-run instead of assuming this is the whole answer.",
		);
	}
	return lines.join("\n");
}

/** A NULL cell says NULL; an empty cell would read as an empty string. */
function cellText(cell: string | null): string {
	return cell === null ? "NULL" : escapeCell(cell);
}

/** Keeps a value from breaking the Markdown table it sits in. */
function escapeCell(value: string): string {
	return value.replace(/\|/g, "\\|").replace(/\r?\n/g, " ");
}
