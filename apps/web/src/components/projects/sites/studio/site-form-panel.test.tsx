// The studio's form panel is a second door into the same destination contract as
// the leads tab. It only switches the kind, so a save has to carry the receiver
// project the owner picked over there — dropping it would silently pull a site's
// leads back home while the leads tab still shows the grant.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { ActiveForm } from "@/components/projects/sites/studio/use-inline-field";
import type { SiteForm } from "@/lib/site-api";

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

// The panel's header renders a router <Link>, which wants a RouterProvider.
vi.mock("@tanstack/react-router", async () => {
	const actual = await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	);
	return {
		...actual,
		Link: ({ children, to }: ComponentProps<"a"> & Record<string, unknown>) => (
			<a href={typeof to === "string" ? to : undefined}>{children}</a>
		),
	};
});

// jsdom has no ResizeObserver; the panel measures the preview column with one.
vi.stubGlobal(
	"ResizeObserver",
	class {
		observe() {}
		unobserve() {}
		disconnect() {}
	},
);

import { SiteFormPanel } from "./site-form-panel";

const PROJECT = "p1";
const SITE_ID = "s1";

const ACTIVE: ActiveForm = { form: "main", rect: null, page: "/" };

function makeForm(overrides: Partial<SiteForm> = {}): SiteForm {
	return {
		id: "f1",
		site_id: SITE_ID,
		slug: "main",
		name: "Contact",
		fields: [{ key: "name", label: "Name", type: "text" }],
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
		inbox_task_id: "t1",
		target_project_id: PROJECT,
		created_at: "2026-01-01T00:00:00.000Z",
		updated_at: "2026-01-02T00:00:00.000Z",
		...overrides,
	};
}

function renderPanel(form: SiteForm) {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
			mutations: { retry: false },
		},
	});
	// Seeded rather than fetched: the panel's own reads share the forms key.
	client.setQueryData(
		["projects", PROJECT, "sites", SITE_ID, "forms"] as const,
		[form],
	);
	const containerRef = { current: document.createElement("div") };
	const noop = () => {};
	const view = render(
		<QueryClientProvider client={client}>
			<SiteFormPanel
				projectId={PROJECT}
				siteId={SITE_ID}
				containerRef={containerRef}
				active={ACTIVE}
				canWrite
				onSaved={noop}
				onClose={noop}
			/>
		</QueryClientProvider>,
	);
	return { ...view, client };
}

function destinationPayload(): Record<string, unknown> {
	const call = h.put.mock.calls.find(([url]) =>
		String(url).endsWith("/destination"),
	);
	if (!call) throw new Error("no destination PUT was sent");
	return call[1] as Record<string, unknown>;
}

beforeEach(() => {
	h.get.mockReset();
	h.post.mockReset();
	h.put.mockReset();
	h.patch.mockReset();
	h.del.mockReset();
	h.get.mockResolvedValue({ data: { data: { items: [] } } });
	h.put.mockImplementation(async () => ({ data: { data: makeForm() } }));
	h.patch.mockImplementation(async () => ({ data: { data: makeForm() } }));
});

describe("SiteFormPanel destination save", () => {
	it("carries the receiver project the leads tab picked", async () => {
		const form = makeForm({
			lead_project_id: "p9",
			target_project_id: "p9",
		});
		renderPanel(form);

		await userEvent.click(
			await screen.findByRole("button", { name: "Save destination" }),
		);
		await waitFor(() => expect(h.put).toHaveBeenCalled());
		expect(destinationPayload()).toMatchObject({
			kind: "lead_task",
			project_id: "p9",
		});
	});

	it("sends no project_id while leads still land at home", async () => {
		renderPanel(makeForm({ lead_project_id: null }));

		await userEvent.click(
			await screen.findByRole("button", { name: "Save destination" }),
		);
		await waitFor(() => expect(h.put).toHaveBeenCalled());
		expect(destinationPayload().project_id).toBeUndefined();
		expect(destinationPayload().kind).toBe("lead_task");
	});

	it("leaves the receiver out of an automation switch", async () => {
		const form = makeForm({
			destination_kind: "automation",
			lead_project_id: "p9",
			automation_id: "a1",
		});
		renderPanel(form);

		await userEvent.click(
			await screen.findByRole("button", { name: "Save destination" }),
		);
		await waitFor(() => expect(h.put).toHaveBeenCalled());
		// project_id is a lead_task field; sending it with an automation would
		// re-provision the intake for a destination that has no lead routing.
		expect(destinationPayload()).toMatchObject({
			kind: "automation",
			automation_id: "a1",
		});
		expect(destinationPayload().project_id).toBeUndefined();
	});
});
