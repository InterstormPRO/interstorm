import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearClientLogs, recordClientLog } from "./error-log-buffer";
import {
	collectEnvironment,
	collectErrorReport,
	errorReportTitle,
	formatErrorDetails,
	projectIdFromPath,
	REPORT_DETAILS_MAX,
	requestIdFromError,
	submitErrorReport,
} from "./feedback";

const http = vi.hoisted(() => ({ post: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

const PROJECT_ID = "550e8400-e29b-41d4-a716-446655440000";

function apiError(overrides?: {
	status?: number;
	data?: unknown;
	headers?: Record<string, string>;
	url?: string;
}) {
	return Object.assign(new Error("boom"), {
		config: { method: "get", url: overrides?.url ?? "/tasks" },
		response: {
			status: overrides?.status ?? 500,
			data: overrides?.data ?? { error_code: "INTERNAL" },
			headers: overrides?.headers ?? { "x-request-id": "req-42" },
		},
	});
}

describe("formatErrorDetails", () => {
	it("includes message, stack, request, status, request id and response", () => {
		const text = formatErrorDetails(apiError());
		expect(text).toContain("Error: boom");
		expect(text).toContain("Request: GET /tasks");
		expect(text).toContain("HTTP status: 500");
		expect(text).toContain("Request ID: req-42");
		expect(text).toContain('"error_code":"INTERNAL"');
		expect(text).toContain("at ");
	});

	it("drops query strings and non-diagnostic response data", () => {
		const error = apiError({
			status: 400,
			url: "/tasks?token=secret#x",
			data: {
				error_code: "BAD",
				message: "nope",
				task: { title: "private task title" },
			},
		});
		const text = formatErrorDetails(error);
		expect(text).toContain("Request: GET /tasks");
		expect(text).not.toContain("secret");
		expect(text).toContain('"error_code":"BAD"');
		expect(text).not.toContain("private task title");
	});

	it("omits a response body with no diagnostic keys", () => {
		const error = apiError({ data: { rows: [1, 2] } });
		expect(formatErrorDetails(error)).not.toContain("Response:");
	});
});

describe("requestIdFromError", () => {
	it("reads the response header", () => {
		expect(requestIdFromError(apiError())).toBe("req-42");
	});

	it("falls back to the error envelope", () => {
		const error = apiError({ headers: {}, data: { request_id: "body-id" } });
		expect(requestIdFromError(error)).toBe("body-id");
	});

	it("is empty for a plain error", () => {
		expect(requestIdFromError(new Error("offline"))).toBe("");
	});
});

describe("collectErrorReport", () => {
	beforeEach(() => {
		clearClientLogs();
		window.history.pushState({}, "", "/");
	});
	afterEach(() => {
		clearClientLogs();
		window.history.pushState({}, "", "/");
	});

	it("builds the report body from an error and the page", () => {
		window.history.pushState({}, "", `/projects/${PROJECT_ID}/tasks`);
		recordClientLog("error", "Earlier console error");
		const report = collectErrorReport(apiError({ url: "/tasks?token=secret" }));
		expect(report.title).toBe("boom");
		expect(report.description).toBe("boom");
		expect(report.details).toContain("Request: GET /tasks");
		expect(report.details).not.toContain("secret");
		expect(report.area).toBe("Frontend");
		expect(report.request_id).toBe("req-42");
		expect(report.project_id).toBe(PROJECT_ID);
		expect(report.environment.page).toBe(`/projects/${PROJECT_ID}/tasks`);
		expect(report.environment.browser).toBe(window.navigator.userAgent);
		expect(report.client_logs.map((entry) => entry.message)).toContain(
			"Earlier console error",
		);
	});

	it("omits project_id outside a project page and truncates details", () => {
		const error = Object.assign(new Error("kaput"), {
			stack: "stack ".repeat(5000),
		});
		const report = collectErrorReport(error);
		expect(report.project_id).toBeUndefined();
		expect(report.details.length).toBe(REPORT_DETAILS_MAX);
		expect(report.request_id).toBe("");
	});

	it("collapses whitespace in the title and falls back for empty messages", () => {
		expect(errorReportTitle(new Error("line one\n\tline two"))).toBe(
			"line one line two",
		);
		expect(errorReportTitle(new Error(""))).toBe("Unexpected error");
	});
});

describe("environment helpers", () => {
	it("describes the page without its query string", () => {
		window.history.pushState({}, "", "/home?token=secret");
		const env = collectEnvironment();
		expect(env.page).toBe("/home");
		expect(env.language).toBe(window.navigator.language);
		expect(env.viewport).toBe(`${window.innerWidth}x${window.innerHeight}`);
		window.history.pushState({}, "", "/");
	});

	it("recognises a project path", () => {
		expect(projectIdFromPath(`/projects/${PROJECT_ID}`)).toBe(PROJECT_ID);
		expect(projectIdFromPath(`/projects/${PROJECT_ID}/tasks`)).toBe(PROJECT_ID);
		expect(projectIdFromPath("/projects/not-a-uuid/tasks")).toBeUndefined();
		expect(projectIdFromPath("/home")).toBeUndefined();
	});
});

describe("submitErrorReport", () => {
	it("posts the report and returns the queued id", async () => {
		http.post.mockReset();
		http.post.mockResolvedValue({ data: { data: { id: "report-1" } } });
		await expect(submitErrorReport(new Error("kaput"))).resolves.toBe(
			"report-1",
		);
		expect(http.post).toHaveBeenCalledWith(
			"/feedback/reports",
			expect.objectContaining({ title: "kaput", area: "Frontend" }),
		);
	});
});
