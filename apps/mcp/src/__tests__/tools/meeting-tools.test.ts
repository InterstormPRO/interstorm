import { describe, expect, it, vi } from "vitest";

import {
	getMeetingTools,
	handleMeetingTool,
	MEETING_TOOL_NAMES,
} from "../../tools/meeting-tools.js";

const meeting = {
	id: "m1",
	project_id: "p1",
	title: "Release review",
	description: "Go over the checklist",
	scheduled_at: "2026-11-25T11:00:00Z",
	duration_minutes: 30,
	source_task_id: "t1",
	room_name: "meeting-7f2a",
	status: "scheduled",
	recording_status: "idle",
	transcription_status: "pending",
	protocol_generation_status: "none",
	created_at: "2026-11-24T09:00:00Z",
	updated_at: "2026-11-24T09:00:00Z",
};

function makeClient(overrides: Record<string, unknown> = {}) {
	return {
		listMeetings: vi
			.fn()
			.mockResolvedValue({ items: [meeting], nextCursor: null }),
		getMeeting: vi.fn().mockResolvedValue(meeting),
		createMeeting: vi.fn().mockResolvedValue(meeting),
		...overrides,
	} as any;
}

describe("getMeetingTools", () => {
	it("offers exactly the documented tools", () => {
		const names = getMeetingTools().map((tool) => tool.name);
		expect(names).toEqual([...MEETING_TOOL_NAMES]);
	});

	it("requires a project id on every one of them", () => {
		for (const tool of getMeetingTools()) {
			expect(tool.inputSchema).toMatchObject({
				type: "object",
				required: expect.arrayContaining(["projectId"]),
			});
		}
	});

	it("tells the model where a meeting id comes from", () => {
		const get = getMeetingTools().find((tool) => tool.name === "get_meeting");
		const properties = (get?.inputSchema as any).properties;
		expect(properties.meetingId.description).toContain("list_meetings");
		expect(properties.projectId.description).toContain("list_projects");
	});
});

describe("handleMeetingTool – create_meeting", () => {
	it("sends the body the service defaults on, when only the title is given", async () => {
		const client = makeClient();
		await handleMeetingTool(
			"create_meeting",
			{ projectId: "p1", title: "Release review" },
			client,
		);

		expect(client.createMeeting).toHaveBeenCalledWith({
			project_id: "p1",
			title: "Release review",
			description: "",
			// Null start and no duration are the service's own "use the default".
			scheduled_at: null,
			duration_minutes: undefined,
			source_task_id: null,
		});
	});

	it("maps the optional arguments onto the API's field names", async () => {
		const client = makeClient();
		await handleMeetingTool(
			"create_meeting",
			{
				projectId: "p1",
				title: "Release review",
				scheduledAt: "2026-11-25T11:00:00+01:00",
				durationMinutes: 30,
				sourceTaskId: "t1",
				description: "Go over the checklist",
			},
			client,
		);

		expect(client.createMeeting).toHaveBeenCalledWith({
			project_id: "p1",
			title: "Release review",
			scheduled_at: "2026-11-25T11:00:00+01:00",
			duration_minutes: 30,
			source_task_id: "t1",
			description: "Go over the checklist",
		});
	});

	it("treats an empty string as the field being absent", async () => {
		const client = makeClient();
		await handleMeetingTool(
			"create_meeting",
			{ projectId: "p1", title: "Now", scheduledAt: "", sourceTaskId: "" },
			client,
		);

		expect(client.createMeeting).toHaveBeenCalledWith(
			expect.objectContaining({ scheduled_at: null, source_task_id: null }),
		);
	});

	it("answers with the booked meeting and says it is not live yet", async () => {
		const result = await handleMeetingTool(
			"create_meeting",
			{ projectId: "p1", title: "Release review" },
			makeClient(),
		);

		const text = result.content[0].text;
		expect(text).toContain("Meeting booked");
		expect(text).toContain("Meeting: Release review");
		expect(text).toContain("ID: m1");
		expect(text).toContain("Transcript: pending");
		expect(text).toContain("It is scheduled, not live");
	});

	it("refuses a blank title in its own words, before the server is asked", async () => {
		const client = makeClient();
		await expect(
			handleMeetingTool(
				"create_meeting",
				{ projectId: "p1", title: "   " },
				client,
			),
		).rejects.toThrow(/title/);
		expect(client.createMeeting).not.toHaveBeenCalled();
	});

	it("books with the title trimmed, so padding never reaches the card", async () => {
		const client = makeClient();
		await handleMeetingTool(
			"create_meeting",
			{ projectId: "p1", title: "  Release review  " },
			client,
		);

		expect(client.createMeeting).toHaveBeenCalledWith(
			expect.objectContaining({ title: "Release review" }),
		);
	});

	it("refuses an over-long title before the server is asked", async () => {
		const client = makeClient();
		await expect(
			handleMeetingTool(
				"create_meeting",
				{ projectId: "p1", title: "x".repeat(201) },
				client,
			),
		).rejects.toThrow();
		expect(client.createMeeting).not.toHaveBeenCalled();
	});

	it("requires a title", async () => {
		await expect(
			handleMeetingTool("create_meeting", { projectId: "p1" }, makeClient()),
		).rejects.toThrow();
	});
});

describe("handleMeetingTool – list_meetings", () => {
	it("passes the filter, the task and the paging window through", async () => {
		const client = makeClient();
		await handleMeetingTool(
			"list_meetings",
			{
				projectId: "p1",
				filter: "past",
				sourceTaskId: "t1",
				cursor: "c1",
				pageSize: 5,
			},
			client,
		);

		expect(client.listMeetings).toHaveBeenCalledWith("p1", {
			filter: "past",
			sourceTaskId: "t1",
			limit: 5,
			cursor: "c1",
		});
	});

	it("formats the page and tells the agent how to get the next one", async () => {
		const client = makeClient({
			listMeetings: vi
				.fn()
				.mockResolvedValue({ items: [meeting], nextCursor: "c2" }),
		});
		const result = await handleMeetingTool(
			"list_meetings",
			{ projectId: "p1" },
			client,
		);

		const text = result.content[0].text;
		expect(text).toContain("Meetings:");
		expect(text).toContain("Meeting: Release review");
		expect(text).toContain('call list_meetings again with cursor="c2"');
	});

	it("says there is nothing booked rather than printing an empty list", async () => {
		const client = makeClient({
			listMeetings: vi.fn().mockResolvedValue({ items: [], nextCursor: null }),
		});
		const result = await handleMeetingTool(
			"list_meetings",
			{ projectId: "p1", filter: "upcoming" },
			client,
		);

		expect(result.content[0].text).toBe(
			"This project has no upcoming meetings.",
		);
	});

	it("rejects a filter the page does not offer", async () => {
		await expect(
			handleMeetingTool(
				"list_meetings",
				{ projectId: "p1", filter: "last-week" },
				makeClient(),
			),
		).rejects.toThrow();
	});
});

describe("handleMeetingTool – get_meeting", () => {
	it("reads one meeting by project and id", async () => {
		const client = makeClient();
		const result = await handleMeetingTool(
			"get_meeting",
			{ projectId: "p1", meetingId: "m1" },
			client,
		);

		expect(client.getMeeting).toHaveBeenCalledWith("p1", "m1");
		expect(result.content[0].text).toContain("Room: meeting-7f2a");
	});

	it("keeps the description out of the way when there is none", async () => {
		const client = makeClient({
			getMeeting: vi.fn().mockResolvedValue({ ...meeting, description: "" }),
		});
		const result = await handleMeetingTool(
			"get_meeting",
			{ projectId: "p1", meetingId: "m1" },
			client,
		);

		expect(result.content[0].text).not.toContain("Description:");
	});
});

describe("handleMeetingTool – failures", () => {
	it("carries a disabled-meetings refusal out as the API said it", async () => {
		const client = makeClient({
			createMeeting: vi
				.fn()
				.mockRejectedValue(
					new Error("HTTP 409 conflict: meetings are disabled"),
				),
		});

		await expect(
			handleMeetingTool(
				"create_meeting",
				{ projectId: "p1", title: "Release review" },
				client,
			),
		).rejects.toThrow(/meetings are disabled/);
	});

	it("carries a permission failure out as the API said it", async () => {
		const client = makeClient({
			listMeetings: vi
				.fn()
				.mockRejectedValue(
					new Error("HTTP 403 forbidden: meetings:write is required"),
				),
		});

		await expect(
			handleMeetingTool("list_meetings", { projectId: "p1" }, client),
		).rejects.toThrow(/403/);
	});

	it("throws for a name outside the meeting family", async () => {
		await expect(
			handleMeetingTool("nonexistent", {}, makeClient()),
		).rejects.toThrow("Unknown meeting tool");
	});
});
