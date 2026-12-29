// The branding panel's favicon block: the preview carries the row's
// updated_at as a cache-bust (the bytes behind the same URL change on every
// write), and each favicon write reports whether the site's files followed —
// when they did not, the panel says why instead of pretending the icon is live.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { type Site, siteQueryOptions } from "@/lib/site-api";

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

import { SiteBrandingPanel } from "./site-branding-panel";

const PROJECT = "p1";
const SITE_ID = "s1";
const UPDATED_AT = "2026-02-03T04:05:06.000Z";
const FAVICON_URL = "/projects/p1/sites/s1/favicon/content";

function makeSite(overrides: Partial<Site> = {}): Site {
	return {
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
		favicon_url: FAVICON_URL,
		auto_deploy: true,
		ingest_node_id: null,
		error_message: null,
		created_by: null,
		created_at: "2026-01-01T00:00:00.000Z",
		updated_at: UPDATED_AT,
		...overrides,
	};
}

function faviconResponse(
	overrides: Partial<{
		applied: boolean;
		reason: string;
		detail: string;
	}> = {},
) {
	return {
		data: {
			data: {
				site: makeSite(),
				applied: true,
				reason: "",
				detail: "",
				...overrides,
			},
		},
	};
}

function renderPanel(site: Site = makeSite()) {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
			mutations: { retry: false },
		},
	});
	client.setQueryData(siteQueryOptions(PROJECT, SITE_ID).queryKey, site);
	const view = render(
		<QueryClientProvider client={client}>
			<SiteBrandingPanel
				projectId={PROJECT}
				siteId={SITE_ID}
				site={site}
				canWrite
			/>
		</QueryClientProvider>,
	);
	return { ...view, client };
}

beforeEach(() => {
	h.get.mockReset();
	h.post.mockReset();
	h.put.mockReset();
	h.del.mockReset();
	h.get.mockImplementation(async (url: string) => {
		if (url.includes("/branding/fonts/standard")) {
			return { data: { data: { stacks: [] } } };
		}
		return { data: { data: makeSite() } };
	});
	h.post.mockResolvedValue(faviconResponse());
	h.del.mockResolvedValue(faviconResponse());
});

describe("SiteBrandingPanel favicon", () => {
	it("busts the preview cache with the row's updated_at", () => {
		const { container } = renderPanel();
		const img = container.querySelector("img");
		expect(img?.getAttribute("src")).toBe(
			`${FAVICON_URL}?v=${encodeURIComponent(UPDATED_AT)}`,
		);
	});

	it("shows no preview when the site has no favicon", () => {
		const { container } = renderPanel(makeSite({ favicon_url: null }));
		expect(container.querySelector("img")).toBeNull();
	});

	it("warns when the workspace pass failed and names the diagnosis", async () => {
		h.post.mockResolvedValue(
			faviconResponse({
				applied: false,
				reason: "workspace-failed",
				detail: "boom: brand pass failed",
			}),
		);
		const user = userEvent.setup();
		renderPanel();
		await user.type(
			screen.getByPlaceholderText("https://example.com/favicon.ico"),
			"https://example.com/icon.png",
		);
		await user.click(screen.getByRole("button", { name: "From URL" }));
		const warning = await screen.findByText(/could not be updated/);
		expect(warning).toHaveTextContent(
			"The favicon was saved, but the site's files could not be updated. — boom: brand pass failed",
		);
	});

	it("shows no warning when the workspace followed", async () => {
		const user = userEvent.setup();
		renderPanel();
		await user.type(
			screen.getByPlaceholderText("https://example.com/favicon.ico"),
			"https://example.com/icon.png",
		);
		await user.click(screen.getByRole("button", { name: "From URL" }));
		await waitFor(() => {
			expect(h.post).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/favicon/from-url`,
				{ url: "https://example.com/icon.png" },
			);
		});
		expect(screen.queryByText(/could not be updated/)).toBeNull();
		expect(screen.queryByText(/no working copy/)).toBeNull();
	});

	it("says a not-ready site applies the uploaded icon later", async () => {
		h.post.mockResolvedValue(
			faviconResponse({ applied: false, reason: "not-ready" }),
		);
		const { container } = renderPanel();
		const input =
			container.querySelector<HTMLInputElement>('input[type="file"]');
		expect(input).not.toBeNull();
		fireEvent.change(input as HTMLInputElement, {
			target: {
				files: [
					new File([new Uint8Array([1, 2, 3])], "favicon.png", {
						type: "image/png",
					}),
				],
			},
		});
		const warning = await screen.findByText(/no working copy yet/);
		expect(warning).toHaveTextContent(
			"Saved. The site has no working copy yet — the icon applies when it appears.",
		);
	});

	it("reports the clear result when the workspace did not follow", async () => {
		h.del.mockResolvedValue(
			faviconResponse({ applied: false, reason: "no-workspace" }),
		);
		const user = userEvent.setup();
		renderPanel();
		await user.click(screen.getByRole("button", { name: "Remove favicon" }));
		await waitFor(() => {
			expect(h.del).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/favicon`,
			);
		});
		const warning = await screen.findByText(/not available to this server/);
		expect(warning).toHaveTextContent(
			"Saved. The site's working copy is not available to this server, so the site's files still show the old icon.",
		);
	});
});
