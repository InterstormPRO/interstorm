import { CalendarDays, Clock, Minus, Trash2 } from "lucide-react";
import { useState } from "react";
import type { DateRange } from "react-day-picker";
import { useTranslation } from "react-i18next";
import { Calendar } from "@/components/ui/calendar";
import { Input } from "@/components/ui/input";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import { displayDate, toDateObject, toISODate } from "./helpers";

export function SingleDateEditor({
	value,
	placeholder,
	onChange,
}: {
	value?: string | null;
	placeholder?: string;
	onChange?: (v: string | null) => void;
}) {
	const { t } = useTranslation("projects");
	const resolvedPlaceholder =
		placeholder ?? t("taskDetail.propertyField.dateEditor.datePlaceholder");
	return (
		<Popover>
			<PopoverTrigger
				type="button"
				className="inline-flex items-center gap-1.5 rounded-lg border border-border/25 bg-muted/25 px-2.5 py-1.5 text-xs text-muted-foreground hover:border-border/50 hover:bg-muted/40 transition-all duration-150 font-medium"
			>
				<CalendarDays className="size-3 shrink-0 opacity-70" />
				<span>{displayDate(value) ?? resolvedPlaceholder}</span>
			</PopoverTrigger>
			<PopoverContent
				className="w-auto p-2 rounded-xl border border-border/40 shadow-lg"
				align="start"
			>
				<Calendar
					mode="single"
					selected={toDateObject(value)}
					onSelect={(d) => onChange?.(d ? toISODate(d) : null)}
					initialFocus
				/>
				{value && (
					<div className="border-t border-border/30 pt-1.5 px-1 pb-0.5">
						<button
							type="button"
							className="flex items-center gap-1.5 text-xs text-muted-foreground/60 hover:text-destructive transition-colors duration-150"
							onClick={() => onChange?.(null)}
						>
							<Trash2 className="size-3" />
							{t("taskDetail.propertyField.dateEditor.clearDate")}
						</button>
					</div>
				)}
			</PopoverContent>
		</Popover>
	);
}

export type DateRangeValue = {
	startDate: string | null;
	dueDate: string | null;
	/** "HH:MM" time of day on the due date, or null for a whole-day deadline. */
	dueTime: string | null;
};

/** Start and due date edited together in one range calendar: click the first
 * day, then the last (the same day twice gives a one-day span). The change is
 * saved when the second day is clicked, or when the picker closes after only a
 * start was picked.
 *
 * The due time is a separate "HH:MM" field under the calendar — it belongs to
 * the due date (the server refuses one without the other), so clearing the
 * dates clears it too, and a meeting scheduled from this task starts at that
 * moment. */
export function DateRangeEditor({
	startDate,
	dueDate,
	dueTime,
	canEdit,
	onChange,
}: {
	startDate?: string | null;
	dueDate?: string | null;
	dueTime?: string | null;
	canEdit: boolean;
	onChange?: (range: DateRangeValue) => void;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const [draft, setDraft] = useState<DateRange | undefined>(undefined);
	// First day clicked while a range is being picked; null between picks.
	const [anchor, setAnchor] = useState<Date | null>(null);

	const startLabel =
		displayDate(startDate) ??
		t("taskDetail.propertyField.dateEditor.startDate");
	const dueLabel =
		displayDate(dueDate) ?? t("taskDetail.propertyField.dateEditor.dueDate");
	const triggerClass =
		"inline-flex items-center gap-1.5 rounded-lg border border-border/25 bg-muted/25 px-2.5 py-1.5 text-xs text-muted-foreground font-medium";

	if (!canEdit) {
		return (
			<span className={triggerClass}>
				<CalendarDays className="size-3 shrink-0 opacity-70" />
				{startLabel}
				<Minus className="size-3 text-border/40 shrink-0" />
				{dueLabel}
				{dueTime && <span className="tabular-nums">{dueTime}</span>}
			</span>
		);
	}

	const commit = (range: DateRange | undefined) => {
		const nextDate = range?.to ? toISODate(range.to) : null;
		const next: DateRangeValue = {
			startDate: range?.from ? toISODate(range.from) : null,
			dueDate: nextDate,
			// The date carries the time: no date means no time, and an
			// unchanged date keeps the time already stored.
			dueTime: nextDate ? (dueTime ?? null) : null,
		};
		if (
			next.startDate !== (startDate ?? null) ||
			next.dueDate !== (dueDate ?? null) ||
			next.dueTime !== (dueTime ?? null)
		) {
			onChange?.(next);
		}
	};

	// `<input type="time">` hands back "HH:MM" ("HH:MM:SS" when it carries
	// seconds), while tasks.due_time is strictly "HH:MM".
	const commitDueTime = (value: string) => {
		const nextTime = value.slice(0, 5) || null;
		if ((dueDate ?? null) === null || nextTime === (dueTime ?? null)) return;
		onChange?.({
			startDate: startDate ?? null,
			dueDate: dueDate ?? null,
			dueTime: nextTime,
		});
	};

	const handleOpenChange = (next: boolean) => {
		if (next) {
			setDraft({ from: toDateObject(startDate), to: toDateObject(dueDate) });
			setAnchor(null);
		} else if (anchor) {
			// Closed after picking only a start: keep that start, and keep the
			// existing due date unless it would now fall before the new start.
			const due = toDateObject(dueDate);
			commit({ from: anchor, to: due && due >= anchor ? due : undefined });
		}
		setOpen(next);
	};

	return (
		<Popover open={open} onOpenChange={handleOpenChange}>
			<PopoverTrigger
				type="button"
				className={`${triggerClass} hover:border-border/50 hover:bg-muted/40 transition-all duration-150`}
			>
				<CalendarDays className="size-3 shrink-0 opacity-70" />
				<span>{startLabel}</span>
				<Minus className="size-3 text-border/40 shrink-0" />
				<span>{dueLabel}</span>
				{dueTime && <span className="tabular-nums">{dueTime}</span>}
			</PopoverTrigger>
			<PopoverContent
				className="w-auto p-2 rounded-xl border border-border/40 shadow-lg"
				align="start"
			>
				<Calendar
					mode="range"
					numberOfMonths={2}
					defaultMonth={toDateObject(startDate) ?? toDateObject(dueDate)}
					selected={draft}
					// DayPicker treats a first click as a finished one-day range, so
					// the two clicks are handled here: start, then end.
					onSelect={() => {}}
					onDayClick={(day) => {
						if (!anchor) {
							setAnchor(day);
							setDraft({ from: day, to: undefined });
							return;
						}
						const [from, to] = day < anchor ? [day, anchor] : [anchor, day];
						commit({ from, to });
						setAnchor(null);
						setDraft(undefined);
						setOpen(false);
					}}
				/>
				<div className="mt-1 flex items-center gap-2 border-t border-border/30 px-1 pt-2">
					<Clock className="size-3 shrink-0 text-muted-foreground/70" />
					<label
						htmlFor="task-due-time"
						className="text-xs text-muted-foreground"
					>
						{t("taskDetail.propertyField.dateEditor.dueTime")}
					</label>
					<Input
						id="task-due-time"
						type="time"
						disabled={!dueDate}
						value={dueTime ?? ""}
						onChange={(event) => commitDueTime(event.target.value)}
						className="h-7 w-28 text-xs tabular-nums"
					/>
					{dueTime && (
						<button
							type="button"
							className="ml-auto flex items-center gap-1 text-xs text-muted-foreground/60 transition-colors duration-150 hover:text-destructive"
							onClick={() => commitDueTime("")}
						>
							<Trash2 className="size-3" />
							{t("taskDetail.propertyField.dateEditor.clearTime")}
						</button>
					)}
				</div>
				{(startDate || dueDate) && (
					<div className="border-t border-border/30 pt-1.5 px-1 pb-0.5">
						<button
							type="button"
							className="flex items-center gap-1.5 text-xs text-muted-foreground/60 hover:text-destructive transition-colors duration-150"
							onClick={() => {
								onChange?.({ startDate: null, dueDate: null, dueTime: null });
								setAnchor(null);
								setDraft(undefined);
								setOpen(false);
							}}
						>
							<Trash2 className="size-3" />
							{t("taskDetail.propertyField.dateEditor.clearDates")}
						</button>
					</div>
				)}
			</PopoverContent>
		</Popover>
	);
}
