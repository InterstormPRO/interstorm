import { describe, expect, it } from "vitest";
import {
	encodeAskAnswers,
	extractAskAnswers,
	extractAskQuestion,
	isAskQuestionTool,
	mergeAskQuestions,
	parseAskAnswers,
	parseAskQuestion,
	parseAskQuestions,
	parseAskQuestionsFromCall,
	parseAskQuestionText,
	splitAskAnswers,
} from "./ask-question";

const askBlock = (payload: unknown) => ({
	type: "codeBlock",
	props: { language: "interstorm-ask" },
	content: [{ type: "text", text: JSON.stringify(payload) }],
});

describe("ask-question", () => {
	it("recognises prefixed tool names", () => {
		expect(isAskQuestionTool("mcp__interstorm__ask_user_question")).toBe(true);
		// Some runtimes title-case the name and drop the separators.
		expect(isAskQuestionTool("mcp: interstorm  ask user question")).toBe(true);
		expect(isAskQuestionTool("Bash")).toBe(false);
	});

	it("parses string and object options", () => {
		expect(
			parseAskQuestion({
				question: " Q? ",
				options: ["A", { label: "B", description: "d" }, 3, { label: "" }],
				multiSelect: true,
			}),
		).toEqual({
			question: "Q?",
			options: [{ label: "A" }, { label: "B", description: "d" }],
			multiSelect: true,
		});
		expect(parseAskQuestion({ question: "Q?", options: [] })).toBeNull();
		expect(parseAskQuestionText("not json")).toBeNull();
	});

	it("reads a batch and the legacy single form", () => {
		expect(
			parseAskQuestions({
				type: "interstorm-ask-question",
				question: "Legacy?",
				options: ["A"],
				questions: [
					{ question: "Format?", options: ["PDF", "DOCX"] },
					{ question: "Deadline?", options: ["1 day"], multiSelect: true },
				],
			}),
		).toEqual([
			{
				question: "Format?",
				options: [{ label: "PDF" }, { label: "DOCX" }],
				multiSelect: false,
			},
			{
				question: "Deadline?",
				options: [{ label: "1 day" }],
				multiSelect: true,
			},
		]);
		// An older MCP build sent only question/options: one question, one card.
		expect(
			parseAskQuestions({
				type: "interstorm-ask-question",
				question: "Legacy?",
				options: ["A"],
			}).map((q) => q.question),
		).toEqual(["Legacy?"]);
	});

	it("merges the questions of several calls into one card", () => {
		const one = {
			question: "A?",
			options: [{ label: "x" }],
			multiSelect: false,
		};
		const two = {
			question: "B?",
			options: [{ label: "y" }],
			multiSelect: false,
		};
		expect(
			mergeAskQuestions([[one, two], [one], null]).map((q) => q.question),
		).toEqual(["A?", "B?"]);
	});

	it("extracts the questions from comment blocks", () => {
		const blocks = [
			{ type: "paragraph", content: [{ type: "text", text: "hi" }] },
			askBlock({
				type: "interstorm-ask-question",
				question: "Q?",
				options: [{ label: "A" }],
			}),
		];
		const found = extractAskQuestion(blocks);
		expect(found?.asks.map((q) => q.question)).toEqual(["Q?"]);
		expect(found?.rest).toEqual([blocks[0]]);
		expect(
			extractAskQuestion([
				{ type: "codeBlock", content: [{ type: "text", text: "{}" }] },
			]),
		).toBeNull();
	});

	it("falls back to the payload echoed in the tool result", () => {
		const result = `Question shown.\n\n\`\`\`interstorm-ask\n${JSON.stringify({
			type: "interstorm-ask-question",
			question: "Test 123?",
			options: [{ label: "Test 1" }],
			questions: [
				{ question: "Test 123?", options: [{ label: "Test 1" }] },
				{ question: "Test 456?", options: [{ label: "Test 2" }] },
			],
		})}\n\`\`\``;
		expect(
			parseAskQuestionsFromCall("{}", result)?.map((q) => q.question),
		).toEqual(["Test 123?", "Test 456?"]);
		expect(parseAskQuestionsFromCall(undefined, "nothing")).toBeNull();
	});
});

describe("ask-question answers", () => {
	it("round-trips a batch through the message encoding", () => {
		const answers = [
			{ question: "Format?", answer: "PDF" },
			{ question: "Deadline?", answer: null },
		];
		const text = encodeAskAnswers(answers);
		expect(text).toMatch(/^```interstorm-ask-answer\n/);
		expect(parseAskAnswers(text)).toEqual(answers);
		expect(splitAskAnswers(`before\n${text}\nafter`)).toEqual({
			answers,
			rest: "before\n\nafter",
		});
		expect(encodeAskAnswers([])).toBe("");
	});

	it("leaves a hand-typed reply as prose", () => {
		expect(parseAskAnswers("PDF, and make it quick")).toBeNull();
		expect(splitAskAnswers("PDF").rest).toBe("PDF");
		// A payload with no usable row is not an answer message either.
		expect(
			parseAskAnswers(
				'```interstorm-ask-answer\n{"type":"interstorm-ask-answer","answers":[]}\n```',
			),
		).toBeNull();
		expect(
			parseAskAnswers(
				'```interstorm-ask-answer\n{"type":"other","answers":[{"question":"Q","answer":"A"}]}\n```',
			),
		).toBeNull();
	});

	it("reads the answers back out of a reply comment's blocks", () => {
		const blocks = [
			{
				type: "paragraph",
				content: [{ type: "text", text: "@agent" }],
			},
			{
				type: "codeBlock",
				props: { language: "interstorm-ask-answer" },
				content: [
					{
						type: "text",
						text: JSON.stringify({
							type: "interstorm-ask-answer",
							answers: [{ question: "Format?", answer: "PDF" }],
						}),
					},
				],
			},
		];
		const found = extractAskAnswers(blocks);
		expect(found?.answers).toEqual([{ question: "Format?", answer: "PDF" }]);
		expect(found?.rest).toEqual([blocks[0]]);
		expect(
			extractAskAnswers([askBlock({ type: "interstorm-ask-question" })]),
		).toBeNull();
	});
});
