// Tests for site-chrome-panel.tsx
// The panel is a door into the owner's own file, so the two things that must never
// break are: the write carries the whole entry (a key the form does not render has to
// survive a save, or editing the menu would delete a setting nobody can see), and a
// site without the kit's `site` collection is told what to do rather than shown a
// broken form.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import {
	type ContentCollection,
	type ContentEntry,
	contentCollectionsQueryOptions,
	contentEntryQueryOptions,
	type Site,
	siteQueryOptions,
} from "@/lib/site-api";

import { SiteChromePanel } from "./site-chrome-panel";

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

const PROJECT = "p1";
const SITE_ID = "s1";
/** The kit's entry, normalised the way the panel normalises a dump path. */
const ENTRY_PATH = "site.json";

const SITE: Site = {
	id: SITE_ID,
	project_id: PROJECT,
	name: "Coffee roasters",
	slug: "coffee",
	starter: "minimal",
	repository_id: null,
	environment_id: "e1",
	status: "ready",
	hosting_mode: "interstorm",
	domain: null,
	public_url: null,
	locales: [],
	default_locale: "en",
	branding: {
		background: "#ffffff",
		surface: "#f4f4f5",
		text: "#18181b",
		brand: "#6366f1",
		brand_secondary: "#a5b4fc",
	},
	themes_enabled: false,
	favicon_url: null,
	auto_deploy: true,
	ingest_node_id: null,
	error_message: null,
	created_by: null,
	created_at: "2026-01-01T00:00:00.000Z",
	updated_at: "2026-01-01T00:00:00.000Z",
};

/** The entry as the kit seeds it, plus a key this panel has never heard of. */
const STORED: Record<string, unknown> = {
	name: "Coffee roasters",
	description: "Small batch, roasted weekly",
	home: "/",
	menu: [
		{ label: "Beans", href: "/beans" },
		{ label: "About", href: "/about" },
	],
	cta: { label: "Order", href: "/order" },
	contacts: { email: "hi@coffee.test", phone: "+1 555 0100" },
	socials: [{ label: "Telegram", href: "https://t.me/coffee" }],
	legal: "© Coffee Roasters Ltd",
	ogImage: "/images/og.png",
	newsletter: { slug: "weekly" },
};

function collection(withSite: boolean): ContentCollection[] {
	return withSite
		? [
				{
					name: "site",
					schema: { type: "object" },
					entry_paths: ["src/content/site/site.json"],
				},
				{ name: "pages", schema: { type: "object" }, entry_paths: [] },
			]
		: [{ name: "posts", schema: { type: "object" }, entry_paths: [] }];
}

function renderPanel({
	withSite = true,
	entry = STORED,
	canWrite = true,
}: {
	withSite?: boolean;
	/** `null` stands for "the entry cannot be read yet". */
	entry?: Record<string, unknown> | null;
	canWrite?: boolean;
} = {}) {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
			mutations: { retry: false },
		},
	});
	const collections = collection(withSite);
	client.setQueryData(
		contentCollectionsQueryOptions(PROJECT, SITE_ID).queryKey,
		collections,
	);
	client.setQueryData(siteQueryOptions(PROJECT, SITE_ID).queryKey, SITE);
	if (entry) {
		const stored: ContentEntry = {
			collection: "site",
			path: ENTRY_PATH,
			data: entry,
		};
		client.setQueryData(
			contentEntryQueryOptions(PROJECT, SITE_ID, "site", ENTRY_PATH).queryKey,
			stored,
		);
	}
	render(
		<QueryClientProvider client={client}>
			<SiteChromePanel
				projectId={PROJECT}
				siteId={SITE_ID}
				canWrite={canWrite}
			/>
		</QueryClientProvider>,
	);
	return { client, collections };
}

beforeEach(() => {
	h.get.mockReset();
	h.post.mockReset();
	h.put.mockReset();
	h.del.mockReset();
	h.get.mockResolvedValue({ data: { data: { collections: [] } } });
	h.post.mockResolvedValue({
		data: {
			data: {
				site: SITE,
				applied: true,
				installed: true,
				reason: "",
				detail: "",
				files: 9,
				forms: 0,
				site_collection: "wired",
			},
		},
	});
	h.put.mockImplementation(async (_url: string, body: { data: unknown }) => ({
		data: {
			data: {
				collection: "site",
				path: ENTRY_PATH,
				data: body.data,
			},
		},
	}));
	h.del.mockResolvedValue({ data: { data: {} } });
});

describe("SiteChromePanel", () => {
	it("asks for the entry by the collection-relative path", async () => {
		const { collections } = renderPanel({ entry: null });
		// The entry is seeded rather than fetched above, so a fresh client proves the
		// panel trims the dump's project-relative path before reading it: an untrimmed
		// one asks the server for src/content/site/src/content/site/site.json.
		expect(collections[0]?.entry_paths[0]).toBe("src/content/site/site.json");
		await waitFor(() => {
			expect(h.get).toHaveBeenCalled();
		});
		const url = h.get.mock.calls.find(
			(call) => typeof call[0] === "string" && call[0].includes("/content/"),
		);
		expect(url?.[1]).toEqual({ params: { path: "site.json" } });
	});

	it("shows the stored chrome in the three sections", () => {
		renderPanel();
		expect(screen.getByRole("textbox", { name: "Site name" })).toHaveValue(
			"Coffee roasters",
		);
		const menu = screen.getAllByRole("textbox", { name: "Path" });
		expect(menu).toHaveLength(3);
		expect(screen.getByDisplayValue("Beans")).toBeInTheDocument();
		expect(screen.getByDisplayValue("+1 555 0100")).toBeInTheDocument();
		expect(
			screen.getByDisplayValue("© Coffee Roasters Ltd"),
		).toBeInTheDocument();
		// The labels of the three sections are the product's words, not the file's.
		for (const heading of ["Head", "Header", "Footer"]) {
			expect(
				screen.getByRole("heading", { name: heading, level: 3 }),
			).toBeInTheDocument();
		}
	});

	it("saves the whole entry, keeping a key the form does not render", async () => {
		const user = userEvent.setup();
		renderPanel();
		const second = screen.getByDisplayValue("/about");
		await user.clear(second);
		await user.type(second, "/wholesale");
		await user.click(screen.getByRole("button", { name: "Save" }));

		await waitFor(() => {
			expect(h.put).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/content/site/entry`,
				expect.objectContaining({ path: ENTRY_PATH }),
				expect.anything(),
			);
		});
		const body = h.put.mock.calls[0]?.[1] as { data: Record<string, unknown> };
		expect(body.data.menu).toEqual([
			{ label: "Beans", href: "/beans" },
			{ label: "About", href: "/wholesale" },
		]);
		// The one that decides whether this panel is safe to put in front of a file
		// the owner also edits by hand.
		expect(body.data.newsletter).toEqual({ slug: "weekly" });
		expect(body.data.legal).toBe("© Coffee Roasters Ltd");
	});

	it("drops a cleared field instead of writing an empty one", async () => {
		const user = userEvent.setup();
		renderPanel();
		const legal = screen.getByRole("textbox", { name: "Legal line" });
		await user.clear(legal);
		await user.click(screen.getByRole("button", { name: "Save" }));
		await waitFor(() => expect(h.put).toHaveBeenCalled());
		const body = h.put.mock.calls[0]?.[1] as { data: Record<string, unknown> };
		expect("legal" in body.data).toBe(false);
	});

	it("sends the header button as a whole row or not at all", async () => {
		const user = userEvent.setup();
		renderPanel();
		await user.clear(screen.getByRole("textbox", { name: "Button text" }));
		await user.click(screen.getByRole("button", { name: "Save" }));
		await waitFor(() => expect(h.put).toHaveBeenCalled());
		const body = h.put.mock.calls[0]?.[1] as { data: Record<string, unknown> };
		// The target is still on screen and still not sent: the schema requires the
		// label, so an orphan href would come back as a refusal instead of hiding
		// the button the way the hint promises.
		expect("cta" in body.data).toBe(false);
	});

	it("reorders the menu with the row arrows", async () => {
		const user = userEvent.setup();
		renderPanel();
		await user.click(
			within(
				screen.getByDisplayValue("Beans").closest("div") as HTMLElement,
			).getByRole("button", { name: "Move down" }),
		);
		await user.click(screen.getByRole("button", { name: "Save" }));
		await waitFor(() => expect(h.put).toHaveBeenCalled());
		const body = h.put.mock.calls[0]?.[1] as { data: Record<string, unknown> };
		expect(body.data.menu).toEqual([
			{ label: "About", href: "/about" },
			{ label: "Beans", href: "/beans" },
		]);
	});

	it("offers the kit when the site has no site collection", async () => {
		const user = userEvent.setup();
		renderPanel({ withSite: false, entry: null });
		expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
		await user.click(screen.getByRole("button", { name: "Apply the kit" }));
		await waitFor(() => {
			expect(h.post).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/kit/apply`,
			);
		});
	});

	it("reads without writing for a owner who cannot edit", () => {
		renderPanel({ canWrite: false });
		expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
		expect(screen.getByText(/read these settings/i)).toBeInTheDocument();
		expect(screen.getByRole("textbox", { name: "Site name" })).toBeDisabled();
	});
});
