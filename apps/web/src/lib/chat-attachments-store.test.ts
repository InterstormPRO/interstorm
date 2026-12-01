import { beforeEach, describe, expect, it, vi } from "vitest";

// The tray the composer stages files in before the message goes out. What is
// worth pinning down here is the promise the UI makes to the person: a file the
// policy forbids never leaves the machine, a batch that had nowhere to go makes
// exactly one draft dialog, and only files that really arrived are named on the
// message.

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

import type {
	StagedAttachment,
	StageFilesInput,
} from "./chat-attachments-store";
import { useChatAttachmentsStore } from "./chat-attachments-store";
import type { AttachmentLimitsDto } from "./conversation-upload-api";

const LIMITS: AttachmentLimitsDto = {
	blocked_extensions: ["exe", "zip"],
	max_file_bytes: 1024 * 1024,
	max_files_per_turn: 3,
	max_turn_bytes: 2 * 1024 * 1024,
	updated_at: "",
};

// Stage 2: the same policy with the direct path on, which is what moves the
// per-file ceiling from 1 MiB to 40 MiB and the transport away from multipart.
const DIRECT: AttachmentLimitsDto = {
	...LIMITS,
	presigned_enabled: true,
	presigned_max_file_bytes: 40 * 1024 * 1024,
};

function file(name: string, bytes = 16, type = "text/plain"): File {
	return new File([new Uint8Array(bytes)], name, { type });
}

/** The store is a module-level singleton, so every case clears the tray first. */
function resetTray() {
	useChatAttachmentsStore.setState({
		items: [],
		targetKey: null,
		projectId: null,
		conversationId: null,
		isDraft: false,
		draft: null,
	});
}

/** A staged row as the store writes it, so a case can seed a chip mid-flight
 *  (the state an interrupted upload leaves behind) instead of running one. */
function staged(overrides: Partial<StagedAttachment> & { key: string }) {
	return {
		fileName: "a.bin",
		contentType: "application/octet-stream",
		fileSize: 1024,
		status: "uploading",
		loaded: 0,
		error: null,
		attachmentId: "",
		extractStatus: "",
		transport: "form",
		partsDone: 0,
		partsTotal: 0,
		file: null,
		session: null,
		...overrides,
	} satisfies StagedAttachment;
}

/** Answers every upload with a row whose id carries the file's name, so a test
 *  can read the pick order straight off `readyIds()`. */
function acceptUploads(extractStatus = "ready") {
	mockPost.mockImplementation(async (_url: string, form: FormData) => {
		const name = String((form.get("file") as File).name);
		return {
			data: {
				data: {
					id: `att-${name}`,
					conversation_id: "conv-1",
					file_id: `file-${name}`,
					created_at: "2026-01-01T00:00:00Z",
					extract_status: extractStatus,
				},
			},
		};
	});
}

/** The server's envelope-shaped refusal, as axios rejects it. */
function refuseUpload(errorCode: string) {
	mockPost.mockRejectedValue({ response: { data: { error_code: errorCode } } });
}

function stage(files: File[], input: Partial<StageFilesInput> = {}) {
	return useChatAttachmentsStore.getState().addFiles(files, {
		limits: LIMITS,
		conversationId: null,
		createConversation: async () => "draft-1",
		...input,
	});
}

beforeEach(() => {
	vi.clearAllMocks();
	resetTray();
});

describe("chat-attachments-store", () => {
	it("refuses a blocked extension without a request or a draft", async () => {
		const createConversation = vi.fn(async () => "draft-1");
		await stage([file("setup.exe")], { createConversation });

		expect(createConversation).not.toHaveBeenCalled();
		expect(mockPost).not.toHaveBeenCalled();
		expect(useChatAttachmentsStore.getState().items).toEqual([
			expect.objectContaining({ status: "failed", error: "blocked" }),
		]);
		expect(useChatAttachmentsStore.getState().readyIds()).toEqual([]);
	});

	it("refuses a file over the per-file ceiling", async () => {
		await stage([file("big.txt", 2 * 1024 * 1024)]);

		expect(mockPost).not.toHaveBeenCalled();
		expect(useChatAttachmentsStore.getState().items[0]).toEqual(
			expect.objectContaining({ status: "failed", error: "tooLarge" }),
		);
	});

	it("refuses the file that would break the count cap", async () => {
		acceptUploads();
		await stage([file("a.txt"), file("b.txt"), file("c.txt"), file("d.txt")]);

		expect(mockPost).toHaveBeenCalledTimes(3);
		expect(useChatAttachmentsStore.getState().items[3]).toEqual(
			expect.objectContaining({ fileName: "d.txt", error: "tooMany" }),
		);
	});

	it("refuses the file that would break the total cap", async () => {
		acceptUploads();
		await stage([file("a.bin", 800), file("b.bin", 800)], {
			limits: { ...LIMITS, max_turn_bytes: 1024 },
		});

		expect(mockPost).toHaveBeenCalledTimes(1);
		expect(useChatAttachmentsStore.getState().items[1]).toEqual(
			expect.objectContaining({ fileName: "b.bin", error: "turnTooLarge" }),
		);
	});

	it("makes one draft dialog for a whole batch and uploads into it", async () => {
		acceptUploads();
		const createConversation = vi.fn(async () => "draft-1");
		useChatAttachmentsStore.getState().bind("new:global", null);
		await stage([file("a.txt"), file("b.txt")], { createConversation });

		const state = useChatAttachmentsStore.getState();
		expect(createConversation).toHaveBeenCalledTimes(1);
		expect(state.conversationId).toBe("draft-1");
		expect(state.isDraft).toBe(true);
		expect(mockPost.mock.calls.map((call) => call[0])).toEqual([
			"/agents/conversations/draft-1/attachments",
			"/agents/conversations/draft-1/attachments",
		]);
		// Pick order, not completion order: the thread lists the files as named.
		expect(state.readyIds()).toEqual(["att-a.txt", "att-b.txt"]);
		expect(state.items[0].extractStatus).toBe("ready");
	});

	it("reuses the draft a previous drop is still creating", async () => {
		let releaseDraft: (id: string) => void = () => {};
		const createConversation = vi.fn(
			() =>
				new Promise<string>((resolve) => {
					releaseDraft = resolve;
				}),
		);
		useChatAttachmentsStore.getState().bind("new:global", null);

		const first = stage([file("a.txt")], { createConversation });
		await Promise.resolve();
		const second = stage([file("b.txt")], { createConversation });
		releaseDraft("draft-1");
		await Promise.all([first, second]);

		expect(createConversation).toHaveBeenCalledTimes(1);
		expect(useChatAttachmentsStore.getState().items).toHaveLength(2);
	});

	it("uses a conversation the caller already has", async () => {
		acceptUploads();
		const createConversation = vi.fn(async () => "draft-1");
		useChatAttachmentsStore.getState().bind("conv-9", "p-1");
		await stage([file("a.txt")], {
			conversationId: "conv-9",
			createConversation,
		});

		const state = useChatAttachmentsStore.getState();
		expect(createConversation).not.toHaveBeenCalled();
		expect(mockPost).toHaveBeenCalledWith(
			"/projects/p-1/conversations/conv-9/attachments",
			expect.any(FormData),
			expect.any(Object),
		);
		expect(state.isDraft).toBe(false);
		expect(state.conversationId).toBe("conv-9");
	});

	it("marks a file failed when the draft could not be created", async () => {
		await stage([file("a.txt")], {
			createConversation: async () => {
				throw new Error("nope");
			},
		});

		expect(mockPost).not.toHaveBeenCalled();
		expect(useChatAttachmentsStore.getState().items[0]).toEqual(
			expect.objectContaining({ status: "failed", error: "uploadFailed" }),
		);
	});

	it("maps a server refusal onto its own reason", async () => {
		refuseUpload("ATTACHMENT_TYPE_BLOCKED");
		await stage([file("a.txt")], { conversationId: "conv-9" });
		expect(useChatAttachmentsStore.getState().items[0]).toEqual(
			expect.objectContaining({ status: "failed", error: "blocked" }),
		);

		refuseUpload("ATTACHMENT_QUOTA_EXCEEDED");
		resetTray();
		await stage([file("b.txt")], { conversationId: "conv-9" });
		expect(useChatAttachmentsStore.getState().items[0]).toEqual(
			expect.objectContaining({ error: "tooMany" }),
		);

		mockPost.mockRejectedValue(new Error("network"));
		resetTray();
		await stage([file("c.txt")], { conversationId: "conv-9" });
		expect(useChatAttachmentsStore.getState().items[0]).toEqual(
			expect.objectContaining({ error: "uploadFailed" }),
		);
		expect(useChatAttachmentsStore.getState().readyIds()).toEqual([]);
	});

	it("reports an upload still in flight", async () => {
		let resolveUpload: (value: unknown) => void = () => {};
		mockPost.mockImplementation(
			() =>
				new Promise((resolve) => {
					resolveUpload = resolve;
				}),
		);
		useChatAttachmentsStore.getState().bind("conv-9", null);

		const pending = stage([file("a.txt")], { conversationId: "conv-9" });
		await Promise.resolve();
		expect(useChatAttachmentsStore.getState().isUploading()).toBe(true);

		resolveUpload({
			data: {
				data: {
					id: "att-a.txt",
					conversation_id: "conv-9",
					file_id: "f",
					created_at: "",
					extract_status: "none",
				},
			},
		});
		await pending;
		expect(useChatAttachmentsStore.getState().isUploading()).toBe(false);
	});

	it("keeps the tray when the surface learns its own draft id", () => {
		acceptUploads();
		useChatAttachmentsStore.getState().bind("new:global", null);
		useChatAttachmentsStore.setState({
			conversationId: "draft-1",
			isDraft: true,
			items: [
				staged({
					key: "staged-1",
					fileName: "a.txt",
					contentType: "text/plain",
					status: "ready",
					loaded: 16,
					fileSize: 16,
					attachmentId: "att-a.txt",
					extractStatus: "ready",
				}),
			],
		});

		useChatAttachmentsStore.getState().bind("draft-1", null);
		expect(useChatAttachmentsStore.getState().items).toHaveLength(1);
		expect(useChatAttachmentsStore.getState().targetKey).toBe("draft-1");

		// Any other target really is another dialog: no route moves a file.
		useChatAttachmentsStore.getState().bind("conv-9", null);
		expect(useChatAttachmentsStore.getState().items).toEqual([]);
		expect(useChatAttachmentsStore.getState().conversationId).toBeNull();
	});

	it("forgets a chip by key or by server id and drops an abandoned draft", async () => {
		acceptUploads();
		useChatAttachmentsStore.getState().bind("new:global", null);
		await stage([file("a.txt"), file("b.txt")]);
		const [first, second] = useChatAttachmentsStore.getState().items;

		useChatAttachmentsStore.getState().discard([first.key]);
		expect(useChatAttachmentsStore.getState().readyIds()).toEqual([
			"att-b.txt",
		]);
		// The dialog still holds a file, so the draft must survive the removal.
		expect(useChatAttachmentsStore.getState().isDraft).toBe(true);

		useChatAttachmentsStore.getState().discard([second.attachmentId]);
		expect(useChatAttachmentsStore.getState().items).toEqual([]);
		expect(useChatAttachmentsStore.getState().isDraft).toBe(false);
		expect(useChatAttachmentsStore.getState().conversationId).toBeNull();
	});

	it("sends a file the form cannot carry straight to the store", async () => {
		const puts: string[] = [];
		mockPost.mockImplementation(async (url: string) =>
			url.endsWith("/initiate-upload")
				? {
						data: {
							data: {
								file_id: "f-1",
								is_multipart: true,
								multipart: {
									upload_id: "u-1",
									parts: [
										{ part_number: 1, upload_url: "https://store/1" },
										{ part_number: 2, upload_url: "https://store/2" },
									],
								},
							},
						},
					}
				: {
						data: {
							data: {
								id: "att-direct",
								conversation_id: "conv-9",
								file_id: "f-1",
								created_at: "",
								extract_status: "too_large",
							},
						},
					},
		);
		vi.stubGlobal(
			"fetch",
			vi.fn().mockImplementation(async (url: string) => {
				puts.push(url);
				return {
					ok: true,
					status: 200,
					headers: { get: () => `"e-${puts.length}"` },
				};
			}),
		);
		useChatAttachmentsStore.getState().bind("conv-9", null);

		// 1.5 MiB: over the form ceiling of 1 MiB, under the direct one of 40.
		await stage([file("clip.bin", 1536 * 1024)], {
			limits: DIRECT,
			conversationId: "conv-9",
		});

		// Never a multipart POST to the attachments route: the API is asked for
		// signed URLs, the bytes go to the store, and only then is it told.
		expect(mockPost.mock.calls.map((call) => call[0])).toEqual([
			"/agents/conversations/conv-9/attachments/initiate-upload",
			"/agents/conversations/conv-9/attachments/complete-upload",
		]);
		expect(puts).toEqual(["https://store/1", "https://store/2"]);
		const item = useChatAttachmentsStore.getState().items[0];
		expect(item).toEqual(
			expect.objectContaining({
				status: "ready",
				transport: "direct",
				partsDone: 2,
				partsTotal: 2,
				attachmentId: "att-direct",
				// Too big for the inline read the extraction needs, which the chip
				// says instead of showing a silent nothing.
				extractStatus: "too_large",
				// The dialog holds the bytes: the tray has no reason to keep them.
				file: null,
				session: null,
			}),
		);
		expect(useChatAttachmentsStore.getState().readyIds()).toEqual([
			"att-direct",
		]);
	});

	it("refuses only past both ceilings", async () => {
		const createConversation = vi.fn(async () => "draft-1");
		// 25 MiB: above the form ceiling, above this policy's direct ceiling.
		const tooBig = {
			name: "big.bin",
			size: 25 * 1024 * 1024,
			type: "application/octet-stream",
		} as unknown as File;
		await stage([tooBig], {
			limits: { ...DIRECT, presigned_max_file_bytes: 20 * 1024 * 1024 },
			createConversation,
		});
		expect(mockPost).not.toHaveBeenCalled();
		expect(createConversation).not.toHaveBeenCalled();
		expect(useChatAttachmentsStore.getState().items[0]).toEqual(
			expect.objectContaining({ status: "failed", error: "tooLarge" }),
		);

		// The same file under the direct ceiling is refused by nothing: it travels.
		resetTray();
		const puts: string[] = [];
		mockPost.mockImplementation(async (url: string) =>
			url.endsWith("/initiate-upload")
				? {
						data: {
							data: {
								file_id: "f-1",
								is_multipart: false,
								upload_url: "https://store/single",
							},
						},
					}
				: {
						data: {
							data: {
								id: "att-1",
								conversation_id: "conv-9",
								file_id: "f-1",
								created_at: "",
							},
						},
					},
		);
		vi.stubGlobal(
			"XMLHttpRequest",
			class {
				status = 200;
				upload = { addEventListener: () => {} };
				open() {}
				setRequestHeader() {}
				addEventListener(_name: string, cb: () => void) {
					if (_name === "load") this.onload = cb;
				}
				onload: (() => void) | null = null;
				send() {
					puts.push("sent");
					this.onload?.();
				}
			},
		);
		useChatAttachmentsStore.getState().bind("conv-9", null);
		await stage([tooBig], {
			limits: { ...DIRECT, max_turn_bytes: 50 * 1024 * 1024 },
			conversationId: "conv-9",
		});
		expect(useChatAttachmentsStore.getState().items[0]).toEqual(
			expect.objectContaining({ status: "ready", transport: "direct" }),
		);
	});

	it("resumes an interrupted upload from the parts the store kept", async () => {
		const puts: string[] = [];
		mockPost.mockImplementation(async (url: string) =>
			url.endsWith("/initiate-upload")
				? {
						data: {
							data: {
								file_id: "f-1",
								is_multipart: true,
								multipart: {
									upload_id: "u-1",
									parts: [1, 2, 3].map((n) => ({
										part_number: n,
										upload_url: `https://store/${n}`,
									})),
								},
							},
						},
					}
				: {
						data: {
							data: {
								id: "att-1",
								conversation_id: "conv-9",
								file_id: "f-1",
								created_at: "",
							},
						},
					},
		);
		const fetchMock = vi.fn().mockImplementation(async (url: string) => {
			puts.push(url);
			// The link drops on the second part of the first attempt.
			if (puts.length === 2) {
				return { ok: false, status: 500, headers: { get: () => null } };
			}
			return { ok: true, status: 200, headers: { get: () => `"e-${url}"` } };
		});
		vi.stubGlobal("fetch", fetchMock);
		useChatAttachmentsStore.getState().bind("conv-9", null);
		const input = {
			limits: { ...DIRECT, max_turn_bytes: 50 * 1024 * 1024 },
			conversationId: "conv-9",
			createConversation: async () => "conv-9",
		};

		await stage([file("clip.bin", 6 * 1024 * 1024)], input);
		const key = useChatAttachmentsStore.getState().items[0].key;
		expect(useChatAttachmentsStore.getState().items[0]).toEqual(
			expect.objectContaining({
				status: "failed",
				error: "uploadFailed",
				// Part 1 is in the store, and the chip remembers it.
				partsDone: 1,
			}),
		);
		expect(puts).toEqual(["https://store/1", "https://store/2"]);

		fetchMock.mockImplementation(async (url: string) => {
			puts.push(url);
			return { ok: true, status: 200, headers: { get: () => `"e-${url}"` } };
		});
		await useChatAttachmentsStore.getState().retry(key, input);

		// The retry reopened nothing and resent nothing that had landed: part 1 was
		// PUT once, and the second attempt starts at the completion of part 2.
		expect(puts.filter((url) => url === "https://store/1")).toHaveLength(1);
		expect(puts.slice(2)).toEqual(["https://store/2", "https://store/3"]);
		expect(
			mockPost.mock.calls.filter((call) =>
				String(call[0]).endsWith("/initiate-upload"),
			),
		).toHaveLength(1);
		const item = useChatAttachmentsStore.getState().items[0];
		expect(item.status).toBe("ready");
		expect(item.attachmentId).toBe("att-1");
	});

	it("finishes the chip when the server says the upload already landed", async () => {
		// The state an answered-lost completion leaves behind: every part is in the
		// store, the browser never learnt the attachment id, and the retry's
		// completion is refused as no longer pending. That is a finished upload.
		const fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);
		mockPost.mockImplementation(async (url: string) =>
			url.endsWith("/complete-upload")
				? Promise.reject({
						response: {
							data: { error_code: "ATTACHMENT_UPLOAD_NOT_PENDING" },
						},
					})
				: Promise.reject(new Error("unexpected request")),
		);
		mockGet.mockResolvedValue({
			data: {
				data: [
					{
						id: "att-late",
						conversation_id: "conv-9",
						file_id: "f-9",
						created_at: "",
						extract_status: "too_large",
					},
				],
			},
		});
		useChatAttachmentsStore.setState({
			targetKey: "conv-9",
			conversationId: "conv-9",
			items: [
				staged({
					key: "staged-1",
					status: "failed",
					error: "uploadFailed",
					transport: "direct",
					file: file("clip.bin", 64),
					partsTotal: 1,
					session: {
						fileId: "f-9",
						isMultipart: true,
						uploadId: "u-9",
						parts: [{ part_number: 1, upload_url: "https://store/1" }],
						completed: { 1: '"e1"' },
					},
				}),
			],
		});

		await useChatAttachmentsStore.getState().retry("staged-1", {
			limits: DIRECT,
			conversationId: "conv-9",
			createConversation: async () => "conv-9",
		});

		expect(fetchMock).not.toHaveBeenCalled();
		const item = useChatAttachmentsStore.getState().items[0];
		expect(item.status).toBe("ready");
		expect(item.attachmentId).toBe("att-late");
		expect(mockGet).toHaveBeenCalledWith(
			"/agents/conversations/conv-9/attachments",
		);
	});
});
