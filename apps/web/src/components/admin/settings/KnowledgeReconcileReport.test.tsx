import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { KnowledgeReconcileRun } from "@/lib/knowledge-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { KnowledgeReconcileReport } from "./KnowledgeReconcileReport";

const http = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

function run(
	overrides: Partial<KnowledgeReconcileRun> = {},
): KnowledgeReconcileRun {
	return {
		id: "run-1",
		started_at: "2026-03-01T09:00:00.000Z",
		finished_at: "2026-03-01T09:00:02.000Z",
		status: "ok",
		orphan_bindings: 1,
		orphan_documents: 2,
		stale_base_links: 1,
		...overrides,
	};
}

beforeEach(() => {
	vi.clearAllMocks();
	http.get.mockResolvedValue({ data: { data: { run: null } } });
	http.post.mockResolvedValue({
		data: {
			data: run({
				id: "run-2",
				orphan_bindings: 0,
				orphan_documents: 0,
				stale_base_links: 0,
			}),
		},
	});
});

describe("KnowledgeReconcileReport", () => {
	it("says so when no pass has run yet", async () => {
		renderWithQueries(<KnowledgeReconcileReport disabled={false} />);

		expect(
			await screen.findByText("No reconcile pass has run yet."),
		).toBeVisible();
	});

	it("shows what the last pass removed", async () => {
		http.get.mockResolvedValue({ data: { data: { run: run() } } });
		renderWithQueries(<KnowledgeReconcileReport disabled={false} />);

		expect(await screen.findByText("OK")).toBeVisible();
		expect(screen.getByText("Orphan bindings")).toBeVisible();
		expect(screen.getByText("Orphan documents")).toBeVisible();
		expect(screen.getByText("Stale base links")).toBeVisible();
		expect(
			screen.getByText(
				"Removed 1 orphan bindings, 2 orphan documents and 1 stale base links.",
			),
		).toBeVisible();
	});

	it("carries the error of a pass that did not finish", async () => {
		http.get.mockResolvedValue({
			data: {
				data: {
					run: run({
						status: "failed",
						orphan_bindings: 0,
						orphan_documents: 0,
						stale_base_links: 0,
						error: "main database unreachable",
					}),
				},
			},
		});
		renderWithQueries(<KnowledgeReconcileReport disabled={false} />);

		expect(await screen.findByText("Failed")).toBeVisible();
		expect(
			screen.getByText("The pass did not finish: main database unreachable"),
		).toBeVisible();
	});

	it("runs a pass on demand and shows its report", async () => {
		const user = userEvent.setup();
		// The screen reads the same endpoint again after the run, so the stub
		// has to move with it the way the API would.
		let last = run();
		http.get.mockImplementation(async () => ({
			data: { data: { run: last } },
		}));
		http.post.mockImplementation(async () => {
			last = run({
				id: "run-2",
				orphan_bindings: 0,
				orphan_documents: 0,
				stale_base_links: 0,
			});
			return { data: { data: last } };
		});
		renderWithQueries(<KnowledgeReconcileReport disabled={false} />);
		await screen.findByText("OK");

		await user.click(screen.getByRole("button", { name: "Run now" }));

		await waitFor(() =>
			expect(http.post).toHaveBeenCalledWith("/knowledge-sync/reconcile"),
		);
		expect(
			await screen.findByText(
				"Everything is in step; nothing needed removing.",
			),
		).toBeVisible();
	});

	it("does nothing while the knowledge database is not configured", async () => {
		renderWithQueries(<KnowledgeReconcileReport disabled />);

		expect(screen.getByRole("button", { name: "Run now" })).toBeDisabled();
		expect(http.get).not.toHaveBeenCalled();
	});
});
