import { afterEach, describe, expect, it, vi } from "vitest";
import type { Meeting, MeetingTranscript } from "@/lib/meeting-api";
import {
	buildTranscriptMarkdown,
	downloadTextFile,
	formatTimestamp,
	transcriptFileName,
} from "./transcript-download";

type MeetingLite = Pick<
	Meeting,
	"title" | "scheduled_at" | "duration_minutes" | "status"
>;

// Noon UTC keeps the local calendar day stable in every time zone the suite may
// run in, so the file name assertion does not depend on the machine clock.
const meeting: MeetingLite = {
	title: "Weekly sync",
	scheduled_at: "2026-11-24T12:00:00Z",
	duration_minutes: 30,
	status: "ended",
};

function transcript(
	partial: Partial<MeetingTranscript> = {},
): MeetingTranscript {
	return { text: "", segments: [], ...partial };
}

/** The meta line, i.e. whatever sits between the heading and the body. */
function metaLine(markdown: string): string {
	return markdown.split("\n")[2] ?? "";
}

describe("formatTimestamp", () => {
	it("counts whole minutes and pads the seconds", () => {
		expect(formatTimestamp(0)).toBe("0:00");
		expect(formatTimestamp(5)).toBe("0:05");
		expect(formatTimestamp(65)).toBe("1:05");
		// Minutes keep growing instead of rolling over into hours.
		expect(formatTimestamp(3659)).toBe("60:59");
	});

	it("clamps unparsable offsets to the start of the recording", () => {
		expect(formatTimestamp(-10)).toBe("0:00");
		expect(formatTimestamp(Number.NaN)).toBe("0:00");
	});
});

describe("buildTranscriptMarkdown", () => {
	it("writes a heading and a timecoded bullet per segment", () => {
		const markdown = buildTranscriptMarkdown(
			meeting,
			transcript({
				segments: [
					{ start: 0, end: 12, text: "Доброе утро." },
					{ start: 12.4, end: 30, text: "Доброе." },
				],
			}),
		);

		expect(markdown.startsWith("# Weekly sync\n")).toBe(true);
		expect(markdown).toContain("- [0:00–0:12] Доброе утро.");
		expect(markdown).toContain("- [0:12–0:30] Доброе.");
		// A file that ends mid-line is annoying in every viewer that appends to it.
		expect(markdown.endsWith("\n")).toBe(true);
		// Heading, blank, meta, blank, then one line per segment.
		expect(markdown.trimEnd().split("\n")).toHaveLength(6);
	});

	it("prefers segments over the plain text, because only they carry timing", () => {
		const markdown = buildTranscriptMarkdown(
			meeting,
			transcript({
				text: "This copy has no timecodes",
				segments: [{ start: 60, end: 75, text: "First line" }],
			}),
		);

		expect(markdown).toContain("- [1:00–1:15] First line");
		expect(markdown).not.toContain("This copy has no timecodes");
	});

	it("drops segments that hold no text", () => {
		const markdown = buildTranscriptMarkdown(
			meeting,
			transcript({
				segments: [
					{ start: 0, end: 3, text: "   " },
					{ start: 3, end: 9, text: "There" },
				],
			}),
		);

		expect(markdown).not.toContain("- [0:00–0:03]");
		expect(markdown).toContain("- [0:03–0:09] There");
	});

	it("falls back to the full text split into paragraphs", () => {
		const markdown = buildTranscriptMarkdown(
			meeting,
			transcript({ text: "First paragraph.\r\n\r\nSecond paragraph." }),
		);

		expect(markdown).toContain("First paragraph.\n\nSecond paragraph.\n");
		expect(markdown).not.toContain("- [");
	});

	it("keeps single-newline text as one paragraph", () => {
		const markdown = buildTranscriptMarkdown(
			meeting,
			transcript({ text: "Line one\nLine two" }),
		);

		expect(markdown).toContain("Line one\nLine two\n");
	});

	it("describes the meeting in the labels it was given", () => {
		const markdown = buildTranscriptMarkdown(meeting, transcript(), {
			status: "Завершена",
			duration: "30 мин",
			locale: "ru-RU",
		});

		const meta = metaLine(markdown);
		expect(meta).toContain("30 мин");
		expect(meta).toContain("Завершена");
		expect(meta).toMatch(/2026/);
	});

	it("falls back to server values when no labels are passed", () => {
		expect(metaLine(buildTranscriptMarkdown(meeting, transcript()))).toContain(
			"30 min · ended",
		);
	});

	it("names an untitled meeting after the section instead of leaving it blank", () => {
		const markdown = buildTranscriptMarkdown(
			{ ...meeting, title: "   " },
			transcript(),
			{ untitled: "Видеовстречи" },
		);

		expect(markdown.startsWith("# Видеовстречи\n")).toBe(true);
	});

	it("leaves the date out of the meta line when it cannot be read", () => {
		const markdown = buildTranscriptMarkdown(
			{ ...meeting, scheduled_at: "not-a-date" },
			transcript(),
			{ duration: "30 min", status: "ended" },
		);

		expect(metaLine(markdown)).toBe("30 min · ended");
	});

	it("still produces a readable file for an empty transcript", () => {
		const markdown = buildTranscriptMarkdown(meeting, transcript());

		expect(
			markdown.split("\n").filter((line) => line.trim() !== ""),
		).toHaveLength(2);
		expect(markdown.startsWith("# Weekly sync\n")).toBe(true);
	});
});

describe("transcriptFileName", () => {
	it("dates the file after the meeting", () => {
		expect(transcriptFileName(meeting)).toBe(
			"meeting-transcript-2026-11-24.md",
		);
	});

	it("does not invent a date for an unreadable schedule", () => {
		expect(transcriptFileName({ scheduled_at: "" })).toBe(
			"meeting-transcript-unknown-date.md",
		);
	});
});

describe("downloadTextFile", () => {
	const original = {
		createObjectURL: URL.createObjectURL,
		revokeObjectURL: URL.revokeObjectURL,
	};

	afterEach(() => {
		vi.restoreAllMocks();
		URL.createObjectURL = original.createObjectURL;
		URL.revokeObjectURL = original.revokeObjectURL;
	});

	it("hands the body to a throwaway anchor and releases the blob", async () => {
		let blob: Blob | undefined;
		URL.createObjectURL = vi.fn((value: Blob) => {
			blob = value;
			return "blob:paca/transcript";
		});
		URL.revokeObjectURL = vi.fn();

		let anchor: HTMLAnchorElement | undefined;
		vi.spyOn(HTMLElement.prototype, "click").mockImplementation(function (
			this: HTMLElement,
		) {
			anchor = this as HTMLAnchorElement;
		});

		downloadTextFile("meeting-transcript.md", "text/markdown", "# Hi\n");

		expect(URL.createObjectURL).toHaveBeenCalledTimes(1);
		expect(blob?.type).toBe("text/markdown");
		expect(await blob?.text()).toBe("# Hi\n");
		expect(anchor?.download).toBe("meeting-transcript.md");
		expect(anchor?.href).toBe("blob:paca/transcript");
		// The anchor must not outlive the click, or every download would leave a
		// node behind in the document.
		expect(anchor?.isConnected).toBe(false);
		expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:paca/transcript");
	});
});
