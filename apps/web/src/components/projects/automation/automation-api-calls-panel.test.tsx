import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { apiClient } from "@/lib/api-client";
import { AutomationApiCallsPanel } from "./automation-api-calls-panel";

const sent = {
	id: "c1",
	automation_id: "a1",
	node_id: "n1",
	kind: "call_api",
	dedup_key: "ORD-7",
	run_id: "r1",
	status: "sent",
	attempts: 1,
	duplicates: 0,
	method: "POST",
	host: "edi.example.test",
	path: "/orders",
	response_status: 200,
	last_error: "",
	expires_at: "2026-12-05T10:00:00Z",
	body_expires_at: null,
	has_body: false,
	created_at: "2026-12-04T09:00:00Z",
	updated_at: "2026-12-04T09:00:05Z",
};

/** The row an operator actually comes here for: no answer, no failure. */
const stuck = {
	...sent,
	id: "c2",
	path: "/shipments",
	dedup_key: "SHIP-11",
	status: "unknown",
	attempts: 2,
	duplicates: 1,
	response_status: null,
	last_error: "connection reset by peer",
	has_body: true,
	body_expires_at: "2026-12-05T10:00:00Z",
};

const rows = [sent, stuck];

function renderPanel(
	props: { canReset?: boolean; canReadBody?: boolean } = {},
) {
	render(
		<QueryClientProvider client={new QueryClient()}>
			<AutomationApiCallsPanel
				projectId="p1"
				automationId="a1"
				nodeLabel={(id) => (id === "n1" ? "Send to EDI" : id)}
				canReset={props.canReset ?? false}
				canReadBody={props.canReadBody ?? false}
			/>
		</QueryClientProvider>,
	);
}

/** Answers the journal list, and one row's stored answer when it is asked for. */
function mockJournal(items: Record<string, unknown>[]) {
	return vi.spyOn(apiClient.instance, "get").mockImplementation((async (
		url: string,
	) => {
		if (url.endsWith("/body")) {
			return {
				data: {
					data: {
						id: "c2",
						response_body: '{"accepted":true}',
						body_expires_at: "2026-12-05T10:00:00Z",
					},
				},
			};
		}
		return { data: { data: { items } } };
	}) as never);
}

/** Opens one row, which is where the metadata details live. */
async function expandRow(hostPath: string) {
	await userEvent.click(await screen.findByText(hostPath));
}

describe("outbound call journal", () => {
	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("lists what left the workflow without pulling a single answer", async () => {
		const get = mockJournal(rows);
		renderPanel({ canReadBody: true });

		expect(
			await screen.findByText("POST edi.example.test/orders"),
		).toBeInTheDocument();
		expect(
			screen.getByText("POST edi.example.test/shipments"),
		).toBeInTheDocument();
		// Metadata only: nothing on the list may fetch the callee's reply.
		expect(
			get.mock.calls.filter(([url]) => String(url).endsWith("/body")),
		).toHaveLength(0);
	});

	it("hides the answer from a reader without the connector permission", async () => {
		mockJournal(rows);
		renderPanel({ canReadBody: false });

		await expandRow("POST edi.example.test/shipments");
		expect(await screen.findByText("connection reset by peer")).toBeTruthy();
		expect(
			screen.queryByRole("button", { name: /show the response/i }),
		).toBeNull();
	});

	it("fetches the answer only once it is asked for", async () => {
		const get = mockJournal(rows);
		renderPanel({ canReadBody: true });

		await expandRow("POST edi.example.test/shipments");
		await userEvent.click(
			await screen.findByRole("button", { name: /show the response/i }),
		);

		expect(await screen.findByText('{"accepted":true}')).toBeInTheDocument();
		expect(
			get.mock.calls
				.map(([url]) => String(url))
				.filter((url) => url.endsWith("/api-calls/c2/body")),
		).toHaveLength(1);
	});

	it("names the key and the counters that explain the suppression", async () => {
		mockJournal(rows);
		renderPanel();

		await expandRow("POST edi.example.test/shipments");
		expect(await screen.findByText("Key: SHIP-11")).toBeInTheDocument();
		expect(screen.getByText("Attempts: 2")).toBeInTheDocument();
		expect(screen.getByText("Suppressed: 1")).toBeInTheDocument();
		expect(screen.getByText("Send to EDI")).toBeInTheDocument();
	});

	it("offers the release only for a call whose outcome is unknown", async () => {
		const post = vi.spyOn(apiClient.instance, "post").mockResolvedValue({
			data: { data: stuck },
		} as never);
		mockJournal(rows);
		renderPanel({ canReset: true });

		await expandRow("POST edi.example.test/orders");
		// A sent row is never releasable — that is how an order gets booked twice.
		expect(
			screen.queryByRole("button", { name: /let it send again/i }),
		).toBeNull();

		await expandRow("POST edi.example.test/shipments");
		await userEvent.click(
			await screen.findByRole("button", { name: /let it send again/i }),
		);
		await userEvent.type(
			screen.getByPlaceholderText(/what you checked/i),
			"проверили в ЭДО",
		);
		await userEvent.click(screen.getByRole("button", { name: /^release$/i }));

		await waitFor(() => expect(post).toHaveBeenCalled());
		expect(post.mock.calls[0][0]).toBe(
			"/projects/p1/automations/a1/api-calls/c2/reset",
		);
		expect(post.mock.calls[0][1]).toEqual({ reason: "проверили в ЭДО" });
	});

	it("withholds the release from a reader who cannot write", async () => {
		mockJournal(rows);
		renderPanel({ canReset: false });

		await expandRow("POST edi.example.test/shipments");
		expect(await screen.findByText("connection reset by peer")).toBeTruthy();
		expect(
			screen.queryByRole("button", { name: /let it send again/i }),
		).toBeNull();
	});

	it("sends the filters the journal route knows", async () => {
		const get = mockJournal(rows);
		renderPanel();
		await screen.findByText("POST edi.example.test/orders");
		get.mockClear();

		const lastParams = (get: { mock: { calls: unknown[][] } }) =>
			(
				get.mock.calls.at(-1) as [string, { params: Record<string, unknown> }]
			)[1].params;

		await userEvent.click(screen.getAllByRole("combobox")[0]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: "Unknown",
			}),
		);
		await waitFor(() =>
			expect(lastParams(get)).toMatchObject({ status: "unknown", page: 1 }),
		);

		// The second filter is looked up again: the first pick re-renders the bar.
		await userEvent.click(screen.getAllByRole("combobox")[1]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: "Send document",
			}),
		);

		await waitFor(() =>
			expect(lastParams(get)).toMatchObject({
				status: "unknown",
				kind: "docauto_send",
				page: 1,
				page_size: 50,
			}),
		);
	});
});
