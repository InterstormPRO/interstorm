/** A task's due moment as a `datetime-local` value ("YYYY-MM-DDTHH:MM"):
 *  the date from `tasks.due_date` plus the wall-clock time from
 *  `tasks.due_time`, or DUE_TIME_FALLBACK when the task only names a day.
 *  Null when the task has no due date at all — there is no moment to plan a
 *  meeting from then.
 *
 *  The date part is read straight out of the ISO string instead of through
 *  Date, because due_date is a calendar day pinned to UTC midnight: parsing it
 *  locally would shift the day back for negative UTC offsets. */
export const DUE_TIME_FALLBACK = "09:00";

export function dueMomentValue(task: {
	due_date?: string | null;
	due_time?: string | null;
}): string | null {
	const parts = /^(\d{4})-(\d{2})-(\d{2})/.exec(task.due_date ?? "");
	if (!parts) return null;
	const time =
		task.due_time && /^([01]\d|2[0-3]):[0-5]\d$/.test(task.due_time)
			? task.due_time
			: DUE_TIME_FALLBACK;
	return `${parts[1]}-${parts[2]}-${parts[3]}T${time}`;
}

/** A `datetime-local` value for the same moment a meeting scheduled now would
 *  get: one hour from now, in the browser's own timezone. */
export function defaultScheduledValue(): string {
	const date = new Date(Date.now() + 60 * 60 * 1000);
	const offset = date.getTimezoneOffset() * 60_000;
	return new Date(date.getTime() - offset).toISOString().slice(0, 16);
}

/** A `datetime-local` value for a stored instant, in the browser's timezone. */
export function scheduledLocalValue(iso: string): string {
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) return "";
	const offset = date.getTimezoneOffset() * 60_000;
	return new Date(date.getTime() - offset).toISOString().slice(0, 16);
}
