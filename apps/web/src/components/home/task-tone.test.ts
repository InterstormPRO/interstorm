import { describe, expect, it } from "vitest";
import { MS_PER_DAY } from "@/components/projects/interactions/gantt-scale";
import { type TaskTone, TONE_CLASSES, taskTone } from "./task-tone";

// The tone function takes its own "today", so the expectations are written against
// a fixed day number instead of the machine clock.
const TODAY = Math.floor(Date.UTC(2026, 10, 24) / MS_PER_DAY);

/** The stored form of a date `offset` days from TODAY. */
function iso(offset: number): string {
	return new Date((TODAY + offset) * MS_PER_DAY).toISOString();
}

const TONES: TaskTone[] = ["done", "overdue", "today", "planned"];

describe("taskTone", () => {
	it("puts the status ahead of the deadline", () => {
		// A closed task is never late, however old its deadline is: red would ask
		// the viewer to chase work that is already done.
		expect(
			taskTone({ due_date: iso(-6), status_category: "done" }, TODAY),
		).toBe("done");
		expect(taskTone({ due_date: iso(0), status_category: "done" }, TODAY)).toBe(
			"done",
		);
	});

	it("separates a missed deadline from one due today", () => {
		// A deadline only chases a task that is known to be open, so every row here
		// carries the category the assigned-to-me read sends.
		const open = { status_category: "todo" };
		expect(taskTone({ ...open, due_date: iso(-1) }, TODAY)).toBe("overdue");
		expect(taskTone({ ...open, due_date: iso(0) }, TODAY)).toBe("today");
		expect(taskTone({ ...open, due_date: iso(1) }, TODAY)).toBe("planned");
	});

	it("does not treat a start date as a deadline", () => {
		// A task that opened long ago and has no due date is still just planned.
		const task = { start_date: iso(-30), due_date: null };
		expect(taskTone(task, TODAY)).toBe("planned");
	});

	it("falls back to planned for a missing or unparsable date", () => {
		expect(taskTone({ due_date: null }, TODAY)).toBe("planned");
		expect(taskTone({ due_date: undefined }, TODAY)).toBe("planned");
		expect(taskTone({ due_date: "March" }, TODAY)).toBe("planned");
	});

	it("ignores a status category that is not done", () => {
		// Only "done" changes the colour; "in_progress"/"todo" stay date-driven.
		expect(
			taskTone({ due_date: iso(-2), status_category: "in_progress" }, TODAY),
		).toBe("overdue");
	});

	it("does not shout overdue about a task whose status is gone", () => {
		// A deleted status row arrives as NULL, and a read that never loaded the
		// category arrives as absent. Neither confirms the work is still open, so
		// neither may colour a past deadline red.
		expect(taskTone({ due_date: iso(-2), status_category: null }, TODAY)).toBe(
			"planned",
		);
		expect(taskTone({ due_date: iso(-2) }, TODAY)).toBe("planned");
	});
});

describe("TONE_CLASSES", () => {
	it("styles every tone, and never the same way twice", () => {
		const seen = new Set<string>();
		for (const tone of TONES) {
			expect(TONE_CLASSES[tone]).toBeTruthy();
			seen.add(TONE_CLASSES[tone]);
		}
		expect(seen.size).toBe(TONES.length);
	});

	it("draws each tone from a different semantic token", () => {
		expect(TONE_CLASSES.done).toContain("success");
		expect(TONE_CLASSES.overdue).toContain("destructive");
		expect(TONE_CLASSES.today).toContain("warning");
		expect(TONE_CLASSES.planned).toContain("primary");
	});
});
