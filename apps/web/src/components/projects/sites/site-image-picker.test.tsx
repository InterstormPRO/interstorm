// Tests for site-image-picker.tsx (and the library panel's folder selector).
// Slice C's promise is that a page's pictures are the page's own: the picker
// opens on public/images/pages/<slug>/, every write names that folder, and the
// whole library stays reachable as a fallback. A name is only unique inside a
// folder, so the same-name pair below is the case that must not collapse.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { SiteImagePickerDialog } from "@/components/projects/sites/site-image-picker";
import { SiteImagesPanel } from "@/components/projects/sites/site-images-panel";
import {
	type SiteImage,
	type SitePage,
	siteImagesQueryOptions,
	sitePagesQueryOptions,
} from "@/lib/site-api";

// The HTTP layer, not the api module: the query options capture their own
// fetchers, and a mutation calls the module's function directly.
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

const LIBRARY: SiteImage[] = [
	{ name: "hero.jpg", url: "/images/hero.jpg", size: 5 },
	{
		name: "one.png",
		page: "about",
		url: "/images/pages/about/one.png",
		size: 7,
	},
	{
		name: "hero.jpg",
		page: "home",
		url: "/images/pages/home/hero.jpg",
		size: 9,
	},
];

const PAGES: SitePage[] = [
	{
		route: "/",
		file: "src/content/pages/home.json",
		kind: "template",
		entry: "home",
		editable: true,
		in_menu: true,
		locale: "",
		title: "Home",
		description: "",
		updated_at: "2026-01-01T00:00:00.000Z",
		size: 10,
		hide_header: false,
		hide_footer: false,
		toggleable: true,
	},
	{
		route: "/about",
		file: "src/content/pages/about.json",
		kind: "template",
		entry: "about",
		editable: true,
		in_menu: true,
		locale: "",
		title: "About",
		description: "",
		updated_at: "2026-01-01T00:00:00.000Z",
		size: 12,
		hide_header: false,
		hide_footer: false,
		toggleable: true,
	},
];

function seedClient() {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
			mutations: { retry: false },
		},
	});
	client.setQueryData(
		siteImagesQueryOptions(PROJECT, SITE_ID).queryKey,
		LIBRARY,
	);
	client.setQueryData(sitePagesQueryOptions(PROJECT, SITE_ID).queryKey, PAGES);
	return client;
}

function renderPicker({
	page,
	onPicked = vi.fn(),
}: {
	page: string;
	onPicked?: (image: SiteImage) => void;
}) {
	const client = seedClient();
	const onOpenChange = vi.fn();
	render(
		<QueryClientProvider client={client}>
			<SiteImagePickerDialog
				projectId={PROJECT}
				siteId={SITE_ID}
				page={page}
				open
				onOpenChange={onOpenChange}
				onPicked={onPicked}
			/>
		</QueryClientProvider>,
	);
	return { client, onOpenChange, onPicked };
}

beforeEach(() => {
	h.get.mockReset();
	h.post.mockReset();
	h.put.mockReset();
	h.del.mockReset();
	h.get.mockResolvedValue({ data: { data: { content_base64: "YWJj" } } });
	h.post.mockResolvedValue({
		data: {
			data: {
				name: "new.png",
				page: "about",
				url: "/images/pages/about/new.png",
				size: 3,
			},
		},
	});
});

describe("SiteImagePickerDialog", () => {
	it("opens on the record's own folder", () => {
		renderPicker({ page: "about" });
		expect(screen.getByText("one.png")).toBeInTheDocument();
		// The root's file and another page's are not this page's pictures.
		expect(screen.queryByText("hero.jpg")).toBeNull();
		expect(
			screen.getByText(/public\/images\/pages\/about\//),
		).toBeInTheDocument();
	});

	it("hands the picked picture's url to the field and closes", async () => {
		const { onPicked, onOpenChange } = renderPicker({ page: "about" });
		await userEvent.click(screen.getByText("one.png"));
		expect(onPicked).toHaveBeenCalledWith(
			expect.objectContaining({
				name: "one.png",
				url: "/images/pages/about/one.png",
			}),
		);
		expect(onOpenChange).toHaveBeenCalledWith(false);
	});

	it("shows the whole library behind the fallback switch", async () => {
		renderPicker({ page: "about" });
		await userEvent.click(screen.getByRole("button", { name: /All pictures/ }));
		// Both hero.jpg files are listed — the folder is what tells them apart.
		expect(screen.getAllByText("hero.jpg")).toHaveLength(2);
		await userEvent.click(
			screen.getByRole("button", { name: /Only this page/ }),
		);
		expect(screen.queryByText("hero.jpg")).toBeNull();
	});

	// A root record (no page of its own) has nothing to fall back to: the switch
	// is not offered and the listing is the whole library.
	it("is the plain library when the record has no page", () => {
		renderPicker({ page: "" });
		expect(screen.queryByRole("button", { name: /All pictures/ })).toBeNull();
		expect(screen.getByText(/Every picture in the site/)).toBeInTheDocument();
		expect(screen.getAllByText("hero.jpg")).toHaveLength(2);
	});

	it("uploads into the record's folder", async () => {
		renderPicker({ page: "about" });
		const input = document.querySelector(
			'input[type="file"]',
		) as HTMLInputElement | null;
		expect(input).not.toBeNull();
		await userEvent.upload(
			input as HTMLInputElement,
			new File(["abc"], "new.png", { type: "image/png" }),
		);
		await waitFor(() => {
			expect(h.post).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/images`,
				expect.objectContaining({ name: "new.png", page: "about" }),
			);
		});
	});
});

describe("SiteImagesPanel folder selector", () => {
	it("filters the grid to the chosen folder and names it on a write", async () => {
		const client = seedClient();
		render(
			<QueryClientProvider client={client}>
				<SiteImagesPanel projectId={PROJECT} siteId={SITE_ID} canWrite />
			</QueryClientProvider>,
		);
		const selector = (await screen.findByLabelText(
			"Page",
		)) as HTMLSelectElement;
		// The selector's value is the folder's slug, its label the route a person
		// recognises: the inventory's pages plus every folder the library carries.
		expect(
			within(selector)
				.getAllByRole("option")
				.map((o) => (o as HTMLOptionElement).value),
		).toEqual(["", "about", "home"]);
		expect(
			within(selector)
				.getAllByRole("option")
				.map((o) => o.textContent),
		).toEqual(["All pages", "/about", "/"]);

		await userEvent.selectOptions(selector, "about");
		expect(screen.getByText("one.png")).toBeInTheDocument();
		expect(screen.queryByText("hero.jpg")).toBeNull();

		const input = document.querySelector(
			'input[type="file"]',
		) as HTMLInputElement;
		await userEvent.upload(
			input,
			new File(["abc"], "new.png", { type: "image/png" }),
		);
		await waitFor(() => {
			expect(h.post).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/images`,
				expect.objectContaining({ name: "new.png", page: "about" }),
			);
		});
	});

	it("writes the root while showing everything", async () => {
		const client = seedClient();
		render(
			<QueryClientProvider client={client}>
				<SiteImagesPanel projectId={PROJECT} siteId={SITE_ID} canWrite />
			</QueryClientProvider>,
		);
		expect((await screen.findAllByText("hero.jpg")).length).toBeGreaterThan(0);
		const input = document.querySelector(
			'input[type="file"]',
		) as HTMLInputElement;
		await userEvent.upload(
			input,
			new File(["abc"], "new.png", { type: "image/png" }),
		);
		await waitFor(() => {
			expect(h.post).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/images`,
				expect.not.objectContaining({ page: expect.anything() }),
			);
		});
	});
});
