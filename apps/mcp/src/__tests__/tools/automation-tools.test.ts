import { describe, expect, it, vi } from "vitest";

import {
	ACTION_TYPES,
	AUTOMATION_NODE_CONFIG_DESC,
	getAutomationTools,
	handleAutomationTool,
	TRIGGER_TYPES,
} from "../../tools/automation-tools.js";

describe("automation node config description", () => {
	it("documents the task-less run a trigger without target_task_id allows", () => {
		const desc = AUTOMATION_NODE_CONFIG_DESC;
		expect(desc).toContain("target_task_id");
		expect(desc).toContain("task-less run");
		expect(desc).toContain(
			"Without target_task_id the downstream nodes may only be",
		);
		// The task-less-reachable list must name every node type the API
		// accepts without a task, and the condition fields that read no task.
		for (const want of [
			"call_api",
			"trigger_ai_agent (direct message)",
			"wait",
			"update_sprint",
			"complete_sprint",
			"mail_send",
			"mail_wait_reply",
			"create_task",
			"notify",
			"member_ids only",
			"event_field",
			"docauto_status",
		]) {
			expect(desc).toContain(want);
		}
	});

	it("documents create_task's cross-project destination and templates", () => {
		const desc = AUTOMATION_NODE_CONFIG_DESC;
		expect(desc).toContain(
			"project_id files the task at the TOP LEVEL of another project",
		);
		expect(desc).toContain('{"due_date": {"source": "now", "offset_days": 0}}');
		expect(desc).toContain("{{event.*}}");
		expect(desc).toContain("{{event.<field_key>}}");
	});

	it("documents notify as in-app only, with task-less member_ids", () => {
		const desc = AUTOMATION_NODE_CONFIG_DESC;
		expect(desc).toContain("an in-app notification");
		expect(desc).toContain("for e-mail use mail_send");
		expect(desc).toContain("a task-less trigger may use member_ids only");
	});

	it("interpolates the shared id descriptions", () => {
		const desc = AUTOMATION_NODE_CONFIG_DESC;
		expect(desc).toContain("Use list_task_statuses to get status IDs.");
		expect(desc).toContain("Use list_project_members to get member IDs.");
		expect(desc).not.toContain("${");
	});

	it("is the config field description of the node schema used by the tools", () => {
		const tools = getAutomationTools();
		expect(tools.map((t) => t.name)).toEqual([
			"get_automation",
			"create_automation",
			"update_automation",
			"delete_automation",
			"list_plugin_node_types",
			"list_docauto_forms",
		]);
		const create = tools.find((t) => t.name === "create_automation");
		expect(create?.description).toContain("config shape per type");
	});

	it("documents the sprint and mail triggers and their task-less runs", () => {
		const desc = AUTOMATION_NODE_CONFIG_DESC;
		for (const want of [
			"sprint_created / sprint_started / sprint_completed / sprint_deleted",
			"mail_new_message",
			"mailbox_id",
			"{{mail.subject}}",
			"{{mail.thread_id}}",
			"AUTOMATION_EDGE_REQUIRES_TARGET_TASK",
		]) {
			expect(desc).toContain(want);
		}
	});

	it("documents every action family the graph can carry", () => {
		const desc = AUTOMATION_NODE_CONFIG_DESC;
		for (const want of [
			"wait_minutes",
			"sprint_update",
			"move_to_sprint_id",
			"idempotency_key",
			'"replied"',
			'"timeout"',
			"docauto_send_document",
			"docauto_verify_document",
			"drive_folder_files",
			"access.mode",
			"Cross-project reach",
			"AUTOMATION_NODE_CROSS_PROJECT",
		]) {
			expect(desc).toContain(want);
		}
	});

	it("exports the trigger and action vocabularies carrying the newer types", () => {
		expect(TRIGGER_TYPES).toEqual(
			expect.arrayContaining([
				"status_changed",
				"api_trigger",
				"sprint_started",
				"mail_new_message",
			]),
		);
		expect(ACTION_TYPES).toEqual(
			expect.arrayContaining([
				"update_task",
				"trigger_ai_agent",
				"mail_wait_reply",
				"mail_send",
				"docauto_parse_scan",
				"docauto_send_document",
				"drive_folder_files",
			]),
		);
		// The get_automation description must name every type in the lists, or
		// an agent reading only tool descriptions cannot discover it.
		const get = getAutomationTools().find((t) => t.name === "get_automation");
		for (const type of [...TRIGGER_TYPES, ...ACTION_TYPES]) {
			expect(get?.description).toContain(type);
		}
	});

	it("carries the config vocabulary and the edge fields on get_automation", () => {
		// The hardcoded JSON inputSchemas drop every zod .describe(), so the
		// tool description is the only place an agent reads the config shape.
		const get = getAutomationTools().find((t) => t.name === "get_automation");
		expect(get?.description).toContain(AUTOMATION_NODE_CONFIG_DESC);
		expect(get?.description).toContain("Config shape per node type");
		expect(get?.description).toContain("Edge fields");
		expect(get?.description).toContain(
			'mail_wait_reply action it is optional ("replied" or "timeout"',
		);
	});
});

describe("automation lookup tools", () => {
	it("describes the plugin node type lookup with its configSchema contract", () => {
		const tool = getAutomationTools().find(
			(t) => t.name === "list_plugin_node_types",
		);
		expect(tool).toBeDefined();
		expect(tool?.description).toContain("reverse-DNS");
		expect(tool?.description).toContain("configSchema");
		expect(tool?.description).toContain("eventTopic");
		expect(tool?.description).toContain("taskless");
		expect(tool?.description).toContain("workflows:read");
		expect(tool?.inputSchema.required).toEqual(["projectId"]);
	});

	it("describes the docauto forms lookup and the published-only rule", () => {
		const tool = getAutomationTools().find(
			(t) => t.name === "list_docauto_forms",
		);
		expect(tool).toBeDefined();
		expect(tool?.description).toContain("published");
		expect(tool?.description).toContain("form_id");
		expect(tool?.description).toContain("never invent a form_id");
		expect(tool?.description).toContain("docauto_parse_scan");
		expect(tool?.description).toContain("workflows:read");
		expect(tool?.inputSchema.required).toEqual(["projectId"]);
	});

	it("points get_automation at both lookups", () => {
		const get = getAutomationTools().find((t) => t.name === "get_automation");
		expect(get?.description).toContain("list_plugin_node_types");
		expect(get?.description).toContain("list_docauto_forms");
	});

	it("formats plugin node types with label, flags and configSchema", async () => {
		const client = {
			listPluginNodeTypes: vi.fn().mockResolvedValue({
				triggers: [
					{
						type: "com.acme.github.pr_status",
						label: "GitHub PR status",
						eventTopic: "plugin.github.pr",
						taskless: true,
					},
				],
				conditions: [],
				actions: [
					{
						type: "com.acme.github.open_pr",
						label: "Open PR",
						configSchema: { type: "object", required: ["repo"] },
					},
				],
			}),
		} as any;
		const res = await handleAutomationTool(
			"list_plugin_node_types",
			{ projectId: "p1" },
			client,
		);
		const text = res.content[0].text;
		expect(res.isError).toBeUndefined();
		expect(client.listPluginNodeTypes).toHaveBeenCalledWith("p1");
		expect(text).toContain("1 trigger(s), 0 condition(s), 1 action(s)");
		expect(text).toContain(
			"**GitHub PR status** type=com.acme.github.pr_status (taskless, eventTopic: plugin.github.pr)",
		);
		expect(text).toContain(
			'configSchema: {"type":"object","required":["repo"]}',
		);
		expect(text).toContain("configSchema: (none)");
		expect(text).not.toContain("Conditions:");
	});

	it("explains an empty plugin node type reply", async () => {
		const client = {
			listPluginNodeTypes: vi
				.fn()
				.mockResolvedValue({ triggers: [], conditions: [], actions: [] }),
		} as any;
		const res = await handleAutomationTool(
			"list_plugin_node_types",
			{ projectId: "p1" },
			client,
		);
		expect(res.content[0].text).toContain(
			"No plugin-contributed automation node types in this project",
		);
	});

	it("formats docauto forms and marks drafts as not runnable", async () => {
		const client = {
			listDocautoForms: vi.fn().mockResolvedValue([
				{
					id: "f1",
					name: "Invoice",
					description: "Vendor invoice",
					output_format: "xlsx",
					status: "published",
					fields: [{ key: "a" }, { key: "b" }],
					created_at: "",
					updated_at: "",
				},
				{
					id: "f2",
					name: "Waybill",
					description: "",
					output_format: "pdf",
					status: "draft",
					fields: [],
					created_at: "",
					updated_at: "",
				},
			]),
		} as any;
		const res = await handleAutomationTool(
			"list_docauto_forms",
			{ projectId: "p1" },
			client,
		);
		const text = res.content[0].text;
		expect(client.listDocautoForms).toHaveBeenCalledWith("p1");
		expect(text).toContain("Document-automation forms (2):");
		expect(text).toContain(
			"- **Invoice** (status: published, format: xlsx, 2 field(s))",
		);
		expect(text).toContain("ID: f1");
		expect(text).toContain("Description: Vendor invoice");
		expect(text).toContain(
			"not published yet; a docauto block only runs a published form",
		);
		expect(text).toContain("ID: f2");
		expect(text).not.toContain("Description: \n");
	});

	it("explains an empty docauto forms reply", async () => {
		const client = {
			listDocautoForms: vi.fn().mockResolvedValue([]),
		} as any;
		const res = await handleAutomationTool(
			"list_docauto_forms",
			{ projectId: "p1" },
			client,
		);
		expect(res.content[0].text).toContain(
			"No document-automation forms in this project",
		);
	});
});
