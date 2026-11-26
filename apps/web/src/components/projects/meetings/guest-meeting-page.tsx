import { useMutation, useQuery } from "@tanstack/react-query";
import {
	AlertCircle,
	CalendarClock,
	ShieldCheck,
	Users,
	Video,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	guestMeetingInviteQueryOptions,
	joinGuestMeeting,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";
import { MeetingJoinForm } from "./meeting-join-form";
import { MeetingRoom } from "./meeting-room";

export function GuestMeetingPage({ token }: { token: string }) {
	const { t, i18n } = useTranslation("meetings");
	const invite = useQuery(guestMeetingInviteQueryOptions(token));
	const [joinResult, setJoinResult] = useState<Awaited<
		ReturnType<typeof joinGuestMeeting>
	> | null>(null);
	const [joinError, setJoinError] = useState<string | null>(null);
	const joinMutation = useMutation({
		mutationFn: ({
			displayName,
			consent,
		}: {
			displayName: string;
			consent: boolean;
		}) => joinGuestMeeting(token, displayName, consent),
		onSuccess: setJoinResult,
		onError: (error) => {
			// The invitation may have filled up between loading the page and
			// pressing join: every simultaneous seat is taken.
			setJoinError(
				getApiErrorCode(error) === ApiErrorCode.MeetingInviteExhausted
					? t("guest.limitReached")
					: error instanceof Error
						? error.message
						: t("join.failed"),
			);
			notifyError(error, t("join.failed"));
		},
	});

	if (joinResult) {
		return (
			<div className="h-screen bg-black">
				<MeetingRoom
					joinResult={joinResult}
					recording={joinResult.recording_active}
					onLeave={() => setJoinResult(null)}
				/>
			</div>
		);
	}
	if (invite.isLoading) {
		return (
			<div className="flex min-h-screen items-center justify-center">
				<Spinner />
			</div>
		);
	}
	if (invite.isError || !invite.data) {
		return (
			<main className="flex min-h-screen flex-col items-center justify-center gap-4 p-6 text-center">
				<AlertCircle className="size-12 text-destructive/60" />
				<h1 className="text-xl font-semibold">{t("guest.invalidTitle")}</h1>
				<p className="max-w-md text-sm text-muted-foreground">
					{t("guest.invalidDescription")}
				</p>
			</main>
		);
	}

	const data = invite.data;
	const expired =
		!!data.expires_at && new Date(data.expires_at).getTime() <= Date.now();
	const meetingStatus =
		data.meeting_status ?? (data.live ? "live" : "scheduled");
	const isShared = data.is_shared === true;
	const usesLeft = isShared ? (data.uses_left ?? 0) : null;
	// A revoked, declined, expired, cancelled, or finished meeting keeps the
	// link readable but never offers a join control. A scheduled meeting still
	// allows joining: the guest waits in the room for the organizer.
	const blocked:
		| "guest.expired"
		| "guest.revoked"
		| "guest.declined"
		| "guest.cancelled"
		| "guest.ended"
		| "guest.limitReached"
		| null = expired
		? "guest.expired"
		: data.status === "revoked"
			? "guest.revoked"
			: data.status === "declined"
				? "guest.declined"
				: meetingStatus === "cancelled"
					? "guest.cancelled"
					: meetingStatus === "ended"
						? "guest.ended"
						: usesLeft === 0
							? "guest.limitReached"
							: null;
	const notStarted = !blocked && meetingStatus === "scheduled";
	const date = new Intl.DateTimeFormat(i18n.language, {
		dateStyle: "medium",
		timeStyle: "short",
	}).format(new Date(data.scheduled_at));

	return (
		<main className="min-h-screen bg-muted/20 px-4 py-10">
			<div className="mx-auto max-w-3xl space-y-6">
				<header className="rounded-2xl border border-border/60 bg-card p-6 shadow-sm">
					<div className="flex items-start gap-4">
						<div className="flex size-12 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-primary">
							<Video className="size-6 text-primary" />
						</div>
						<div className="min-w-0">
							<p className="text-xs font-medium uppercase tracking-wider text-primary">
								{t("guest.badge")}
							</p>
							<h1 className="mt-1 text-2xl font-bold break-words">
								{data.title}
							</h1>
							{data.guest_name ? (
								<p className="mt-1 text-sm text-muted-foreground">
									{t("guest.hello", { name: data.guest_name })}
								</p>
							) : null}
						</div>
					</div>
					<div className="mt-5 grid gap-3 text-sm sm:grid-cols-2">
						<div className="flex items-center gap-2">
							<CalendarClock className="size-4 text-muted-foreground" />
							<span>{date}</span>
						</div>
						<div className="flex items-center gap-2">
							<ShieldCheck className="size-4 text-muted-foreground" />
							<span>{t("guest.organizer", { name: data.organizer })}</span>
						</div>
					</div>
					<p className="mt-5 rounded-lg bg-muted/40 p-3 text-xs text-muted-foreground">
						{isShared ? t("guest.isolationShared") : t("guest.isolation")}
					</p>
				</header>
				{blocked ? (
					<div className="rounded-xl border border-border/60 bg-card p-8 text-center">
						<AlertCircle className="mx-auto size-8 text-muted-foreground" />
						<p className="mt-3 font-medium">{t(blocked)}</p>
					</div>
				) : (
					<>
						{notStarted ? (
							<div className="flex items-start gap-3 rounded-xl border border-border/60 bg-card p-4 text-left">
								<CalendarClock className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
								<div>
									<p className="text-sm font-medium">{t("guest.notStarted")}</p>
									<p className="mt-0.5 text-xs text-muted-foreground">
										{t("guest.notStartedHint", { time: date })}
									</p>
								</div>
							</div>
						) : null}
						{usesLeft !== null ? (
							<div className="flex items-start gap-3 rounded-xl border border-border/60 bg-card p-4 text-left">
								<Users className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
								<div>
									<p className="text-sm font-medium">
										{t("guest.sharedTitle")}
									</p>
									<p className="mt-0.5 text-xs text-muted-foreground">
										{t("guest.sharedHint", { uses: usesLeft })}
									</p>
								</div>
							</div>
						) : null}
						<MeetingJoinForm
							guest
							defaultName={data.guest_name}
							recordingActive={data.recording_active}
							pending={joinMutation.isPending}
							error={joinError}
							onJoin={(displayName, consent) =>
								joinMutation.mutate({ displayName, consent })
							}
						/>
					</>
				)}
			</div>
		</main>
	);
}
