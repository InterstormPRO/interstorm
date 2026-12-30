import type { QueryClient } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { api, state } = vi.hoisted(() => ({
	api: {
		updateProjectAccess: vi.fn(),
		grantProjectCrossAccess: vi.fn(),
		revokeProjectCrossAccess: vi.fn(),
	},
	state: {
		project: {} as Record<string, unknown>,
		grants: [] as Record<string, unknown>[],
		projects: [] as { id: string; name: string }[],
	},
}));

vi.mock("@/lib/project-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/project-api")>(
			"@/lib/project-api",
		);
	return {
		...actual,
		projectQueryOptions: (projectId: string) => ({
			queryKey: ["projects", projectId],
			queryFn: async () => state.project,
		}),
		projectCrossAccessQueryOptions: (projectId: string) => ({
			queryKey: ["projects", projectId, "cross-access"],
			queryFn: async () => state.grants,
		}),
		updateProjectAccess: api.updateProjectAccess,
		grantProjectCrossAccess: api.grantProjectCrossAccess,
		revokeProjectCrossAccess: api.revokeProjectCrossAccess,
	};
});

// The picker's candidate list is the workspace-wide lookup, which drains every
// project page; a test says the rows it needs instead.
vi.mock("@/components/home/use-projects-lookup", () => ({
	useProjectsLookup: () => ({
		projects: state.projects,
		projectsById: new Map(state.projects.map((p) => [p.id, p])),
	}),
}));

import { renderWithQueries } from "@/test/render-with-queries";
import { ProjectAccessSettings } from "./ProjectAccessSettings";

const SITE_HINT =
	"Only takes effect while the project is marked as a site; the list itself is kept.";

function makeProject(overrides: Record<string, unknown> = {}) {
	return {
		id: "p1",
		name: "Current",
		type: "standard",
		sites_enabled: false,
		settings: {},
		...overrides,
	};
}

function makeGrant(targetId = "p2", name = "Other") {
	return {
		target_project_id: targetId,
		target_project_name: name,
		op: "tasks",
		created_at: "2026-01-01T00:00:00.000Z",
	};
}

/** The settings route's loader has already put the project in the cache, so the
 *  block reads its kind and flags synchronously; prime it the same way. */
async function renderBlock({
	project = makeProject(),
	grants = [] as Record<string, unknown>[],
	projects = [] as { id: string; name: string }[],
	canEdit = true,
} = {}) {
	state.project = project;
	state.grants = grants;
	state.projects = projects;
	const view = renderWithQueries(<div />);
	view.client.setQueryData(["projects", "p1"], project);
	view.client.setQueryData(["projects", "p1", "cross-access"], grants);
	view.rerender(<ProjectAccessSettings projectId="p1" canEdit={canEdit} />);
	return view;
}

/** A write that never settles, so a test can watch the optimistic cache while
 *  the request is still in flight. */
function pendingWrite() {
	return new Promise(() => {});
}

/** The block folds each write into the same project cache entry the sidebar
 *  reads, so that entry — not a refetch — is what a test asserts on. */
function cachedField(client: QueryClient, field: string) {
	const project = client.getQueryData<Record<string, unknown>>([
		"projects",
		"p1",
	]);
	return project?.[field];
}

const cachedSitesEnabled = (client: QueryClient) =>
	cachedField(client, "sites_enabled") === true;

const cachedType = (client: QueryClient) => cachedField(client, "type");

beforeEach(() => {
	api.updateProjectAccess.mockReset();
	api.grantProjectCrossAccess.mockReset();
	api.revokeProjectCrossAccess.mockReset();
});

describe("ProjectAccessSettings — kind and modules", () => {
	it("shows the stored kind, the module off and the site-only caveat", async () => {
		await renderBlock();
		expect(
			screen.getByRole("combobox", { name: "Project type" }),
		).toHaveTextContent("Standard");
		expect(screen.getByRole("switch")).not.toBeChecked();
		expect(screen.getByText(SITE_HINT)).toBeInTheDocument();
		expect(screen.getByText("No project is allowed.")).toBeInTheDocument();
	});

	it("switches the sites module into the cached project on the click", async () => {
		api.updateProjectAccess.mockReturnValue(pendingWrite());
		const { client } = await renderBlock({
			projects: [{ id: "p2", name: "Other" }],
		});

		await userEvent.click(screen.getByRole("switch"));

		expect(api.updateProjectAccess).toHaveBeenCalledWith("p1", {
			sites_enabled: true,
		});
		// The sidebar reads the same entry, so its Sites row appears at once.
		await waitFor(() => expect(cachedSitesEnabled(client)).toBe(true));
	});

	it("rolls the cache back and says so when the server refuses", async () => {
		api.updateProjectAccess.mockRejectedValue(new Error("403"));
		const { client } = await renderBlock();

		await userEvent.click(screen.getByRole("switch"));

		expect(
			await screen.findByText("Could not change the access."),
		).toBeInTheDocument();
		await waitFor(() => expect(cachedSitesEnabled(client)).toBe(false));
	});

	it("sends the kind chosen in the select", async () => {
		api.updateProjectAccess.mockReturnValue(pendingWrite());
		const { client } = await renderBlock();

		await userEvent.click(
			screen.getByRole("combobox", { name: "Project type" }),
		);
		await userEvent.click(await screen.findByRole("option", { name: "Site" }));

		expect(api.updateProjectAccess).toHaveBeenCalledWith("p1", {
			type: "site",
		});
		await waitFor(() => expect(cachedType(client)).toBe("site"));
		// The caveat disappears with the kind it describes.
		expect(screen.queryByText(SITE_HINT)).not.toBeInTheDocument();
	});
});

describe("ProjectAccessSettings — access to other projects", () => {
	it("lists a grant, then drops its row on the click", async () => {
		api.revokeProjectCrossAccess.mockReturnValue(pendingWrite());
		await renderBlock({
			project: makeProject({ type: "site", sites_enabled: true }),
			grants: [makeGrant()],
			projects: [{ id: "p2", name: "Other" }],
		});

		expect(screen.getByText("Tasks")).toBeInTheDocument();
		await userEvent.click(
			screen.getByRole("button", { name: "Remove access" }),
		);

		expect(api.revokeProjectCrossAccess).toHaveBeenCalledWith("p1", "p2");
		await waitFor(() =>
			expect(screen.queryByText("Tasks")).not.toBeInTheDocument(),
		);
		expect(screen.getByText("No project is allowed.")).toBeInTheDocument();
	});

	it("marks a target that has been deleted", async () => {
		await renderBlock({
			project: makeProject({ type: "site", sites_enabled: true }),
			grants: [makeGrant("p9", "")],
		});

		// The row keeps its id as the only name left, and says why.
		expect(screen.getByText("p9")).toBeInTheDocument();
		expect(screen.getByText(/project deleted/)).toBeInTheDocument();
	});

	it("offers the picker only while there is a project left to grant", async () => {
		const taken = await renderBlock({
			project: makeProject({ type: "site", sites_enabled: true }),
			grants: [makeGrant()],
			projects: [{ id: "p2", name: "Other" }],
		});
		// The one candidate is already on the list.
		expect(
			screen.queryByRole("button", { name: "Add project" }),
		).not.toBeInTheDocument();

		taken.unmount();
		await renderBlock({
			project: makeProject({ type: "site", sites_enabled: true }),
			projects: [{ id: "p2", name: "Other" }],
		});
		expect(
			screen.getByRole("button", { name: "Add project" }),
		).toBeInTheDocument();
	});

	it("grants the project picked from the list", async () => {
		api.grantProjectCrossAccess.mockReturnValue(pendingWrite());
		await renderBlock({
			project: makeProject({ type: "site", sites_enabled: true }),
			projects: [{ id: "p2", name: "Other" }],
		});

		await userEvent.click(screen.getByRole("button", { name: "Add project" }));
		await userEvent.click(await screen.findByRole("option", { name: "Other" }));

		expect(api.grantProjectCrossAccess).toHaveBeenCalledWith("p1", "p2");
		await waitFor(() => expect(screen.getByText("Tasks")).toBeInTheDocument());
	});
});

describe("ProjectAccessSettings — without the super admin's grant", () => {
	it("disables every control and says who can change them", async () => {
		api.revokeProjectCrossAccess.mockReturnValue(pendingWrite());
		await renderBlock({
			grants: [makeGrant()],
			projects: [
				{ id: "p2", name: "Other" },
				{ id: "p3", name: "Third" },
			],
			canEdit: false,
		});

		// Switch renders as a span with aria-disabled, not a native disabled input.
		expect(screen.getByRole("switch")).toHaveAttribute("aria-disabled", "true");
		expect(
			screen.getByRole("button", { name: "Remove access" }),
		).toBeDisabled();
		expect(screen.getByRole("button", { name: "Add project" })).toBeDisabled();
		expect(
			screen.getByText("Only a super admin can change this."),
		).toBeInTheDocument();
	});
});
