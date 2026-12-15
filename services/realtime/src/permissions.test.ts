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

const mailTopics = [
	"mail.thread.created",
	"mail.thread.updated",
	"mail.message.created",
	"mail.mailbox.updated",
];

describe("mail realtime authorization", () => {
	for (const topic of mailTopics) {
		it(`routes ${topic} through the mail namespace`, () => {
			const namespace = eventNamespace(topic);
			expect(namespace).toBe("mail");
			expect(NAMESPACE_PERMISSIONS[namespace as "mail"]).toBe("mail:read");
		});
	}

	// Reading a colleague's correspondence is its own permission: holding the right to
	// answer must not be what puts a thread on someone's screen.
	it("does not grant mail events through the answer or connect permission", () => {
		expect(NAMESPACE_PERMISSIONS.mail).not.toBe("mail:write");
		expect(NAMESPACE_PERMISSIONS.mail).not.toBe("mail:connect");
	});
});

const siteTopics = [
	"site.created",
	"site.updated",
	"site.deleted",
	"site.published",
	"site.lead.created",
];

describe("site realtime authorization", () => {
	for (const topic of siteTopics) {
		it(`routes ${topic} through the sites namespace`, () => {
			const namespace = eventNamespace(topic);
			expect(namespace).toBe("sites");
			expect(NAMESPACE_PERMISSIONS[namespace as "sites"]).toBe("sites:read");
		});
	}

	// Publishing a site is a write; watching one change is a read. Holding
	// sites:write must not be what puts a site's events on someone's screen.
	it("does not grant site events through the write permission", () => {
		expect(NAMESPACE_PERMISSIONS.sites).not.toBe("sites:write");
	});
});
