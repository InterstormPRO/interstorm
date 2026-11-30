import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { KnowledgeBase } from "@/lib/knowledge-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { KnowledgeSyncSettings } from "./KnowledgeSyncSettings";

const http = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

/** A base with the two fields the block edits, plus what the list query would
 * carry so a fixture is a complete KnowledgeBase. */
function kb(overrides: Partial<KnowledgeBase> = {}): KnowledgeBase {
	return {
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
		...overrides,
	};
}

const projectField = () => screen.getByLabelText("Project");
const mirrorSwitch = () =>
	screen.getByRole("switch", { name: "Mirror the project's documents" });
const saveButton = () => screen.getByRole("button", { name: "Save" });

beforeEach(() => {
	vi.clearAllMocks();
	http.get.mockImplementation(async (url: string) => {
		if (url === "/projects") {
			return {
				data: {
					data: {
						items: [
							{ id: "p1", name: "Platform" },
							{ id: "p2", name: "Growth" },
						],
						total: 2,
						page: 1,
						page_size: 100,
					},
				},
			};
		}
		return { data: { data: { items: [] } } };
	});
	http.put.mockImplementation(async (_url: string, body: object) => ({
		data: { data: { ...kb(), ...body } },
	}));
});

describe("KnowledgeSyncSettings", () => {
	/** The selector is disabled while the project list loads, so every test
	 * starts by waiting for one of the options. */
	async function projectsLoaded() {
		await screen.findByRole("option", { name: "Platform" });
	}

	it("keeps Save disabled until something changes", async () => {
		renderWithQueries(<KnowledgeSyncSettings kb={kb()} />);
		await projectsLoaded();

		expect(saveButton()).toBeDisabled();
		expect(http.put).not.toHaveBeenCalled();
	});

	it("stores the chosen project with the mirror left off", async () => {
		const user = userEvent.setup();
		renderWithQueries(<KnowledgeSyncSettings kb={kb()} />);
		await projectsLoaded();

		await user.selectOptions(projectField(), "p1");
		expect(saveButton()).toBeEnabled();
		await user.click(saveButton());

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith("/knowledge-bases/kb-1/sync", {
				project_id: "p1",
				sync_project_docs: false,
			}),
		);
	});

	it("stores the project and the mirror switch together", async () => {
		const user = userEvent.setup();
		renderWithQueries(<KnowledgeSyncSettings kb={kb()} />);
		await projectsLoaded();

		await user.selectOptions(projectField(), "p1");
		await user.click(mirrorSwitch());
		await user.click(saveButton());

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith("/knowledge-bases/kb-1/sync", {
				project_id: "p1",
				sync_project_docs: true,
			}),
		);
	});

	it("refuses to mirror without a project", async () => {
		const user = userEvent.setup();
		renderWithQueries(<KnowledgeSyncSettings kb={kb()} />);
		await projectsLoaded();

		await user.click(mirrorSwitch());

		// The base's schema requires a project whenever the mirror is on, so
		// the button never fires a request that the server would reject.
		expect(saveButton()).toBeDisabled();
		expect(http.put).not.toHaveBeenCalled();
	});

	it("explains a project the main database no longer has", async () => {
		const user = userEvent.setup();
		http.put.mockRejectedValue({
			response: { status: 400, data: { error_code: "BAD_REQUEST" } },
		});
		renderWithQueries(
			<KnowledgeSyncSettings
				kb={kb({ project_id: "p2", sync_project_docs: true })}
			/>,
		);
		await projectsLoaded();

		await user.selectOptions(projectField(), "p1");
		await user.click(saveButton());

		expect(
			await screen.findByText("That project no longer exists."),
		).toBeVisible();
	});

	it("re-seeds when a saved answer arrives with other settings", async () => {
		const { rerender } = renderWithQueries(<KnowledgeSyncSettings kb={kb()} />);
		await projectsLoaded();

		rerender(
			<KnowledgeSyncSettings
				kb={kb({ project_id: "p2", sync_project_docs: true })}
			/>,
		);

		await waitFor(() => expect(projectField()).toHaveValue("p2"));
		expect(mirrorSwitch()).toHaveAttribute("aria-checked", "true");
		expect(saveButton()).toBeDisabled();
	});
});
