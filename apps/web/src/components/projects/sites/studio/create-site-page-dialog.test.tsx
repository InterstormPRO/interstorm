// Tests for create-site-page-dialog.tsx
// A loaded source file is the custom-page path: the markup rides to the API
// under `source`/`source_ext`, the kit template picker steps aside, and a file
// the service would refuse is named inline before any request is made.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { SitePage } from "@/lib/site-api";

import { CreateSitePageDialog } from "./create-site-page-dialog";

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

const CREATED: SitePage = {
	route: "/promo",
	file: "src/pages/promo.astro",
	kind: "custom",
	entry: "",
	editable: false,
	in_menu: false,
	locale: "",
	title: "Promo",
	description: "",
	updated_at: "2026-01-01T00:00:00.000Z",
	size: 15,
	hide_header: false,
	hide_footer: false,
	toggleable: false,
};

function renderDialog() {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	const onCreated = vi.fn();
	const onOpenChange = vi.fn();
	render(
		<QueryClientProvider client={client}>
			<CreateSitePageDialog
				projectId={PROJECT}
				siteId={SITE_ID}
				open
				onOpenChange={onOpenChange}
				onCreated={onCreated}
			/>
		</QueryClientProvider>,
	);
	return { onCreated, onOpenChange };
}

function fileInput(): HTMLInputElement {
	const input = document.querySelector<HTMLInputElement>('input[type="file"]');
	if (!input) throw new Error("file input not rendered");
	return input;
}

beforeEach(() => {
	vi.resetAllMocks();
	h.post.mockResolvedValue({ data: { data: CREATED } });
});

describe("CreateSitePageDialog", () => {
	it("loads an existing source file and sends it as custom markup", async () => {
		const user = userEvent.setup();
		const { onCreated } = renderDialog();

		await user.type(screen.getByLabelText("Title"), "Promo");
		expect(screen.getByLabelText("Route")).toHaveValue("promo");
		expect(screen.getByText("Template")).toBeInTheDocument();

		const content = "<h1>Promo</h1>\n";
		await user.upload(
			fileInput(),
			new File([content], "promo.astro", { type: "text/plain" }),
		);

		await waitFor(() => {
			expect(screen.getByLabelText("Loaded source preview")).toHaveValue(
				content,
			);
		});
		expect(screen.getByText("promo.astro")).toBeInTheDocument();
		// A custom-markup page has no kit template to pick.
		expect(screen.queryByText("Template")).toBeNull();

		await user.click(screen.getByRole("button", { name: "Create page" }));

		await waitFor(() => {
			expect(h.post).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/pages`,
				expect.objectContaining({
					route: "promo",
					title: "Promo",
					source: content,
					source_ext: "astro",
				}),
			);
		});
		const payload = h.post.mock.calls[0]?.[1] as Record<string, unknown>;
		expect(payload).not.toHaveProperty("template");
		expect(onCreated).toHaveBeenCalledWith(CREATED);
	});

	it("keeps the kit template path when no source is loaded", async () => {
		const user = userEvent.setup();
		renderDialog();

		await user.type(screen.getByLabelText("Title"), "About us");
		await user.click(screen.getByRole("button", { name: "Create page" }));

		await waitFor(() => {
			expect(h.post).toHaveBeenCalledWith(
				`/projects/${PROJECT}/sites/${SITE_ID}/pages`,
				expect.objectContaining({ route: "about-us", template: "page" }),
			);
		});
		const payload = h.post.mock.calls[0]?.[1] as Record<string, unknown>;
		expect(payload).not.toHaveProperty("source");
	});

	it("refuses an unsupported file type inline", async () => {
		const user = userEvent.setup({ applyAccept: false });
		renderDialog();

		await user.upload(
			fileInput(),
			new File(["console.log(1)"], "script.js", { type: "text/plain" }),
		);

		expect(
			await screen.findByText(
				"Unsupported file type. Use .astro, .html, .md or .mdx.",
			),
		).toBeInTheDocument();
		expect(screen.queryByLabelText("Loaded source preview")).toBeNull();
		expect(screen.getByText("Template")).toBeInTheDocument();
	});

	it("refuses an empty file inline", async () => {
		const user = userEvent.setup();
		renderDialog();

		await user.upload(
			fileInput(),
			new File(["   \n"], "blank.astro", { type: "text/plain" }),
		);

		expect(await screen.findByText("The file is empty.")).toBeInTheDocument();
		expect(screen.queryByLabelText("Loaded source preview")).toBeNull();
	});

	it("brings the template picker back when the source is removed", async () => {
		const user = userEvent.setup();
		renderDialog();

		await user.upload(
			fileInput(),
			new File(["<h1>Promo</h1>\n"], "promo.astro", { type: "text/plain" }),
		);
		expect(await screen.findByText("promo.astro")).toBeInTheDocument();
		expect(screen.queryByText("Template")).toBeNull();

		await user.click(screen.getByTitle("Remove file"));

		expect(screen.getByText("Template")).toBeInTheDocument();
		expect(screen.queryByLabelText("Loaded source preview")).toBeNull();
	});
});
