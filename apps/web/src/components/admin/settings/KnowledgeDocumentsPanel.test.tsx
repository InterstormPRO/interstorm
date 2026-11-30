import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { KnowledgeBase, KnowledgeDocument } from "@/lib/knowledge-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { KnowledgeDocumentsPanel } from "./KnowledgeDocumentsPanel";

const http = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

const kb: KnowledgeBase = {
	id: "kb-1",
	name: "Runbooks",
	description: "",
	chunk_size: 800,
	chunk_overlap: 150,
	owner_project_id: null,
	project_id: null,
	sync_project_docs: false,
	document_count: 0,
	chunk_count: 0,
	created_at: "2026-01-01T00:00:00.000Z",
	updated_at: "2026-01-01T00:00:00.000Z",
};

function doc(overrides: Partial<KnowledgeDocument> = {}): KnowledgeDocument {
	return {
		id: "doc-1",
		kb_id: kb.id,
		source_name: "handbook.md",
		source_type: "upload",
		mime: "text/markdown",
		bytes: 1024,
		status: "ready",
		chunk_count: 3,
		added_at: "2026-03-01T09:00:00.000Z",
		...overrides,
	};
}

const webPage = (overrides: Partial<KnowledgeDocument> = {}) =>
	doc({
		id: "doc-web",
		source_name: "Deployment guide.md",
		source_type: "web",
		source_url: "https://example.com/guide",
		...overrides,
	});

function serveDocuments(documents: KnowledgeDocument[]) {
	http.get.mockResolvedValue({ data: { data: { items: documents } } });
}

async function openLinkDialog() {
	const user = userEvent.setup();
	await user.click(await screen.findByRole("button", { name: "Add link" }));
	return { user, dialog: screen.getByRole("dialog", { name: "Add web page" }) };
}

beforeEach(() => {
	vi.clearAllMocks();
	serveDocuments([]);
});

describe("KnowledgeDocumentsPanel — web sources", () => {
	it("adds a page by URL and closes the dialog once it is queued", async () => {
		http.post.mockResolvedValue({
			data: { data: { document: webPage(), queued: true } },
		});
		renderWithQueries(<KnowledgeDocumentsPanel kb={kb} />);
		const { user, dialog } = await openLinkDialog();

		await user.type(
			within(dialog).getByLabelText("Page URL"),
			"https://example.com/guide",
		);
		await user.click(within(dialog).getByRole("button", { name: "Add link" }));

		await waitFor(() =>
			expect(http.post).toHaveBeenCalledWith("/knowledge-bases/kb-1/sources", {
				url: "https://example.com/guide",
			}),
		);
		await waitFor(() =>
			expect(
				screen.queryByRole("dialog", { name: "Add web page" }),
			).not.toBeInTheDocument(),
		);
	});

	it("keeps the dialog open when the page cannot be fetched", async () => {
		http.post.mockRejectedValue({
			response: {
				status: 502,
				data: { error_code: "KNOWLEDGE_SOURCE_UNREACHABLE" },
			},
		});
		renderWithQueries(<KnowledgeDocumentsPanel kb={kb} />);
		const { user, dialog } = await openLinkDialog();

		await user.type(
			within(dialog).getByLabelText("Page URL"),
			"https://example.com/gone",
		);
		await user.click(within(dialog).getByRole("button", { name: "Add link" }));

		expect(
			await within(dialog).findByText(
				"The page could not be fetched. Check the address and make sure it is reachable from the server.",
			),
		).toBeVisible();
		expect(screen.getByRole("dialog", { name: "Add web page" })).toBeVisible();
		// The address stays in the field, so a typo can be corrected.
		expect(within(dialog).getByLabelText("Page URL")).toHaveValue(
			"https://example.com/gone",
		);
	});

	it("marks web pages and project documents in the table", async () => {
		serveDocuments([
			webPage(),
			doc({
				id: "doc-mirror",
				source_name: "Runbook.md",
				source_type: "project_doc",
			}),
			doc(),
		]);
		renderWithQueries(<KnowledgeDocumentsPanel kb={kb} />);

		const webRow = (await screen.findByText("Deployment guide.md")).closest(
			"tr",
		) as HTMLElement;
		expect(within(webRow).getByText("Web page")).toBeVisible();
		expect(within(webRow).getByRole("link")).toHaveAttribute(
			"href",
			"https://example.com/guide",
		);

		const mirrorRow = screen
			.getByText("Runbook.md")
			.closest("tr") as HTMLElement;
		expect(within(mirrorRow).getByText("Project document")).toBeVisible();

		// An upload is the default and carries no badge.
		const uploadRow = screen
			.getByText("handbook.md")
			.closest("tr") as HTMLElement;
		expect(within(uploadRow).queryByText("Uploaded")).not.toBeInTheDocument();
	});
});
