import { describe, expect, it, vi } from "vitest";
import { getAskTools, handleAskTool } from "../../tools/ask-tools.js";

function makeClients() {
	return {
		task: { addTaskComment: vi.fn().mockResolvedValue({}) } as any,
		doc: { addDocumentComment: vi.fn().mockResolvedValue({}) } as any,
	};
}

describe("ask_user_question", () => {
	it("is registered", () => {
		expect(getAskTools().map((t) => t.name)).toEqual(["ask_user_question"]);
	});

	it("posts nothing in chat mode", async () => {
		const { task, doc } = makeClients();
		const res = await handleAskTool(
			"ask_user_question",
			{ question: "Which?", options: ["A", "B"] },
			task,
			doc,
		);
		expect(res.content[0].text).toMatch(/next message/);
		expect(res.content[0].text).toMatch(/```interstorm-ask\n.*"Which\?"/);
		expect(task.addTaskComment).not.toHaveBeenCalled();
	});

	it("posts a task comment carrying the question payload", async () => {
		const { task, doc } = makeClients();
		await handleAskTool(
			"ask_user_question",
			{
				question: "Which?",
				options: ["A", { label: "B", description: "slower" }],
				multiSelect: true,
				projectId: "p1",
				taskId: "t1",
			},
			task,
			doc,
		);
		const [projectId, taskId, input] = task.addTaskComment.mock.calls[0];
		expect([projectId, taskId]).toEqual(["p1", "t1"]);
		expect(input.content).toMatch(/^```interstorm-ask\n/);
		const json = JSON.parse(input.content.split("\n").slice(1, -1).join("\n"));
		// The first question is duplicated at the top level so a web build older
		// than batching still renders the card.
		expect(json).toEqual({
			type: "interstorm-ask-question",
			question: "Which?",
			options: [{ label: "A" }, { label: "B", description: "slower" }],
			multiSelect: true,
			questions: [
				{
					question: "Which?",
					options: [{ label: "A" }, { label: "B", description: "slower" }],
					multiSelect: true,
				},
			],
		});
	});

	it("puts a whole batch into one comment", async () => {
		const { task, doc } = makeClients();
		const res = await handleAskTool(
			"ask_user_question",
			{
				questions: [
					{ question: "Format?", options: ["PDF", "DOCX"] },
					{
						question: "Who signs?",
						options: [{ label: "Alice" }, { label: "Bob" }],
					},
					{ question: "Deadline?", options: ["1 day", "1 week"] },
				],
				projectId: "p1",
				taskId: "t1",
			},
			task,
			doc,
		);
		expect(task.addTaskComment).toHaveBeenCalledTimes(1);
		const content: string = task.addTaskComment.mock.calls[0][2].content;
		const json = JSON.parse(content.split("\n").slice(1, -1).join("\n"));
		expect(json.questions.map((q: { question: string }) => q.question)).toEqual(
			["Format?", "Who signs?", "Deadline?"],
		);
		expect(res.content[0].text).toMatch(/3 questions posted as one comment/);
	});

	it("asks for all answers in one message in chat mode", async () => {
		const { task, doc } = makeClients();
		const res = await handleAskTool(
			"ask_user_question",
			{
				questions: [
					{ question: "Format?", options: ["PDF", "DOCX"] },
					{ question: "Deadline?", options: ["1 day", "1 week"] },
				],
			},
			task,
			doc,
		);
		expect(res.content[0].text).toMatch(/2 questions shown to the user/);
		const json = JSON.parse(
			res.content[0].text.split("```interstorm-ask\n")[1].split("\n```")[0],
		);
		expect(json.questions).toHaveLength(2);
		// The legacy fields carry the first question, not a merged mush.
		expect(json.question).toBe("Format?");
	});

	it("rejects both forms and neither form", async () => {
		const { task, doc } = makeClients();
		await expect(
			handleAskTool(
				"ask_user_question",
				{
					question: "Q?",
					options: ["A"],
					questions: [{ question: "R?", options: ["B"] }],
				},
				task,
				doc,
			),
		).rejects.toThrow(/not both/);
		await expect(
			handleAskTool("ask_user_question", {}, task, doc),
		).rejects.toThrow(/not both, and not neither/);
	});

	it("caps a batch at six questions", async () => {
		const { task, doc } = makeClients();
		const questions = Array.from({ length: 7 }, (_, i) => ({
			question: `Q${i}?`,
			options: ["A"],
		}));
		await expect(
			handleAskTool("ask_user_question", { questions }, task, doc),
		).rejects.toThrow();
		expect(task.addTaskComment).not.toHaveBeenCalled();
	});

	it("mentions the conversation's owner when no mention is given", async () => {
		const { task, doc } = makeClients();
		await handleAskTool(
			"ask_user_question",
			{ question: "Q?", options: ["A"], projectId: "p1", docId: "d1" },
			task,
			doc,
			"m-1",
		);
		expect(doc.addDocumentComment.mock.calls[0][2]).toMatch(
			/^@owner \(id: m-1\)\n\n```interstorm-ask\n/,
		);
	});

	it("posts without a mention when the owner is unknown", async () => {
		const { task, doc } = makeClients();
		await handleAskTool(
			"ask_user_question",
			{ question: "Q?", options: ["A"], projectId: "p1", taskId: "t1" },
			task,
			doc,
			undefined,
		);
		expect(task.addTaskComment.mock.calls[0][2].content).toMatch(
			/^```interstorm-ask\n/,
		);
	});

	it("posts a doc comment for docId", async () => {
		const { task, doc } = makeClients();
		await handleAskTool(
			"ask_user_question",
			{ question: "Which?", options: ["A"], projectId: "p1", docId: "d1" },
			task,
			doc,
		);
		expect(doc.addDocumentComment).toHaveBeenCalledWith(
			"p1",
			"d1",
			expect.stringContaining("interstorm-ask-question"),
		);
		expect(task.addTaskComment).not.toHaveBeenCalled();
	});

	it("prepends an @mention when asked", async () => {
		const { task, doc } = makeClients();
		await handleAskTool(
			"ask_user_question",
			{
				question: "Q?",
				options: ["A"],
				projectId: "p1",
				taskId: "t1",
				mention: "@alice",
			},
			task,
			doc,
		);
		expect(task.addTaskComment.mock.calls[0][2].content).toMatch(
			/^@alice\n\n```interstorm-ask\n/,
		);
	});

	it("requires projectId with taskId", async () => {
		const { task, doc } = makeClients();
		await expect(
			handleAskTool(
				"ask_user_question",
				{ question: "Q?", options: ["A"], taskId: "t1" },
				task,
			),
		).rejects.toThrow(/projectId/);
	});
});
