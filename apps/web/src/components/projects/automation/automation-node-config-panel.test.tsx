import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { invalidateAgentDirectory } from "@/lib/agent-directory";
import { apiClient } from "@/lib/api-client";
import { type AutomationNode, webhookTokenKey } from "@/lib/automation-api";
import { invalidateMemberDirectory } from "@/lib/member-directory";
import { AutomationNodeConfigPanel } from "./automation-node-config-panel";

const node = {
	id: "n1",
	automation_id: "a1",
	kind: "condition",
	type: "condition",
	config: {
		branches: [
			{
				handle: "b1",
				label: "",
				tree: { field: "status_id", operator: "equals" },
			},
		],
	},
	pos_x: 0,
	pos_y: 0,
} as unknown as AutomationNode;

function renderPanel() {
	return render(
		<QueryClientProvider client={new QueryClient()}>
			<AutomationNodeConfigPanel
				node={node}
				projectId="p1"
				automationId="a1"
				statuses={[{ id: "s1", name: "Todo" } as never]}
				customFields={[]}
				taskTypes={[
					{ id: "t1", name: "Story" } as never,
					{ id: "t2", name: "Bug" } as never,
				]}
				canEdit
				onSave={vi.fn()}
				onClose={vi.fn()}
				onRemove={vi.fn()}
			/>
		</QueryClientProvider>,
	);
}

describe("condition branch value picker", () => {
	it("lists task types after switching the field from status to task type", async () => {
		renderPanel();
		const [fieldSelect] = screen.getAllByRole("combobox");
		await userEvent.click(fieldSelect);
		const fieldList = await screen.findByRole("listbox");
		await userEvent.click(
			within(fieldList).getByRole("option", { name: /task type/i }),
		);

		const combos = screen.getAllByRole("combobox");
		// field, operator, value
		await userEvent.click(combos[2]);
		const list = await screen.findByRole("listbox");
		expect(within(list).getByRole("option", { name: "Story" })).toBeTruthy();
		expect(within(list).getByRole("option", { name: "Bug" })).toBeTruthy();
	});

	it("clears the old field's value when the field changes", async () => {
		const onSave = vi.fn();
		const withValue = {
			...node,
			config: {
				branches: [
					{
						handle: "b1",
						tree: { field: "status_id", operator: "equals", value: "s1" },
					},
				],
			},
		} as unknown as AutomationNode;
		render(
			<QueryClientProvider client={new QueryClient()}>
				<AutomationNodeConfigPanel
					node={withValue}
					projectId="p1"
					automationId="a1"
					statuses={[{ id: "s1", name: "Todo" } as never]}
					customFields={[]}
					taskTypes={[{ id: "t1", name: "Story" } as never]}
					canEdit
					onSave={onSave}
					onClose={vi.fn()}
					onRemove={vi.fn()}
				/>
			</QueryClientProvider>,
		);
		await userEvent.click(screen.getAllByRole("combobox")[0]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: /task type/i,
			}),
		);
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			branches: { tree: { field: string; value?: unknown } }[];
		};
		expect(saved.branches[0].tree.field).toBe("task_type_id");
		expect(saved.branches[0].tree.value).toBeUndefined();
	});

	it("picks a document status and drops the task target", async () => {
		const onSave = vi.fn();
		render(
			<QueryClientProvider client={new QueryClient()}>
				<AutomationNodeConfigPanel
					node={node}
					projectId="p1"
					automationId="a1"
					statuses={[{ id: "s1", name: "Todo" } as never]}
					customFields={[]}
					taskTypes={[]}
					canEdit
					onSave={onSave}
					onClose={vi.fn()}
					onRemove={vi.fn()}
				/>
			</QueryClientProvider>,
		);
		// field, operator, value, and — for a task field — the target picker.
		expect(screen.getAllByRole("combobox")).toHaveLength(4);

		await userEvent.click(screen.getAllByRole("combobox")[0]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: /document status/i,
			}),
		);
		// A document-scoped leaf reads the run's document, so there is no
		// task to retarget: field, operator, value only.
		expect(screen.getAllByRole("combobox")).toHaveLength(3);

		await userEvent.click(screen.getAllByRole("combobox")[2]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: "Filled",
			}),
		);
		await userEvent.click(screen.getByRole("button", { name: /save/i }));

		const saved = onSave.mock.calls[0][0] as {
			branches: {
				tree: { field: string; value?: unknown; target?: unknown };
			}[];
		};
		expect(saved.branches[0].tree.field).toBe("docauto_status");
		expect(saved.branches[0].tree.value).toBe("filled");
		expect(saved.branches[0].tree.target).toBeUndefined();
	});
});

function actionNode(type: string, config: Record<string, unknown>) {
	return {
		id: "n2",
		automation_id: "a1",
		kind: "action",
		type,
		config,
		pos_x: 0,
		pos_y: 0,
	} as unknown as AutomationNode;
}

function renderAction(
	type: string,
	config: Record<string, unknown>,
	onSave = vi.fn(),
) {
	render(
		<QueryClientProvider client={new QueryClient()}>
			<AutomationNodeConfigPanel
				node={actionNode(type, config)}
				projectId="p1"
				automationId="a1"
				statuses={[{ id: "s1", name: "Todo" } as never]}
				customFields={[]}
				taskTypes={[{ id: "t1", name: "Story" } as never]}
				canEdit
				onSave={onSave}
				onClose={vi.fn()}
				onRemove={vi.fn()}
			/>
		</QueryClientProvider>,
	);
	return onSave;
}

describe("update_task field operations", () => {
	it("keeps tag add mode, clear and dynamic rows through a save", async () => {
		const onSave = renderAction("update_task", {
			update: {
				tags: ["review"],
				tags_mode: "add",
				clear: ["due_date"],
				dynamic: { assignee_ids: { source: "parent" } },
			},
		});
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave).toHaveBeenCalledTimes(1);
		const saved = onSave.mock.calls[0][0] as {
			update: Record<string, unknown>;
		};
		expect(saved.update.tags).toEqual(["review"]);
		expect(saved.update.tags_mode).toBe("add");
		expect(saved.update.clear).toEqual(["due_date"]);
		expect(saved.update.dynamic).toEqual({
			assignee_ids: { source: "parent" },
		});
		// The meta keys are not saved as if they were field rows.
		expect(Object.keys(saved.update).sort()).toEqual(
			["clear", "dynamic", "tags", "tags_mode"].sort(),
		);
	});

	it("keeps a stored description through a save", async () => {
		const description = [
			{
				type: "paragraph",
				content: [{ type: "text", text: "Steps", styles: {} }],
			},
		];
		const onSave = renderAction("update_task", {
			update: { description },
		});
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			update: Record<string, unknown>;
		};
		expect(saved.update.description).toEqual(description);
	});

	it("lets the operation of a row be switched to clear", async () => {
		const onSave = renderAction("update_task", {
			update: { due_date: "2026-01-01T00:00:00Z" },
		});
		// the row's operation dropdown reads "Set to"
		await userEvent.click(screen.getByLabelText(/how to apply/i));
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: /clear/i,
			}),
		);
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			update: Record<string, unknown>;
		};
		expect(saved.update).toEqual({ clear: ["due_date"] });
	});
});

describe("new actions", () => {
	it("add_comment saves its text and needs text to save", async () => {
		const onSave = renderAction("add_comment", {});
		const save = screen.getByRole("button", { name: /save/i });
		expect((save as HTMLButtonElement).disabled).toBe(true);
		await userEvent.type(screen.getAllByRole("textbox")[0], "All done");
		await userEvent.click(save);
		expect(onSave.mock.calls[0][0]).toMatchObject({
			comment: { text: "All done" },
		});
	});

	it("notify needs a recipient and a message", async () => {
		const onSave = renderAction("notify", {});
		const save = screen.getByRole("button", { name: /save/i });
		await userEvent.type(screen.getAllByRole("textbox")[0], "Ready");
		expect((save as HTMLButtonElement).disabled).toBe(true);
		await userEvent.click(screen.getAllByRole("switch")[0]);
		await userEvent.click(save);
		expect(onSave.mock.calls[0][0]).toMatchObject({
			notify: { recipients: ["assignees"], message: "Ready" },
		});
	});

	it("link_task saves a type and a single-task target", async () => {
		const onSave = renderAction("link_task", {
			link: { type: "blocks", to: { kind: "parent" } },
		});
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave.mock.calls[0][0]).toMatchObject({
			link: { type: "blocks", to: { kind: "parent" } },
		});
	});

	it("create_task keeps its link and dynamic fields", async () => {
		const onSave = renderAction("create_task", {
			create: {
				title: "T",
				link: "blocks",
				dynamic: { due_date: { source: "parent", offset_days: -1 } },
			},
		});
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			create: Record<string, unknown>;
		};
		expect(saved.create.title).toBe("T");
		expect(saved.create.link).toBe("blocks");
		expect(saved.create.dynamic).toEqual({
			due_date: { source: "parent", offset_days: -1 },
		});
	});
});

const webhookNode: AutomationNode = {
	id: "n-webhook",
	automation_id: "a1",
	kind: "trigger",
	type: "api_trigger",
	config: {},
	pos_x: 0,
	pos_y: 0,
};

const webhookTokenPath =
	"/projects/p1/automations/a1/nodes/n-webhook/webhook-token";

function renderWebhookTokenPanel(
	client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	}),
) {
	const view = render(
		<QueryClientProvider client={client}>
			<AutomationNodeConfigPanel
				node={webhookNode}
				projectId="p1"
				automationId="a1"
				statuses={[]}
				customFields={[]}
				taskTypes={[]}
				canEdit
				onSave={vi.fn()}
				onClose={vi.fn()}
				onRemove={vi.fn()}
			/>
		</QueryClientProvider>,
	);
	return { client, ...view };
}

describe("webhook token persistence", () => {
	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("loads and displays the saved token after reopening the panel", async () => {
		const savedToken = {
			id: "wt1",
			token_prefix: "12345678",
			created_at: "2026-01-01T00:00:00Z",
			last_used_at: null,
		};
		const get = vi
			.spyOn(apiClient.instance, "get")
			.mockResolvedValue({ data: { data: savedToken } } as never);

		renderWebhookTokenPanel();

		expect(await screen.findByText("pacahk_12345678…")).toBeInTheDocument();
		expect(screen.getByText(/token saved/i)).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: /regenerate token/i }),
		).toBeEnabled();
		expect(get).toHaveBeenCalledWith(webhookTokenPath);
	});

	it("shows a generated secret once and caches only its metadata", async () => {
		const initialToken = {
			id: "wt1",
			token_prefix: "12345678",
			created_at: "2026-01-01T00:00:00Z",
			last_used_at: null,
		};
		const rawToken = "pacahk_deadbeef0123456789abcdef0123456789";
		const generatedMetadata = {
			id: "wt2",
			token_prefix: "deadbeef",
			created_at: "2026-01-02T00:00:00Z",
			last_used_at: null,
		};
		const get = vi
			.spyOn(apiClient.instance, "get")
			.mockResolvedValue({ data: { data: initialToken } } as never);
		const post = vi.spyOn(apiClient.instance, "post").mockResolvedValue({
			data: { data: { ...generatedMetadata, token: rawToken } },
		} as never);
		const { client, unmount } = renderWebhookTokenPanel();

		await userEvent.click(
			await screen.findByRole("button", { name: /regenerate token/i }),
		);

		expect(await screen.findByText(rawToken)).toBeInTheDocument();
		expect(post).toHaveBeenCalledWith(webhookTokenPath);
		await waitFor(() =>
			expect(
				client.getQueryData(webhookTokenKey("p1", "a1", "n-webhook")),
			).toEqual(generatedMetadata),
		);
		expect(
			client.getQueryData(webhookTokenKey("p1", "a1", "n-webhook")),
		).not.toHaveProperty("token");

		unmount();
		get.mockResolvedValue({ data: { data: generatedMetadata } } as never);
		renderWebhookTokenPanel(client);

		expect(await screen.findByText("pacahk_deadbeef…")).toBeInTheDocument();
		expect(screen.queryByText(rawToken)).not.toBeInTheDocument();
		expect(screen.getByText(/token saved/i)).toBeInTheDocument();
	});
});

// trigger_ai_agent's sandbox switch follows the chat composer's rule: only a
// chat agent without a static default environment can escalate, so only that
// agent gets a working switch. The switch itself is always rendered — disabled
// with the reason under it for every other agent — so it never disappears
// without an explanation when the picked agent changes.
describe("trigger_ai_agent sandbox switch", () => {
	beforeEach(() => {
		// The member/agent directories are module-level caches keyed by project
		// id, so one test's resolved agent would otherwise answer the next one.
		invalidateMemberDirectory("p1");
		invalidateAgentDirectory("p1");
	});

	afterEach(() => {
		vi.restoreAllMocks();
	});

	function mockDirectories(
		memberId: string,
		agentId: string,
		agent: Record<string, unknown>,
	) {
		vi.spyOn(apiClient.instance, "get").mockImplementation((async (
			url: string,
		) => {
			if (url === "/projects/p1/members") {
				return {
					data: {
						data: {
							items: [
								{
									id: memberId,
									full_name: "Sandbox Agent",
									username: "sandbox-agent",
									member_type: "agent",
									agent_id: agentId,
								},
							],
							next_cursor: null,
						},
					},
				};
			}
			if (url === "/projects/p1/agents") {
				return {
					data: { data: { items: [agent], next_cursor: null } },
				};
			}
			return { data: { data: { items: [], next_cursor: null } } };
		}) as never);
	}

	it("offers the switch for a chat agent and saves code_interpreter", async () => {
		// Distinct ids per test: the member/agent directories are module-level
		// caches, so a reused id would serve the previous test's agent.
		mockDirectories("m1", "ag1", {
			id: "ag1",
			name: "Helper",
			handle: "helper",
			agent_type: "chat",
		});
		const onSave = renderAction("trigger_ai_agent", {
			member_id: "m1",
			message: "Look at this",
		});

		// The name only appears once the member-to-agent lookup resolved.
		expect(await screen.findByText("Sandbox Agent")).toBeInTheDocument();
		const toggle = await screen.findByRole("switch");
		expect(toggle).not.toBeChecked();

		await userEvent.click(toggle);
		await userEvent.click(screen.getByRole("button", { name: /save/i }));

		expect(onSave.mock.calls[0][0]).toMatchObject({
			member_id: "m1",
			code_interpreter: true,
		});
	});

	it("shows a disabled switch for an agent that brings its own environment", async () => {
		mockDirectories("m2", "ag2", {
			id: "ag2",
			name: "Helper",
			handle: "helper",
			agent_type: "chat",
			default_environment_id: "env1",
		});
		renderAction("trigger_ai_agent", { member_id: "m2", message: "Look" });

		expect(await screen.findByText("Sandbox Agent")).toBeInTheDocument();
		// Switch renders as a span with aria-disabled, not a native disabled input.
		expect(screen.getByRole("switch")).toHaveAttribute("aria-disabled", "true");
		// The hint follows the agent directory's own async resolution, so it is
		// awaited too — asserting synchronously here reads the moment before the
		// member→agent lookup landed, when the panel still asks to pick an agent.
		expect(await screen.findByText(/static environment/i)).toBeInTheDocument();
	});

	it("shows a disabled switch for an llm agent, which is always sandboxed", async () => {
		mockDirectories("m3", "ag3", {
			id: "ag3",
			name: "Helper",
			handle: "helper",
			agent_type: "llm",
		});
		renderAction("trigger_ai_agent", { member_id: "m3", message: "Look" });

		expect(await screen.findByText("Sandbox Agent")).toBeInTheDocument();
		expect(screen.getByRole("switch")).toHaveAttribute("aria-disabled", "true");
		expect(
			await screen.findByText(/already runs in a disposable sandbox/i),
		).toBeInTheDocument();
	});
});

// A cron trigger has two mutually exclusive stored shapes: the user-facing
// schedule and the legacy UTC expression. The panel must save exactly the
// shape its active mode shows, because the backend replaces the whole node
// config on save — sending both fields (or a stale one) would either be
// rejected or silently reinterpret the node.
describe("cron schedule builder", () => {
	function renderCron(config: Record<string, unknown>) {
		const onSave = vi.fn();
		render(
			<QueryClientProvider client={new QueryClient()}>
				<AutomationNodeConfigPanel
					node={
						{
							id: "n3",
							automation_id: "a1",
							kind: "trigger",
							type: "cron",
							config,
							pos_x: 0,
							pos_y: 0,
						} as unknown as AutomationNode
					}
					projectId="p1"
					automationId="a1"
					statuses={[{ id: "s1", name: "Todo" } as never]}
					customFields={[]}
					taskTypes={[{ id: "t1", name: "Story" } as never]}
					canEdit
					onSave={onSave}
					onClose={vi.fn()}
					onRemove={vi.fn()}
				/>
			</QueryClientProvider>,
		);
		return onSave;
	}

	it("saves the days, window, step and timezone the builder shows", async () => {
		const onSave = renderCron({});

		// Defaults for a new node: weekdays, 09:00–18:00, hourly.
		const [, intervalSelect] = screen.getAllByRole("combobox");
		await userEvent.click(intervalSelect);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: /45 min/i,
			}),
		);
		// from, to — the weekday chips above are buttons, not inputs.
		const [, toInput] = Array.from(
			document.querySelectorAll<HTMLInputElement>('input[type="time"]'),
		);
		fireEvent.change(toInput, { target: { value: "19:00" } });
		fireEvent.change(screen.getByLabelText("Time zone"), {
			target: { value: "Europe/Moscow" },
		});

		// The summary runs the same window math as the scheduler: 14 fires.
		expect(screen.getByText(/about 14 runs a day/)).toBeInTheDocument();

		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			schedule: Record<string, unknown>;
			cron_expression?: string;
		};
		expect(saved.schedule).toEqual({
			days: [1, 2, 3, 4, 5],
			time_from: "09:00",
			time_to: "19:00",
			interval_minutes: 45,
			timezone: "Europe/Moscow",
		});
		expect(saved).not.toHaveProperty("cron_expression");
	});

	it("refuses to save a schedule without days", async () => {
		const onSave = renderCron({});
		for (const day of ["Mon", "Tue", "Wed", "Thu", "Fri"]) {
			await userEvent.click(screen.getByRole("button", { name: day }));
		}

		expect(
			await screen.findByText(/pick at least one day/i),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: /save/i })).toBeDisabled();
		expect(onSave).not.toHaveBeenCalled();
	});

	it("converts a legacy UTC expression to the builder in UTC", async () => {
		const onSave = renderCron({ cron_expression: "0 9 * * 1-5" });

		// A stored expression opens on the advanced form and says it is UTC.
		expect(screen.getByDisplayValue("0 9 * * 1-5")).toBeInTheDocument();
		expect(screen.getByText(/runs in UTC/i)).toBeInTheDocument();

		await userEvent.click(
			screen.getByRole("button", { name: /convert to builder/i }),
		);
		expect(screen.getByLabelText("Time zone")).toHaveValue("UTC");

		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			schedule: { timezone: string };
			cron_expression?: string;
		};
		expect(saved.schedule.timezone).toBe("UTC");
		expect(saved).not.toHaveProperty("cron_expression");
	});

	it("saves the advanced expression alone", async () => {
		const onSave = renderCron({});
		await userEvent.click(
			screen.getByRole("button", { name: /advanced cron/i }),
		);
		fireEvent.change(screen.getByPlaceholderText("*/15 * * * *"), {
			target: { value: "*/30 * * * *" },
		});

		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			cron_expression?: string;
			schedule?: unknown;
		};
		expect(saved.cron_expression).toBe("*/30 * * * *");
		expect(saved).not.toHaveProperty("schedule");
	});
});

describe("drive folder block", () => {
	/** Answers the panel's four reads: the connections, the caller's accounts,
	 * who the caller is, and one folder's listing. */
	function mockDriveGet(routes: Record<string, unknown> = {}) {
		return vi.spyOn(apiClient.instance, "get").mockImplementation((async (
			url: string,
		) => {
			for (const [prefix, payload] of Object.entries(routes)) {
				if (url.startsWith(prefix)) return payload;
			}
			return { data: { data: { items: [] } } };
		}) as never);
	}

	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("saves the link, the folder and the limits a public block was given", async () => {
		mockDriveGet();
		const onSave = renderAction("drive_folder_files", {
			drive: {
				access: { mode: "public", public_key: "https://disk.yandex.ru/d/abc" },
				path: "disk:/Inbox",
				extensions: ["PDF"],
				portion: 5,
				max_file_mb: 20,
			},
		});

		await userEvent.click(screen.getByRole("button", { name: /save/i }));

		const saved = onSave.mock.calls[0][0] as {
			drive: { access: Record<string, unknown> };
		};
		expect(saved.drive).toMatchObject({
			access: { mode: "public", public_key: "https://disk.yandex.ru/d/abc" },
			path: "disk:/Inbox",
			extensions: ["pdf"],
			backfill: false,
			portion: 5,
			max_file_mb: 20,
		});
		// Only the key of the chosen access is carried, so a later change of
		// mode cannot leave a stale connection behind.
		expect(saved.drive.access).not.toHaveProperty("connection_id");
		expect(saved.drive.access).not.toHaveProperty("user_account_id");
	});

	it("browses only folders and saves the one walked into", async () => {
		mockDriveGet({
			"/projects/p1/drive/browse": {
				data: {
					data: {
						items: [
							{
								path: "disk:/Inbox",
								name: "Inbox",
								is_dir: true,
								checksum: "",
								size: 0,
								modified: "",
							},
							{
								path: "disk:/report.pdf",
								name: "report.pdf",
								is_dir: false,
								checksum: "abc",
								size: 10,
								modified: "",
							},
						],
					},
				},
			},
		});
		const onSave = renderAction("drive_folder_files", {
			drive: {
				access: { mode: "public", public_key: "https://disk.yandex.ru/d/abc" },
			},
		});

		const folder = await screen.findByRole("button", { name: /inbox/i });
		expect(screen.queryByText("report.pdf")).toBeNull();
		await userEvent.click(folder);
		await userEvent.click(screen.getByRole("button", { name: /save/i }));

		const saved = onSave.mock.calls[0][0] as { drive: { path: string } };
		expect(saved.drive.path).toBe("disk:/Inbox");
	});

	it("binds a personal block to the member who picked the account", async () => {
		mockDriveGet({
			"/drive/accounts": {
				data: {
					data: {
						items: [
							{
								id: "d1",
								provider: "yandex_disk",
								name: "My disk",
								credential_kind: "token",
								has_credential: true,
								account_login: "ivan",
								token_expires_at: null,
								status: "active",
								created_at: "",
								updated_at: "",
							},
						],
					},
				},
			},
			"/users/me": { data: { data: { id: "u1" } } },
		});
		const onSave = renderAction("drive_folder_files", {});

		await userEvent.click(screen.getAllByRole("combobox")[0]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: /my account/i,
			}),
		);
		await userEvent.click(screen.getAllByRole("combobox")[1]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: /ivan/i,
			}),
		);
		await userEvent.click(screen.getByRole("button", { name: /save/i }));

		const saved = onSave.mock.calls[0][0] as {
			drive: { access: Record<string, unknown> };
		};
		expect(saved.drive.access).toEqual({
			mode: "personal",
			user_account_id: "d1",
			owner_user_id: "u1",
		});
	});

	it("keeps another member's account and says whose access it is", async () => {
		mockDriveGet({ "/users/me": { data: { data: { id: "u1" } } } });
		const onSave = renderAction("drive_folder_files", {
			drive: {
				access: {
					mode: "personal",
					user_account_id: "d2",
					owner_user_id: "u2",
				},
				path: "disk:/Shared",
			},
		});

		expect(
			await screen.findByText("Another member's account"),
		).toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: /save/i }));

		const saved = onSave.mock.calls[0][0] as {
			drive: { access: Record<string, unknown>; path: string };
		};
		// Saving from another account must not move the block onto it.
		expect(saved.drive.access).toEqual({
			mode: "personal",
			user_account_id: "d2",
			owner_user_id: "u2",
		});
		expect(saved.drive.path).toBe("disk:/Shared");
	});
});

// A credential never belongs in the node config: the builder round-trips the
// whole thing to everyone with workflows:read. What the block stores is a
// reference, and the warning below is the only way an author learns that before
// the activation click refuses.
describe("outbound credential handling", () => {
	const stored = {
		id: "s1",
		project_id: "p1",
		name: "EDI",
		reference: "secret:s1",
		created_at: "2026-12-04T10:00:00Z",
		updated_at: "2026-12-04T10:00:00Z",
	};

	function mockSecrets(secrets: Record<string, unknown>[] = []) {
		vi.spyOn(apiClient.instance, "get").mockImplementation((async (
			url: string,
		) => {
			if (url.startsWith("/projects/p1/http-secrets")) {
				return { data: { data: { items: secrets } } };
			}
			return { data: { data: { items: [] } } };
		}) as never);
		const post = vi.spyOn(apiClient.instance, "post").mockResolvedValue({
			data: { data: stored },
		} as never);
		return post;
	}

	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("flags a literal token sitting in a credential header", async () => {
		mockSecrets();
		renderAction("call_api", {
			method: "POST",
			url: "https://edi.example.test/orders",
			headers: { Authorization: "Bearer super-secret" },
		});

		expect(
			await screen.findByText(/holds the credential itself/i),
		).toBeInTheDocument();
	});

	it("moves the token into a secret and keeps only its reference", async () => {
		const post = mockSecrets();
		const onSave = renderAction("call_api", {
			method: "POST",
			url: "https://edi.example.test/orders",
			headers: { Authorization: "Bearer super-secret" },
		});

		await userEvent.click(
			await screen.findByRole("button", { name: /move to a secret/i }),
		);
		// The header's name seeds the label; the token itself is typed again
		// rather than copied, so it is not spread into a second field.
		expect(screen.getByLabelText("Name")).toHaveValue("Authorization");
		await userEvent.type(screen.getByLabelText("Value"), "Bearer super-secret");
		await userEvent.click(
			screen.getByRole("button", { name: /create secret/i }),
		);

		await waitFor(() => expect(post).toHaveBeenCalled());
		expect(post.mock.calls[0][0]).toBe("/projects/p1/http-secrets");
		expect(post.mock.calls[0][1]).toEqual({
			name: "Authorization",
			value: "Bearer super-secret",
		});

		await userEvent.click(screen.getByRole("button", { name: /^save$/i }));
		const saved = onSave.mock.calls[0][0] as {
			headers: Record<string, string>;
		};
		expect(saved.headers).toEqual({ Authorization: "secret:s1" });
	});

	it("names the secret a reference points at and stays quiet", async () => {
		mockSecrets([stored]);
		renderAction("call_api", {
			method: "GET",
			url: "https://edi.example.test/orders",
			headers: { "X-Api-Key": "secret:s1" },
		});

		expect(await screen.findByText('References "EDI"')).toBeInTheDocument();
		expect(screen.queryByText(/holds the credential itself/i)).toBeNull();
	});

	it("stores the ledger key and the response choice on the node", async () => {
		mockSecrets();
		const onSave = renderAction("call_api", {
			method: "POST",
			url: "https://edi.example.test/orders",
		});

		// fireEvent rather than userEvent.type: the template's braces are typing
		// syntax for userEvent, and 500 keystrokes are slow besides.
		fireEvent.change(screen.getByLabelText("Idempotency key"), {
			target: { value: "{{task.custom_field.order_no}}" },
		});
		await userEvent.click(screen.getByRole("switch"));
		await userEvent.click(screen.getByRole("button", { name: /^save$/i }));

		const saved = onSave.mock.calls[0][0] as Record<string, unknown>;
		expect(saved.idempotency_key).toBe("{{task.custom_field.order_no}}");
		expect(saved.save_response).toBe(true);
	});

	it("leaves both policy fields out when the block was given neither", async () => {
		mockSecrets();
		const onSave = renderAction("call_api", {
			method: "GET",
			url: "https://edi.example.test/orders",
		});

		await userEvent.click(screen.getByRole("button", { name: /^save$/i }));
		const saved = onSave.mock.calls[0][0] as Record<string, unknown>;
		expect(saved).not.toHaveProperty("idempotency_key");
		expect(saved).not.toHaveProperty("save_response");
	});

	it("keeps a stored key and switch when the block is reopened", async () => {
		mockSecrets();
		const onSave = renderAction("call_api", {
			method: "POST",
			url: "https://edi.example.test/orders",
			idempotency_key: "{{task.id}}",
			save_response: true,
		});

		expect(screen.getByLabelText("Idempotency key")).toHaveValue("{{task.id}}");
		expect(screen.getByRole("switch")).toBeChecked();

		await userEvent.click(screen.getByRole("button", { name: /^save$/i }));
		const saved = onSave.mock.calls[0][0] as Record<string, unknown>;
		expect(saved.idempotency_key).toBe("{{task.id}}");
		expect(saved.save_response).toBe(true);
	});

	it("warns past the key's length instead of silently truncating", async () => {
		mockSecrets();
		renderAction("call_api", {
			method: "POST",
			url: "https://edi.example.test/orders",
		});

		fireEvent.change(screen.getByLabelText("Idempotency key"), {
			target: { value: "x".repeat(513) },
		});
		expect(
			await screen.findByText(/must stay under 512 characters/i),
		).toBeInTheDocument();
	});
});

/** A trigger node with the given config — the api_trigger form's own surface. */
function renderTriggerConfig(
	config: Record<string, unknown>,
	onSave = vi.fn(),
) {
	vi.spyOn(apiClient.instance, "get").mockResolvedValue({
		data: { data: null },
	} as never);
	render(
		<QueryClientProvider client={new QueryClient()}>
			<AutomationNodeConfigPanel
				node={
					{
						id: "n-webhook",
						automation_id: "a1",
						kind: "trigger",
						type: "api_trigger",
						config,
						pos_x: 0,
						pos_y: 0,
					} as unknown as AutomationNode
				}
				projectId="p1"
				automationId="a1"
				statuses={[]}
				customFields={[]}
				taskTypes={[]}
				canEdit
				onSave={onSave}
				onClose={vi.fn()}
				onRemove={vi.fn()}
			/>
		</QueryClientProvider>,
	);
	return onSave;
}

describe("api_trigger input fields", () => {
	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("shows the declared contract and a curl example that matches it", () => {
		renderTriggerConfig({
			input_fields: [
				{ key: "order_id", type: "string", required: true, enum: ["a", "b"] },
				{ key: "amount", type: "number" },
			],
			idempotency_field: "order_id",
		});

		expect(screen.getAllByLabelText("Field key")[0]).toHaveValue("order_id");
		// A comma-separated list is how the enum is edited, so it has to read back.
		expect(screen.getByLabelText("Allowed values")).toHaveValue("a, b");
		expect(screen.getByText("Repeat key field")).toBeInTheDocument();
		expect(screen.getByText("Example call")).toBeInTheDocument();
		expect(screen.getByText(/-d '\{"order_id":"a","amount":1\}'/)).toBeTruthy();
	});

	it("saves a typed field as the trigger's input contract", async () => {
		const onSave = renderTriggerConfig({});

		await userEvent.click(screen.getByRole("button", { name: /add field/i }));
		await userEvent.type(screen.getByLabelText("Field key"), "sku");
		await userEvent.click(screen.getByRole("button", { name: /^save$/i }));

		const saved = onSave.mock.calls[0][0] as {
			input_fields: { key: string; type: string; required?: boolean }[];
		};
		expect(saved.input_fields).toEqual([{ key: "sku", type: "string" }]);
	});

	it("refuses to save a key the request body already owns", async () => {
		const onSave = renderTriggerConfig({ input_fields: [{ key: "raw" }] });

		expect(
			await screen.findByText(/is reserved for the request body/i),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: /^save$/i })).toBeDisabled();
		expect(onSave).not.toHaveBeenCalled();
	});
});

describe("condition on an activation field", () => {
	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("names the field by key and hides the task target", async () => {
		const onSave = vi.fn();
		render(
			<QueryClientProvider client={new QueryClient()}>
				<AutomationNodeConfigPanel
					node={node}
					projectId="p1"
					automationId="a1"
					statuses={[{ id: "s1", name: "Todo" } as never]}
					customFields={[]}
					taskTypes={[]}
					canEdit
					onSave={onSave}
					onClose={vi.fn()}
					onRemove={vi.fn()}
				/>
			</QueryClientProvider>,
		);
		// field, operator, value, and the target picker a task field needs.
		expect(screen.getAllByRole("combobox")).toHaveLength(4);

		await userEvent.click(screen.getAllByRole("combobox")[0]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: /activation field/i,
			}),
		);

		// The value came from the request, not from a task: field and operator
		// only, with a free-text key beside them.
		expect(screen.getAllByRole("combobox")).toHaveLength(2);
		const keyInput = screen.getByPlaceholderText(/field key, e\.g\. order_id/i);
		fireEvent.change(keyInput, { target: { value: "order_id" } });

		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			branches: {
				tree: { field: string; field_key?: string; target?: unknown };
			}[];
		};
		expect(saved.branches[0].tree.field).toBe("event_field");
		expect(saved.branches[0].tree.field_key).toBe("order_id");
		expect(saved.branches[0].tree.target).toBeUndefined();
	});
});

// The mail blocks write through a mailbox the author may not be allowed to read,
// and the pause they configure is the only one whose deadline the server enforces
// on the author's behalf. Both facts show up here: the picker degrades to a plain
// id when mail:read is missing, and an unpaced pause cannot be saved at all — a
// wait without a ceiling would hold its run open forever.
describe("mail blocks", () => {
	const mailboxes = [
		{
			id: "mb1",
			project_id: "p1",
			email: "help@acme.test",
			display_name: "Helpdesk",
			allow_send: true,
			status: "active",
		},
		{
			id: "mb2",
			project_id: "p1",
			email: "muted@acme.test",
			display_name: "Muted",
			allow_send: false,
			status: "active",
		},
	];

	/** Answers the panel's reads: the caller's project actions and the mailbox list. */
	function mockMailGet(actions: string[]) {
		return vi.spyOn(apiClient.instance, "get").mockImplementation((async (
			url: string,
		) => {
			if (url.startsWith("/projects/p1/members/me/permissions")) {
				return { data: { data: { actions } } };
			}
			if (url.startsWith("/projects/p1/mailboxes")) {
				return { data: { data: { items: mailboxes } } };
			}
			return { data: { data: { items: [] } } };
		}) as never);
	}

	function renderTrigger(type: string, config: Record<string, unknown>) {
		const onSave = vi.fn();
		render(
			<QueryClientProvider client={new QueryClient()}>
				<AutomationNodeConfigPanel
					node={
						{
							id: "n4",
							automation_id: "a1",
							kind: "trigger",
							type,
							config,
							pos_x: 0,
							pos_y: 0,
						} as unknown as AutomationNode
					}
					projectId="p1"
					automationId="a1"
					statuses={[{ id: "s1", name: "Todo" } as never]}
					customFields={[]}
					taskTypes={[{ id: "t1", name: "Story" } as never]}
					canEdit
					onSave={onSave}
					onClose={vi.fn()}
					onRemove={vi.fn()}
				/>
			</QueryClientProvider>,
		);
		return onSave;
	}

	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("narrows the trigger to one mailbox and drops the field for any", async () => {
		mockMailGet(["mail:read", "workflows:write"]);
		const onSave = renderTrigger("mail_new_message", {});

		// "Any mailbox of this project" is the default, so the saved config carries
		// no mailbox_id at all rather than an empty one.
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave.mock.calls[0][0]).toEqual({});

		await userEvent.click(screen.getByRole("combobox"));
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: /helpdesk/i,
			}),
		);
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave.mock.calls[1][0]).toEqual({ mailbox_id: "mb1" });
	});

	it("hides the mailbox picker without mail:read but still saves", async () => {
		mockMailGet(["workflows:write"]);
		const onSave = renderTrigger("mail_new_message", { mailbox_id: "mb1" });

		expect(
			await screen.findByText(/cannot read this project's mail/i),
		).toBeInTheDocument();
		expect(screen.queryByRole("combobox")).toBeNull();

		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		// The stored id survives without the list: hiding the picker must not
		// quietly erase which mailbox the block was pointed at.
		expect(onSave.mock.calls[0][0]).toEqual({ mailbox_id: "mb1" });
	});

	it("sends to typed addresses and offers only a mailbox allowed to send", async () => {
		mockMailGet(["mail:read", "workflows:write"]);
		const onSave = renderAction("mail_send", {
			mail: {
				subject: "Re: {{mail.subject}}",
				text: "We are on it.",
			},
		});

		// An empty To is a normal shape under a mail trigger — the letter answers
		// the request the run came from — so it warns instead of blocking the save.
		expect(
			await screen.findByText(/goes to whoever wrote the request/i),
		).toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave.mock.calls[0][0]).toMatchObject({
			mail: { subject: "Re: {{mail.subject}}", text: "We are on it." },
		});
		expect(onSave.mock.calls[0][0].mail.to).toBeUndefined();

		await userEvent.type(
			screen.getByLabelText("To"),
			"a@acme.test, b@acme.test\nc@acme.test",
		);
		await userEvent.click(screen.getByRole("combobox"));
		const options = within(await screen.findByRole("listbox"));
		expect(options.getByRole("option", { name: /helpdesk/i })).toBeTruthy();
		// Muted cannot send, so it is not offered as a sender.
		expect(options.queryByRole("option", { name: /muted/i })).toBeNull();
		await userEvent.click(options.getByRole("option", { name: /helpdesk/i }));
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave.mock.calls[1][0]).toMatchObject({
			mail: {
				mailbox_id: "mb1",
				to: ["a@acme.test", "b@acme.test", "c@acme.test"],
			},
		});
	});

	it("refuses a letter with no body and a key past the service's bound", async () => {
		mockMailGet(["mail:read", "workflows:write"]);
		const onSave = renderAction("mail_send", {});

		const save = screen.getByRole("button", { name: /save/i });
		expect(await screen.findByText(/needs a body/i)).toBeInTheDocument();
		// No body alone does not block the button: the run may still fill it from
		// the request. It is the oversized key that has to stop the save.
		await userEvent.type(
			screen.getByLabelText("Text"),
			"Hello there, one moment please.",
		);
		fireEvent.change(screen.getByLabelText(/idempotency/i), {
			target: { value: "k".repeat(300) },
		});
		expect(await screen.findByText(/too long/i)).toBeInTheDocument();
		await userEvent.click(save);
		expect(onSave).not.toHaveBeenCalled();
	});

	it("pauses for a reply only with a deadline inside the allowed ceiling", async () => {
		mockMailGet(["mail:read", "workflows:write"]);
		const onSave = renderAction("mail_wait_reply", {});

		// The two endings are named where the author draws the edges from.
		expect(await screen.findByText(/two ways out/i)).toBeInTheDocument();
		expect(screen.getByText(/replied/i)).toBeTruthy();
		expect(screen.getByText(/timeout/i)).toBeTruthy();
		expect(
			(screen.getByRole("button", { name: /save/i }) as HTMLButtonElement)
				.disabled,
		).toBe(true);

		fireEvent.change(screen.getByLabelText("Wait (minutes)"), {
			target: { value: "120" },
		});
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave.mock.calls[0][0]).toEqual({
			mail: { wait_minutes: 120 },
		});

		fireEvent.change(screen.getByLabelText("Wait (minutes)"), {
			target: { value: "99999999" },
		});
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave).toHaveBeenCalledTimes(1);
	});
});

// ── Cross-project destinations (a6.8) ────────────────────────────────────────

// The allow-list read is the only new request these nodes make; every other
// listing stays empty, so a test states the grants and nothing else.
function mockCrossAccess(view: {
	constrained: boolean;
	targets?: { project_id: string; name: string; op?: string }[];
}) {
	return vi.spyOn(apiClient.instance, "get").mockImplementation((async (
		url: string,
	) => {
		if (url === "/projects/p1/cross-access/targets") {
			return { data: { data: view } };
		}
		return { data: { data: { items: [] } } };
	}) as never);
}

describe("create_task destination project", () => {
	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("stays out of the way while the allow-list does not bind the project", async () => {
		mockCrossAccess({ constrained: false, targets: [] });
		const onSave = renderAction("create_task", { create: { title: "T" } });

		await waitFor(() =>
			expect(screen.queryByText(/no receiving project is allowed/i)).toBeNull(),
		);
		expect(
			screen.queryByRole("combobox", { name: "Receiving project" }),
		).toBeNull();

		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			create: Record<string, unknown>;
		};
		expect(saved.create.project_id).toBeUndefined();
	});

	it("offers the granted project, files there and drops what the board owns", async () => {
		mockCrossAccess({
			constrained: true,
			targets: [{ project_id: "p9", name: "CRM", op: "tasks" }],
		});
		const onSave = renderAction("create_task", {
			create: { title: "T", status_id: "s1", link: "blocks" },
		});

		const trigger = await screen.findByRole("combobox", {
			name: "Receiving project",
		});
		await userEvent.click(trigger);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: "CRM",
			}),
		);

		// A foreign destination invalidates the home board: the status row, the
		// parent link and the hint that says why.
		expect(
			await screen.findByText(/filed in the receiving project/i),
		).toBeInTheDocument();
		expect(screen.queryByText("Link to parent")).toBeNull();

		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		const saved = onSave.mock.calls[0][0] as {
			create: Record<string, unknown>;
		};
		expect(saved.create.project_id).toBe("p9");
		expect(saved.create.status_id).toBeUndefined();
		expect(saved.create.link).toBeUndefined();
		expect(saved.create.title).toBe("T");
	});

	it("keeps a revoked destination visible and says the save will be refused", async () => {
		mockCrossAccess({
			constrained: true,
			targets: [{ project_id: "p9", name: "CRM", op: "tasks" }],
		});
		renderAction("create_task", {
			create: { title: "T", project_id: "p7" },
		});

		const trigger = await screen.findByRole("combobox", {
			name: "Receiving project",
		});
		expect(trigger.textContent).toContain("p7");
		expect(
			screen.getByText(/no longer on the site's access list/i),
		).toBeInTheDocument();
	});

	it("says leads stay home when the list grants nothing", async () => {
		mockCrossAccess({ constrained: true, targets: [] });
		renderAction("create_task", { create: { title: "T" } });

		expect(
			await screen.findByText(/no receiving project is allowed/i),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("combobox", { name: "Receiving project" }),
		).toBeNull();
	});

	it("takes a task id instead of a picker for a foreign target project", async () => {
		mockCrossAccess({
			constrained: true,
			targets: [{ project_id: "p9", name: "CRM", op: "tasks" }],
		});
		const onSave = renderAction("update_task", {
			update: { tags: ["x"] },
			target: { kind: "other" },
		});

		// The write actions name a task in another project, and only a site project
		// with a grant is asked which one that task lives in.
		const scope = await screen.findByRole("combobox", {
			name: "Target project",
		});
		await userEvent.click(scope);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: "CRM",
			}),
		);

		// The grant is a write, not a read: no browse list, and the reason shown.
		const input = await screen.findByPlaceholderText(
			"Task id in the receiving project",
		);
		expect(screen.getByText(/opens a write, not a read/i)).toBeInTheDocument();
		fireEvent.change(input, { target: { value: "  9d2b-1  " } });
		await userEvent.click(screen.getByRole("button", { name: /save/i }));
		expect(onSave.mock.calls[0][0]).toMatchObject({
			target: { kind: "other", other_task_id: "9d2b-1" },
		});
	});
});
