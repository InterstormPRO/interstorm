import "@livekit/components-styles";
import {
	LiveKitRoom,
	useConnectionState,
	useRoomContext,
	VideoConference,
} from "@livekit/components-react";
import { ConnectionState, type Room, RoomEvent } from "livekit-client";
import { Circle, PhoneOff } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import type { MeetingJoinResult } from "@/lib/meeting-api";

function RoomStatus({
	room,
	recording,
	onError,
}: {
	room: Room;
	recording: boolean;
	onError: (message: string) => void;
}) {
	const { t } = useTranslation("meetings");
	const connectionState = useConnectionState(room);

	useEffect(() => {
		const mediaError = (error: Error) =>
			onError(error.message || t("room.mediaError"));
		const subscriptionError = () => onError(t("room.mediaError"));
		room.on(RoomEvent.MediaDevicesError, mediaError);
		room.on(RoomEvent.TrackSubscriptionFailed, subscriptionError);
		return () => {
			room.off(RoomEvent.MediaDevicesError, mediaError);
			room.off(RoomEvent.TrackSubscriptionFailed, subscriptionError);
		};
	}, [onError, room, t]);

	return (
		<div className="pointer-events-none absolute inset-x-0 top-3 z-20 flex items-center justify-center gap-2">
			{recording && (
				<span className="flex items-center gap-1.5 rounded-full bg-destructive px-3 py-1 text-xs font-semibold text-white shadow-lg">
					<Circle className="size-2 fill-current" />
					{t("room.recording")}
				</span>
			)}
			{connectionState !== ConnectionState.Connected && (
				<span className="rounded-full bg-background/90 px-3 py-1 text-xs text-muted-foreground shadow">
					{connectionState === ConnectionState.Disconnected
						? t("room.connection.disconnected")
						: connectionState === ConnectionState.Connecting
							? t("room.connection.connecting")
							: t("room.connection.reconnecting")}
				</span>
			)}
		</div>
	);
}

function RoomContextBridge({
	recording,
	onError,
	onLeave,
}: {
	recording: boolean;
	onError: (message: string) => void;
	onLeave: () => void;
}) {
	const room = useRoomContext();
	const { t } = useTranslation("meetings");

	return (
		<>
			<RoomStatus room={room} recording={recording} onError={onError} />
			<div className="pointer-events-auto absolute right-4 bottom-24 z-20">
				<Button
					size="icon"
					variant="destructive"
					aria-label={t("room.leave")}
					title={t("room.leave")}
					onClick={() => {
						room.disconnect();
						onLeave();
					}}
				>
					<PhoneOff className="size-4" />
				</Button>
			</div>
		</>
	);
}

export function MeetingRoom({
	joinResult,
	recording,
	onLeave,
}: {
	joinResult: MeetingJoinResult;
	recording: boolean;
	onLeave: () => void;
}) {
	const { t } = useTranslation("meetings");
	const [error, setError] = useState<string | null>(null);
	const handleError = useCallback((message: string) => setError(message), []);

	return (
		// data-lk-theme is what @livekit/components-styles hangs its --lk-*
		// variables on; without it the prefab's markup is laid out but unstyled.
		<div
			data-lk-theme="default"
			className="relative h-full min-h-[480px] overflow-hidden bg-black"
		>
			<LiveKitRoom
				token={joinResult.token}
				serverUrl={joinResult.server_url}
				connect
				audio
				video
				onDisconnected={onLeave}
				onError={(roomError) =>
					setError(roomError.message || t("room.mediaError"))
				}
			>
				<VideoConference />
				<RoomContextBridge
					recording={recording}
					onError={handleError}
					onLeave={onLeave}
				/>
			</LiveKitRoom>
			{error && (
				<div
					role="alert"
					className="absolute bottom-4 left-1/2 z-30 flex max-w-lg -translate-x-1/2 items-center gap-3 rounded-lg bg-destructive px-4 py-2 text-center text-sm text-white shadow-lg"
				>
					<span>{error}</span>
					<button
						type="button"
						className="shrink-0 font-semibold underline underline-offset-2"
						onClick={() => setError(null)}
					>
						{t("room.dismissError")}
					</button>
				</div>
			)}
		</div>
	);
}
