import { beforeEach, describe, expect, it, vi } from "vitest";

// The routes a person's own file travels through (migration 000119): a project
// dialog and the workspace's own dialog differ only in path, and the composer
// depends on both shapes being right — a wrong path is a 404 the user sees as a
// failed upload.

const { mockGet, mockPost, mockPut, mockDelete } = vi.hoisted(() => ({
	mockGet: vi.fn(),
	mockPost: vi.fn(),
	mockPut: vi.fn(),
	mockDelete: vi.fn(),
}));

vi.mock("./api-client", () => ({
	apiClient: {
		instance: {
			get: mockGet,
			post: mockPost,
			put: mockPut,
			delete: mockDelete,
		},
	},
}));

import {
	ATTACHMENT_FALLBACK_LIMITS,
	ATTACHMENT_HARD_MAX_FILE_BYTES,
	conversationAttachmentContentUrl,
	conversationAttachmentsQueryOptions,
	conversationAttachmentToChatAttachment,
	conversationUploadMaxFileBytes,
	conversationUploadTransport,
	deleteConversationAttachment,
	getAttachmentLimits,
	isBlockedUpload,
	listConversationAttachments,
	saveAttachmentLimits,
	uploadConversationAttachment,
	uploadConversationAttachmentDirect,
} from "./conversation-upload-api";

const envelope = (data: unknown) => ({
	data: { data, error_code: null, message: "ok" },
});

const PROJECT = { projectId: "p-1" } as const;
const GLOBAL = { projectId: null } as const;

/** The least an XMLHttpRequest has to be for the single-part PUT: `open` with the
 *  presigned URL, a progress listener on `upload`, and a load event. Recording
 *  `send` is the point — the browser must be told which URL to write the bytes to.
 */
function fakeXhr(sent: { url: string; body: unknown }[], status = 200) {
	type Progress = (event: {
		lengthComputable: boolean;
		loaded: number;
		total: number;
	}) => void;
	return class {
		url = "";
		status = 0;
		timeout = 0;
		private listeners: Record<string, () => void> = {};
		private progress: Progress | null = null;
		readonly upload = {
			addEventListener: (name: string, cb: Progress) => {
				if (name === "progress") this.progress = cb;
			},
		};
		open(_method: string, url: string) {
			this.url = url;
		}
		setRequestHeader() {}
		addEventListener(name: string, cb: () => void) {
			this.listeners[name] = cb;
		}
		send(body: unknown) {
			sent.push({ url: this.url, body });
			this.status = status;
			this.progress?.({ lengthComputable: true, loaded: 5, total: 5 });
			this.listeners.load?.();
		}
	};
}

beforeEach(() => {
	vi.clearAllMocks();
});

describe("conversation-upload-api", () => {
	it("posts the file as multipart to the dialog's own route", async () => {
		mockPost.mockResolvedValue(
			envelope({
				id: "a-1",
				conversation_id: "c-1",
				file_id: "f-1",
				created_at: "2026-01-01T00:00:00Z",
				extract_status: "ready",
			}),
		);
		const onProgress = vi.fn();

		const created = await uploadConversationAttachment(
			PROJECT,
			"c-1",
			new File(["hello"], "notes.txt", { type: "text/plain" }),
			(loaded) => onProgress(loaded),
		);

		expect(mockPost).toHaveBeenCalledTimes(1);
		const [url, form, config] = mockPost.mock.calls[0];
		expect(url).toBe("/projects/p-1/conversations/c-1/attachments");
		expect((form as FormData).get("file")).toBeInstanceOf(File);
		expect(
			(config as { headers: Record<string, string> }).headers["Content-Type"],
		).toBe("multipart/form-data");
		// A 10 MiB upload must not die on the client's default timeout.
		expect((config as { timeout: number }).timeout).toBe(0);

		// The interceptor contract: the unwrapped row, not the envelope.
		expect(created.id).toBe("a-1");
		expect(created.extract_status).toBe("ready");
	});

	it("reports upload progress only once the total is known", async () => {
		mockPost.mockResolvedValue(
			envelope({ id: "a-1", conversation_id: "c-1", file_id: "f-1" }),
		);
		const onLoaded = vi.fn();

		await uploadConversationAttachment(
			GLOBAL,
			"c-1",
			new File(["x"], "a.txt"),
			(loaded) => onLoaded(loaded),
		);

		const [, , config] = mockPost.mock.calls[0];
		const { onUploadProgress } = config as {
			onUploadProgress: (event: { loaded: number; total?: number }) => void;
		};
		onUploadProgress({ loaded: 10 });
		expect(onLoaded).not.toHaveBeenCalled();
		onUploadProgress({ loaded: 10, total: 100 });
		expect(onLoaded).toHaveBeenCalledWith(10);
		expect(mockPost.mock.calls[0][0]).toBe(
			"/agents/conversations/c-1/attachments",
		);
	});

	it("lists and deletes through the same scoped path", async () => {
		mockGet.mockResolvedValue(envelope([{ id: "a-1" }]));
		await expect(listConversationAttachments(GLOBAL, "c-9")).resolves.toEqual([
			{ id: "a-1" },
		]);
		expect(mockGet).toHaveBeenCalledWith(
			"/agents/conversations/c-9/attachments",
		);

		await deleteConversationAttachment(PROJECT, "c-9", "a-1");
		expect(mockDelete).toHaveBeenCalledWith(
			"/projects/p-1/conversations/c-9/attachments/a-1",
		);
	});

	it("reads and writes the workspace policy as a whole", async () => {
		const limits = {
			blocked_extensions: ["exe"],
			max_file_bytes: ATTACHMENT_HARD_MAX_FILE_BYTES,
			max_files_per_turn: 5,
			max_turn_bytes: 40 * 1024 * 1024,
			updated_at: "2026-01-01T00:00:00Z",
		};
		mockGet.mockResolvedValue(envelope(limits));
		await expect(getAttachmentLimits()).resolves.toEqual(limits);
		expect(mockGet).toHaveBeenCalledWith("/admin/settings/attachment-limits");

		mockPut.mockResolvedValue(envelope(limits));
		await saveAttachmentLimits({
			blocked_extensions: ["exe"],
			max_file_bytes: limits.max_file_bytes,
			max_files_per_turn: 5,
			max_turn_bytes: limits.max_turn_bytes,
			presigned_enabled: true,
			presigned_max_file_bytes: 30 * 1024 * 1024,
		});
		// PUT, not PATCH: clearing the blacklist means sending an empty list.
		expect(mockPut).toHaveBeenCalledWith("/admin/settings/attachment-limits", {
			blocked_extensions: ["exe"],
			max_file_bytes: ATTACHMENT_HARD_MAX_FILE_BYTES,
			max_files_per_turn: 5,
			max_turn_bytes: 40 * 1024 * 1024,
			// Both stage-2 fields on every save: the body replaces the whole policy,
			// so omitting them would switch the direct path off whenever somebody
			// edits the file count.
			presigned_enabled: true,
			presigned_max_file_bytes: 30 * 1024 * 1024,
		});

		mockPut.mockResolvedValue(envelope(limits));
		await saveAttachmentLimits({
			blocked_extensions: [],
			max_file_bytes: 1,
			max_files_per_turn: 1,
			max_turn_bytes: 1,
		});
		expect(mockPut.mock.calls[1][1]).toMatchObject({
			presigned_enabled: false,
			presigned_max_file_bytes: 0,
		});
	});

	it("picks the transport and the ceiling the composer measures against", () => {
		const direct = {
			...ATTACHMENT_FALLBACK_LIMITS,
			presigned_enabled: true,
			presigned_max_file_bytes: 50 * 1024 * 1024,
		};
		// At or under the form's ceiling there is no reason to leave the API path.
		expect(conversationUploadTransport(1024, direct)).toBe("form");
		expect(conversationUploadTransport(direct.max_file_bytes, direct)).toBe(
			"form",
		);
		expect(conversationUploadTransport(direct.max_file_bytes + 1, direct)).toBe(
			"direct",
		);
		// Without the path the only ceiling is the form's, and a bigger file is the
		// composer's refusal rather than a request the server would reject.
		expect(
			conversationUploadTransport(
				direct.max_file_bytes + 1,
				ATTACHMENT_FALLBACK_LIMITS,
			),
		).toBe("form");
		expect(conversationUploadMaxFileBytes(ATTACHMENT_FALLBACK_LIMITS)).toBe(
			10 * 1024 * 1024,
		);
		expect(conversationUploadMaxFileBytes(direct)).toBe(50 * 1024 * 1024);
		// A policy that reports a direct ceiling below its own form ceiling cannot
		// shrink what a person may attach.
		expect(
			conversationUploadMaxFileBytes({
				...direct,
				presigned_max_file_bytes: 1024,
			}),
		).toBe(10 * 1024 * 1024);
	});

	it("sends a big file straight to the store in parts and completes it", async () => {
		const puts: string[] = [];
		mockPost.mockImplementation(async (url: string, body: unknown) => {
			if (url.endsWith("/initiate-upload")) {
				expect(body).toMatchObject({
					file_name: "clip.bin",
					content_type: "application/octet-stream",
				});
				return envelope({
					file_id: "f-9",
					is_multipart: true,
					multipart: {
						upload_id: "up-1",
						parts: [
							{ part_number: 1, upload_url: "https://store/1" },
							{ part_number: 2, upload_url: "https://store/2" },
						],
					},
				});
			}
			expect(url).toBe("/agents/conversations/c-1/attachments/complete-upload");
			expect(body).toEqual({
				file_id: "f-9",
				upload_id: "up-1",
				parts: [
					{ part_number: 1, etag: '"e1"' },
					{ part_number: 2, etag: '"e2"' },
				],
			});
			return envelope({
				id: "a-9",
				conversation_id: "c-1",
				file_id: "f-9",
				created_at: "2026-01-01T00:00:00Z",
				// The API never reads a file this big: the sandbox gets the bytes.
				extract_status: "too_large",
			});
		});
		const fetchMock = vi.fn().mockImplementation(async (url: string) => {
			puts.push(url);
			return {
				ok: true,
				status: 200,
				headers: { get: () => (url.endsWith("1") ? '"e1"' : '"e2"') },
			};
		});
		vi.stubGlobal("fetch", fetchMock);

		const onProgress = vi.fn();
		const created = await uploadConversationAttachmentDirect(
			GLOBAL,
			"c-1",
			new File([new Uint8Array(4)], "clip.bin"),
			{ onProgress },
		);

		expect(puts).toEqual(["https://store/1", "https://store/2"]);
		// Progress is reported per part, so the chip moves instead of jumping.
		expect(onProgress).toHaveBeenCalledTimes(2);
		expect(created.extract_status).toBe("too_large");
	});

	it("resumes an interrupted session without resending its accepted parts", async () => {
		mockPost.mockImplementation(async (url: string) =>
			url.endsWith("/complete-upload")
				? envelope({
						id: "a-9",
						conversation_id: "c-1",
						file_id: "f-9",
						created_at: "",
					})
				: null,
		);
		const fetchMock = vi.fn().mockResolvedValue({
			ok: true,
			part: null,
			headers: { get: () => '"e3"' },
		});
		vi.stubGlobal("fetch", fetchMock);

		await uploadConversationAttachmentDirect(
			GLOBAL,
			"c-1",
			new File([new Uint8Array(3)], "clip.bin"),
			{
				resumeFrom: {
					fileId: "f-9",
					isMultipart: true,
					uploadId: "up-1",
					parts: [
						{ part_number: 1, upload_url: "https://store/1" },
						{ part_number: 2, upload_url: "https://store/2" },
						{ part_number: 3, upload_url: "https://store/3" },
					],
					completed: { 1: '"e1"', 2: '"e2"' },
				},
			},
		);

		// No initiate round trip, one PUT, and the completion still names all three
		// parts — the store needs the whole list to assemble the object.
		expect(mockPost.mock.calls.map((call) => call[0])).toEqual([
			"/agents/conversations/c-1/attachments/complete-upload",
		]);
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			"https://store/3",
		]);
		expect(mockPost.mock.calls[0][1]).toMatchObject({
			parts: [
				{ part_number: 1, etag: '"e1"' },
				{ part_number: 2, etag: '"e2"' },
				{ part_number: 3, etag: '"e3"' },
			],
		});
	});

	it("reopens the session once when a resumed upload is no longer accepted", async () => {
		let initiate = 0;
		mockPost.mockImplementation(async (url: string) => {
			if (url.endsWith("/initiate-upload")) {
				initiate += 1;
				return envelope({
					file_id: `f-${initiate}`,
					is_multipart: true,
					multipart: {
						upload_id: `up-${initiate}`,
						parts: [
							{ part_number: 1, upload_url: `https://store/${initiate}` },
						],
					},
				});
			}
			return envelope({
				id: "a-1",
				conversation_id: "c-1",
				file_id: `f-${initiate}`,
				created_at: "",
			});
		});
		const fetchMock = vi
			.fn()
			// The store has forgotten the upload id the resumed session was built on.
			.mockResolvedValueOnce({
				ok: false,
				status: 403,
				headers: { get: () => null },
			})
			.mockResolvedValueOnce({
				ok: true,
				status: 200,
				headers: { get: () => '"e1"' },
			});
		vi.stubGlobal("fetch", fetchMock);

		await expect(
			uploadConversationAttachmentDirect(
				GLOBAL,
				"c-1",
				new File([new Uint8Array(2)], "a.bin"),
				{
					resumeFrom: {
						fileId: "f-old",
						isMultipart: true,
						uploadId: "up-old",
						parts: [{ part_number: 1, upload_url: "https://store/old" }],
						completed: {},
					},
				},
			),
		).resolves.toMatchObject({ id: "a-1" });

		// Exactly one reopen — a store that refuses twice is not worth hammering —
		// and the completion names the fresh upload, not the id it rejected. The
		// resumed session itself was never re-initiated, so this is the only call.
		expect(initiate).toBe(1);
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			"https://store/old",
			"https://store/1",
		]);
		expect(mockPost.mock.calls.at(-1)?.[1]).toMatchObject({
			file_id: "f-1",
			upload_id: "up-1",
			parts: [{ part_number: 1, etag: '"e1"' }],
		});
	});

	it("reports a refused part when there was nothing to resume from", async () => {
		let initiate = 0;
		mockPost.mockImplementation(async (url: string) => {
			if (url.endsWith("/initiate-upload")) initiate += 1;
			return envelope({
				file_id: "f-1",
				is_multipart: true,
				multipart: {
					upload_id: "up-1",
					parts: [{ part_number: 1, upload_url: "https://store/1" }],
				},
			});
		});
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValue({
				ok: false,
				status: 403,
				headers: { get: () => null },
			}),
		);

		await expect(
			uploadConversationAttachmentDirect(
				GLOBAL,
				"c-1",
				new File([new Uint8Array(2)], "a.bin"),
			),
		).rejects.toThrow("part 1 rejected with 403");

		// No silent second transfer on the first attempt: the chip shows the failure,
		// and its retry starts from a clean session the user can watch.
		expect(initiate).toBe(1);
	});

	it("puts a single-part direct file with XHR so progress still arrives", async () => {
		const sent: { url: string; body: unknown }[] = [];
		mockPost.mockImplementation(async (url: string) =>
			url.endsWith("/initiate-upload")
				? envelope({
						file_id: "f-1",
						is_multipart: false,
						upload_url: "https://store/single",
					})
				: envelope({
						id: "a-1",
						conversation_id: "c-1",
						file_id: "f-1",
						created_at: "",
						extract_status: "too_large",
					}),
		);
		vi.stubGlobal("XMLHttpRequest", fakeXhr(sent));
		const onProgress = vi.fn();

		await uploadConversationAttachmentDirect(
			PROJECT,
			"c-1",
			new File(["hello"], "big.txt", { type: "text/plain" }),
			{ onProgress },
		);

		expect(sent).toEqual([
			{ url: "https://store/single", body: expect.any(File) },
		]);
		expect(onProgress).toHaveBeenCalledWith(5, 5);
		// A single PUT has no parts to name: the file id is the whole confirmation.
		expect(mockPost.mock.calls[1][1]).toEqual({ file_id: "f-1" });
		expect(mockPost.mock.calls[0][0]).toBe(
			"/projects/p-1/conversations/c-1/attachments/initiate-upload",
		);
	});

	it("matches blocked extensions on the suffix, not the bare name", () => {
		const blocked = ["exe", "ZIP"];
		expect(isBlockedUpload("report.exe", blocked)).toBe(true);
		expect(isBlockedUpload("Report.EXE", blocked)).toBe(true);
		// The list is case-insensitive both ways.
		expect(isBlockedUpload("archive.zip", blocked)).toBe(true);
		expect(isBlockedUpload("notes.md", blocked)).toBe(false);
		// A dotless file called "exe" has no extension to block.
		expect(isBlockedUpload("exe", blocked)).toBe(false);
		expect(isBlockedUpload("notes.", blocked)).toBe(false);
		expect(isBlockedUpload("a.tar.gz", ["gz"])).toBe(true);
	});

	it("turns a row into the card shape the thread renders", () => {
		const card = conversationAttachmentToChatAttachment(
			{
				id: "a-1",
				conversation_id: "c-1",
				file_id: "f-1",
				created_at: "2026-01-01T00:00:00Z",
				file: {
					id: "f-1",
					file_name: "chart.png",
					content_type: "image/png",
					file_size: 2048,
					created_at: "2026-01-01T00:00:00Z",
				},
			},
			PROJECT,
		);

		expect(card).toEqual({
			attachmentId: "a-1",
			fileId: "f-1",
			fileName: "chart.png",
			contentType: "image/png",
			fileSize: 2048,
			createdAt: "2026-01-01T00:00:00Z",
			url: conversationAttachmentContentUrl(PROJECT, "c-1", "a-1"),
		});
		expect(card.url).toBe(
			"/api/v1/projects/p-1/conversations/c-1/attachments/a-1/content",
		);
	});

	it("skips the list request while there is no dialog", () => {
		const off = conversationAttachmentsQueryOptions(PROJECT, null, true);
		expect(off.enabled).toBe(false);
		const unused = conversationAttachmentsQueryOptions(PROJECT, "c-1", false);
		expect(unused.enabled).toBe(false);
		const on = conversationAttachmentsQueryOptions(PROJECT, "c-1");
		expect(on.enabled).toBe(true);
		expect(on.queryKey).toEqual(["conversation-attachments", "p-1", "c-1"]);
	});
});
