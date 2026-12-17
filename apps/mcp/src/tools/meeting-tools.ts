import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIMeetingClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import { formatList, formatMeeting } from "../utils/index.js";

/** Every meeting tool's name, so the dispatcher and the docs list them once. */
export const MEETING_TOOL_NAMES = new Set([
	"create_meeting",
	"list_meetings",
	"get_meeting",
]);

/** What the service trims a title to before it stores it. */
const TITLE_MAX = 200;

const CreateMeetingSchema = z.object({
	projectId: z.string().min(1),
	title: z.string().min(1).max(TITLE_MAX),
	scheduledAt: z.string().optional(),
	durationMinutes: z.number().int().min(5).max(480).optional(),
	sourceTaskId: z.string().optional(),
	description: z.string().optional(),
});

const ListMeetingsSchema = z.object({
	projectId: z.string().min(1),
	filter: z.enum(["upcoming", "live", "past", "cancelled"]).optional(),
	sourceTaskId: z.string().optional(),
	...pagingFields,
});

const GetMeetingSchema = z.object({
	projectId: z.string().min(1),
	meetingId: z.string().min(1),
});

const PROJECT_ID_PROPERTY = {
	type: "string",
	description:
		"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
} as const;

/**
 * Returns the meeting MCP tools: booking a meeting and reading what is booked.
 */
export function getMeetingTools(): Tool[] {
	return [
		{
			name: "create_meeting",
			description:
				"Book a meeting in a project — the same entry the Meetings page's Create button makes. " +
				"It is scheduled, not started: nobody is called, and the room is ready for the first person who joins. " +
				`- title: 1-${TITLE_MAX} characters, trimmed by the server.\n` +
				"- scheduledAt: RFC3339/ISO 8601 with an explicit offset (e.g. '2026-11-25T11:00:00+01:00'). Omit it for a meeting that starts now. Convert the person's own time zone into an offset rather than sending a bare local time.\n" +
				"- durationMinutes: 5 to the server's ceiling (480 by default, lowered by MEETING_MAX_DURATION_MINUTES). Omit for the default 60.\n" +
				"- sourceTaskId: the task the meeting is about; the protocol will be attached to it later. The task must belong to this same project — another project's id is refused, not silently dropped.\n" +
				"Refused before anything is created when meetings are switched off on the instance ('meetings are disabled') or when the caller's project role has no meetings:write; neither changes between retries, so say so instead of calling again.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: PROJECT_ID_PROPERTY,
					title: {
						type: "string",
						description: `What the meeting is about (${TITLE_MAX} characters at most)`,
					},
					scheduledAt: {
						type: "string",
						description:
							"RFC3339 instant with an offset, e.g. '2026-11-25T11:00:00+01:00'. Omit to start now.",
					},
					durationMinutes: {
						type: "number",
						description:
							"How long to book, 5 minutes to the server's ceiling (480 by default). Omit for 60.",
					},
					sourceTaskId: {
						type: "string",
						description:
							"The technical UUID of a task in the SAME project (see list_tasks / get_task). Where the protocol lands afterwards.",
					},
					description: {
						type: "string",
						description:
							"Context for the participants: agenda, links, what to prepare.",
					},
				},
				required: ["projectId", "title"],
			},
		},
		{
			name: "list_meetings",
			description:
				"List a project's meetings, soonest first, one page at a time. When more remain, the reply says so and gives a cursor to pass to the next call. Use it to find a meeting's id before changing or joining it.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: PROJECT_ID_PROPERTY,
					filter: {
						type: "string",
						enum: ["upcoming", "live", "past", "cancelled"],
						description:
							"Which slice to read, matching the page's tabs. Omit for everything not cancelled.",
					},
					sourceTaskId: {
						type: "string",
						description:
							"Only meetings booked out of this task (its technical UUID).",
					},
					...pagingProperties,
				},
				required: ["projectId"],
			},
		},
		{
			name: "get_meeting",
			description:
				"Read one meeting: when it is booked for, how long it runs, which task it belongs to, and how far its recording, transcript and protocol have got.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: PROJECT_ID_PROPERTY,
					meetingId: {
						type: "string",
						description:
							"The technical UUID of the meeting (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_meetings to get the meeting ID.",
					},
				},
				required: ["projectId", "meetingId"],
			},
		},
	];
}

/**
 * Handles meeting-related tool calls.
 * @param toolName - Name of the tool being called
 * @param args - Tool arguments
 * @param client - Meeting API client instance
 * @returns Tool response
 */
export async function handleMeetingTool(
	toolName: string,
	args: any,
	client: InterstormAPIMeetingClient,
): Promise<any> {
	switch (toolName) {
		case "create_meeting": {
			const {
				projectId,
				title,
				scheduledAt,
				durationMinutes,
				sourceTaskId,
				description,
			} = CreateMeetingSchema.parse(args);
			// The service trims the title and then refuses an empty one; trimming here
			// turns "   " into one actionable sentence instead of a server's
			// "invalid meeting".
			const cleanTitle = title.trim();
			if (!cleanTitle) {
				throw new Error(
					"A meeting needs a title that says what it is about. Nothing was booked.",
				);
			}
			const meeting = await client.createMeeting({
				project_id: projectId,
				title: cleanTitle,
				// An empty string means the model left the field out, and an absent
				// start or duration is the service's own "now" and "60 minutes".
				scheduled_at: scheduledAt?.trim() || null,
				duration_minutes: durationMinutes,
				source_task_id: sourceTaskId?.trim() || null,
				description: description ?? "",
			});
			return {
				content: [
					{
						type: "text",
						text:
							`Meeting booked:\n\n${formatMeeting(meeting)}\n` +
							"_It is scheduled, not live: participants join from the meeting page, and the recording has to be started there._",
					},
				],
			};
		}

		case "list_meetings": {
			const { projectId, filter, sourceTaskId, cursor, pageSize } =
				ListMeetingsSchema.parse(args);
			const page = await client.listMeetings(projectId, {
				filter,
				sourceTaskId: sourceTaskId?.trim() || undefined,
				limit: pageSize,
				cursor,
			});
			if (page.items.length === 0) {
				return {
					content: [
						{
							type: "text",
							text: filter
								? `This project has no ${filter} meetings.`
								: "This project has no meetings yet.",
						},
					],
				};
			}
			const formatted = formatList(page.items, formatMeeting);
			return {
				content: [
					{
						type: "text",
						text: `Meetings:\n\n${formatted}${moreNotice(page, "list_meetings")}`,
					},
				],
			};
		}

		case "get_meeting": {
			const { projectId, meetingId } = GetMeetingSchema.parse(args);
			const meeting = await client.getMeeting(projectId, meetingId);
			return {
				content: [
					{
						type: "text",
						text: formatMeeting(meeting),
					},
				],
			};
		}

		default:
			throw new Error(`Unknown meeting tool: ${toolName}`);
	}
}
