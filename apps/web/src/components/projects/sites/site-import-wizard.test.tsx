// The wizard decides where content lands by looking at the site's collections:
// a kit site's `pages` collection means import writes pages JSON, so the wizard
// labels the mode as the site's own pages, hides the collection selector, omits
// `collection` from the request and reports the created routes and skips.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import {
	type ContentCollection,
	contentCollectionsQueryOptions,
	type SiteImport,
	type SiteImportPage,
	sitesKey,
} from "@/lib/site-api";

// The HTTP layer, not the api module: the query options capture their own fetchers.
const h = vi.hoisted(() => ({
	get: vi.fn(),
	post: vi.fn(),
	put: vi.fn(),
	del: vi.fn(),
}));

vi.mock("@/lib/api-client", () => ({
	apiClient: {
		instance: { get: h.get, post: h.post, put: h.put, delete: h.del },
	},
}));

const router = vi.hoisted(() => ({ navigate: vi.fn() }));

vi.mock("@tanstack/react-router", () => ({
	useNavigate: () => router.navigate,
}));

import { SiteImportWizard } from "./site-import-wizard";

const PROJECT = "p1";
const SITE_ID = "s1";

const FOUND: SiteImportPage[] = [
	{
		url: "https://old.example/about",
		path: "/about",
		title: "About us",
		depth: 0,
		parent: "",
		kind: "page",
	},
	{
		url: "https://old.example/pricing",
		path: "/pricing",
		title: "Pricing",
		depth: 0,
		parent: "",
		kind: "page",
	},
];

const DONE: SiteImport = {
	id: "imp1",
	site_id: SITE_ID,
	source_url: "https://old.example",
	collection: "pages",
	mode: "content",
	status: "success",
	total_count: 2,
	imported_count: 1,
	error_message: null,
	created_by: null,
	created_at: "2026-01-01T00:00:00.000Z",
	updated_at: "2026-01-01T00:00:01.000Z",
	pages: [
		{
			source_url: "https://old.example/about",
			route: "/about",
			entry_path: "about.json",
			title: "About us",
		},
		{
			source_url: "https://old.example/pricing",
			title: "Pricing",
			error: "src/pages/pricing.astro is owned by the site",
		},
	],
};

function kitCollections(): ContentCollection[] {
	return [
		{ name: "site", schema: { type: "object" }, entry_paths: [] },
		{ name: "pages", schema: { type: "object" }, entry_paths: [] },
	];
}

function renderWizard(collections: ContentCollection[]) {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
			mutations: { retry: false },
		},
	});
	client.setQueryData(
		contentCollectionsQueryOptions(PROJECT, SITE_ID).queryKey,
		collections,
	);
	client.setQueryData([...sitesKey(PROJECT), SITE_ID, "import", DONE.id], DONE);
	render(
		<QueryClientProvider client={client}>
			<SiteImportWizard
				projectId={PROJECT}
				siteId={SITE_ID}
				open
				onOpenChange={vi.fn()}
			/>
		</QueryClientProvider>,
	);
}

/** Walk the wizard from a source to the move step with both found pages ticked. */
async function reachMoveStep(user: ReturnType<typeof userEvent.setup>) {
	await user.type(screen.getByLabelText("Source site"), "old.example");
	await user.click(screen.getByRole("button", { name: "Find pages" }));
	await user.click(await screen.findByRole("button", { name: "Select all" }));
	await user.click(screen.getByRole("button", { name: "Continue" }));
}

function startCall() {
	return h.post.mock.calls.find(([url]) =>
		String(url).endsWith(`/sites/${SITE_ID}/imports`),
	);
}

beforeEach(() => {
	h.get.mockReset();
	h.post.mockReset();
	h.put.mockReset();
	h.del.mockReset();
	h.get.mockResolvedValue({ data: { data: {} } });
	h.put.mockResolvedValue({ data: { data: {} } });
	h.del.mockResolvedValue({ data: { data: {} } });
	h.post.mockImplementation(async (url: string) => {
		if (url.endsWith("/imports/discover")) {
			return {
				data: { data: { source_url: "https://old.example", pages: FOUND } },
			};
		}
		if (url.endsWith("/imports")) {
			return { data: { data: DONE } };
		}
		throw new Error(`unexpected POST ${url}`);
	});
});

describe("SiteImportWizard on a kit site", () => {
	it("imports into site pages without a collection choice and lists created pages", async () => {
		const user = userEvent.setup();
		renderWizard(kitCollections());
		await reachMoveStep(user);

		// Content mode is the kit's own pages, and the collection selector is gone.
		expect(screen.getByRole("combobox", { name: "Mode" })).toHaveTextContent(
			"Site pages",
		);
		expect(
			screen.queryByRole("combobox", { name: "Into collection" }),
		).not.toBeInTheDocument();

		await user.click(screen.getByRole("button", { name: "Start import" }));
		await waitFor(() => expect(startCall()).toBeDefined());
		const body = startCall()?.[1] as Record<string, unknown>;
		expect(body).toEqual({
			source_url: "old.example",
			pages: ["https://old.example/about", "https://old.example/pricing"],
		});
		expect("collection" in body).toBe(false);

		// Done step names the created route and why the other page was skipped.
		expect(await screen.findByText("Created pages")).toBeInTheDocument();
		expect(screen.getByText("/about")).toBeInTheDocument();
		expect(screen.getByText("About us")).toBeInTheDocument();
		expect(
			screen.getByText(
				/skipped: src\/pages\/pricing\.astro is owned by the site/,
			),
		).toBeInTheDocument();
	});
});

describe("SiteImportWizard on a collection site", () => {
	it("keeps the collection choice and sends the chosen collection", async () => {
		const user = userEvent.setup();
		renderWizard([
			{ name: "posts", schema: { type: "object" }, entry_paths: [] },
		]);
		await reachMoveStep(user);

		expect(screen.getByRole("combobox", { name: "Mode" })).toHaveTextContent(
			"Content",
		);
		await user.click(screen.getByRole("combobox", { name: "Into collection" }));
		await user.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: "posts",
			}),
		);
		await user.click(screen.getByRole("button", { name: "Start import" }));

		await waitFor(() => expect(startCall()).toBeDefined());
		expect(startCall()?.[1]).toEqual({
			source_url: "old.example",
			pages: ["https://old.example/about", "https://old.example/pricing"],
			collection: "posts",
		});
	});
});
