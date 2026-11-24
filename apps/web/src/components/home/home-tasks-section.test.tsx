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
	it("defaults to the list view", () => {
		render(<HomeTasksSection />);

		const controls = screen.getByRole("group", { name: "Task view" });
		expect(
			within(controls).getByRole("button", { name: "My Tasks" }),
		).toHaveAttribute("aria-pressed", "true");
		expect(
			within(controls).getByRole("button", { name: "Calendar" }),
		).toHaveAttribute("aria-pressed", "false");
		expect(screen.getByTestId("assigned-tasks-list")).toBeInTheDocument();
		expect(
			screen.queryByTestId("assigned-tasks-calendar"),
		).not.toBeInTheDocument();
	});

	it("switches to the calendar and persists the selection", async () => {
		const { unmount } = render(<HomeTasksSection />);

		await userEvent.click(screen.getByRole("button", { name: "Calendar" }));

		expect(screen.getByTestId("assigned-tasks-calendar")).toBeInTheDocument();
		expect(screen.queryByTestId("assigned-tasks-list")).not.toBeInTheDocument();
		expect(window.localStorage.getItem(HOME_TASKS_VIEW_STORAGE_KEY)).toBe(
			"calendar",
		);

		unmount();
		render(<HomeTasksSection />);

		expect(screen.getByTestId("assigned-tasks-calendar")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Calendar" })).toHaveAttribute(
			"aria-pressed",
			"true",
		);
	});

	it("ignores an invalid stored view", () => {
		window.localStorage.setItem(HOME_TASKS_VIEW_STORAGE_KEY, "timeline");

		render(<HomeTasksSection />);

		expect(screen.getByTestId("assigned-tasks-list")).toBeInTheDocument();
	});
});
