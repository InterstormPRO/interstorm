import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { apiClient } from "@/lib/api-client";
import { HttpSecretsSection } from "./HttpSecretsSection";

const workspaceSecret = {
	id: "s1",
	project_id: null,
	name: "Billing API",
	reference: "secret:s1",
	created_at: "2026-12-01T10:00:00Z",
	updated_at: "2026-12-03T10:00:00Z",
};

const projectSecret = {
	...workspaceSecret,
	id: "s2",
	project_id: "p1",
	name: "EDI",
	reference: "secret:s2",
};

function mockList(items: Record<string, unknown>[]) {
	return vi
		.spyOn(apiClient.instance, "get")
		.mockResolvedValue({ data: { data: { items } } } as never);
}

function renderSection(props: { projectId?: string; canWrite?: boolean }) {
	render(
		<QueryClientProvider client={new QueryClient()}>
			<HttpSecretsSection
				projectId={props.projectId}
				canWrite={props.canWrite ?? true}
			/>
		</QueryClientProvider>,
	);
}

describe("HTTP secrets section", () => {
	afterEach(() => {
		vi.restoreAllMocks();
	});

	it("shows each row's reference and nothing of its value", async () => {
		mockList([projectSecret]);
		renderSection({ projectId: "p1" });

		expect(await screen.findByText("EDI")).toBeInTheDocument();
		expect(screen.getByText("secret:s2")).toBeInTheDocument();
		// The screen never claims a value can be read back.
		expect(
			screen.getByText(/can be replaced but never read back/i),
		).toBeInTheDocument();
	});

	it("keeps a workspace row read-only inside a project", async () => {
		mockList([workspaceSecret, projectSecret]);
		renderSection({ projectId: "p1" });

		await screen.findByText("Billing API");
		const [foreignEdit, ownEdit] = screen.getAllByText("Edit");
		expect(foreignEdit.closest("button")).toBeDisabled();
		expect(ownEdit.closest("button")).not.toBeDisabled();
	});

	it("writes the reference to the clipboard when it is copied", async () => {
		mockList([projectSecret]);
		const writeText = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(navigator, "clipboard", {
			configurable: true,
			value: { writeText },
		});
		renderSection({ projectId: "p1" });

		await userEvent.click(
			await screen.findByRole("button", { name: /copy reference/i }),
		);
		await waitFor(() => expect(writeText).toHaveBeenCalledWith("secret:s2"));
	});

	it("warns what a deletion does before sending it", async () => {
		mockList([projectSecret]);
		const del = vi
			.spyOn(apiClient.instance, "delete")
			.mockResolvedValue({ data: {} } as never);
		renderSection({ projectId: "p1" });

		await userEvent.click(
			await screen.findByRole("button", { name: /delete secret/i }),
		);
		const dialog = within(await screen.findByRole("dialog"));
		expect(
			dialog.getByText(/every block that references it will fail/i),
		).toBeInTheDocument();

		await userEvent.click(
			dialog.getByRole("button", { name: /delete secret/i }),
		);
		await waitFor(() =>
			expect(del).toHaveBeenCalledWith("/projects/p1/http-secrets/s2"),
		);
	});

	it("renders no write path for a reader without the permission", async () => {
		mockList([projectSecret]);
		renderSection({ projectId: "p1", canWrite: false });

		await screen.findByText("EDI");
		expect(screen.queryByRole("button", { name: /new secret/i })).toBeNull();
		expect(
			screen.getByRole("button", { name: /delete secret/i }),
		).toBeDisabled();
	});
});
