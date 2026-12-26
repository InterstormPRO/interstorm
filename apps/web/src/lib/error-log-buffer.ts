/**
 * Small in-memory ring of recent client-side diagnostics (console errors,
 * uncaught exceptions, failed requests). An in-app error report carries a
 * snapshot of it so the admin sees what led up to the failure, not only the
 * error that was clicked.
 */

export interface ClientLogEntry {
	/** ISO-8601 timestamp of when the entry was recorded. */
	time: string;
	level: string;
	message: string;
}

/** Matches the server's own ceiling so the report body never exceeds it. */
export const MAX_CLIENT_LOG_ENTRIES = 100;
export const MAX_CLIENT_LOG_MESSAGE_LENGTH = 500;

const entries: ClientLogEntry[] = [];
let installed = false;

function clip(message: string): string {
	return message.length > MAX_CLIENT_LOG_MESSAGE_LENGTH
		? `${message.slice(0, MAX_CLIENT_LOG_MESSAGE_LENGTH - 1)}…`
		: message;
}

function stringifyArg(value: unknown): string {
	if (typeof value === "string") return value;
	if (value instanceof Error) return `${value.name}: ${value.message}`;
	try {
		const json = JSON.stringify(value);
		if (json !== undefined) return json;
	} catch {
		// Circular or otherwise unserializable — fall through to String().
	}
	try {
		return String(value);
	} catch {
		return "[unprintable]";
	}
}

/** Renders console arguments as one single-line string. */
export function formatClientLogMessage(args: unknown[]): string {
	let message: string;
	try {
		message = args.map(stringifyArg).join(" ");
	} catch {
		message = "[unprintable log message]";
	}
	return clip(message.replace(/\s+/g, " ").trim());
}

/** Records one entry, dropping the oldest once the ring is full. */
export function recordClientLog(level: string, message: string): void {
	const text = message.replace(/\s+/g, " ").trim();
	if (!text) return;
	entries.push({
		time: new Date().toISOString(),
		level: level.trim().toLowerCase() || "error",
		message: clip(text),
	});
	if (entries.length > MAX_CLIENT_LOG_ENTRIES) {
		entries.splice(0, entries.length - MAX_CLIENT_LOG_ENTRIES);
	}
}

/** Snapshot of the ring, oldest first. */
export function recentClientLogs(): ClientLogEntry[] {
	return entries.map((entry) => ({ ...entry }));
}

/** Empties the ring (used by tests). */
export function clearClientLogs(): void {
	entries.length = 0;
}

/** Drops the query string and fragment, which can carry tokens or ids. */
export function stripQuery(url: string): string {
	return url.replace(/[?#].*$/s, "");
}

/** Records a failed HTTP call in the ring with its sanitized path. */
export function recordFailedRequest(
	method: string | undefined,
	url: string | undefined,
	status: number | undefined,
	requestID?: string,
): void {
	if (!url) return;
	const parts = [
		`Request failed: ${(method ?? "GET").toUpperCase()} ${stripQuery(url)}`,
	];
	if (status !== undefined) parts.push(`HTTP ${status}`);
	if (requestID) parts.push(`request_id ${requestID}`);
	recordClientLog("error", parts.join(" — "));
}

/**
 * Starts capturing console.error, uncaught errors and unhandled rejections
 * into the ring. Idempotent; called once at app startup.
 */
export function installClientLogCapture(): void {
	if (installed || typeof window === "undefined") return;
	installed = true;

	const originalError = console.error.bind(console);
	console.error = (...args: unknown[]) => {
		recordClientLog("error", formatClientLogMessage(args));
		originalError(...args);
	};

	window.addEventListener("error", (event) => {
		const error = event.error;
		const detail =
			error instanceof Error
				? `${error.name}: ${error.message}`
				: event.message || "Unknown error";
		const where = event.filename
			? ` (${stripQuery(event.filename)}:${event.lineno}:${event.colno})`
			: "";
		recordClientLog("error", `${detail}${where}`);
	});
	window.addEventListener("unhandledrejection", (event) => {
		const reason = event.reason;
		const detail =
			reason instanceof Error
				? `${reason.name}: ${reason.message}`
				: formatClientLogMessage([reason]);
		recordClientLog("error", `Unhandled rejection: ${detail}`);
	});
}
