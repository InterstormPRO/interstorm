// The «Forms and leads» destination block after the cross-project allow-list:
// the receiver picker is fed by GET /cross-access/targets rather than the
// project directory, a receiver whose grant died stays listed under its own
// name with a warning, the assignee roster follows the receiver, and the runs
// ledger says which project the leads landed in.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { SiteForm, SiteFormField, SiteFormRunsPage } from "@/lib/site-api";

// Query options capture their fetchers at module scope, so the seam is the HTTP
// layer rather than the api module.
const h = vi.hoisted(() => ({
	get: vi.fn(),
	post: vi.fn(),
	put: vi.fn(),
	patch: vi.fn(),
	del: vi.fn(),
}));

vi.mock("@/lib/api-client", () => ({
	apiClient: {
		instance: {
			get: h.get,
			post: h.post,
			put: h.put,
			patch: h.patch,
			delete: h.del,
		},
	},
}));

// <Link> wants a RouterProvider ancestor; the ledger's task link is under test
// for its params, so a plain anchor that carries them is enough.
vi.mock("@tanstack/react-router", async () => {
	const actual = await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	);
	return {
		...actual,
		Link: ({
			children,
			to,
			params,
		}: ComponentProps<"a"> & Record<string, unknown>) => (
			<a
				href={typeof to === "string" ? to : undefined}
				data-params={JSON.stringify(params)}
			>
				{children}
			</a>
		),
	};
});

import { SiteLeadsPanel } from "./site-leads-panel";

const PROJECT = "p1";
const SITE_ID = "s1";
const FORM_ID = "f1";

/** The directory (/projects) — what the picker used to offer wholesale. */
const DIRECTORY = [
	{ id: PROJECT, name: "Site HQ" },
	{ id: "p9", name: "CRM" },
	{ id: "p2", name: "Marketing" },
	{ id: "p7", name: "Legacy CRM" },
];

const MEMBERS = {
	items: [
		{ id: "m1", user_id: "u1", username: "ann", full_name: "Ann" },
		{ id: "m2", user_id: "u2", username: "bob", full_name: "Bob" },
	],
};

function field(overrides: Partial<SiteFormField> = {}): SiteFormField {
	return { key: "name", label: "Name", type: "text", ...overrides };
}

function makeForm(overrides: Partial<SiteForm> = {}): SiteForm {
	return {
		id: FORM_ID,
		site_id: SITE_ID,
		slug: "main",
		name: "Contact",
		fields: [field()],
		submit_label: "",
		success_text: "",
		destination_kind: "lead_task",
		lead_project_id: null,
		lead_tags: [],
		lead_assignee_id: null,
		lead_task_type_id: null,
		lead_due_days: null,
		lead_notify_emails: [],
		automation_id: null,
		node_id: null,
		has_token: true,
		webhook_path: "/api/v1/public/automation/n1",
		inbox_task_id: null,
		target_project_id: PROJECT,
		created_at: "2026-01-01T00:00:00.000Z",
		updated_at: "2026-01-02T00:00:00.000Z",
		...overrides,
	};
}

type CrossView = {
	constrained: boolean;
	targets?: { project_id: string; name: string; op?: string }[];
};

let form: SiteForm = makeForm();
let runs: SiteFormRunsPage = { items: [], page_size: 10 };
let cross: CrossView = { constrained: false, targets: [] };
let taskTypes: { id: string; project_id: string; name: string }[] = [];

function env<T>(payload: T) {
	return { data: { data: payload } };
}

function renderPanel() {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
			mutations: { retry: false },
		},
	});
	const view = render(
		<QueryClientProvider client={client}>
			<SiteLeadsPanel projectId={PROJECT} siteId={SITE_ID} canWrite />
		</QueryClientProvider>,
	);
	return { ...view, client };
}

/** Opens the receiver picker and clicks the option with this label. */
async function pickReceiver(name: string | RegExp) {
	const trigger = await screen.findByRole("combobox", {
		name: "Receiving project",
	});
	await userEvent.click(trigger);
	const listbox = await screen.findByRole("listbox");
	await userEvent.click(within(listbox).getByRole("option", { name }));
}

function savedDestination(): Record<string, unknown> {
	const call = h.put.mock.calls.find(([url]) =>
		String(url).endsWith("/destination"),
	);
	if (!call) throw new Error("no destination PUT was sent");
	return call[1] as Record<string, unknown>;
}

beforeEach(() => {
	form = makeForm();
	runs = { items: [], page_size: 10 };
	cross = { constrained: false, targets: [] };
	taskTypes = [];
	h.get.mockReset();
	h.post.mockReset();
	h.put.mockReset();
	h.patch.mockReset();
	h.del.mockReset();
	h.get.mockImplementation(async (url: string) => {
		if (url.endsWith("/forms")) return env({ items: [form] });
		if (url.endsWith("/runs")) return env(runs);
		if (url.endsWith("/forms/destinations")) return env({ items: [] });
		if (url.endsWith("/cross-access/targets")) return env(cross);
		if (url === "/projects") return env({ items: DIRECTORY });
		if (url.endsWith("/members")) return env(MEMBERS);
		if (url.endsWith("/task-types")) return env({ items: taskTypes });
		return env({ items: [] });
	});
	h.put.mockImplementation(async () => env(form));
});

describe("SiteLeadsPanel receiver project", () => {
	it("still lists the whole directory while the allow-list does not bind", async () => {
		cross = { constrained: false, targets: [] };
		renderPanel();

		await pickReceiver("Marketing");
		await userEvent.click(
			screen.getByRole("button", { name: "Save destination" }),
		);

		await waitFor(() => expect(savedDestination()).toBeTruthy());
		expect(savedDestination().project_id).toBe("p2");
	});

	it("offers only the granted receiver once the site is constrained", async () => {
		cross = {
			constrained: true,
			targets: [{ project_id: "p9", name: "CRM", op: "tasks" }],
		};
		renderPanel();

		const trigger = await screen.findByRole("combobox", {
			name: "Receiving project",
		});
		await userEvent.click(trigger);
		const listbox = await screen.findByRole("listbox");
		expect(within(listbox).getByRole("option", { name: "CRM" })).toBeTruthy();
		// The directory holds Marketing, but no grant points there: choosing it
		// would be a choice the save refuses.
		expect(
			within(listbox).queryByRole("option", { name: "Marketing" }),
		).toBeNull();

		await userEvent.click(within(listbox).getByRole("option", { name: "CRM" }));
		await userEvent.click(
			screen.getByRole("button", { name: "Save destination" }),
		);
		await waitFor(() =>
			expect(savedDestination()).toMatchObject({
				kind: "lead_task",
				project_id: "p9",
				assignee_id: null,
			}),
		);
	});

	it("keeps a revoked receiver visible by name and warns the save is refused", async () => {
		cross = {
			constrained: true,
			targets: [{ project_id: "p9", name: "CRM", op: "tasks" }],
		};
		form = makeForm({ lead_project_id: "p7" });
		renderPanel();

		await pickReceiver("Legacy CRM");
		expect(
			await screen.findByText(/grant for this receiver was revoked/i),
		).toBeInTheDocument();
		// The picker still offers it: the form really does route there today, and
		// hiding the row would show "own project" while the server disagrees.
		expect(
			screen.getByText(/only projects on this site's access list/i),
		).toBeTruthy();
	});

	it("says leads stay home when the list grants nothing", async () => {
		cross = { constrained: true, targets: [] };
		renderPanel();

		expect(
			await screen.findByText(/no receiving project/i),
		).toBeInTheDocument();
		await pickReceiver(/this site's project/i);
		expect(screen.queryByRole("option", { name: "CRM" })).toBeNull();
	});

	it("re-points the assignee roster at the receiver and drops a stale assignee", async () => {
		cross = {
			constrained: true,
			targets: [{ project_id: "p9", name: "CRM", op: "tasks" }],
		};
		form = makeForm({ lead_assignee_id: "u1", lead_task_type_id: "tt1" });
		renderPanel();

		await pickReceiver("CRM");
		await waitFor(() =>
			expect(h.get).toHaveBeenCalledWith(
				`/projects/p9/members`,
				expect.objectContaining({
					params: expect.objectContaining({ page_size: 100 }),
				}),
			),
		);

		await userEvent.click(
			screen.getByRole("button", { name: "Save destination" }),
		);
		await waitFor(() =>
			expect(savedDestination()).toMatchObject({
				project_id: "p9",
				assignee_id: null,
				task_type_id: null,
			}),
		);
	});

	it("carries the task type, arrival-relative due date and e-mail list into the save", async () => {
		taskTypes = [{ id: "tt1", project_id: PROJECT, name: "Epic" }];
		renderPanel();

		const typeTrigger = await screen.findByRole("combobox", {
			name: "Task type",
		});
		await userEvent.click(typeTrigger);
		const listbox = await screen.findByRole("listbox");
		await userEvent.click(
			within(listbox).getByRole("option", { name: "Epic" }),
		);

		await userEvent.type(
			screen.getByPlaceholderText("0 — today; leave empty for no due date"),
			"0",
		);
		await userEvent.type(
			screen.getByPlaceholderText(
				"Comma-separated addresses, e.g. sales@example.com",
			),
			"sales@example.com, owner@example.com",
		);
		await userEvent.click(
			screen.getByRole("button", { name: "Save destination" }),
		);
		await waitFor(() =>
			expect(savedDestination()).toMatchObject({
				kind: "lead_task",
				task_type_id: "tt1",
				due_days: 0,
				notify_emails: ["sales@example.com", "owner@example.com"],
			}),
		);
	});

	it("explains the missing mailbox and clears the hint once the list changes", async () => {
		h.put.mockRejectedValue({
			response: {
				data: {
					success: false,
					error_code: "LEAD_NOTIFY_MAILBOX_MISSING",
					error: "receiving project has no sendable mailbox",
				},
			},
		});
		renderPanel();

		const emails = await screen.findByPlaceholderText(
			"Comma-separated addresses, e.g. sales@example.com",
		);
		await userEvent.type(emails, "sales@example.com");
		await userEvent.click(
			screen.getByRole("button", { name: "Save destination" }),
		);
		expect(
			await screen.findByText(/has no sendable mailbox/i),
		).toBeInTheDocument();

		await userEvent.clear(emails);
		await waitFor(() =>
			expect(screen.queryByText(/has no sendable mailbox/i)).toBeNull(),
		);
	});
});

describe("SiteLeadsPanel runs ledger", () => {
	it("names the receiving project and links the task into it", async () => {
		form = makeForm({ destination_kind: "lead_task", target_project_id: "p9" });
		runs = {
			items: [
				{
					id: "r1",
					status: "completed",
					task_id: "t9",
					started_at: "2026-03-01T10:00:00.000Z",
					finished_at: "2026-03-01T10:00:05.000Z",
				},
			],
			page_size: 10,
		};
		renderPanel();

		expect(
			await screen.findByText(/leads from this form are filed in CRM/i),
		).toBeInTheDocument();
		const link = await screen.findByRole("link", { name: "Task" });
		expect(JSON.parse(link.getAttribute("data-params") ?? "{}")).toMatchObject({
			projectId: "p9",
			taskId: "t9",
		});
	});

	it("stays silent when the leads land in the site's own project", async () => {
		runs = {
			items: [
				{
					id: "r2",
					status: "completed",
					task_id: "t1",
					started_at: "2026-03-01T10:00:00.000Z",
					finished_at: null,
				},
			],
			page_size: 10,
		};
		renderPanel();

		await screen.findByRole("link", { name: "Task" });
		expect(screen.queryByText(/are filed in/i)).toBeNull();
		expect(
			JSON.parse(
				screen
					.getByRole("link", { name: "Task" })
					.getAttribute("data-params") ?? "{}",
			),
		).toMatchObject({ projectId: PROJECT, taskId: "t1" });
	});
});
