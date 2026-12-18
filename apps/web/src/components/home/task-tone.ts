import { toDay } from "@/components/projects/interactions/gantt-scale";
import type { Task } from "@/lib/interaction-api";

/** What a task chip has to say before its title is read: finished, already late,
 *  due on the viewer's own day, or simply scheduled. */
export type TaskTone = "done" | "overdue" | "today" | "planned";

/** Status first — a closed task is never overdue, however old its deadline is, and
 *  colouring it red would ask the viewer to chase work that is done.
 *
 *  Then the deadline against `today` (a day number, so the caller keeps one clock
 *  for the whole grid). A task with no due date is planned: its start date is when
 *  the work opened, not a promise about the future.
 *
 *  A NULL or missing status_category (e.g. the status was deleted) is treated as
 *  "planned", not as overdue — we cannot confirm the work is still open, so we
 *  do not shout about it. */
export function taskTone(
	task: Pick<Task, "due_date" | "status_category">,
	today: number,
): TaskTone {
	if (task.status_category === "done") return "done";
	// A task whose status row is gone (NULL status_category) cannot be confirmed
	// as open; treat it as planned rather than letting it fall into overdue.
	if (!task.status_category) return "planned";
	const due = toDay(task.due_date);
	if (due === null) return "planned";
	if (due < today) return "overdue";
	if (due === today) return "today";
	return "planned";
}

/** The palette, on the same semantic tokens the status settings use, so a chip in
 *  the grid means the same thing as the badge on the board in either theme. */
export const TONE_CLASSES: Record<TaskTone, string> = {
	done: "border-success/40 bg-success/12 hover:border-success/60 hover:bg-success/18",
	overdue:
		"border-destructive/45 bg-destructive/12 hover:border-destructive/65 hover:bg-destructive/18",
	today:
		"border-warning/50 bg-warning/14 hover:border-warning/70 hover:bg-warning/20",
	planned:
		"border-primary/15 bg-primary/8 hover:border-primary/30 hover:bg-primary/14",
};
