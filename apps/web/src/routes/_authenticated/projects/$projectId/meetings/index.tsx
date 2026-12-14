import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { CalendarClock, Plus, Video } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { MeetingCreateDialog } from "@/components/projects/meetings/meeting-create-dialog";
import { MeetingStatusBadge } from "@/components/projects/meetings/meeting-status-badge";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { isForbiddenError } from "@/lib/api-error";
import {
	type MeetingFilter,
	meetingCapabilitiesQueryOptions,
	meetingsInfiniteQueryOptions,
} from "@/lib/meeting-api";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/meetings/",
)({
	validateSearch: (search: Record<string, unknown>) => {
		const value = search.filter;
		const filter: MeetingFilter =
			value === "live" || value === "past" || value === "cancelled"
				? value
				: "upcoming";
		return { filter };
	},
	component: MeetingsPage,
});

function MeetingsPage() {
	const { t, i18n } = useTranslation("meetings");
	const { projectId } = Route.useParams();
	const { filter } = Route.useSearch();
	const navigate = Route.useNavigate();
	const [createOpen, setCreateOpen] = useState(false);
	const { hasProjectPermission, isLoading: permissionsLoading } =
		useProjectPermissions(projectId);
	const canRead = hasProjectPermission("projects:read");
	const capabilities = useQuery({
		...meetingCapabilitiesQueryOptions(projectId),
		enabled: canRead,
	});
	const enabled = capabilities.data?.enabled === true;
	const canWrite = capabilities.data?.can_write === true;
	const meetings = useInfiniteQuery({
		...meetingsInfiniteQueryOptions(projectId, filter),
		enabled: canRead && enabled,
	});
	const items = meetings.data?.pages.flatMap((page) => page.items) ?? [];
	const dateFormat = new Intl.DateTimeFormat(i18n.language, {
		dateStyle: "medium",
		timeStyle: "short",
	});

	function changeFilter(next: MeetingFilter) {
		void navigate({ search: { filter: next }, replace: true });
	}

	if (permissionsLoading || capabilities.isLoading) {
		return (
			<div className="space-y-4 p-6">
				<Skeleton className="h-24 w-full rounded-xl" />
				<div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
					{Array.from({ length: 6 }).map((_, index) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: loading placeholder
						<Skeleton key={index} className="h-44 rounded-xl" />
					))}
				</div>
			</div>
		);
	}

	if (
		!canRead ||
		(capabilities.isError && isForbiddenError(capabilities.error))
	) {
		return (
			<div className="p-6">
				<NoPermissionState
					icon={Video}
					title={t("page.noPermission")}
					description={t("page.noPermissionHint")}
				/>
			</div>
		);
	}

	return (
		<div className="flex min-h-full flex-col">
			<header className="border-b border-border/50 px-6 py-7">
				<div className="flex flex-wrap items-end justify-between gap-4">
					<div>
						<h1 className="font-[Syne] text-2xl font-bold tracking-tight">
							{t("page.title")}
						</h1>
						<p className="mt-1 text-sm text-muted-foreground">
							{t("page.subtitle")}
						</p>
					</div>
					{enabled && canWrite && (
						<Button onClick={() => setCreateOpen(true)} className="gap-1.5">
							<Plus className="size-4" />
							{t("page.create")}
						</Button>
					)}
				</div>
			</header>

			<div className="space-y-5 p-6">
				{!enabled ? (
					<div className="flex flex-col items-center gap-3 rounded-xl border border-border/60 bg-muted/20 py-16 text-center">
						<Video className="size-10 text-muted-foreground/50" />
						<p className="font-medium">{t("page.disabled")}</p>
						<p className="max-w-md text-sm text-muted-foreground">
							{t("page.disabledHint")}
						</p>
					</div>
				) : (
					<>
						<Tabs
							value={filter}
							onValueChange={(value) => changeFilter(value as MeetingFilter)}
						>
							<TabsList>
								{(
									["upcoming", "live", "past", "cancelled"] as MeetingFilter[]
								).map((value) => (
									<TabsTrigger key={value} value={value}>
										{t(`filters.${value}`)}
									</TabsTrigger>
								))}
							</TabsList>
						</Tabs>

						{meetings.isLoading ? (
							<div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
								{Array.from({ length: 6 }).map((_, index) => (
									// biome-ignore lint/suspicious/noArrayIndexKey: loading placeholder
									<Skeleton key={index} className="h-44 rounded-xl" />
								))}
							</div>
						) : meetings.isError ? (
							<div className="rounded-xl border border-destructive/30 bg-destructive/5 p-8 text-center">
								<p className="text-sm text-destructive">
									{t("page.loadFailed")}
								</p>
								<Button
									className="mt-4"
									variant="outline"
									onClick={() => void meetings.refetch()}
								>
									{t("common.retry")}
								</Button>
							</div>
						) : items.length === 0 ? (
							<div className="flex flex-col items-center gap-3 py-16 text-center">
								<CalendarClock className="size-10 text-muted-foreground/50" />
								<p className="font-medium">{t(`empty.${filter}`)}</p>
								{canWrite && (
									<Button variant="outline" onClick={() => setCreateOpen(true)}>
										<Plus className="size-4" />
										{t("page.create")}
									</Button>
								)}
							</div>
						) : (
							<div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
								{items.map((meeting) => (
									<Link
										key={meeting.id}
										to="/projects/$projectId/meetings/$meetingId"
										params={{ projectId, meetingId: meeting.id }}
										className="group flex flex-col rounded-xl border border-border/60 bg-card p-5 transition-all hover:border-primary/30 hover:shadow-sm"
									>
										<div className="flex items-start justify-between gap-3">
											<div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
												<Video className="size-4.5" />
											</div>
											<MeetingStatusBadge status={meeting.status} />
										</div>
										<h2 className="mt-4 line-clamp-2 font-semibold">
											{meeting.title}
										</h2>
										{meeting.description && (
											<p className="mt-1 line-clamp-2 text-sm text-muted-foreground">
												{meeting.description}
											</p>
										)}
										<div className="mt-auto flex items-center gap-2 pt-5 text-xs text-muted-foreground">
											<CalendarClock className="size-3.5" />
											<span>
												{dateFormat.format(new Date(meeting.scheduled_at))}
											</span>
											<span>·</span>
											<span>
												{t("page.duration", {
													minutes: meeting.duration_minutes,
												})}
											</span>
										</div>
									</Link>
								))}
							</div>
						)}
						<LoadMoreSentinel
							hasMore={meetings.hasNextPage}
							isLoadingMore={meetings.isFetchingNextPage}
							isError={meetings.isFetchNextPageError}
							onLoadMore={() => void meetings.fetchNextPage()}
						/>
					</>
				)}
			</div>
			<MeetingCreateDialog
				projectId={projectId}
				open={createOpen}
				onOpenChange={setCreateOpen}
			/>
		</div>
	);
}
