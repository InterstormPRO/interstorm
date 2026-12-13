import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("./assigned-tasks-list", () => ({
	AssignedTasksList: () => <div data-testid="assigned-tasks-list" />,
}));

vi.mock("./assigned-tasks-calendar", () => ({
	AssignedTasksCalendar: () => <div data-testid="assigned-tasks-calendar" />,
}));

import {
	HOME_TASKS_VIEW_STORAGE_KEY,
	HomeTasksSection,
} from "./home-tasks-section";

beforeEach(() => {
	window.localStorage.clear();
});

describe("HomeTasksSection", () => {
	it("defaults to the calendar view", () => {
		render(<HomeTasksSection />);

		const controls = screen.getByRole("group", { name: "Task view" });
		expect(
			within(controls).getByRole("button", { name: "My Tasks" }),
		).toHaveAttribute("aria-pressed", "false");
		expect(
			within(controls).getByRole("button", { name: "Calendar" }),
		).toHaveAttribute("aria-pressed", "true");
		expect(screen.getByTestId("assigned-tasks-calendar")).toBeInTheDocument();
		expect(screen.queryByTestId("assigned-tasks-list")).not.toBeInTheDocument();
	});

	it("switches to the list and persists the selection", async () => {
		const { unmount } = render(<HomeTasksSection />);

		await userEvent.click(screen.getByRole("button", { name: "My Tasks" }));

		expect(screen.getByTestId("assigned-tasks-list")).toBeInTheDocument();
		expect(
			screen.queryByTestId("assigned-tasks-calendar"),
		).not.toBeInTheDocument();
		expect(window.localStorage.getItem(HOME_TASKS_VIEW_STORAGE_KEY)).toBe(
			"list",
		);

		unmount();
		render(<HomeTasksSection />);

		expect(screen.getByTestId("assigned-tasks-list")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "My Tasks" })).toHaveAttribute(
			"aria-pressed",
			"true",
		);
	});

	it("ignores an invalid stored view", () => {
		window.localStorage.setItem(HOME_TASKS_VIEW_STORAGE_KEY, "timeline");

		render(<HomeTasksSection />);

		expect(screen.getByTestId("assigned-tasks-calendar")).toBeInTheDocument();
	});

	// The key is versioned precisely so a v1 "list" preference cannot veto the new
	// calendar default for everyone who used the home page before.
	it("ignores a preference stored under the unversioned key", () => {
		window.localStorage.setItem("interstorm:home-tasks-view", "list");

		render(<HomeTasksSection />);

		expect(screen.getByTestId("assigned-tasks-calendar")).toBeInTheDocument();
	});
});
