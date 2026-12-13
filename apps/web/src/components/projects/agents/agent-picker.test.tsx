import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Environment } from "@/lib/environment-api";
import {
	AgentPickerContext,
	AgentPickerInline,
	type AgentPickerState,
	AUTO_AGENT_ID,
	defaultAgentId,
	EnvironmentPickerContext,
	EnvironmentPickerInline,
	type EnvironmentPickerState,
	FolderPickerInline,
} from "./agent-picker";

// EnvironmentPickerInline/FolderPickerInline each render a *CreateDialog
// sibling (EnvironmentCreateDialog/FolderCreateDialog) that calls
// useQueryClient for its own invalidation on success — needed here purely
// to satisfy that hook, since neither dialog is ever opened in these tests.
function renderWithQueryClient(ui: ReactNode) {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>,
	);
}

// Regression coverage: an ACP-type agent runs entirely through the user's
// own local ACP client (apps/acp-bridge) and never attaches to one of the
// project's static environments — see useEnvironmentPicker's own `hidden`
// doc comment and agent-detail.tsx's identical `!isAcp` gate on its own
// Environment section. The inline pickers docked in the "new conversation"
// composer (new-conversation-thread.tsx's ComposerStartRow) must hide
// entirely for that agent type, not merely disable — this exercises the
// `hidden` flag directly against a hand-built EnvironmentPickerState rather
// than through useEnvironmentPicker's own queries, since both components
// only ever read that state via context.

const environment: Environment = {
	id: "env-1",
	project_id: "project-1",
	name: "Env One",
	slug: "env-one",
	ssh_port: null,
	status: "running",
	backend: "docker",
	image: null,
	cpu_limit: "1",
	memory_limit: "1Gi",
	disk_limit_gb: 10,
	docker_enabled: true,
	idle_timeout_minutes: 30,
	last_active_at: "2024-01-01T00:00:00.000Z",
	ports_pending_restart: false,
	created_at: "2024-01-01T00:00:00.000Z",
	updated_at: "2024-01-01T00:00:00.000Z",
};

const baseState: EnvironmentPickerState = {
	projectId: "project-1",
	hasEnvironments: true,
	environment,
	environmentsLoading: false,
	environmentId: "",
	onEnvironmentChange: () => {},
	folderId: "",
	onFolderChange: () => {},
};

describe("EnvironmentPickerInline", () => {
	it("hides entirely when hidden (ACP-type agent)", () => {
		renderWithQueryClient(
			<EnvironmentPickerContext.Provider value={{ ...baseState, hidden: true }}>
				<EnvironmentPickerInline />
			</EnvironmentPickerContext.Provider>,
		);
		expect(screen.queryByText("Temporary environment")).not.toBeInTheDocument();
	});

	it("renders when not hidden", () => {
		renderWithQueryClient(
			<EnvironmentPickerContext.Provider
				value={{ ...baseState, hidden: false }}
			>
				<EnvironmentPickerInline />
			</EnvironmentPickerContext.Provider>,
		);
		expect(screen.getByText("Temporary environment")).toBeInTheDocument();
	});
});

describe("FolderPickerInline", () => {
	const withEnvironmentSelected: EnvironmentPickerState = {
		...baseState,
		environmentId: environment.id,
	};

	it("hides entirely when hidden (ACP-type agent), even with an environment selected", () => {
		renderWithQueryClient(
			<EnvironmentPickerContext.Provider
				value={{ ...withEnvironmentSelected, hidden: true }}
			>
				<FolderPickerInline />
			</EnvironmentPickerContext.Provider>,
		);
		expect(screen.queryByText("Select a folder…")).not.toBeInTheDocument();
	});

	it("renders when not hidden and an environment is selected", () => {
		renderWithQueryClient(
			<EnvironmentPickerContext.Provider
				value={{ ...withEnvironmentSelected, hidden: false }}
			>
				<FolderPickerInline />
			</EnvironmentPickerContext.Provider>,
		);
		expect(screen.getByText("Select a folder…")).toBeInTheDocument();
	});
});

describe("AgentPickerInline", () => {
	// Regression coverage for Auto mode (see useAgentPicker's own doc
	// comment): when the picker's agent list includes the synthetic
	// AUTO_AGENT_ID entry (prepended by useAgentPicker/useGlobalAgentPicker
	// only when Jev is configured), it must render as a real, selectable
	// option alongside the actual agents — tested here directly against a
	// hand-built AgentPickerState, same as the EnvironmentPickerInline
	// tests above, rather than through the hook's own query/useJevEnabled
	// wiring.
	const agentPickerState: AgentPickerState = {
		agents: [
			{ id: AUTO_AGENT_ID, name: "Auto" },
			{ id: "agent-1", name: "Real Agent" },
		],
		agentsLoading: false,
		agentId: AUTO_AGENT_ID,
		onAgentChange: () => {},
		emptyStateLink: null,
	};

	it("renders the Auto option alongside real agents", () => {
		renderWithQueryClient(
			<AgentPickerContext.Provider value={agentPickerState}>
				<AgentPickerInline />
			</AgentPickerContext.Provider>,
		);
		expect(screen.getByText("Auto")).toBeInTheDocument();
	});

	it("keeps distinct name endings visible and full names accessible when selecting an agent", async () => {
		const user = userEvent.setup();
		const onAgentChange = vi.fn();
		const names = ["backend-refactor-agent-v2", "backend-refactor-agent-v3"];
		renderWithQueryClient(
			<AgentPickerContext.Provider
				value={{
					...agentPickerState,
					agents: names.map((name, i) => ({ id: `agent-${i + 1}`, name })),
					agentId: "agent-1",
					onAgentChange,
				}}
			>
				<AgentPickerInline />
			</AgentPickerContext.Provider>,
		);

		const trigger = screen.getByRole("button", { name: names[0] });
		expect(within(trigger).getByTitle(names[0])).toBeInTheDocument();
		expect(within(trigger).getByText("agent-v2")).toBeVisible();
		await user.click(trigger);

		const option = screen.getByRole("option", { name: names[1] });
		expect(within(option).getByTitle(names[1])).toBeInTheDocument();
		expect(within(option).getByText("agent-v3")).toBeVisible();
		await user.click(option);
		expect(onAgentChange).toHaveBeenCalledWith("agent-2");
	});
});

// The composer's default agent, behind the attach control's need to create a
// dialog (a draft names an agent, and the agent is fixed for the dialog's whole
// life). useAgentPicker's effect only calls this, so the chain it falls back
// through — Auto, the remembered agent, the first listed one — is pinned here.
describe("defaultAgentId", () => {
	const roster = [{ id: "a" }, { id: "b" }];

	beforeEach(() => localStorage.clear());

	it("picks nothing when there is nothing to pick", () => {
		expect(defaultAgentId("p1", [], false)).toBe("");
	});

	it("leaves the choice to Jev once Jev is configured", () => {
		localStorage.setItem("interstorm:chat:lastAgent:p1", "b");
		// The remembered agent loses: Auto resolves a better one per message.
		expect(defaultAgentId("p1", roster, true)).toBe(AUTO_AGENT_ID);
	});

	it("prefers the agent this scope used last", () => {
		localStorage.setItem("interstorm:chat:lastAgent:p1", "b");
		expect(defaultAgentId("p1", roster, false)).toBe("b");
	});

	it("ignores a remembered agent that is no longer on the roster", () => {
		// Deleted or newly unreachable: selecting it would fail at send time.
		localStorage.setItem("interstorm:chat:lastAgent:p1", "gone");
		expect(defaultAgentId("p1", roster, false)).toBe("a");
	});

	it("falls back to the first listed agent, which the server orders by name", () => {
		expect(defaultAgentId("p1", roster, false)).toBe("a");
	});

	it("keeps the two picker scopes' memories apart", () => {
		// A global roster is a different set of agents than a project's, so the
		// global picker must not offer an id the project cannot use.
		localStorage.setItem("interstorm:chat:lastAgent:global", "b");
		expect(defaultAgentId("p1", roster, false)).toBe("a");
		expect(defaultAgentId("global", roster, false)).toBe("b");
	});
});
