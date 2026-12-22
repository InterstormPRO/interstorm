import { describe, expect, it } from "vitest";
// The route's own text, not its component: nothing in the web suite renders
// this page, so the flags can only be pinned against the source (?raw keeps
// the check inside the package and out of the type graph).
import routeSource from "../routes/_authenticated/projects/$projectId/settings/index.tsx?raw";
import { canEditProjectSettings } from "./project-settings-permissions";

/**
 * The settings page decides editability from the caller's project-scoped
 * actions only. A workspace grant such as "projects:write" on the platform root
 * lets a person create projects, not edit somebody else's: PATCH
 * /projects/{id} is gated by require.Project(ActionProjectsWrite) on
 * project/{id}, so honouring the global grant in the UI advertises fields the
 * API answers with 403.
 */
const flags = ["canDelete", "canEditProject", "canManageRoles"] as const;

function initializer(name: string): string {
	const match = routeSource.match(new RegExp(`const ${name} =([\\s\\S]*?);\n`));
	expect(
		match,
		`${name} is no longer declared in the settings route`,
	).not.toBeNull();
	return match?.[1] ?? "";
}

describe("project settings permission wiring", () => {
	it("reads a real route source", () => {
		// Guards the check itself: an empty string would pass every match below.
		expect(routeSource).toContain("function SettingsPage");
	});

	it.each(
		flags,
	)("%s is derived without the workspace-level permission", (name) => {
		const value = initializer(name);
		expect(value).not.toContain("hasPermission(");
		expect(value).toContain("hasProjectPermission(");
	});

	it("routes the edit flag through the shared helper", () => {
		// An inline boolean would silently drift back to the old OR; the helper
		// is what a reader and a unit test can reason about.
		expect(initializer("canEditProject")).toContain("canEditProjectSettings(");
		expect(canEditProjectSettings(false)).toBe(false);
	});
});
