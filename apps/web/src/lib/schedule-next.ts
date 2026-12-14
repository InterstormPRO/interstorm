// Client-side mirror of the Go CronSchedule (services/api/internal/domain/
// automation/schedule.go). The builder previews "next fires" and validates as
// the user types, which cannot wait for a round-trip; the server stays the
// authority and re-validates on save. Both sides are covered by the same
// table of cases (see schedule-next.test.ts and schedule_test.go) — change one,
// change the other.

/** Which days, which daily window, and how often inside it. Mirrors the
 * JSON shape of the Go type, so it can be sent as-is. */
export interface CronSchedule {
	/** ISO-8601 weekdays: 1 = Monday … 7 = Sunday. */
	days: number[];
	/** "HH:MM" in `timezone`. */
	time_from: string;
	time_to: string;
	interval_minutes: number;
	/** IANA location name; empty means UTC (the legacy-cron convention). */
	timezone: string;
}

export const SCHEDULE_MIN_INTERVAL_MINUTES = 5;
export const SCHEDULE_MAX_INTERVAL_MINUTES = 24 * 60;
/** Offered as one-click choices; any other value above the minimum is allowed
 * through "Custom". 45 is the one a cron expression cannot express. */
export const SCHEDULE_INTERVAL_PRESETS = [5, 10, 15, 20, 30, 45, 60] as const;

export const SCHEDULE_ALL_DAYS = [1, 2, 3, 4, 5, 6, 7] as const;
export const SCHEDULE_WEEKDAYS = [1, 2, 3, 4, 5] as const;
export const SCHEDULE_WEEKEND = [6, 7] as const;

export type ScheduleErrorCode =
	| "scheduleNoDays"
	| "scheduleDayRange"
	| "scheduleDuplicateDay"
	| "scheduleBadTime"
	| "scheduleWindowOrder"
	| "scheduleIntervalTooSmall"
	| "scheduleIntervalTooLarge"
	| "scheduleIntervalBeyondWindow"
	| "scheduleUnknownTimezone";

export type ScheduleValidationError =
	| { code: "scheduleNoDays" }
	| { code: "scheduleDayRange"; day: number }
	| { code: "scheduleDuplicateDay"; day: number }
	| { code: "scheduleBadTime"; time: string }
	| { code: "scheduleWindowOrder" }
	| { code: "scheduleIntervalTooSmall"; min: number }
	| { code: "scheduleIntervalTooLarge" }
	| { code: "scheduleIntervalBeyondWindow" }
	| { code: "scheduleUnknownTimezone"; timezone: string };

/** Defaults a node picks up when it is created, or when a legacy cron node is
 * converted to the builder: the working day, every hour. */
export function defaultSchedule(timezone: string): CronSchedule {
	return {
		days: [...SCHEDULE_WEEKDAYS],
		time_from: "09:00",
		time_to: "18:00",
		interval_minutes: 60,
		timezone,
	};
}

/** The viewer's own timezone — what a new node's timezone selector starts on. */
export function browserTimezone(): string {
	try {
		return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
	} catch {
		return "UTC";
	}
}

/** IANA zones for the selector, with the browser's own zone and UTC always
 * present (older engines expose neither the full list nor `supportedValuesOf`). */
export function listTimezones(): string[] {
	const zones = new Set<string>(["UTC", browserTimezone()]);
	try {
		const supported = (
			Intl as unknown as { supportedValuesOf?: (key: string) => string[] }
		).supportedValuesOf?.("timeZone");
		for (const zone of supported ?? []) zones.add(zone);
	} catch {
		// Older engines: the two defaults above are enough to keep the
		// selector usable.
	}
	return [...zones].sort();
}

/** True when `timezone` is an empty string (UTC) or a zone this runtime knows. */
export function isKnownTimezone(timezone: string): boolean {
	if (!timezone) return true;
	try {
		new Intl.DateTimeFormat("en-US", { timeZone: timezone });
		return true;
	} catch {
		return false;
	}
}

/** "HH:MM" → minutes since midnight, or null for anything else. The length
 * check rejects "9:00" the same way the Go parser does. */
export function parseClockMinutes(value: string): number | null {
	if (value.length !== 5 || value[2] !== ":") return null;
	const hours = Number(value.slice(0, 2));
	const minutes = Number(value.slice(3));
	if (!Number.isInteger(hours) || !Number.isInteger(minutes)) return null;
	if (hours < 0 || hours > 23 || minutes < 0 || minutes > 59) return null;
	return hours * 60 + minutes;
}

export function minutesToClock(total: number): string {
	const hours = Math.floor(total / 60);
	const minutes = total % 60;
	return `${String(hours).padStart(2, "0")}:${String(minutes).padStart(2, "0")}`;
}

/** Server-side validation mirrored, so an invalid schedule never reaches the
 * API and the user sees the reason next to the field they are editing. */
export function validateSchedule(
	schedule: CronSchedule,
): ScheduleValidationError | null {
	if (schedule.days.length === 0) return { code: "scheduleNoDays" };
	const seen = new Set<number>();
	for (const day of schedule.days) {
		if (!Number.isInteger(day) || day < 1 || day > 7) {
			return { code: "scheduleDayRange", day };
		}
		if (seen.has(day)) return { code: "scheduleDuplicateDay", day };
		seen.add(day);
	}
	const from = parseClockMinutes(schedule.time_from);
	if (from === null) {
		return { code: "scheduleBadTime", time: schedule.time_from };
	}
	const to = parseClockMinutes(schedule.time_to);
	if (to === null) return { code: "scheduleBadTime", time: schedule.time_to };
	if (to <= from) return { code: "scheduleWindowOrder" };
	if (schedule.interval_minutes < SCHEDULE_MIN_INTERVAL_MINUTES) {
		return {
			code: "scheduleIntervalTooSmall",
			min: SCHEDULE_MIN_INTERVAL_MINUTES,
		};
	}
	if (schedule.interval_minutes > SCHEDULE_MAX_INTERVAL_MINUTES) {
		return { code: "scheduleIntervalTooLarge" };
	}
	if (schedule.interval_minutes > to - from) {
		return { code: "scheduleIntervalBeyondWindow" };
	}
	if (!isKnownTimezone(schedule.timezone)) {
		return { code: "scheduleUnknownTimezone", timezone: schedule.timezone };
	}
	return null;
}

/** How many fires one full day produces — shown as "≈N times a day". */
export function occurrencesPerDay(schedule: CronSchedule): number {
	const from = parseClockMinutes(schedule.time_from);
	const to = parseClockMinutes(schedule.time_to);
	if (from === null || to === null) return 0;
	if (schedule.interval_minutes < SCHEDULE_MIN_INTERVAL_MINUTES) return 0;
	if (to <= from) return 0;
	return Math.floor((to - from) / schedule.interval_minutes) + 1;
}

interface LocalParts {
	year: number;
	month: number;
	day: number;
	hour: number;
	minute: number;
}

function localPartsIn(timezone: string, instant: Date): LocalParts {
	if (!timezone || timezone === "UTC") {
		return {
			year: instant.getUTCFullYear(),
			month: instant.getUTCMonth() + 1,
			day: instant.getUTCDate(),
			hour: instant.getUTCHours(),
			minute: instant.getUTCMinutes(),
		};
	}
	const parts = new Intl.DateTimeFormat("en-US", {
		timeZone: timezone,
		hourCycle: "h23",
		year: "numeric",
		month: "2-digit",
		day: "2-digit",
		hour: "2-digit",
		minute: "2-digit",
	}).formatToParts(instant);
	const read = (type: string) =>
		Number(parts.find((part) => part.type === type)?.value ?? "0");
	return {
		year: read("year"),
		month: read("month"),
		day: read("day"),
		hour: read("hour"),
		minute: read("minute"),
	};
}

/** Offset of `timezone` from UTC at `instant`, in minutes east of UTC. */
function timezoneOffsetMinutes(timezone: string, instant: Date): number {
	if (!timezone || timezone === "UTC") return 0;
	const parts = localPartsIn(timezone, instant);
	const asUtc = Date.UTC(
		parts.year,
		parts.month - 1,
		parts.day,
		parts.hour,
		parts.minute,
		instant.getUTCSeconds(),
	);
	return Math.round((asUtc - instant.getTime()) / 60_000);
}

/** The instant whose wall clock in `timezone` is the given local time. Two
 * passes resolve a DST edge: the first offset guess can be the other side of
 * the transition. */
function zonedWallTimeToInstant(
	timezone: string,
	year: number,
	month: number,
	day: number,
	hour: number,
	minute: number,
): Date {
	const naive = Date.UTC(year, month - 1, day, hour, minute);
	const firstOffset = timezoneOffsetMinutes(timezone, new Date(naive));
	let candidate = new Date(naive - firstOffset * 60_000);
	const secondOffset = timezoneOffsetMinutes(timezone, candidate);
	if (secondOffset !== firstOffset) {
		candidate = new Date(naive - secondOffset * 60_000);
	}
	return candidate;
}

/** First fire strictly after `after`, or null when the schedule can never
 * fire (misconfigured) — same contract as the Go implementation. */
export function nextFire(schedule: CronSchedule, after: Date): Date | null {
	const from = parseClockMinutes(schedule.time_from);
	const to = parseClockMinutes(schedule.time_to);
	if (from === null || to === null || to <= from) return null;
	if (schedule.interval_minutes < SCHEDULE_MIN_INTERVAL_MINUTES) return null;
	const days = new Set(schedule.days.filter((day) => day >= 1 && day <= 7));
	if (days.size === 0) return null;

	const timezone = schedule.timezone;
	const start = localPartsIn(timezone, after);
	for (let offset = 0; offset <= 8; offset++) {
		// Calendar arithmetic on the local date, so "Monday 09:00" is Monday
		// where the schedule lives, not where the viewer happens to be.
		const calendar = new Date(
			Date.UTC(start.year, start.month - 1, start.day + offset),
		);
		const isoWeekday = calendar.getUTCDay() === 0 ? 7 : calendar.getUTCDay();
		if (!days.has(isoWeekday)) continue;
		for (let minute = from; minute <= to; minute += schedule.interval_minutes) {
			const candidate = zonedWallTimeToInstant(
				timezone,
				calendar.getUTCFullYear(),
				calendar.getUTCMonth() + 1,
				calendar.getUTCDate(),
				Math.floor(minute / 60),
				minute % 60,
			);
			if (candidate.getTime() > after.getTime()) return candidate;
		}
	}
	return null;
}

/** The next `count` fires, for the "Далее: …" preview line. */
export function nextFires(
	schedule: CronSchedule,
	after: Date,
	count: number,
): Date[] {
	const fires: Date[] = [];
	let cursor = after;
	for (let i = 0; i < count; i++) {
		const next = nextFire(schedule, cursor);
		if (next === null) break;
		fires.push(next);
		cursor = next;
	}
	return fires;
}

/** "HH:MM" in the schedule's own timezone — the preview must not shift times
 * into the viewer's zone the way a plain toLocaleTimeString would. */
export function formatFireTime(schedule: CronSchedule, instant: Date): string {
	const parts = localPartsIn(schedule.timezone, instant);
	return minutesToClock(parts.hour * 60 + parts.minute);
}

/** Weekday index (1 = Monday … 7 = Sunday) of a fire in the schedule's zone,
 * used to label the preview with a day when it is not today. */
export function fireWeekday(schedule: CronSchedule, instant: Date): number {
	const parts = localPartsIn(schedule.timezone, instant);
	const calendar = new Date(Date.UTC(parts.year, parts.month - 1, parts.day));
	const weekday = calendar.getUTCDay();
	return weekday === 0 ? 7 : weekday;
}

export function sameDays(days: number[], preset: readonly number[]): boolean {
	if (days.length !== preset.length) return false;
	const sorted = [...days].sort((a, b) => a - b);
	return preset.every((day, index) => sorted[index] === day);
}
