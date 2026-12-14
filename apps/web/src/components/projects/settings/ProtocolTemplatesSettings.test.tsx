import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { MeetingProtocolTemplate } from "@/lib/meeting-api";

const mocks = vi.hoisted(() => ({
	templates: [] as MeetingProtocolTemplate[],
	create: vi.fn(),
	update: vi.fn(),
	remove: vi.fn(),
	setDefault: vi.fn(),
}));

vi.mock("@/lib/meeting-api", () => ({
	useProtocolTemplates: () => ({
		data: { items: mocks.templates },
		isPending: false,
		isError: false,
		error: null,
	}),
	protocolTemplatesQueryOptions: (projectId: string) => ({
		queryKey: ["projects", projectId, "meetings", "protocol-templates"],
	}),
	createProtocolTemplate: mocks.create,
	updateProtocolTemplate: mocks.update,
	deleteProtocolTemplate: mocks.remove,
	setDefaultProtocolTemplate: mocks.setDefault,
}));

import { ProtocolTemplatesSettings } from "./ProtocolTemplatesSettings";

function wrapper({ children }: { children: ReactNode }) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

function renderSettings(canWrite = true) {
	render(
		<ProtocolTemplatesSettings projectId="project-1" canWrite={canWrite} />,
		{ wrapper },
	);
}

function baseTemplate(): MeetingProtocolTemplate {
	return {
		id: "00000000-0000-0000-0000-000000000000",
		name: "Base meeting protocol",
		description: "",
		instruction: "",
		sections: [],
		is_default: false,
		built_in: true,
	};
}

function ownTemplate(): MeetingProtocolTemplate {
	return {
		id: "tpl-own",
		name: "Weekly planning",
		description: "Planning of the week",
		instruction: "Summarize the planning.",
		sections: [
			{ title: "Decisions", hint: "What was decided" },
			{ title: "Next steps", hint: "Who does what" },
		],
		is_default: false,
		built_in: false,
	};
}

beforeEach(() => {
	mocks.templates = [baseTemplate(), ownTemplate()];
	mocks.create.mockReset().mockResolvedValue(ownTemplate());
	mocks.update.mockReset().mockResolvedValue(ownTemplate());
	mocks.remove.mockReset().mockResolvedValue(undefined);
	mocks.setDefault.mockReset().mockResolvedValue(ownTemplate());
});

describe("protocol template settings", () => {
	it("lists the project templates next to the built-in base one", () => {
		renderSettings();

		expect(screen.getByText("Built-in")).toBeInTheDocument();
		expect(screen.getByText("Weekly planning")).toBeInTheDocument();
		expect(screen.getByText("Sections: 2")).toBeInTheDocument();
		// The base template lives in the API's code, so it has no row actions.
		expect(
			screen.getAllByRole("button", { name: "Edit template" }),
		).toHaveLength(1);
	});

	it("creates a template with the sections typed in the dialog", async () => {
		renderSettings();

		await userEvent.click(screen.getByRole("button", { name: "New template" }));
		const dialog = within(await screen.findByRole("dialog"));
		await userEvent.type(dialog.getByLabelText("Name"), "Release review");
		await userEvent.type(
			dialog.getByLabelText("Instruction for the model"),
			"Summarize the release.",
		);

		await userEvent.click(dialog.getByRole("button", { name: "Add section" }));
		await userEvent.type(
			dialog.getByPlaceholderText("Section heading"),
			"Risks",
		);
		await userEvent.type(
			dialog.getByPlaceholderText("What belongs in this section"),
			"What could delay the release",
		);
		// A second, blank row is dropped instead of asking the model for a
		// section nobody named.
		await userEvent.click(dialog.getByRole("button", { name: "Add section" }));
		await userEvent.click(
			dialog.getByRole("button", { name: "Create template" }),
		);

		expect(mocks.create).toHaveBeenCalledWith("project-1", {
			name: "Release review",
			description: "",
			instruction: "Summarize the release.",
			sections: [{ title: "Risks", hint: "What could delay the release" }],
			is_default: false,
		});
	});

	it("opens the editor filled with the template being changed", async () => {
		renderSettings();

		await userEvent.click(
			screen.getByRole("button", { name: "Edit template" }),
		);
		const dialog = within(await screen.findByRole("dialog"));

		expect(dialog.getByLabelText("Name")).toHaveValue("Weekly planning");
		expect(dialog.getByLabelText("Instruction for the model")).toHaveValue(
			"Summarize the planning.",
		);
		expect(dialog.getByDisplayValue("Decisions")).toBeInTheDocument();
		expect(dialog.getByDisplayValue("Next steps")).toBeInTheDocument();
	});

	it("deletes a template only after the confirmation", async () => {
		renderSettings();

		await userEvent.click(
			screen.getByRole("button", { name: "Delete template" }),
		);
		const dialog = within(await screen.findByRole("dialog"));
		await userEvent.click(
			dialog.getByRole("button", { name: "Delete template" }),
		);

		expect(mocks.remove).toHaveBeenCalledWith("project-1", "tpl-own");
	});

	it("makes a template the default of the project", async () => {
		renderSettings();

		await userEvent.click(screen.getByRole("button", { name: "Make default" }));

		expect(mocks.setDefault).toHaveBeenCalledWith("project-1", "tpl-own");
	});

	it("hides every write action without the project right to edit", () => {
		renderSettings(false);

		expect(screen.queryByRole("button", { name: "New template" })).toBeNull();
		expect(screen.queryByRole("button", { name: "Edit template" })).toBeNull();
		expect(
			screen.queryByRole("button", { name: "Delete template" }),
		).toBeNull();
	});
});
