import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { ArrowLeft, Mic, PhoneOff, Square } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { MeetingJoinForm } from "@/components/projects/meetings/meeting-join-form";
import { MeetingRoom } from "@/components/projects/meetings/meeting-room";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { currentUserQueryOptions } from "@/lib/auth-api";
import {
	endMeeting,
	joinMeeting,
	meetingQueryKeys,
	startRecording,
	stopRecording,
	useMeeting,
	useMeetingCapabilities,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/meetings/$meetingId/room",
)({ component: MeetingRoomPage });

function MeetingRoomPage() {
	const { t } = useTranslation("meetings");
	const { projectId, meetingId } = Route.useParams();
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const meeting = useMeeting(projectId, meetingId);
	const capabilities = useMeetingCapabilities(projectId);
	const currentUser = useQuery(currentUserQueryOptions);
	const [joinResult, setJoinResult] = useState<Awaited<
		ReturnType<typeof joinMeeting>
	> | null>(null);
	const [joinError, setJoinError] = useState<string | null>(null);
	const isHost =
		!!currentUser.data?.id && meeting.data?.created_by === currentUser.data.id;
	// Recording is a room decision, not an owner decision: whoever the project
	// lets manage meetings may turn it on and off. Ending stays with the host.
	const canRecord = capabilities.data?.can_write === true;
	const recordingActive =
		meeting.data?.recording_status === "recording" ||
		meeting.data?.recording_status === "starting";

	const joinMutation = useMutation({
		mutationFn: ({ displayName }: { displayName: string }) =>
			joinMeeting(projectId, meetingId, displayName),
		onSuccess: setJoinResult,
		onError: (error) => {
			setJoinError(error instanceof Error ? error.message : t("join.failed"));
			notifyError(error, t("join.failed"));
		},
	});
	const recordingMutation = useMutation({
		mutationFn: () =>
			recordingActive
				? stopRecording(projectId, meetingId)
				: startRecording(projectId, meetingId),
		onSuccess: () =>
			void queryClient.invalidateQueries({
				queryKey: meetingQueryKeys.detail(projectId, meetingId),
			}),
		onError: (error) => notifyError(error, t("detail.recordingFailed")),
	});
	const endMutation = useMutation({
		mutationFn: () => endMeeting(projectId, meetingId),
		onSuccess: () => leave(),
		onError: (error) => notifyError(error, t("detail.endFailed")),
	});

	function leave() {
		setJoinResult(null);
		void navigate({
			to: "/projects/$projectId/meetings/$meetingId",
			params: { projectId, meetingId },
		});
	}

	if (meeting.isLoading) {
		return (
			<div className="flex h-full items-center justify-center">
				<Spinner />
			</div>
		);
	}
	if (!meeting.data) {
		return (
			<div className="p-6 text-center text-muted-foreground">
				{t("detail.notFound")}
			</div>
		);
	}

	return (
		<div className="flex h-full min-h-[36rem] flex-col bg-black">
			<header className="flex flex-wrap items-center gap-3 border-b border-white/10 bg-zinc-950 px-4 py-3 text-white">
				<Button
					size="icon"
					variant="ghost"
					className="text-white hover:bg-white/10 hover:text-white"
					aria-label={t("room.back")}
					onClick={leave}
				>
					<ArrowLeft className="size-4" />
				</Button>
				<div className="min-w-0">
					<p className="truncate text-sm font-semibold">{meeting.data.title}</p>
					<p className="text-xs text-zinc-400">{t("room.title")}</p>
				</div>
				<div className="ml-auto flex gap-2">
					{joinResult &&
						(meeting.data.status === "live" ||
							meeting.data.status === "scheduled") && (
							<>
								{canRecord && (
									<Button
										size="sm"
										variant="secondary"
										disabled={recordingMutation.isPending}
										onClick={() => recordingMutation.mutate()}
									>
										{recordingActive ? (
											<Square className="size-3.5" />
										) : (
											<Mic className="size-3.5" />
										)}
										{t(
											recordingActive
												? "detail.stopRecording"
												: "detail.startRecording",
										)}
									</Button>
								)}
								{isHost && (
									<Button
										size="sm"
										variant="destructive"
										disabled={endMutation.isPending}
										onClick={() => endMutation.mutate()}
									>
										<PhoneOff className="size-3.5" />
										{t("detail.end")}
									</Button>
								)}
							</>
						)}
				</div>
			</header>
			<div className="min-h-0 flex-1">
				{joinResult ? (
					<MeetingRoom
						joinResult={joinResult}
						recording={recordingActive || joinResult.recording_active}
						onLeave={leave}
					/>
				) : (
					<div className="h-full overflow-y-auto bg-background p-6">
						<MeetingJoinForm
							pending={joinMutation.isPending}
							error={joinError}
							onJoin={(displayName) => joinMutation.mutate({ displayName })}
						/>
					</div>
				)}
			</div>
		</div>
	);
}
