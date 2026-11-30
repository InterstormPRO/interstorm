import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import {
	type CronSchedule,
	fireWeekday,
	formatFireTime,
	listTimezones,
	nextFires,
	occurrencesPerDay,
	SCHEDULE_ALL_DAYS,
	SCHEDULE_INTERVAL_PRESETS,
	SCHEDULE_WEEKDAYS,
	SCHEDULE_WEEKEND,
	type ScheduleValidationError,
	sameDays,
	validateSchedule,
} from "@/lib/schedule-next";

/** ISO weekday → the i18n key of its short label, in ISO order. */
const DAY_LABELS = [
	{ day: 1, key: "mon" },
	{ day: 2, key: "tue" },
	{ day: 3, key: "wed" },
	{ day: 4, key: "thu" },
	{ day: 5, key: "fri" },
	{ day: 6, key: "sat" },
	{ day: 7, key: "sun" },
] as const;

/** The count of daily fires is the one string that needs plural forms; the
 *  rest read the same for any number. */
type Translate = (key: string, options?: Record<string, unknown>) => string;

const DAY_PRESETS = {
	everyDay: SCHEDULE_ALL_DAYS,
	weekdays: SCHEDULE_WEEKDAYS,
	weekends: SCHEDULE_WEEKEND,
} as const;

function presetDaysLabel(t: Translate, days: number[]): string {
	if (sameDays(days, DAY_PRESETS.everyDay)) {
		return t("automation.nodeConfig.schedule.presetEveryDay");
	}
	if (sameDays(days, DAY_PRESETS.weekdays)) {
		return t("automation.nodeConfig.schedule.presetWeekdays");
	}
	if (sameDays(days, DAY_PRESETS.weekends)) {
		return t("automation.nodeConfig.schedule.presetWeekends");
	}
	return DAY_LABELS.filter((entry) => days.includes(entry.day))
		.map((entry) => t(`automation.nodeConfig.schedule.dayShort.${entry.key}`))
		.join(", ");
}

/** "По будням, 09:00–19:00, каждые 45 мин" — the compact form used on the
 *  graph node itself. */
export function scheduleShortSummary(
	t: Translate,
	schedule: CronSchedule,
): string {
	return t("automation.nodeConfig.schedule.summaryShort", {
		days: presetDaysLabel(t, schedule.days),
		from: schedule.time_from,
		to: schedule.time_to,
		interval: schedule.interval_minutes,
	});
}

/** The same plus "— ≈14 раз в день", for the config panel. */
export function scheduleSummary(t: Translate, schedule: CronSchedule): string {
	return t("automation.nodeConfig.schedule.summary", {
		count: occurrencesPerDay(schedule),
		days: presetDaysLabel(t, schedule.days),
		from: schedule.time_from,
		to: schedule.time_to,
		interval: schedule.interval_minutes,
	});
}

/** "Далее: пн 09:00, пн 09:45, пн 10:30" — the fires the scheduler will
 *  actually make, in the schedule's own timezone. */
export function schedulePreview(
	t: Translate,
	schedule: CronSchedule,
	count = 3,
): string {
	const fires = nextFires(schedule, new Date(), count);
	if (fires.length === 0) return "";
	const times = fires
		.map((fire) => {
			const day = t(
				`automation.nodeConfig.schedule.dayShort.${
					DAY_LABELS[fireWeekday(schedule, fire) - 1].key
				}`,
			);
			return `${day} ${formatFireTime(schedule, fire)}`;
		})
		.join(", ");
	return t("automation.nodeConfig.schedule.nextFires", { times });
}

/** The builder's error message, or null when the schedule is valid. */
export function scheduleErrorMessage(
	t: Translate,
	error: ScheduleValidationError | null,
): string | null {
	if (!error) return null;
	switch (error.code) {
		case "scheduleNoDays":
			return t("automation.nodeConfig.schedule.error.noDays");
		case "scheduleBadTime":
			return t("automation.nodeConfig.schedule.error.badTime");
		case "scheduleWindowOrder":
			return t("automation.nodeConfig.schedule.error.windowOrder");
		case "scheduleIntervalTooSmall":
			return t("automation.nodeConfig.schedule.error.intervalTooSmall", {
				min: error.min,
			});
		case "scheduleIntervalTooLarge":
		case "scheduleIntervalBeyondWindow":
			return t("automation.nodeConfig.schedule.error.intervalBeyondWindow");
		case "scheduleUnknownTimezone":
			return t("automation.nodeConfig.schedule.error.unknownTimezone");
		default:
			// Day range/duplicate cannot be produced by the chips, but a config
			// saved by hand could still carry them.
			return t("automation.nodeConfig.schedule.error.invalid");
	}
}

/** The schedule form: day chips with presets, a time window, a step, and the
 *  timezone the window is read in. Deliberately no free-text cron here. */
export function ScheduleBuilder({
	value,
	onChange,
	disabled,
}: {
	value: CronSchedule;
	onChange: (next: CronSchedule) => void;
	disabled?: boolean;
}) {
	const { t } = useTranslation("projects");
	const timezoneListId = useId();
	// The i18n `t` is strongly typed over the whole locale namespace; the
	// summary helpers take the plain (key, options) shape.
	const translate = t as unknown as Translate;

	const preset = sameDays(value.days, DAY_PRESETS.everyDay)
		? "everyDay"
		: sameDays(value.days, DAY_PRESETS.weekdays)
			? "weekdays"
			: sameDays(value.days, DAY_PRESETS.weekends)
				? "weekends"
				: "custom";

	const intervalPreset = (
		SCHEDULE_INTERVAL_PRESETS as readonly number[]
	).includes(value.interval_minutes)
		? String(value.interval_minutes)
		: "custom";

	const toggleDay = (day: number) => {
		const days = value.days.includes(day)
			? value.days.filter((existing) => existing !== day)
			: [...value.days, day].sort((a, b) => a - b);
		onChange({ ...value, days });
	};

	const error = scheduleErrorMessage(translate, validateSchedule(value));

	return (
		<div className="space-y-3">
			<div className="space-y-1.5">
				<Label>{t("automation.nodeConfig.schedule.daysLabel")}</Label>
				<Select
					value={preset}
					onValueChange={(next) => {
						if (next === "custom" || !next) return;
						onChange({
							...value,
							days: [...DAY_PRESETS[next as keyof typeof DAY_PRESETS]],
						});
					}}
					disabled={disabled}
				>
					<SelectTrigger className="w-full">
						<SelectValue>
							{preset === "everyDay" &&
								t("automation.nodeConfig.schedule.presetEveryDay")}
							{preset === "weekdays" &&
								t("automation.nodeConfig.schedule.presetWeekdays")}
							{preset === "weekends" &&
								t("automation.nodeConfig.schedule.presetWeekends")}
							{preset === "custom" &&
								t("automation.nodeConfig.schedule.presetCustom")}
						</SelectValue>
					</SelectTrigger>
					<SelectContent>
						<SelectItem value="everyDay">
							{t("automation.nodeConfig.schedule.presetEveryDay")}
						</SelectItem>
						<SelectItem value="weekdays">
							{t("automation.nodeConfig.schedule.presetWeekdays")}
						</SelectItem>
						<SelectItem value="weekends">
							{t("automation.nodeConfig.schedule.presetWeekends")}
						</SelectItem>
						<SelectItem value="custom">
							{t("automation.nodeConfig.schedule.presetCustom")}
						</SelectItem>
					</SelectContent>
				</Select>
				<div className="flex flex-wrap gap-1 pt-1">
					{DAY_LABELS.map((entry) => {
						const selected = value.days.includes(entry.day);
						return (
							<Button
								key={entry.day}
								type="button"
								size="sm"
								variant={selected ? "default" : "outline"}
								className="h-7 min-w-9 px-2 text-xs"
								aria-pressed={selected}
								disabled={disabled}
								onClick={() => toggleDay(entry.day)}
							>
								{t(`automation.nodeConfig.schedule.dayShort.${entry.key}`)}
							</Button>
						);
					})}
				</div>
			</div>

			<div className="space-y-1.5">
				<Label>{t("automation.nodeConfig.schedule.windowLabel")}</Label>
				<div className="flex items-end gap-2">
					<div className="flex-1 space-y-1">
						<span className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.schedule.fromLabel")}
						</span>
						<Input
							type="time"
							value={value.time_from}
							disabled={disabled}
							onChange={(event) =>
								onChange({ ...value, time_from: event.target.value })
							}
						/>
					</div>
					<div className="flex-1 space-y-1">
						<span className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.schedule.toLabel")}
						</span>
						<Input
							type="time"
							value={value.time_to}
							disabled={disabled}
							onChange={(event) =>
								onChange({ ...value, time_to: event.target.value })
							}
						/>
					</div>
				</div>
			</div>

			<div className="space-y-1.5">
				<Label>{t("automation.nodeConfig.schedule.intervalLabel")}</Label>
				<Select
					value={intervalPreset}
					onValueChange={(next) => {
						if (!next || next === "custom") return;
						onChange({ ...value, interval_minutes: Number(next) });
					}}
					disabled={disabled}
				>
					<SelectTrigger className="w-full">
						<SelectValue>
							{intervalPreset === "custom"
								? t("automation.nodeConfig.schedule.intervalCustom")
								: t("automation.nodeConfig.schedule.intervalEvery", {
										minutes: value.interval_minutes,
									})}
						</SelectValue>
					</SelectTrigger>
					<SelectContent>
						{SCHEDULE_INTERVAL_PRESETS.map((minutes) => (
							<SelectItem key={minutes} value={String(minutes)}>
								{t("automation.nodeConfig.schedule.intervalEvery", { minutes })}
							</SelectItem>
						))}
						<SelectItem value="custom">
							{t("automation.nodeConfig.schedule.intervalCustom")}
						</SelectItem>
					</SelectContent>
				</Select>
				{intervalPreset === "custom" && (
					<Input
						type="number"
						min={1}
						value={value.interval_minutes}
						disabled={disabled}
						onChange={(event) =>
							onChange({
								...value,
								interval_minutes: Number(event.target.value) || 0,
							})
						}
					/>
				)}
			</div>

			<div className="space-y-1.5">
				<Label htmlFor={timezoneListId}>
					{t("automation.nodeConfig.schedule.timezoneLabel")}
				</Label>
				<Input
					id={timezoneListId}
					list={`${timezoneListId}-zones`}
					value={value.timezone}
					placeholder="Europe/Moscow"
					disabled={disabled}
					onChange={(event) =>
						onChange({ ...value, timezone: event.target.value })
					}
				/>
				<datalist id={`${timezoneListId}-zones`}>
					{listTimezones().map((zone) => (
						<option key={zone} value={zone} />
					))}
				</datalist>
			</div>

			{error ? (
				<p className="text-xs text-destructive">{error}</p>
			) : (
				<>
					<p className="text-xs text-muted-foreground">
						{scheduleSummary(translate, value)}
					</p>
					<p className="text-xs text-muted-foreground">
						{schedulePreview(translate, value)}
					</p>
				</>
			)}
		</div>
	);
}
