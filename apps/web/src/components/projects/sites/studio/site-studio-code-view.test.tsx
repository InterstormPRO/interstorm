// Tests for site-studio-code-view.tsx
// The code view is the active page's own file: it reads the workspace source by
// the inventory's file path, saves an edit through the source route and hands
// the studio an onSaved so the frame republishes. What must hold: a save sends
// the whole draft, a non-object JSON entry is refused before the request, a
// read-only visitor never gets a Save or a Delete action, and the removal asks
// once before it unlinks the file — except for the home page, which the panel
// only explains.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { type SitePage, sitePagesQueryOptions } from "@/lib/site-api";

import { SiteStudioCodeView } from "./site-studio-code-view";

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

const PROJECT = "p1";
const SITE_ID = "s1";
const UPDATED_AT = "2026-01-01T00:00:00.000Z";

function pageFixture(over: Partial<SitePage>): SitePage {
	return {
		route: "/about",
		file: "src/content/pages/about.json",
		kind: "template",
		entry: "about",
		editable: true,
		in_menu: false,
		locale: "",
		title: "About",
		description: "",
		updated_at: UPDATED_AT,
		size: 10,
		hide_header: false,
		hide_footer: false,
		toggleable: true,
		...over,
	};
}

const LANDING = pageFixture({
	route: "/landing",
	file: "src/pages/landing.astro",
	kind: "custom",
	entry: "",
	editable: false,
	toggleable: false,
	title: "Landing",
});
const ABOUT = pageFixture({});
const HOME = pageFixture({
	route: "/",
	file: "src/content/pages/home.json",
	entry: "home",
	title: "Home",
});

const SOURCES: Record<string, string> = {
	"src/pages/landing.astro": "<h1>Landing</h1>\n",
	"src/content/pages/about.json": '{\n  "title": "About"\n}\n',
	"src/content/pages/home.json": '{\n  "title": "Home"\n}\n',
};

function renderCodeView({
	activeRoute = "/landing",
	canWrite = true,
	pages = [LANDING, ABOUT, HOME],
}: {
	activeRoute?: string;
	canWrite?: boolean;
	pages?: SitePage[];
} = {}) {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
			mutations: { retry: false },
		},
	});
	client.setQueryData(sitePagesQueryOptions(PROJECT, SITE_ID).queryKey, pages);
	const onSaved = vi.fn();
	const onDeleted = vi.fn();
	render(
		<QueryClientProvider client={client}>
			<SiteStudioCodeView
				projectId={PROJECT}
				siteId={SITE_ID}
				activeRoute={activeRoute}
				canWrite={canWrite}
				onSaved={onSaved}
				onDeleted={onDeleted}
			/>
		</QueryClientProvider>,
	);
	return { client, onSaved, onDeleted };
}

beforeEach(() => {
	vi.resetAllMocks();
	h.get.mockImplementation(
		async (url: string, opts?: { params?: { file?: string } }) => {
			if (url.endsWith("/pages/source")) {
				const file = opts?.params?.file ?? "";
				const content = SOURCES[file] ?? "";
				return {
					data: {
						data: {
							file,
							content,
							kind: file.endsWith(".json") ? "template" : "custom",
							size: content.length,
							updated_at: UPDATED_AT,
						},
					},
				};
			}
			return { data: { data: { items: [] } } };
		},
	);
	h.put.mockImplementation(
		async (_url: string, body: { file: string; content: string }) => ({
			data: {
				data: {
					file: body.file,
					content: body.content,
					kind: body.file.endsWith(".json") ? "template" : "custom",
					size: body.content.length,
					updated_at: UPDATED_AT,
				},
			},
		}),
	);
	h.del.mockImplementation(
		async (_url: string, opts?: { params?: { file?: string } }) => ({
			data: {
				data: {
					file: opts?.params?.file ?? "",
					kind: (opts?.params?.file ?? "").endsWith(".json")
						? "template"
						: "custom",
					route: "/deleted",
				},
			},
		}),
	);
});

describe("SiteStudioCodeView", () => {
	it("loads the active page's source and saves an edit", async () => {
		const user = userEvent.setup();
		const { onSaved } = renderCodeView();

		const editor = await screen.findByLabelText("Page source");
		expect(editor).toHaveValue("<h1>Landing</h1>\n");
		expect(h.get).toHaveBeenCalledWith(
			`/projects/${PROJECT}/sites/${SITE_ID}/pages/source`,
			{ params: { file: "src/pages/landing.astro" } },
		);
		expect(screen.getByText("src/pages/landing.astro")).toBeInTheDocument();
		const save = screen.getByRole("button", { name: "Save" });
		expect(save).toBeDisabled();

		const next = "<h1>Fresh</h1>\n";
		fireEvent.change(editor, { target: { value: next } });
		expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
		expect(save).toBeEnabled();

		await user.click(save);

		await waitFor(() => {
			expect(h.put).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/pages/source`,
				{ file: "src/pages/landing.astro", content: next },
			);
		});
		await waitFor(() => expect(onSaved).toHaveBeenCalled());
		await waitFor(() => {
			expect(screen.queryByText("Unsaved changes")).toBeNull();
		});
		expect(editor).toHaveValue(next);
	});

	it("refuses a pages entry that is not a JSON object before saving", async () => {
		renderCodeView({ activeRoute: "/about" });

		const editor = await screen.findByLabelText("Page source");
		expect(editor).toHaveValue('{\n  "title": "About"\n}\n');
		expect(h.get).toHaveBeenCalledWith(
			`/projects/${PROJECT}/sites/${SITE_ID}/pages/source`,
			{ params: { file: "src/content/pages/about.json" } },
		);

		fireEvent.change(editor, { target: { value: "[1, 2]" } });

		expect(
			await screen.findByText("The entry must be a JSON object."),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
		expect(h.put).not.toHaveBeenCalled();
	});

	it("keeps a read-only visitor to viewing the source", async () => {
		renderCodeView({ canWrite: false });

		const editor = await screen.findByLabelText("Page source");
		expect(editor).toHaveValue("<h1>Landing</h1>\n");
		expect(editor).toHaveAttribute("readonly");
		expect(screen.getByText("Read only")).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
		expect(screen.queryByRole("button", { name: "Delete page" })).toBeNull();
		expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
	});

	it("asks before it unlinks the page's own file", async () => {
		const user = userEvent.setup();
		const { onDeleted, onSaved } = renderCodeView();

		await screen.findByLabelText("Page source");
		await user.click(screen.getByRole("button", { name: "Delete page" }));

		expect(await screen.findByText("Delete /landing?")).toBeInTheDocument();
		expect(h.del).not.toHaveBeenCalled();

		await user.click(screen.getByRole("button", { name: "Delete" }));

		await waitFor(() => {
			expect(h.del).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/pages`,
				{ params: { file: "src/pages/landing.astro" } },
			);
		});
		await waitFor(() => expect(onDeleted).toHaveBeenCalled());
		await waitFor(() => expect(onSaved).toHaveBeenCalled());
		// Removal is its own write: it never goes through the source route, which
		// would leave the file behind with new text in it.
		expect(h.put).not.toHaveBeenCalled();
		expect(h.del).toHaveBeenCalledTimes(1);
	});

	it("explains that the home page stays", async () => {
		renderCodeView({ activeRoute: "/" });

		await screen.findByLabelText("Page source");
		expect(
			screen.getByText(
				"The home page cannot be deleted — the site must always answer /.",
			),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Delete page" })).toBeNull();
		expect(h.del).not.toHaveBeenCalled();
	});

	it("says when no page on the site answers the route", async () => {
		renderCodeView({ activeRoute: "/missing" });

		expect(
			await screen.findByText("No page on the site answers this route."),
		).toBeInTheDocument();
		expect(h.get).not.toHaveBeenCalled();
	});
});
