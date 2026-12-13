import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type {
	InterstormAPIDocClient,
	InterstormAPITaskExtendedClient,
} from "../api/index.js";

// Must match ASK_QUESTION_MARKER in apps/web/src/lib/ask-question.ts, which
// renders a comment carrying this payload as a clickable question.
const ASK_QUESTION_MARKER = "interstorm-ask-question";

// A batch is capped so the card stays answerable at a glance — the same
// ceiling interstorm-clarify recommends for clarifying questions.
const MAX_QUESTIONS = 6;
const MAX_OPTIONS = 10;

const OptionSchema = z.union([
	z.string().min(1),
	z.object({
		label: z.string().min(1),
		description: z.string().optional(),
	}),
]);

/** One question with its choices, standalone or inside `questions[]`. */
const QuestionSchema = z.object({
	question: z.string().min(1),
	options: z.array(OptionSchema).min(1).max(MAX_OPTIONS),
	multiSelect: z.boolean().optional(),
});

// Either a single question (`question` + `options`) or a batch (`questions[]`).
// The single form stays accepted because skills, agents and already-stored tool
// calls were written before batching existed and pass only it.
const AskUserQuestionSchema = z
	.object({
		question: z.string().min(1).optional(),
		options: z.array(OptionSchema).min(1).max(MAX_OPTIONS).optional(),
		multiSelect: z.boolean().optional(),
		questions: z.array(QuestionSchema).min(1).max(MAX_QUESTIONS).optional(),
		mention: z.string().optional(),
		projectId: z.string().optional(),
		taskId: z.string().optional(),
		docId: z.string().optional(),
	})
	.refine((input) => Boolean(input.questions) !== Boolean(input.question), {
		message:
			"Pass either question + options, or a questions[] batch — not both, and not neither",
	});

type AskItem = {
	question: string;
	options: { label: string; description?: string }[];
	multiSelect: boolean;
};

function toAskItem(raw: z.infer<typeof QuestionSchema>): AskItem {
	return {
		question: raw.question,
		options: raw.options.map((o) => (typeof o === "string" ? { label: o } : o)),
		multiSelect: raw.multiSelect === true,
	};
}

/** The questions to show: one item for the legacy form, N for `questions[]`. */
function askItems(input: z.infer<typeof AskUserQuestionSchema>): AskItem[] {
	if (input.questions) return input.questions.map(toAskItem);
	return [
		toAskItem({
			question: input.question ?? "",
			options: input.options ?? [],
			multiSelect: input.multiSelect,
		}),
	];
}

/** The payload the web turns into a question card. `questions` carries the
 *  batch; the first question is also spread at the top level so a web build
 *  older than batching still renders something instead of dropping the card. */
function askPayload(items: AskItem[]) {
	return { type: ASK_QUESTION_MARKER, ...items[0], questions: items };
}

const OPTION_ITEMS_SCHEMA = {
	anyOf: [
		{ type: "string" },
		{
			type: "object",
			properties: {
				label: { type: "string" },
				description: { type: "string" },
			},
			required: ["label"],
		},
	],
};

export function getAskTools(): Tool[] {
	return [
		{
			name: "ask_user_question",
			description:
				"Ask the user one or several multiple-choice questions and let them pick answers with clicks instead of typing. " +
				"Use it when you need decisions you can't make yourself (which approach, which format, confirm a risky step) and the choices are a short, known list. " +
				"Batch EVERY question you need into a single call with questions[] (up to 6): the user then answers them all in one message. " +
				"Calling this tool several times in one turn is a mistake — only the first answer gets through, the rest of the questions are lost and you have to ask again. " +
				"In a chat conversation, omit projectId/taskId/docId: the questions are shown in the chat and the user's answers arrive as their next message. " +
				"When working from a task or document, pass projectId plus taskId (or docId): all questions go into ONE comment there and the answers come back as a single reply comment that @-mentions you. " +
				"The tool returns immediately without answers — after calling it, stop and wait; do not guess an answer or keep working on the blocked part. " +
				"For one question, the legacy question + options form works too. " +
				"The user can always type a custom answer too, so don't add an 'Other' option yourself.",
			inputSchema: {
				type: "object",
				properties: {
					questions: {
						type: "array",
						description:
							"The questions to ask together, 1-6 of them. Preferred over question/options: one call, one card, one combined answer message.",
						items: {
							type: "object",
							properties: {
								question: {
									type: "string",
									description: "The complete question, ending with '?'.",
								},
								options: {
									type: "array",
									description: "2-10 short, distinct choices.",
									items: OPTION_ITEMS_SCHEMA,
								},
								multiSelect: {
									type: "boolean",
									description:
										"Allow choosing several options for this question (answers joined with commas). Default false.",
								},
							},
							required: ["question", "options"],
						},
					},
					question: {
						type: "string",
						description:
							"A single question to ask, ending with '?'. Use instead of questions when there is only one.",
					},
					options: {
						type: "array",
						description:
							"2-10 short, distinct choices for the single `question`. Each is a label string or an object with a label and an optional description explaining the trade-off.",
						items: OPTION_ITEMS_SCHEMA,
					},
					multiSelect: {
						type: "boolean",
						description:
							"For the single `question`: allow choosing several options (answers are joined with commas). Default false.",
					},
					mention: {
						type: "string",
						description:
							"Username of the person to ask (e.g. 'alice', without '@'). Only used with taskId/docId: they are @-mentioned in the comment so they get notified. Optional — when omitted, the person who started this conversation is mentioned. You do not need list_project_members for this.",
					},
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project. Only when asking on a task or document.",
					},
					taskId: {
						type: "string",
						description:
							"The technical UUID of the task to ask on. Requires projectId.",
					},
					docId: {
						type: "string",
						description:
							"The technical UUID of the document to ask on. Requires projectId.",
					},
				},
			},
		},
	];
}

/**
 * The mention for whoever started the conversation this server runs in, so a
 * question on a task/document reaches them even when the agent does not know
 * their username (and may not be allowed to list project members). Written in
 * the `@Name (id: <member id>)` form the API resolves to a real mention. The
 * member id comes from agent-runner (INTERSTORM_OWNER_MEMBER_ID): the conversation
 * itself is an owner-private chat, which the agent API does not return.
 * Undefined when there is no such person.
 */
function conversationOwnerMention(
	ownerMemberId: string | undefined,
): string | undefined {
	return ownerMemberId ? `owner (id: ${ownerMemberId})` : undefined;
}

export const ASK_TOOL_NAMES = ["ask_user_question"] as const;

export async function handleAskTool(
	toolName: string,
	args: unknown,
	taskClient: InterstormAPITaskExtendedClient,
	docClient: InterstormAPIDocClient,
	ownerMemberId: string | undefined = process.env.INTERSTORM_OWNER_MEMBER_ID ||
		undefined,
): Promise<any> {
	if (toolName !== "ask_user_question") {
		throw new Error(`Unknown ask tool: ${toolName}`);
	}
	const input = AskUserQuestionSchema.parse(args);
	const items = askItems(input);
	const label = items.length > 1 ? `${items.length} questions` : "A question";

	if (input.taskId || input.docId) {
		if (!input.projectId) {
			throw new Error("projectId is required with taskId or docId");
		}
		if (input.taskId && input.docId) {
			throw new Error("Pass either taskId or docId, not both");
		}
		// One comment for the whole batch: N comments would split the answer
		// across N reply threads and the agent would get only some of them.
		const payload = JSON.stringify(askPayload(items), null, 2);
		const mention =
			input.mention?.trim().replace(/^@/, "") ||
			conversationOwnerMention(ownerMemberId);
		const block = `\`\`\`interstorm-ask\n${payload}\n\`\`\``;
		const content = mention ? `@${mention}\n\n${block}` : block;
		if (input.taskId) {
			await taskClient.addTaskComment(input.projectId, input.taskId, {
				content,
			});
		} else if (input.docId) {
			await docClient.addDocumentComment(input.projectId, input.docId, content);
		}
		return {
			content: [
				{
					type: "text",
					text: `${label} posted as one comment. Stop now and wait: the user's answers will arrive as a reply comment that mentions you.`,
				},
			],
		};
	}

	// Some agent runtimes (e.g. Goose-wrapped CLIs) report tool input as an
	// empty object, so the chat UI could not show the question from the call
	// alone. Echo it in the result too, where it always reaches the client.
	const payload = JSON.stringify(askPayload(items));
	return {
		content: [
			{
				type: "text",
				text: `${label} shown to the user. Stop now and wait: their answers will arrive together as their next message.\n\n\`\`\`interstorm-ask\n${payload}\n\`\`\``,
			},
		],
	};
}
