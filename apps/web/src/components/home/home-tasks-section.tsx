import { CalendarDays, List } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";

import { AssignedTasksCalendar } from "./assigned-tasks-calendar";
import { AssignedTasksList } from "./assigned-tasks-list";

type HomeTasksView = "list" | "calendar";

export const HOME_TASKS_VIEW_STORAGE_KEY = "paca:home-tasks-view";

function readStoredView(): HomeTasksView {
	try {
		return window.localStorage.getItem(HOME_TASKS_VIEW_STORAGE_KEY) ===
			"calendar"
			? "calendar"
			: "list";
	} catch {
		return "list";
	}
}

export function HomeTasksSection() {
	const { t } = useTranslation("shared");
	const [view, setView] = useState<HomeTasksView>(readStoredView);
	const isCalendar = view === "calendar";

	const changeView = (next: HomeTasksView) => {
		setView(next);
		try {
			window.localStorage.setItem(HOME_TASKS_VIEW_STORAGE_KEY, next);
		} catch {
			// Storage can be blocked; the selection still works for this visit.
		}
	};

	return (
		<div>
			<div className="mb-4 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
				<div>
					<h2 className="font-[Syne] text-base font-bold tracking-tight">
						{isCalendar
							? t("home.myTasks.calendar.title")
							: t("home.myTasks.title")}
					</h2>
					<p className="mt-0.5 text-xs text-muted-foreground">
						{isCalendar
							? t("home.myTasks.calendar.subtitle")
							: t("home.myTasks.subtitle")}
					</p>
				</div>
				<ButtonGroup
					aria-label={t("home.myTasks.view.label")}
					className="shrink-0"
				>
					<Button
						type="button"
						size="sm"
						variant={isCalendar ? "ghost" : "secondary"}
						aria-pressed={!isCalendar}
						className="gap-1.5"
						onClick={() => changeView("list")}
					>
						<List className="size-3.5" />
						{t("home.myTasks.title")}
					</Button>
					<Button
						type="button"
						size="sm"
						variant={isCalendar ? "secondary" : "ghost"}
						aria-pressed={isCalendar}
						className="gap-1.5"
						onClick={() => changeView("calendar")}
					>
						<CalendarDays className="size-3.5" />
						{t("home.myTasks.calendar.title")}
					</Button>
				</ButtonGroup>
			</div>
			{isCalendar ? <AssignedTasksCalendar /> : <AssignedTasksList />}
		</div>
	);
}
