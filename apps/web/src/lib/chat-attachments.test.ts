import { describe, expect, it } from "vitest";
import {
	attachmentDownloadUrl,
	attachmentExtension,
	attachmentInlineUrl,
	attachmentPreviewPdfUrl,
	baseContentType,
	chatAttachmentKind,
	chatAttachmentPreviewKind,
	formatAttachmentSize,
	namePastedFile,
	parseArtifactProblem,
	parseAttachmentIds,
	parseChatAttachments,
	pastedFilesForTray,
} from "@/lib/chat-attachments";

const EVENT_ATTACHMENT = {
	attachment_id: "att-1",
	file_id: "file-1",
	file_name: "sales-report.docx",
	content_type:
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	file_size: 20480,
	created_at: "2026-11-20T10:00:00Z",
	url: "/api/v1/projects/p/conversations/c/attachments/att-1/content",
};

describe("parseChatAttachments", () => {
	it("reads the snake_case event payload", () => {
		expect(parseChatAttachments([EVENT_ATTACHMENT])).toEqual([
			{
				attachmentId: "att-1",
				fileId: "file-1",
				fileName: "sales-report.docx",
				contentType:
					"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				fileSize: 20480,
				createdAt: "2026-11-20T10:00:00Z",
				url: "/api/v1/projects/p/conversations/c/attachments/att-1/content",
			},
		]);
	});

	it("round-trips the camelCase shape it stores on a message", () => {
		const [parsed] = parseChatAttachments([
			{
				attachmentId: "att-2",
				fileName: "chart.png",
				contentType: "image/png",
				url: "/content/att-2",
			},
		]);
		expect(parsed).toMatchObject({
			attachmentId: "att-2",
			fileName: "chart.png",
			contentType: "image/png",
			url: "/content/att-2",
			fileSize: 0,
		});
		// No created_at means no createdAt key at all, not an empty string.
		expect(parsed).not.toHaveProperty("createdAt");
	});

	it("drops malformed entries instead of throwing", () => {
		expect(
			parseChatAttachments([
				null,
				"nope",
				{ fileName: "no-url.txt" },
				{ url: "/no-name" },
				{ fileName: "", url: "/empty-name" },
				{ fileName: "ok.txt", url: "/ok.txt", file_size: "big" },
			]),
		).toEqual([
			{
				attachmentId: "",
				fileId: "",
				fileName: "ok.txt",
				contentType: "application/octet-stream",
				fileSize: 0,
				url: "/ok.txt",
			},
		]);
	});

	it("returns an empty list for a non-array value", () => {
		expect(parseChatAttachments(undefined)).toEqual([]);
		expect(parseChatAttachments({ fileName: "x" })).toEqual([]);
	});
});

describe("chatAttachmentKind", () => {
	it("trusts the media type over the extension", () => {
		expect(
			chatAttachmentKind({ contentType: "image/png", fileName: "data.bin" }),
		).toBe("image");
		expect(
			chatAttachmentKind({ contentType: "text/html", fileName: "report.txt" }),
		).toBe("html");
	});

	it("falls back to the extension for octet-stream uploads", () => {
		expect(
			chatAttachmentKind({
				contentType: "application/octet-stream",
				fileName: "Report.DOCX",
			}),
		).toBe("office");
		expect(
			chatAttachmentKind({
				contentType: "application/octet-stream",
				fileName: "page.html",
			}),
		).toBe("html");
		expect(chatAttachmentKind({ contentType: "", fileName: "notes.md" })).toBe(
			"markdown",
		);
		expect(chatAttachmentKind({ contentType: "", fileName: "rows.csv" })).toBe(
			"text",
		);
	});

	it("classifies the remaining media types", () => {
		expect(
			chatAttachmentKind({ contentType: "application/pdf", fileName: "a" }),
		).toBe("pdf");
		expect(
			chatAttachmentKind({ contentType: "application/json", fileName: "a" }),
		).toBe("json");
		expect(
			chatAttachmentKind({ contentType: "text/plain", fileName: "a" }),
		).toBe("text");
		expect(
			chatAttachmentKind({
				contentType: "application/zip",
				fileName: "bundle.zip",
			}),
		).toBe("file");
	});

	it("previews every kind it can render, including Office documents", () => {
		expect(
			chatAttachmentPreviewKind({
				contentType: "image/svg+xml",
				fileName: "logo.svg",
			}),
		).toBe("image");
		expect(
			chatAttachmentPreviewKind({ contentType: "text/html", fileName: "p" }),
		).toBe("html");
		expect(
			chatAttachmentPreviewKind({
				contentType: "application/pdf",
				fileName: "p",
			}),
		).toBe("pdf");
		expect(
			chatAttachmentPreviewKind({
				contentType: "application/vnd.ms-excel",
				fileName: "sheet.xlsx",
			}),
		).toBe("office");
		expect(
			chatAttachmentPreviewKind({
				contentType: "application/zip",
				fileName: "a.zip",
			}),
		).toBeNull();
	});
});

describe("attachment urls and sizes", () => {
	it("adds download=1 with the right separator", () => {
		expect(attachmentDownloadUrl({ url: "/content/a" })).toBe(
			"/content/a?download=1",
		);
		expect(attachmentDownloadUrl({ url: "/content/a?inline=1" })).toBe(
			"/content/a?inline=1&download=1",
		);
	});

	it("adds the inline and PDF switches with the right separator", () => {
		expect(attachmentInlineUrl({ url: "/content/a" })).toBe(
			"/content/a?preview=1",
		);
		expect(attachmentInlineUrl({ url: "/content/a?download=1" })).toBe(
			"/content/a?download=1&preview=1",
		);
		expect(attachmentPreviewPdfUrl({ url: "/content/a" })).toBe(
			"/content/a?preview=pdf",
		);
		expect(attachmentPreviewPdfUrl({ url: "/content/a?x=1" })).toBe(
			"/content/a?x=1&preview=pdf",
		);
	});

	it("reads the extension without the query string", () => {
		expect(attachmentExtension("report.final.PDF")).toBe("pdf");
		expect(attachmentExtension("README")).toBe("");
		expect(attachmentExtension("trailing.")).toBe("");
		expect(baseContentType("Text/HTML; charset=UTF-8")).toBe("text/html");
	});

	it("formats sizes in binary units", () => {
		expect(formatAttachmentSize(0)).toBe("0 B");
		expect(formatAttachmentSize(Number.NaN)).toBe("0 B");
		expect(formatAttachmentSize(512)).toBe("512 B");
		expect(formatAttachmentSize(1024)).toBe("1.0 KB");
		expect(formatAttachmentSize(20480)).toBe("20 KB");
		expect(formatAttachmentSize(3 * 1024 * 1024)).toBe("3.0 MB");
	});
});

describe("namePastedFile", () => {
	it("renames a screenshot the clipboard left anonymous", () => {
		const renamed = namePastedFile(
			new File(["x"], "image.png", { type: "image/png" }),
		);

		expect(renamed.name).toMatch(
			/^screenshot-\d{4}-\d{2}-\d{2}-\d{2}-\d{2}-\d{2}\.png$/,
		);
		expect(renamed.type).toBe("image/png");
		expect(renamed.size).toBe(1);
		// A pasted file that arrived nameless is renamed just the same.
		expect(namePastedFile(new File(["x"], "blob")).name).toMatch(
			/^screenshot-/,
		);
	});

	it("keeps a name the person gave the file", () => {
		expect(
			namePastedFile(new File(["x"], "diagram.svg", { type: "image/svg+xml" }))
				.name,
		).toBe("diagram.svg");
	});

	it("spells jpeg the way the file list does", () => {
		expect(
			namePastedFile(new File(["x"], "", { type: "image/jpeg" })).name,
		).toMatch(/\.jpg$/);
	});
});

describe("pastedFilesForTray", () => {
	const clipboard = {
		files: [new File(["x"], "image.png", { type: "image/png" })],
	};

	it("takes the files only when the dialog accepts uploads", () => {
		expect(pastedFilesForTray(clipboard, true)).toHaveLength(1);
		// Without the write gate the paste keeps its old meaning: a link, not a
		// file the server would refuse anyway.
		expect(pastedFilesForTray(clipboard, false)).toEqual([]);
		expect(pastedFilesForTray(null, true)).toEqual([]);
	});
});

describe("parseAttachmentIds", () => {
	it("reads a payload array and the same array encoded as a string", () => {
		expect(parseAttachmentIds(["a", "b"])).toEqual(["a", "b"]);
		expect(parseAttachmentIds('["a",42,""]')).toEqual(["a"]);
		expect(parseAttachmentIds(undefined)).toEqual([]);
		expect(parseAttachmentIds("not json")).toEqual([]);
		expect(parseAttachmentIds({ a: 1 })).toEqual([]);
	});
});

describe("parseArtifactProblem", () => {
	it("reads the runner's snake_case payload", () => {
		expect(
			parseArtifactProblem({
				reason: "skipped_too_large",
				files: [
					{ name: "dump.iso", size: 40 * 1024 * 1024, why: "too_large" },
					{ name: "", size: 1, why: "too_large" },
				],
				turn_started_at: "2026-01-01T00:00:00.000Z",
			}),
		).toEqual({
			reason: "skipped_too_large",
			files: [{ name: "dump.iso", size: 40 * 1024 * 1024, why: "too_large" }],
			turnStartedAt: "2026-01-01T00:00:00.000Z",
		});
	});

	it("survives the round trip through metadata.custom", () => {
		const problem = parseArtifactProblem({
			reason: "claimed_no_file",
			files: [],
		});
		expect(parseArtifactProblem(problem)).toEqual({
			reason: "claimed_no_file",
			files: [],
		});
	});

	it("says nothing about a reason it does not know", () => {
		// A future runner must not buy a banner in words that do not fit it.
		expect(
			parseArtifactProblem({ reason: "disk_on_fire", files: [] }),
		).toBeNull();
		expect(parseArtifactProblem({ files: [] })).toBeNull();
		expect(parseArtifactProblem(undefined)).toBeNull();
		expect(parseArtifactProblem("not json")).toBeNull();
		expect(parseArtifactProblem([])).toBeNull();
	});
});
