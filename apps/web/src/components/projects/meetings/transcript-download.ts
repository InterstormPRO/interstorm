import type { Meeting, MeetingTranscript } from "@/lib/meeting-api";

/** `1:05` — the same clock the transcript tab shows next to each segment. */
export function formatTimestamp(seconds: number): string {
	const safe = Number.isFinite(seconds) && seconds > 0 ? seconds : 0;
	const minutes = Math.floor(safe / 60);
	const remaining = Math.floor(safe % 60);
	return `${minutes}:${remaining.toString().padStart(2, "0")}`;
}

/** Labels the caller already translated, so the file is not stuck in English. */
export interface TranscriptFileLabels {
	/** Heading to use when the meeting row carries no title. */
	untitled?: string;
	/** Localized meeting status, e.g. "Завершена". */
	status?: string;
	/** Localized duration, e.g. "30 мин". */
	duration?: string;
	/** BCP-47 tag used to format the date, usually the active UI language. */
	locale?: string;
}

/** `<4-digit year>-<month>-<day>` in the viewer's own time zone. */
function fileDate(iso: string): string {
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) return "unknown-date";
	const pad = (value: number) => value.toString().padStart(2, "0");
	return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

export function transcriptFileName(
	meeting: Pick<Meeting, "scheduled_at">,
): string {
	return `meeting-transcript-${fileDate(meeting.scheduled_at)}.md`;
}

/** Formats the start of the meeting, or an empty string when it is unusable. */
function formatScheduledAt(iso: string, locale?: string): string {
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) return "";
	return new Intl.DateTimeFormat(locale, {
		dateStyle: "medium",
		timeStyle: "short",
	}).format(date);
}

/**
 * Renders a transcript as Markdown: a title, one meta line, then a timecoded
 * bullet per segment. Segments win over `text` because they carry the timing a
 * reader needs to find a passage again; `text` is the fallback for recordings
 * that were transcribed without segmentation.
 */
export function buildTranscriptMarkdown(
	meeting: Pick<
		Meeting,
		"title" | "scheduled_at" | "duration_minutes" | "status"
	>,
	transcript: MeetingTranscript,
	labels: TranscriptFileLabels = {},
): string {
	const lines: string[] = [
		`# ${meeting.title.trim() || labels.untitled || "Meeting"}`,
		"",
	];

	const meta = [
		formatScheduledAt(meeting.scheduled_at, labels.locale),
		labels.duration ?? `${meeting.duration_minutes} min`,
		labels.status ?? meeting.status,
	].filter((part) => part.trim() !== "");
	if (meta.length > 0) lines.push(meta.join(" · "), "");

	const segments = transcript.segments ?? [];
	if (segments.length > 0) {
		for (const segment of segments) {
			const text = segment.text.trim();
			if (!text) continue;
			lines.push(
				`- [${formatTimestamp(segment.start)}–${formatTimestamp(segment.end)}] ${text}`,
			);
		}
	} else {
		// Blank-line separated paragraphs keep the export readable in any viewer.
		const normalized = (transcript.text ?? "").replace(/\r\n?/g, "\n");
		const paragraphs = normalized.split(/\n\s*\n/);
		for (const paragraph of paragraphs) {
			const text = paragraph.trim();
			if (text) lines.push(text, "");
		}
	}

	return `${lines.join("\n").replace(/\n+$/, "")}\n`;
}

/** Hands `body` to the browser as a download, then releases the blob URL. */
export function downloadTextFile(
	name: string,
	mime: string,
	body: string,
): void {
	const url = URL.createObjectURL(new Blob([body], { type: mime }));
	const anchor = document.createElement("a");
	anchor.href = url;
	anchor.download = name;
	document.body.appendChild(anchor);
	anchor.click();
	anchor.remove();
	URL.revokeObjectURL(url);
}
