import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { AutomationRun, AutomationRunStep } from "@/lib/automation-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { AutomationRunHistoryPanel } from "./automation-run-history-panel";

const http = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

const run: AutomationRun = {
	id: "run-1",
	automation_id: "automation-1",
	trigger_node_id: "trigger-1",
	task_id: "task-1",
	status: "completed",
	started_at: "2026-01-01T10:00:00.000Z",
	finished_at: "2026-01-01T10:00:05.000Z",
};

function step(overrides: Partial<AutomationRunStep>): AutomationRunStep {
	return {
		id: "step-1",
		run_id: run.id,
		node_id: "parse-1",
		status: "completed",
		input_snapshot: null,
		output_snapshot: null,
		executed_at: "2026-01-01T10:00:01.000Z",
		...overrides,
	};
}

const pagination = {
	hasMore: false,
	isLoadingMore: false,
	onLoadMore: () => {},
};

beforeEach(() => {
	vi.clearAllMocks();
});

describe("AutomationRunHistoryPanel", () => {
	it("shows the degradation a completed step warned about", async () => {
		const user = userEvent.setup();
		http.get.mockResolvedValue({
			data: {
				data: {
					items: [
						step({
							output_snapshot: {
								docauto_document_id: "doc-1",
								warnings: [
									{
										code: "extraction_provider_missing",
										message: "Часть полей осталась пустой",
									},
									{
										code: "extraction_provider_missing",
										message: "Часть полей осталась пустой",
									},
									{ code: "future_degradation", message: "Something new" },
								],
							},
						}),
					],
				},
			},
		});
		renderWithQueries(
			<AutomationRunHistoryPanel
				projectId="project-1"
				automationId={run.automation_id}
				runs={[run]}
				pagination={pagination}
				nodeLabel={(nodeId) =>
					nodeId === "parse-1" ? "Parse document" : nodeId
				}
			/>,
		);

		await user.click(await screen.findByText("Completed"));
		expect(await screen.findByText("Parse document")).toBeInTheDocument();
		// The known code is translated, an unknown one falls back to the text the
		// server wrote, and the same degradation is not repeated per field.
		expect(
			await screen.findByText(/masks and patterns could not reach them/),
		).toBeInTheDocument();
		expect(screen.getByText("Something new")).toBeInTheDocument();
		expect(
			screen.getAllByText(/masks and patterns could not reach them/),
		).toHaveLength(1);
	});

	it("prints the error of a failed step instead of hiding it behind the icon", async () => {
		const user = userEvent.setup();
		http.get.mockResolvedValue({
			data: {
				data: {
					items: [
						step({
							status: "failed",
							error:
								"docauto_parse_scan: docauto: no way to read this file — attach a .docx",
						}),
					],
				},
			},
		});
		renderWithQueries(
			<AutomationRunHistoryPanel
				projectId="project-1"
				automationId={run.automation_id}
				runs={[run]}
				pagination={pagination}
				nodeLabel={() => "Parse document"}
			/>,
		);

		await user.click(await screen.findByText("Completed"));
		expect(
			await screen.findByText(/no way to read this file/),
		).toBeInTheDocument();
	});
});
