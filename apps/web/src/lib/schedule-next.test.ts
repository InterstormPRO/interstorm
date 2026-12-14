import { describe, expect, it } from "vitest";
import {
	type CronSchedule,
	fireWeekday,
	formatFireTime,
	nextFire,
	nextFires,
	occurrencesPerDay,
	parseClockMinutes,
	SCHEDULE_ALL_DAYS,
	SCHEDULE_WEEKDAYS,
	SCHEDULE_WEEKEND,
	sameDays,
	validateSchedule,
} from "./schedule-next";

// Mirrors services/api/internal/domain/automation/schedule_test.go case for
// case: the builder preview and the scheduler must agree, or the UI promises
// fires the engine never makes.

const weekdays: CronSchedule = {
	days: [...SCHEDULE_WEEKDAYS],
	time_from: "09:00",
	time_to: "19:00",
	interval_minutes: 45,
	timezone: "UTC",
};

function iso(date: Date | null): string {
	return date === null ? "none" : date.toISOString().replace(/\.\d{3}Z$/, "Z");
}

describe("validateSchedule", () => {
	it("accepts weekdays 09:00–19:00 every 45 minutes", () => {
		expect(validateSchedule(weekdays)).toBeNull();
	});

	it("accepts an empty timezone as UTC", () => {
		expect(validateSchedule({ ...weekdays, timezone: "" })).toBeNull();
	});

	it.each([
		["no days", { ...weekdays, days: [] }, "scheduleNoDays"],
		["day below range", { ...weekdays, days: [0] }, "scheduleDayRange"],
		["day above range", { ...weekdays, days: [8] }, "scheduleDayRange"],
		["duplicate day", { ...weekdays, days: [1, 1] }, "scheduleDuplicateDay"],
		["unpadded clock", { ...weekdays, time_from: "9:00" }, "scheduleBadTime"],
		["empty time_to", { ...weekdays, time_to: "" }, "scheduleBadTime"],
		[
			"window reversed",
			{ ...weekdays, time_from: "19:00", time_to: "09:00" },
			"scheduleWindowOrder",
		],
		[
			"window empty",
			{ ...weekdays, time_from: "09:00", time_to: "09:00" },
			"scheduleWindowOrder",
		],
		[
			"interval too small",
			{ ...weekdays, interval_minutes: 4 },
			"scheduleIntervalTooSmall",
		],
		[
			"interval beyond window",
			{ ...weekdays, time_from: "09:00", time_to: "09:30" },
			"scheduleIntervalBeyondWindow",
		],
		[
			"unknown timezone",
			{ ...weekdays, timezone: "Mars/Olympus" },
			"scheduleUnknownTimezone",
		],
	])("rejects %s", (_name, schedule, code) => {
		expect(validateSchedule(schedule as CronSchedule)?.code).toBe(code);
	});
});

describe("parseClockMinutes", () => {
	it("parses padded times only", () => {
		expect(parseClockMinutes("09:45")).toBe(585);
		expect(parseClockMinutes("00:00")).toBe(0);
		expect(parseClockMinutes("9:45")).toBeNull();
		expect(parseClockMinutes("24:00")).toBeNull();
		expect(parseClockMinutes("09:60")).toBeNull();
	});
});

describe("occurrencesPerDay", () => {
	it("counts an anchored step from time_from", () => {
		// 09:00 … 18:45 = 14 fires; 18:45 + 45m is past 19:00.
		expect(occurrencesPerDay(weekdays)).toBe(14);
		expect(
			occurrencesPerDay({
				...weekdays,
				time_from: "09:00",
				time_to: "10:00",
				interval_minutes: 60,
			}),
		).toBe(2);
		expect(occurrencesPerDay({ ...weekdays, days: [] })).toBe(14);
	});
});

describe("nextFire", () => {
	it.each([
		["before the window", "2026-11-30T08:00:00Z", "2026-11-30T09:00:00Z"],
		["exactly on a fire", "2026-11-30T09:00:00Z", "2026-11-30T09:45:00Z"],
		["mid window", "2026-11-30T10:00:00Z", "2026-11-30T10:30:00Z"],
		["last fire of the day", "2026-11-30T18:45:00Z", "2026-12-01T09:00:00Z"],
		["after the window", "2026-11-30T19:30:00Z", "2026-12-01T09:00:00Z"],
		[
			"friday evening skips the weekend",
			"2026-12-04T19:30:00Z",
			"2026-12-07T09:00:00Z",
		],
		[
			"saturday skips to monday",
			"2026-12-05T12:00:00Z",
			"2026-12-07T09:00:00Z",
		],
		["sunday skips to monday", "2026-12-06T23:59:00Z", "2026-12-07T09:00:00Z"],
	])("%s", (_name, after, expected) => {
		expect(iso(nextFire(weekdays, new Date(after)))).toBe(expected);
	});

	it("walks a whole day on the schedule's own grid", () => {
		const expected = [
			"09:00",
			"09:45",
			"10:30",
			"11:15",
			"12:00",
			"12:45",
			"13:30",
			"14:15",
			"15:00",
			"15:45",
			"16:30",
			"17:15",
			"18:00",
			"18:45",
		];
		const monday: CronSchedule = { ...weekdays, days: [1] };
		const fires = nextFires(
			monday,
			new Date("2026-11-30T00:00:00Z"),
			expected.length,
		);
		expect(fires.map((fire) => formatFireTime(monday, fire))).toEqual(expected);
		// The fire after the last one of the day belongs to the following Monday.
		const next = nextFire(monday, fires[fires.length - 1]);
		expect(iso(next)).toBe("2026-12-07T09:00:00Z");
	});

	it("reads the window in the schedule's timezone", () => {
		const moscow: CronSchedule = {
			days: [...SCHEDULE_ALL_DAYS],
			time_from: "09:00",
			time_to: "10:00",
			interval_minutes: 60,
			timezone: "Europe/Moscow",
		};
		// 05:30 UTC is 08:30 MSK — before the window; 09:00 MSK is 06:00 UTC.
		expect(iso(nextFire(moscow, new Date("2026-11-30T05:30:00Z")))).toBe(
			"2026-11-30T06:00:00Z",
		);
		// 20:00 UTC on Sunday is 23:00 MSK Sunday, so the next fire is Monday.
		expect(iso(nextFire(moscow, new Date("2026-11-29T20:00:00Z")))).toBe(
			"2026-11-30T06:00:00Z",
		);
		expect(fireWeekday(moscow, new Date("2026-11-30T06:00:00Z"))).toBe(1);
	});

	it("never stalls or repeats across a DST transition", () => {
		const newYork: CronSchedule = {
			days: [...SCHEDULE_ALL_DAYS],
			time_from: "01:00",
			time_to: "05:00",
			interval_minutes: 60,
			timezone: "America/New_York",
		};
		for (const start of ["2027-03-13T00:00:00Z", "2027-11-06T00:00:00Z"]) {
			let previous = new Date(start);
			let cursor = previous;
			for (let i = 0; i < 40; i++) {
				const next = nextFire(newYork, cursor);
				expect(next).not.toBeNull();
				expect(next?.getTime() ?? 0).toBeGreaterThan(previous.getTime());
				previous = next as Date;
				cursor = next as Date;
			}
		}
	});

	it("returns null for a schedule that can never fire", () => {
		expect(nextFire({ ...weekdays, days: [] }, new Date())).toBeNull();
		expect(
			nextFire(
				{ ...weekdays, time_from: "09:00", time_to: "09:00" },
				new Date(),
			),
		).toBeNull();
	});
});

describe("sameDays", () => {
	it("detects presets regardless of order", () => {
		expect(sameDays([5, 1, 3, 2, 4], SCHEDULE_WEEKDAYS)).toBe(true);
		expect(sameDays([7, 6], SCHEDULE_WEEKEND)).toBe(true);
		expect(sameDays([1, 3], SCHEDULE_WEEKDAYS)).toBe(false);
		expect(sameDays([1, 2, 3, 4, 5, 6, 7], SCHEDULE_ALL_DAYS)).toBe(true);
	});
});

describe("formatFireTime", () => {
	it("renders in the schedule's zone, not the viewer's", () => {
		const tokyo: CronSchedule = { ...weekdays, timezone: "Asia/Tokyo" };
		expect(formatFireTime(tokyo, new Date("2026-11-30T00:00:00Z"))).toBe(
			"09:00",
		);
	});
});
