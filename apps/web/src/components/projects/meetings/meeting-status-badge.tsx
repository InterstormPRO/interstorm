import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import type {
	MeetingStatus,
	RecordingStatus,
	TranscriptionStatus,
} from "@/lib/meeting-api";
import { cn } from "@/lib/utils";

const STATUS_CLASSES: Record<MeetingStatus, string> = {
	scheduled: "bg-blue-500/10 text-blue-600 dark:text-blue-400",
	live: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
	ended: "bg-muted text-muted-foreground",
	cancelled: "bg-destructive/10 text-destructive",
};

export function MeetingStatusBadge({ status }: { status: MeetingStatus }) {
	const { t } = useTranslation("meetings");
	return (
		<Badge variant="secondary" className={cn("gap-1.5", STATUS_CLASSES[status])}>
			{status === "live" && <span className="size-1.5 rounded-full bg-current" />}
			{t(`status.meeting.${status}`)}
		</Badge>
	);
}

const RECORDING_CLASSES: Record<RecordingStatus, string> = {
	idle: "bg-muted text-muted-foreground",
	starting: "bg-amber-500/10 text-amber-600 dark:text-amber-400",
	recording: "bg-destructive/10 text-destructive",
	processing: "bg-blue-500/10 text-blue-600 dark:text-blue-400",
	ready: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
	failed: "bg-destructive/10 text-destructive",
	expired: "bg-muted text-muted-foreground",
};

export function RecordingStatusBadge({
	status,
}: {
	status: RecordingStatus;
}) {
	const { t } = useTranslation("meetings");
	return (
		<Badge variant="secondary" className={RECORDING_CLASSES[status]}>
			{t(`status.recording.${status}`)}
		</Badge>
	);
}

const TRANSCRIPTION_CLASSES: Record<TranscriptionStatus, string> = {
	pending: "bg-muted text-muted-foreground",
	processing: "bg-blue-500/10 text-blue-600 dark:text-blue-400",
	ready: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
	failed: "bg-destructive/10 text-destructive",
};

export function TranscriptionStatusBadge({
	status,
}: {
	status: TranscriptionStatus;
}) {
	const { t } = useTranslation("meetings");
	return (
		<Badge variant="secondary" className={TRANSCRIPTION_CLASSES[status]}>
			{t(`status.transcription.${status}`)}
		</Badge>
	);
}
