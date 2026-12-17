import type {
	CreateMeetingInput,
	InterstormConfig,
	Meeting,
	MeetingListResult,
	SuccessEnvelope,
} from "../types/index.js";
import { formatApiRequestError } from "../utils/index.js";
import { LIST_PAGE_SIZE, type Page, toPage } from "./paginate.js";

/**
 * API client for project meetings: the calendar entries a project holds, the
 * one meeting behind a room, and the recording/transcription state attached to
 * it.
 *
 * These are the same project routes the Meetings page uses, so the
 * `meetings:write` project action decides what an agent may do here exactly as
 * it decides what the UI's buttons do. Nothing starts a call: creating a
 * meeting books it, and a person (or an agent told to) joins it afterwards.
 */

/** Query the meetings list accepts. */
export interface MeetingQuery {
	/** "upcoming", "live", "past", "cancelled" — as the page's tabs name them. */
	filter?: string;
	/** Only meetings booked out of one task. */
	sourceTaskId?: string;
	limit?: number;
	cursor?: string;
}

export class InterstormAPIMeetingClient {
	private config: InterstormConfig;

	constructor(config: InterstormConfig) {
		this.config = config;
	}

	private async request(
		method: string,
		path: string,
		body?: unknown,
	): Promise<any> {
		const url = `${this.config.baseURL}${path}`;
		const options: RequestInit = {
			method,
			headers: {
				"Content-Type": "application/json",
				"X-API-Key": this.config.apiKey,
			},
		};
		if (body !== undefined) {
			options.body = JSON.stringify(body);
		}

		const response = await fetch(url, options);
		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}
		if (response.status === 204) {
			return undefined;
		}

		const jsonResponse = await response.json();

		// Every endpoint answers inside a SuccessEnvelope; a failure arrives with
		// a non-2xx status, which the branch above already turned into an error.
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<any>;
			if (envelope.success) {
				return envelope.data;
			}
		}

		return jsonResponse;
	}

	/**
	 * GET /api/v1/projects/{id}/meetings/ — one page of the project's meetings,
	 * soonest first. The server caps a page at 100 and falls back to 30 when the
	 * limit is out of range, so `limit` here is a request, not a guarantee.
	 */
	async listMeetings(
		projectId: string,
		query: MeetingQuery = {},
	): Promise<Page<Meeting>> {
		const params = new URLSearchParams();
		if (query.filter) params.set("filter", query.filter);
		if (query.sourceTaskId) params.set("source_task_id", query.sourceTaskId);
		params.set("limit", String(query.limit ?? LIST_PAGE_SIZE));
		if (query.cursor) params.set("cursor", query.cursor);
		const response = await this.request(
			"GET",
			`/api/v1/projects/${projectId}/meetings/?${params.toString()}`,
		);
		return toPage<Meeting>(response as MeetingListResult);
	}

	/** GET /api/v1/projects/{id}/meetings/{meetingId} — one meeting. */
	async getMeeting(projectId: string, meetingId: string): Promise<Meeting> {
		return await this.request(
			"GET",
			`/api/v1/projects/${projectId}/meetings/${meetingId}`,
		);
	}

	/**
	 * POST /api/v1/projects/{id}/meetings — book a meeting. The server trims the
	 * title, defaults the duration to 60 minutes and an absent start to "now",
	 * and refuses a `source_task_id` that belongs to another project.
	 */
	async createMeeting(input: CreateMeetingInput): Promise<Meeting> {
		return await this.request(
			"POST",
			`/api/v1/projects/${input.project_id}/meetings`,
			{
				title: input.title,
				description: input.description ?? "",
				// Null start and zero duration are how the service is told "use your
				// defaults" — now, and 60 minutes.
				scheduled_at: input.scheduled_at ?? null,
				duration_minutes: input.duration_minutes ?? 0,
				source_task_id: input.source_task_id ?? null,
			},
		);
	}
}
