import {
	MediaDeviceMenu,
	StartMediaButton,
	TrackToggle,
	useLocalParticipant,
	useLocalParticipantPermissions,
	usePersistentUserChoices,
	useRoomContext,
} from "@livekit/components-react";
import { Track } from "livekit-client";
import { PhoneOff } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";

// LiveKit's ParticipantPermission.canPublishSources speaks the wire protocol's
// TrackSource, not Track.Source: camera=1, microphone=2, screen_share=3. An empty
// list means "every source is allowed", which is what our tokens grant today.
const PROTOCOL_SOURCE: Partial<Record<Track.Source, number>> = {
	[Track.Source.Camera]: 1,
	[Track.Source.Microphone]: 2,
	[Track.Source.ScreenShare]: 3,
};

function canPublishSource(
	permission: ReturnType<typeof useLocalParticipantPermissions>,
	source: Track.Source,
): boolean {
	if (!permission?.canPublish) return false;
	const allowed = permission.canPublishSources ?? [];
	if (allowed.length === 0) return true;
	const protocol = PROTOCOL_SOURCE[source];
	return protocol !== undefined && allowed.includes(protocol);
}

function supportsScreenSharing(): boolean {
	return (
		typeof navigator !== "undefined" &&
		typeof navigator.mediaDevices?.getDisplayMedia === "function"
	);
}

/**
 * The room's own control strip: microphone, camera, screen sharing, device
 * pickers and leave. The LiveKit prefab's `ControlBar` renders the same buttons
 * with hardcoded English labels (`Microphone`, `Share screen`, `Leave`), so the
 * prefab bar is hidden for this room in index.css and this localized one takes
 * its place; `VideoConference` itself still owns the grid, focus and pin logic.
 */
export function MeetingControlBar({
	onError,
	onLeave,
}: {
	onError: (message: string) => void;
	onLeave: () => void;
}) {
	const { t } = useTranslation("meetings");
	const room = useRoomContext();
	const permissions = useLocalParticipantPermissions();
	const { isMicrophoneEnabled, isCameraEnabled, isScreenShareEnabled } =
		useLocalParticipant();
	const {
		saveAudioInputEnabled,
		saveVideoInputEnabled,
		saveAudioInputDeviceId,
		saveVideoInputDeviceId,
	} = usePersistentUserChoices();

	const mediaError = (error: Error) =>
		onError(error.message || t("room.mediaError"));

	const microphoneLabel = isMicrophoneEnabled
		? t("room.controls.muteMicrophone")
		: t("room.controls.unmuteMicrophone");
	const cameraLabel = isCameraEnabled
		? t("room.controls.disableCamera")
		: t("room.controls.enableCamera");
	const screenShareLabel = isScreenShareEnabled
		? t("room.controls.stopScreenShare")
		: t("room.controls.shareScreen");

	return (
		<div className="pointer-events-none absolute inset-x-0 bottom-4 z-20 flex justify-center px-3">
			<div className="pointer-events-auto flex flex-wrap items-center justify-center gap-1.5 rounded-2xl border border-white/10 bg-black/60 p-1.5 backdrop-blur">
				{canPublishSource(permissions, Track.Source.Microphone) && (
					<div className="lk-button-group">
						<TrackToggle
							source={Track.Source.Microphone}
							title={microphoneLabel}
							aria-label={microphoneLabel}
							onChange={(enabled, isUserInitiated) => {
								if (isUserInitiated) saveAudioInputEnabled(enabled);
							}}
							onDeviceError={mediaError}
						>
							<span className="hidden md:inline">
								{t("room.controls.microphone")}
							</span>
						</TrackToggle>
						<div className="lk-button-group-menu">
							<MediaDeviceMenu
								kind="audioinput"
								aria-label={t("room.controls.selectMicrophone")}
								onActiveDeviceChange={(_kind, deviceId) =>
									saveAudioInputDeviceId(deviceId ?? "default")
								}
							/>
						</div>
					</div>
				)}

				{canPublishSource(permissions, Track.Source.Camera) && (
					<div className="lk-button-group">
						<TrackToggle
							source={Track.Source.Camera}
							title={cameraLabel}
							aria-label={cameraLabel}
							onChange={(enabled, isUserInitiated) => {
								if (isUserInitiated) saveVideoInputEnabled(enabled);
							}}
							onDeviceError={mediaError}
						>
							<span className="hidden md:inline">
								{t("room.controls.camera")}
							</span>
						</TrackToggle>
						<div className="lk-button-group-menu">
							<MediaDeviceMenu
								kind="videoinput"
								aria-label={t("room.controls.selectCamera")}
								onActiveDeviceChange={(_kind, deviceId) =>
									saveVideoInputDeviceId(deviceId ?? "default")
								}
							/>
						</div>
					</div>
				)}

				{canPublishSource(permissions, Track.Source.ScreenShare) &&
					supportsScreenSharing() && (
						<TrackToggle
							source={Track.Source.ScreenShare}
							captureOptions={{ audio: true, selfBrowserSurface: "include" }}
							title={screenShareLabel}
							aria-label={screenShareLabel}
							onDeviceError={mediaError}
						>
							<span className="hidden md:inline">{screenShareLabel}</span>
						</TrackToggle>
					)}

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

				{/* Some browsers block remote audio until a user gesture; the button
				    hides itself as soon as playback is allowed. */}
				<StartMediaButton
					className="lk-button"
					label={t("room.controls.startMedia")}
				/>
			</div>
		</div>
	);
}
