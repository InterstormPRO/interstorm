import { describe, expect, it } from "bun:test";
import { eventNamespace, NAMESPACE_PERMISSIONS } from "./permissions.ts";

const meetingTopics = [
	"meeting.created",
	"meeting.updated",
	"meeting.ended",
	"meeting.recording.status",
	"meeting.transcript.ready",
	"meeting.protocol.attached",
	"meeting.invite.response",
];

describe("meeting realtime authorization", () => {
	for (const topic of meetingTopics) {
		it(`routes ${topic} through the project read namespace`, () => {
			const namespace = eventNamespace(topic);
			expect(namespace).toBe("project");
			expect(NAMESPACE_PERMISSIONS[namespace as "project"]).toBe(
				"projects:read",
			);
		});
	}

	it("does not grant meeting events through the write permission", () => {
		expect(NAMESPACE_PERMISSIONS.project).not.toBe("meetings:write");
	});
});
