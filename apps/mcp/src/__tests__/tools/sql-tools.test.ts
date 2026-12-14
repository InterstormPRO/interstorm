import { describe, expect, it, vi } from "vitest";
import type { SQLQueryResult } from "../../api/sql-client.js";
import {
	getSQLTools,
	handleSQLTool,
	SQL_TOOL_NAMES,
} from "../../tools/sql-tools.js";

const RESULT: SQLQueryResult = {
	columns: ["id", "name", "note"],
	rows: [
		["1", "widget", null],
		["2", "pipe | inside", "ok"],
	],
	truncated: false,
	row_limit: 100,
};

function makeClient(overrides: Record<string, unknown> = {}) {
	return {
		listConnections: vi
			.fn()
			.mockResolvedValue([
				{ id: "c-1", name: "Billing prod", engine: "postgresql" },
			]),
		listTables: vi
			.fn()
			.mockResolvedValue([{ schema: "public", name: "orders" }]),
		tableSchema: vi.fn().mockResolvedValue([
			{ name: "id", data_type: "bigint", nullable: false },
			{ name: "note", data_type: "text", nullable: true },
		]),
		query: vi.fn().mockResolvedValue(RESULT),
		...overrides,
	} as any;
}

function textOf(result: any): string {
	return result.content.map((block: any) => block.text).join("\n");
}

describe("getSQLTools", () => {
	it("exposes the four connector tools with snake_case inputs", () => {
		const tools = getSQLTools();
		expect(tools.map((t) => t.name)).toEqual([...SQL_TOOL_NAMES]);

		const byName = new Map(tools.map((t) => [t.name, t]));
		expect(
			Object.keys(byName.get("sql_list_tables")?.inputSchema.properties ?? {}),
		).toEqual(["connection_id"]);
		expect(
			Object.keys(byName.get("sql_table_schema")?.inputSchema.properties ?? {}),
		).toEqual(["connection_id", "schema", "table"]);
		expect(
			Object.keys(byName.get("sql_query")?.inputSchema.properties ?? {}),
		).toEqual(["connection_id", "query"]);
	});
});

describe("handleSQLTool sql_list_connections", () => {
	it("names each connection with the engine and the id the other tools need", async () => {
		const text = textOf(
			await handleSQLTool("sql_list_connections", {}, makeClient()),
		);
		expect(text).toContain("- Billing prod (postgresql) — connection_id: c-1");
	});

	it("says plainly that nothing is bound instead of guessing", async () => {
		const client = makeClient({
			listConnections: vi.fn().mockResolvedValue([]),
		});
		const text = textOf(
			await handleSQLTool("sql_list_connections", {}, client),
		);
		expect(text).toContain("No databases are bound");
	});
});

describe("handleSQLTool sql_list_tables", () => {
	it("qualifies every table with its schema", async () => {
		const text = textOf(
			await handleSQLTool(
				"sql_list_tables",
				{ connection_id: "c-1" },
				makeClient(),
			),
		);
		expect(text).toContain("- public.orders");
	});

	it("rejects a missing connection_id before calling the API", async () => {
		const client = makeClient();
		await expect(
			handleSQLTool("sql_list_tables", {}, client),
		).rejects.toThrow();
		expect(client.listTables).not.toHaveBeenCalled();
	});
});

describe("handleSQLTool sql_table_schema", () => {
	it("marks which columns accept NULL", async () => {
		const text = textOf(
			await handleSQLTool(
				"sql_table_schema",
				{ connection_id: "c-1", schema: "public", table: "orders" },
				makeClient(),
			),
		);
		expect(text).toContain("- id: bigint (NOT NULL)");
		expect(text).toContain("- note: text (nullable)");
	});
});

describe("handleSQLTool sql_query", () => {
	it("renders rows as a Markdown table and states the row cap", async () => {
		const text = textOf(
			await handleSQLTool(
				"sql_query",
				{ connection_id: "c-1", query: "select 1" },
				makeClient(),
			),
		);
		expect(text).toContain("2 rows returned (cap 100).");
		expect(text).toContain("| id | name | note |");
		expect(text).toContain("| 1 | widget | NULL |");
	});

	it("escapes a pipe so a cell cannot break the table", async () => {
		const text = textOf(
			await handleSQLTool(
				"sql_query",
				{ connection_id: "c-1", query: "select 1" },
				makeClient(),
			),
		);
		expect(text).toContain("| 2 | pipe \\| inside | ok |");
	});

	it("warns that the answer is a slice when the cap was hit", async () => {
		const client = makeClient({
			query: vi.fn().mockResolvedValue({
				...RESULT,
				rows: [RESULT.rows[0]],
				truncated: true,
			}),
		});
		const text = textOf(
			await handleSQLTool(
				"sql_query",
				{ connection_id: "c-1", query: "select 1" },
				client,
			),
		);
		expect(text).toContain("truncated at 100 rows");
	});

	it("passes the statement through unchanged", async () => {
		const client = makeClient();
		const sql = "select count(*) from orders where total > 10";
		await handleSQLTool(
			"sql_query",
			{ connection_id: "c-1", query: sql },
			client,
		);
		expect(client.query).toHaveBeenCalledWith("c-1", sql);
	});

	it("rejects an empty statement before calling the API", async () => {
		const client = makeClient();
		await expect(
			handleSQLTool("sql_query", { connection_id: "c-1", query: "" }, client),
		).rejects.toThrow();
		expect(client.query).not.toHaveBeenCalled();
	});
});
