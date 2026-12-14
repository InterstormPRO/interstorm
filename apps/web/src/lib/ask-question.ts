// Structured multiple-choice questions an agent asks the user through the
// `ask_user_question` MCP tool (apps/mcp/src/tools/ask-tools.ts). In a chat
// conversation the questions ride on the tool call's input; in a task/doc
// activity comment they are embedded in the comment as a fenced code block
// whose JSON body carries ASK_QUESTION_MARKER — see encode/decode below.
//
// A call carries a BATCH of up to 6 questions so the user answers everything in
// one message; the legacy single-question payload (question/options at the top
// level) is still parsed, because it is what older MCP builds and stored tool
// calls produced.

export interface AskOption {
	label: string;
	description?: string;
}

export interface AskQuestion {
	question: string;
	options: AskOption[];
	multiSelect: boolean;
}

/** One answer of a batch reply. `answer: null` means the user skipped it, which
 *  the agent is told to read as "no decision — ask again or take the default". */
export interface AskAnswer {
	question: string;
	answer: string | null;
}

export const ASK_QUESTION_MARKER = "interstorm-ask-question";
export const ASK_ANSWER_MARKER = "interstorm-ask-answer";

const ASK_TOOL_NAME = "ask_user_question";

/** Matches the MCP tool however the agent runtime prefixes it
 *  (`mcp__interstorm__ask_user_question`, `interstorm: ask_user_question`, …). */
export function isAskQuestionTool(toolName: string): boolean {
	// Some runtimes render the name as a title: "mcp: interstorm  ask user question".
	return toolName
		.toLowerCase()
		.replace(/[\s_-]+/g, "_")
		.includes(ASK_TOOL_NAME);
}

/** The questions of one ask payload: the `questions` batch when present, else
 *  the legacy top-level question. Duplicates are dropped, because several
 *  tool calls in one turn are merged into a single card. */
export function parseAskQuestions(value: unknown): AskQuestion[] {
	if (typeof value !== "object" || value === null) return [];
	const { questions } = value as Record<string, unknown>;
	if (Array.isArray(questions)) {
		const batch = dedupeQuestions(
			questions
				.map((item) => parseAskQuestion(item))
				.filter((q): q is AskQuestion => q !== null),
		);
		if (batch.length > 0) return batch;
	}
	const single = parseAskQuestion(value);
	return single ? [single] : [];
}

/** The questions for an ask-tool call: from its input when the runtime reported
 *  one, else from the payload the tool echoes in its result. */
export function parseAskQuestionsFromCall(
	argsText: string | undefined,
	result: unknown,
): AskQuestion[] | null {
	const fromArgs = argsText ? parseAskQuestions(safeJsonParse(argsText)) : [];
	if (fromArgs.length > 0) return fromArgs;
	if (typeof result !== "string") return null;
	const match = result.match(/```interstorm-ask\n([\s\S]*?)\n```/);
	if (!match) return null;
	const fromResult = parseAskQuestions(safeJsonParse(match[1]));
	return fromResult.length > 0 ? fromResult : null;
}

/** One card for the questions of several ask calls of the same turn: an agent
 *  that kept calling the tool once per question still gets a single answer
 *  message instead of N locked cards. */
export function mergeAskQuestions(
	groups: readonly (AskQuestion[] | null)[],
): AskQuestion[] {
	return dedupeQuestions(groups.flatMap((group) => group ?? []));
}

function dedupeQuestions(questions: AskQuestion[]): AskQuestion[] {
	const seen = new Set<string>();
	const out: AskQuestion[] = [];
	for (const q of questions) {
		if (seen.has(q.question)) continue;
		seen.add(q.question);
		out.push(q);
	}
	return out;
}

function parseOption(raw: unknown): AskOption | null {
	if (typeof raw === "string") {
		return raw.trim() ? { label: raw.trim() } : null;
	}
	if (typeof raw !== "object" || raw === null) return null;
	const { label, description } = raw as Record<string, unknown>;
	if (typeof label !== "string" || !label.trim()) return null;
	return {
		label: label.trim(),
		...(typeof description === "string" && description.trim()
			? { description: description.trim() }
			: {}),
	};
}

export function parseAskQuestion(value: unknown): AskQuestion | null {
	if (typeof value !== "object" || value === null) return null;
	const { question, options, multiSelect } = value as Record<string, unknown>;
	if (typeof question !== "string" || !question.trim()) return null;
	if (!Array.isArray(options)) return null;
	const parsed = options
		.map(parseOption)
		.filter((o): o is AskOption => o !== null);
	if (parsed.length === 0) return null;
	return {
		question: question.trim(),
		options: parsed,
		multiSelect: multiSelect === true,
	};
}

export function parseAskQuestionText(
	argsText: string | undefined,
): AskQuestion | null {
	if (!argsText) return null;
	return parseAskQuestion(safeJsonParse(argsText));
}

function safeJsonParse(text: string): unknown {
	try {
		return JSON.parse(text);
	} catch {
		return null;
	}
}

interface BlockLike {
	type?: unknown;
	content?: unknown;
}

function blockText(block: BlockLike): string {
	if (!Array.isArray(block.content)) return "";
	return block.content
		.map((c) => (typeof c?.text === "string" ? c.text : ""))
		.join("");
}

/** Finds the questions embedded in a comment's blocks, if any, along with the
 *  blocks that should still render as ordinary comment text. */
export function extractAskQuestion(
	blocks: unknown[] | null,
): { asks: AskQuestion[]; rest: unknown[] } | null {
	if (!Array.isArray(blocks)) return null;
	for (let i = 0; i < blocks.length; i++) {
		const block = blocks[i] as BlockLike;
		if (block?.type !== "codeBlock") continue;
		const data = safeJsonParse(blockText(block)) as Record<string, unknown>;
		if (data?.type !== ASK_QUESTION_MARKER) continue;
		const asks = parseAskQuestions(data);
		if (asks.length === 0) continue;
		return { asks, rest: blocks.filter((_, j) => j !== i) };
	}
	return null;
}

/** The BlockNote block a task/document reply comment carries the batch answers
 *  in. The agent reads the comment as Markdown, so this reaches it as a fenced
 *  `interstorm-ask-answer` block — the same shape as the chat message above. */
export function encodeAskAnswerBlock(answers: AskAnswer[]): unknown {
	return {
		type: "codeBlock",
		props: { language: ASK_ANSWER_MARKER },
		content: [
			{
				type: "text",
				text: JSON.stringify({ type: ASK_ANSWER_MARKER, answers }),
				styles: {},
			},
		],
		children: [],
	};
}

/** The answers a reply comment carries, plus the blocks to render around them.
 *  Lets the pane show a read-only answer list instead of the raw JSON. */
export function extractAskAnswers(
	blocks: unknown[] | null,
): { answers: AskAnswer[]; rest: unknown[] } | null {
	if (!Array.isArray(blocks)) return null;
	for (let i = 0; i < blocks.length; i++) {
		const block = blocks[i] as BlockLike;
		if (block?.type !== "codeBlock") continue;
		const answers =
			askAnswersFromPayload(safeJsonParse(blockText(block))) ??
			parseAskAnswers(blockText(block));
		if (!answers) continue;
		return { answers, rest: blocks.filter((_, j) => j !== i) };
	}
	return null;
}

/** The message posted when the user answers a batch: a fenced JSON block the
 *  agent parses, with no prose so nothing here depends on the UI language. */
export function encodeAskAnswers(answers: AskAnswer[]): string {
	if (answers.length === 0) return "";
	const payload = JSON.stringify({ type: ASK_ANSWER_MARKER, answers });
	return `\`\`\`${ASK_ANSWER_MARKER}\n${payload}\n\`\`\``;
}

/** The fence `encodeAskAnswers` writes. A RegExp cannot interpolate the marker,
 *  so the literal repeats it — the round-trip test keeps the two in step. */
const ASK_ANSWER_FENCE = /```interstorm-ask-answer\n([\s\S]*?)\n```/;

/** The answers the user sent back for a batch, or null for an ordinary message
 *  (a hand-typed reply stays plain text and is never decoded). */
export function parseAskAnswers(text: string | undefined): AskAnswer[] | null {
	if (!text) return null;
	const match = text.match(ASK_ANSWER_FENCE);
	if (!match) return null;
	return askAnswersFromPayload(safeJsonParse(match[1]));
}

/** The `answers` of a decoded payload, dropping malformed rows. An empty batch
 *  is no answer at all, so it reads as null like an unrelated payload. */
function askAnswersFromPayload(value: unknown): AskAnswer[] | null {
	if (typeof value !== "object" || value === null) return null;
	const { type, answers } = value as Record<string, unknown>;
	if (type !== ASK_ANSWER_MARKER || !Array.isArray(answers)) return null;
	const parsed = answers
		.map((raw): AskAnswer | null => {
			if (typeof raw !== "object" || raw === null) return null;
			const { question, answer } = raw as Record<string, unknown>;
			if (typeof question !== "string" || !question.trim()) return null;
			return {
				question: question.trim(),
				answer: typeof answer === "string" && answer.trim() ? answer : null,
			};
		})
		.filter((a): a is AskAnswer => a !== null);
	return parsed.length > 0 ? parsed : null;
}

/** Splits a user message into the answers it carries and the prose left around
 *  them, so the chat renders a compact list instead of a raw JSON block. */
export function splitAskAnswers(text: string): {
	answers: AskAnswer[] | null;
	rest: string;
} {
	const answers = parseAskAnswers(text);
	if (!answers) return { answers: null, rest: text };
	return {
		answers,
		rest: text.replace(ASK_ANSWER_FENCE, "").trim(),
	};
}

/** The reply for one question when several options are picked. */
export function formatAskAnswer(answers: string[]): string {
	return answers.join(", ");
}
