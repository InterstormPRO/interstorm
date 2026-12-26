import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	clearClientLogs,
	formatClientLogMessage,
	installClientLogCapture,
	MAX_CLIENT_LOG_ENTRIES,
	MAX_CLIENT_LOG_MESSAGE_LENGTH,
	recentClientLogs,
	recordClientLog,
	recordFailedRequest,
} from "./error-log-buffer";

describe("client log ring", () => {
	beforeEach(() => clearClientLogs());
	afterEach(() => clearClientLogs());

	it("keeps the newest entries once the ring is full", () => {
		for (let i = 0; i < MAX_CLIENT_LOG_ENTRIES + 5; i++) {
			recordClientLog("error", `entry ${i}`);
		}
		const logs = recentClientLogs();
		expect(logs).toHaveLength(MAX_CLIENT_LOG_ENTRIES);
		expect(logs[0].message).toBe("entry 5");
		expect(logs[logs.length - 1].message).toBe(
			`entry ${MAX_CLIENT_LOG_ENTRIES + 4}`,
		);
	});

	it("returns a copy, not the live ring", () => {
		recordClientLog("error", "one");
		const snapshot = recentClientLogs();
		snapshot.push({ time: "", level: "error", message: "tampered" });
		expect(recentClientLogs()).toHaveLength(1);
	});

	it("clips long messages and ignores blank ones", () => {
		recordClientLog("error", "   ");
		recordClientLog("warning", "x".repeat(MAX_CLIENT_LOG_MESSAGE_LENGTH + 50));
		const logs = recentClientLogs();
		expect(logs).toHaveLength(1);
		expect(logs[0].level).toBe("warning");
		expect(logs[0].message.length).toBe(MAX_CLIENT_LOG_MESSAGE_LENGTH);
		expect(logs[0].message.endsWith("…")).toBe(true);
	});

	it("records a failed request without its query string", () => {
		recordFailedRequest("post", "/tasks?token=secret#hash", 500, "req-1");
		const [entry] = recentClientLogs();
		expect(entry.message).toBe(
			"Request failed: POST /tasks — HTTP 500 — request_id req-1",
		);
		expect(entry.message).not.toContain("secret");
	});

	it("formats console arguments on one line", () => {
		expect(formatClientLogMessage([new Error("boom"), { a: 1 }, "extra"])).toBe(
			'Error: boom {"a":1} extra',
		);
	});

	it("captures console.error once installed", () => {
		const original = console.error;
		try {
			const spy = vi.spyOn(console, "error").mockImplementation(() => {});
			installClientLogCapture();
			console.error("something broke", { code: 5 });
			expect(spy).toHaveBeenCalled();
			expect(
				recentClientLogs().some((entry) =>
					entry.message.includes("something broke"),
				),
			).toBe(true);
		} finally {
			console.error = original;
		}
	});
});
