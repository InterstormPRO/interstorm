import { describe, expect, it, vi } from "vitest";
import type { OnecData } from "../../api/onec-client.js";
import {
	getOnecTools,
	handleOnecTool,
	ONEC_TOOL_NAMES,
} from "../../tools/onec-tools.js";

const PAGE: OnecData = {
	columns: ["Ref_Key", "Description", "Владелец", "Цена"],
	rows: [
		[
			"0f1c2d3e-0000-0000-0000-000000000001",
			"Кофе | молотый",
			'{"Ref_Key":"aa11","Description":"Напитки"}',
			"1200.5",
		],
		["0f1c2d3e-0000-0000-0000-000000000002", "Чай", null as any, "800"],
	],
	top: 2,
	skip: 0,
	has_more: true,
	cached: false,
};

function makeClient(overrides: Record<string, unknown> = {}) {
	return {
		listConnections: vi.fn().mockResolvedValue([
			{ id: "c-1", name: "Основная", database: "Бухгалтерия" },
			{ id: "c-2", name: "Торговля", database: "" },
		]),
		listEntities: vi.fn().mockResolvedValue([
			{ name: "Catalog_Номенклатура", kind: "catalog" },
			{ name: "Document_ЗаказКлиента", kind: "document" },
			{
				name: "InformationRegister_ЦеныНоменклатуры",
				kind: "information_register",
			},
			{ name: "AccumulationRegister_Продажи", kind: "accumulation_register" },
			{ name: "Constant_ВалютаУчета", kind: "constant" },
		]),
		entityData: vi.fn().mockResolvedValue(PAGE),
		...overrides,
	} as any;
}

function textOf(result: any): string {
	return result.content.map((block: any) => block.text).join("\n");
}

describe("getOnecTools", () => {
	it("exposes the three read-only connector tools", () => {
		const tools = getOnecTools();
		expect(tools.map((t) => t.name)).toEqual([...ONEC_TOOL_NAMES]);

		const byName = new Map(tools.map((t) => [t.name, t]));
		expect(byName.get("onec_list_connections")?.inputSchema.properties).toEqual(
			{},
		);
		expect(
			Object.keys(
				byName.get("onec_list_entities")?.inputSchema.properties ?? {},
			),
		).toEqual(["connection_id"]);
		expect(
			Object.keys(byName.get("onec_entity_data")?.inputSchema.properties ?? {}),
		).toEqual(["connection_id", "entity", "filter", "top", "skip"]);
	});

	it("tells the model that the connector cannot write", () => {
		const data = getOnecTools().find((t) => t.name === "onec_entity_data");
		expect(data?.description).toContain("Read-only");
	});
});

describe("handleOnecTool onec_list_connections", () => {
	it("names each publication and the id the other tools need", async () => {
		const text = textOf(
			await handleOnecTool("onec_list_connections", {}, makeClient()),
		);
		expect(text).toContain("- Основная (Бухгалтерия) — connection_id: c-1");
		expect(text).toContain("- Торговля — connection_id: c-2");
	});

	it("says plainly that nothing is bound instead of guessing", async () => {
		const client = makeClient({
			listConnections: vi.fn().mockResolvedValue([]),
		});
		const text = textOf(
			await handleOnecTool("onec_list_connections", {}, client),
		);
		expect(text).toContain("No 1C publications are bound");
	});
});

describe("handleOnecTool onec_list_entities", () => {
	it("translates every entity family into the Russian an analyst knows", async () => {
		const text = textOf(
			await handleOnecTool(
				"onec_list_entities",
				{ connection_id: "c-1" },
				makeClient(),
			),
		);
		expect(text).toContain("- Catalog_Номенклатура — справочник");
		expect(text).toContain("- Document_ЗаказКлиента — документ");
		expect(text).toContain(
			"- InformationRegister_ЦеныНоменклатуры — регистр сведений",
		);
		expect(text).toContain(
			"- AccumulationRegister_Продажи — регистр накопления",
		);
		expect(text).toContain("- Constant_ВалютаУчета — константа");
	});

	it("explains an empty publication instead of returning nothing", async () => {
		const client = makeClient({ listEntities: vi.fn().mockResolvedValue([]) });
		const text = textOf(
			await handleOnecTool(
				"onec_list_entities",
				{ connection_id: "c-1" },
				client,
			),
		);
		expect(text).toContain("exposes no справочники");
	});

	it("rejects a missing connection_id before calling the API", async () => {
		const client = makeClient();
		await expect(
			handleOnecTool("onec_list_entities", {}, client),
		).rejects.toThrow();
		expect(client.listEntities).not.toHaveBeenCalled();
	});
});

describe("handleOnecTool onec_entity_data", () => {
	it("renders the page as a table with the window it covers", async () => {
		const text = textOf(
			await handleOnecTool(
				"onec_entity_data",
				{ connection_id: "c-1", entity: "Catalog_Номенклатура", top: 2 },
				makeClient(),
			),
		);
		expect(text).toContain(
			"Catalog_Номенклатура — 2 rows (window: skip 0, top 2).",
		);
		expect(text).toContain("| Ref_Key | Description | Владелец | Цена |");
		expect(text).toContain("| Чай | NULL | 800 |");
	});

	it("escapes a pipe so a cell cannot break the table", async () => {
		const text = textOf(
			await handleOnecTool(
				"onec_entity_data",
				{ connection_id: "c-1", entity: "Catalog_Номенклатура" },
				makeClient(),
			),
		);
		expect(text).toContain("Кофе \\| молотый");
	});

	it("points at the next skip when more rows exist", async () => {
		const text = textOf(
			await handleOnecTool(
				"onec_entity_data",
				{ connection_id: "c-1", entity: "Catalog_Номенклатура", top: 2 },
				makeClient(),
			),
		);
		expect(text).toContain("call onec_entity_data again with skip=2");
	});

	it("explains Ref_Key so the model does not dump raw JSON at the reader", async () => {
		const text = textOf(
			await handleOnecTool(
				"onec_entity_data",
				{ connection_id: "c-1", entity: "Catalog_Номенклатура" },
				makeClient(),
			),
		);
		expect(text).toContain("Ref_Key");
		expect(text).toContain("Description");
	});

	it("passes the filter and the window through untouched", async () => {
		const client = makeClient();
		await handleOnecTool(
			"onec_entity_data",
			{
				connection_id: "c-1",
				entity: "Catalog_Номенклатура",
				filter: "Description eq 'Кофе'",
				top: 50,
				skip: 100,
			},
			client,
		);
		expect(client.entityData).toHaveBeenCalledWith(
			"c-1",
			"Catalog_Номенклатура",
			{ filter: "Description eq 'Кофе'", top: 50, skip: 100 },
		);
	});

	it("asks for the entity by name when the answer has no columns", async () => {
		const client = makeClient({
			entityData: vi.fn().mockResolvedValue({ ...PAGE, columns: [], rows: [] }),
		});
		const text = textOf(
			await handleOnecTool(
				"onec_entity_data",
				{ connection_id: "c-1", entity: "Catalog_НетТакого" },
				client,
			),
		);
		expect(text).toContain("no columns");
	});

	it("rejects a page size above the 1C limit before calling the API", async () => {
		const client = makeClient();
		await expect(
			handleOnecTool(
				"onec_entity_data",
				{ connection_id: "c-1", entity: "Catalog_Номенклатура", top: 5000 },
				client,
			),
		).rejects.toThrow();
		expect(client.entityData).not.toHaveBeenCalled();
	});
});
