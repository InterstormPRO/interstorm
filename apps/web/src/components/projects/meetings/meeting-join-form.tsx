import { Camera, CameraOff, Mic, MicOff, Video } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";

export function MeetingJoinForm({
	guest,
	defaultName,
	pending,
	error,
	onJoin,
}: {
	guest?: boolean;
	defaultName?: string;
	pending: boolean;
	error?: string | null;
	onJoin: (displayName: string) => void;
}) {
	const { t } = useTranslation("meetings");
	const [displayName, setDisplayName] = useState(defaultName ?? "");
	const [preview, setPreview] = useState<MediaStream | null>(null);
	const [previewPending, setPreviewPending] = useState(false);
	const [previewError, setPreviewError] = useState<string | null>(null);
	const [micEnabled, setMicEnabled] = useState(false);
	const [cameraEnabled, setCameraEnabled] = useState(false);
	const videoRef = useRef<HTMLVideoElement>(null);

	useEffect(() => {
		if (videoRef.current) {
			videoRef.current.srcObject = preview;
		}
	}, [preview]);

	useEffect(
		() => () => {
			preview?.getTracks().forEach((track) => {
				track.stop();
			});
		},
		[preview],
	);

	function stopPreview() {
		setPreview((current) => {
			current?.getTracks().forEach((track) => {
				track.stop();
			});
			return null;
		});
		setMicEnabled(false);
		setCameraEnabled(false);
	}

	async function startPreview() {
		setPreviewPending(true);
		setPreviewError(null);
		stopPreview();
		try {
			const stream = await navigator.mediaDevices.getUserMedia({
				audio: true,
				video: true,
			});
			setPreview(stream);
			setMicEnabled(true);
			setCameraEnabled(true);
		} catch (cause) {
			setPreviewError(
				cause instanceof Error ? cause.message : t("join.previewUnavailable"),
			);
		} finally {
			setPreviewPending(false);
		}
	}

	function toggleTrack(kind: "audio" | "video") {
		const enabled = kind === "audio" ? micEnabled : cameraEnabled;
		preview
			?.getTracks()
			.filter((track) => track.kind === kind)
			.forEach((track) => {
				track.enabled = !enabled;
			});
		if (kind === "audio") setMicEnabled(!enabled);
		else setCameraEnabled(!enabled);
	}

	return (
		<form
			className="mx-auto flex w-full max-w-md flex-col gap-5 rounded-2xl border border-border/60 bg-card p-6 shadow-sm"
			onSubmit={(event) => {
				event.preventDefault();
				stopPreview();
				onJoin(displayName.trim());
			}}
		>
			<div className="flex size-12 items-center justify-center rounded-xl bg-primary/10 text-primary">
				<Video className="size-6" />
			</div>
			<div className="space-y-1">
				<h1 className="text-xl font-semibold">{t("join.title")}</h1>
				<p className="text-sm text-muted-foreground">
					{guest ? t("join.guestDescription") : t("join.description")}
				</p>
			</div>
			<div className="space-y-1.5">
				<Label htmlFor="meeting-display-name">{t("join.displayName")}</Label>
				<Input
					id="meeting-display-name"
					autoFocus
					required
					maxLength={120}
					value={displayName}
					onChange={(event) => setDisplayName(event.target.value)}
					placeholder={t("join.displayNamePlaceholder")}
				/>
			</div>

			<div className="overflow-hidden rounded-xl border border-border/60 bg-muted/20">
				<div className="aspect-video bg-black">
					<video
						ref={videoRef}
						autoPlay
						muted
						playsInline
						className="size-full object-cover -scale-x-100"
					/>
				</div>
				<div className="flex items-center justify-between gap-2 p-2.5">
					<Button
						type="button"
						size="sm"
						variant="outline"
						disabled={previewPending}
						onClick={() => void startPreview()}
					>
						{previewPending ? <Spinner className="size-3.5" /> : null}
						{t(preview ? "join.previewRestart" : "join.previewStart")}
					</Button>
					{preview && (
						<div className="flex gap-1.5">
							<Button
								type="button"
								size="icon"
								variant={micEnabled ? "secondary" : "destructive"}
								aria-label={t(
									micEnabled ? "join.mutePreview" : "join.unmutePreview",
								)}
								onClick={() => toggleTrack("audio")}
							>
								{micEnabled ? (
									<Mic className="size-4" />
								) : (
									<MicOff className="size-4" />
								)}
							</Button>
							<Button
								type="button"
								size="icon"
								variant={cameraEnabled ? "secondary" : "destructive"}
								aria-label={t(
									cameraEnabled
										? "join.cameraOffPreview"
										: "join.cameraOnPreview",
								)}
								onClick={() => toggleTrack("video")}
							>
								{cameraEnabled ? (
									<Camera className="size-4" />
								) : (
									<CameraOff className="size-4" />
								)}
							</Button>
						</div>
					)}
				</div>
			</div>
			{previewError && (
				<p className="text-xs text-destructive">{previewError}</p>
			)}

			{error ? <p className="text-sm text-destructive">{error}</p> : null}
			<Button type="submit" disabled={pending || !displayName.trim()}>
				{pending ? (
					<Spinner className="size-4" />
				) : (
					<Video className="size-4" />
				)}
				{t("join.submit")}
			</Button>
		</form>
	);
}
