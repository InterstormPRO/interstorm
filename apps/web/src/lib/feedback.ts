/**
 * Error-report intake for the in-app feedback feature. A report carries the
 * error (message, stack, failed request/response, page, browser), a snapshot
 * of the recent client log ring and the X-Request-ID of the failed request so
 * the server can attach its own log slice to the letter an admin receives.
 */

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import {
	type ClientLogEntry,
	recentClientLogs,
	stripQuery,
} from "./error-log-buffer";

/** The body of POST /feedback/reports — mirrors the server's DTO. */
export interface FeedbackReportInput {
	title: string;
	description: string;
	details: string;
	area: string;
	request_id: string;
	project_id?: string;
	environment: Record<string, string>;
	client_logs: ClientLogEntry[];
}

/** Server-side ceilings (see feedbacksvc.CreateReport). Fields are cut here
 *  so a long stack can never make the whole report fail validation. */
export const REPORT_TITLE_MAX = 200;
export const REPORT_DESCRIPTION_MAX = 4000;
export const REPORT_DETAILS_MAX = 16000;

const PROJECT_PATH =
	/^\/projects\/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(?:\/|$)/i;

function truncate(value: string, max: number): string {
	if (value.length <= max) return value;
	return `${value.slice(0, max - 1)}…`;
}

function errorStatus(error: unknown): number | undefined {
	const status = (error as { response?: { status?: unknown } })?.response
		?.status;
	return typeof status === "number" ? status : undefined;
}

function headerValue(headers: unknown, name: string): string | undefined {
	if (!headers || typeof headers !== "object") return undefined;
	const get = (headers as { get?: unknown }).get;
	if (typeof get === "function") {
		const value = (get as (key: string) => unknown).call(headers, name);
		if (typeof value === "string") return value;
	}
	for (const [key, value] of Object.entries(
		headers as Record<string, unknown>,
	)) {
		if (key.toLowerCase() === name && typeof value === "string") {
			return value;
		}
	}
	return undefined;
}

/** The server's request id for the failed call, from the response header or
 *  the error envelope. Empty when the error never reached the API. */
export function requestIdFromError(error: unknown): string {
	const response = (
		error as {
			response?: { headers?: unknown; data?: { request_id?: unknown } };
		}
	)?.response;
	const fromHeader = headerValue(response?.headers, "x-request-id")?.trim();
	if (fromHeader) return fromHeader;
	const fromBody = response?.data?.request_id;
	return typeof fromBody === "string" ? fromBody.trim() : "";
}

/** Response-body keys that describe the failure without echoing user data. */
const SAFE_RESPONSE_KEYS = [
	"error_code",
	"code",
	"error",
	"message",
	"detail",
	"status",
];

/** Keeps only diagnostic keys of an API error body, each capped in length. */
function redactResponse(data: unknown): unknown {
	if (data === null || typeof data !== "object" || Array.isArray(data)) {
		return typeof data === "string" ? data.slice(0, 200) : undefined;
	}
	const out: Record<string, unknown> = {};
	for (const key of SAFE_RESPONSE_KEYS) {
		const value = (data as Record<string, unknown>)[key];
		if (typeof value === "string") out[key] = value.slice(0, 200);
		else if (typeof value === "number" || typeof value === "boolean")
			out[key] = value;
	}
	return Object.keys(out).length > 0 ? out : undefined;
}

/** Everything useful about an error as plain text, for the "logs" field. */
export function formatErrorDetails(error: unknown): string {
	const lines: string[] = [];
	if (error instanceof Error) {
		lines.push(`${error.name}: ${error.message}`);
	} else {
		lines.push(String(error));
	}

	const response = (
		error as {
			response?: { status?: number; data?: unknown };
			config?: { method?: string; url?: string };
		}
	)?.response;
	const config = (error as { config?: { method?: string; url?: string } })
		?.config;
	if (config?.url) {
		lines.push(
			`Request: ${(config.method ?? "GET").toUpperCase()} ${stripQuery(config.url)}`,
		);
	}
	const status = errorStatus(error);
	if (status !== undefined) lines.push(`HTTP status: ${status}`);
	const requestID = requestIdFromError(error);
	if (requestID) lines.push(`Request ID: ${requestID}`);
	const safeBody = redactResponse(response?.data);
	if (safeBody !== undefined) {
		try {
			lines.push(`Response: ${JSON.stringify(safeBody)}`);
		} catch {
			// Circular or otherwise unserializable payload — skip it.
		}
	}

	if (error instanceof Error && error.stack) {
		lines.push("", error.stack);
	}
	const cause = error instanceof Error ? error.cause : undefined;
	if (cause) lines.push("", `Caused by: ${formatErrorDetails(cause)}`);
	return lines.join("\n");
}

/**
 * Non-identifying environment info: the page the user was on (path only — no
 * query string or hash, which can carry tokens), browser, language, viewport.
 */
export function collectEnvironment(): Record<string, string> {
	if (typeof window === "undefined") return {};
	return {
		page: window.location.pathname,
		browser: window.navigator.userAgent,
		language: window.navigator.language,
		viewport: `${window.innerWidth}x${window.innerHeight}`,
	};
}

/** Short report title derived from an error. */
export function errorReportTitle(error: unknown): string {
	const message =
		error instanceof Error && error.message
			? error.message
			: "Unexpected error";
	const oneLine = message.replace(/\s+/g, " ").trim();
	return truncate(oneLine, REPORT_TITLE_MAX);
}

/** The project the page URL names, if any. */
export function projectIdFromPath(pathname: string): string | undefined {
	return PROJECT_PATH.exec(pathname)?.[1];
}

/** Builds the POST /feedback/reports body from an error and the current page. */
export function collectErrorReport(error: unknown): FeedbackReportInput {
	const description =
		error instanceof Error && error.message
			? error.message
			: "Unexpected error";
	const page = typeof window !== "undefined" ? window.location.pathname : "";
	const projectId = projectIdFromPath(page);
	const requestId = requestIdFromError(error);
	return {
		title: errorReportTitle(error),
		description: truncate(description, REPORT_DESCRIPTION_MAX),
		details: truncate(formatErrorDetails(error), REPORT_DETAILS_MAX),
		area: "Frontend",
		request_id: requestId,
		...(projectId ? { project_id: projectId } : {}),
		environment: collectEnvironment(),
		client_logs: recentClientLogs(),
	};
}

/** Sends the report and returns the queued report id. */
export async function submitErrorReport(error: unknown): Promise<string> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ id: string }>
	>("/feedback/reports", collectErrorReport(error));
	return data.data.id;
}
