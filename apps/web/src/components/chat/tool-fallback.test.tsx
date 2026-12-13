import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { parseAskAnswers } from "@/lib/ask-question";
import { ChatProvider } from "./chat-context";
import { AskGroupCard, ToolFallback } from "./tool-fallback";
import type { ChatToolCallPart } from "./types";

function baseProps(overrides: Partial<ChatToolCallPart> = {}) {
	return {
		part: {
			type: "tool-call",
			toolCallId: "tc-1",
			toolName: "list_repositories",
			argsText: "{}",
			result: "done",
			...overrides,
		} as ChatToolCallPart,
		status: { type: "complete" } as const,
	};
}

function renderCard(props: ReturnType<typeof baseProps>) {
	return render(
		<ChatProvider
			value={{ isRunning: false, lastMessageId: "m", send: () => {} }}
		>
			<ToolFallback {...props} />
		</ChatProvider>,
	);
}

function getTrigger(name: string | RegExp) {
	return screen
		.getByText(name)
		.closest('[data-slot="trace-collapsible-trigger"]') as HTMLElement;
}

describe("ToolFallback expand state", () => {
	it("keeps a tool call expanded across a remount of the same toolCallId", () => {
		const props = baseProps();
		const { unmount } = renderCard(props);

		const trigger = getTrigger(/list_repositories/i);
		expect(trigger.getAttribute("aria-expanded")).toBe("false");
		fireEvent.click(trigger);
		expect(trigger.getAttribute("aria-expanded")).toBe("true");

		// Simulates the surrounding message tree remounting this leaf (e.g. a
		// group-boundary reshape as new events stream in) — the component
		// instance is fully destroyed and a fresh one created for the same
		// tool call.
		unmount();
		renderCard(props);

		const triggerAfter = getTrigger(/list_repositories/i);
		expect(triggerAfter.getAttribute("aria-expanded")).toBe("true");
	});

	it("does not leak open state onto a different tool call", () => {
		renderCard(baseProps({ toolCallId: "tc-2", toolName: "other_tool" }));

		const trigger = getTrigger(/other_tool/i);
		expect(trigger.getAttribute("aria-expanded")).toBe("false");
	});

	it("closing collapses and forgets state for a fresh remount", () => {
		const props = baseProps({ toolCallId: "tc-3", toolName: "push_branch" });
		const { unmount } = renderCard(props);

		const trigger = getTrigger(/push_branch/i);
		fireEvent.click(trigger);
		expect(trigger.getAttribute("aria-expanded")).toBe("true");
		fireEvent.click(trigger);
		expect(trigger.getAttribute("aria-expanded")).toBe("false");

		unmount();
		renderCard(props);
		expect(getTrigger(/push_branch/i).getAttribute("aria-expanded")).toBe(
			"false",
		);
	});
});

function askPart(n: number): ChatToolCallPart {
	return {
		type: "tool-call",
		toolCallId: `ask-${n}`,
		toolName: "mcp__interstorm__ask_user_question",
		// The legacy one-question-per-call shape, as an agent that never learned
		// about questions[] still sends it.
		argsText: JSON.stringify({
			question: `Q${n}?`,
			options: [{ label: `A${n}` }],
		}),
		result: "",
	} as ChatToolCallPart;
}

function renderGroup(
	parts: ChatToolCallPart[],
	options: {
		answered?: null | { question: string; answer: string | null }[];
		active?: boolean;
	} = {},
) {
	const send = vi.fn();
	render(
		<ChatProvider value={{ isRunning: false, lastMessageId: "m", send }}>
			<AskGroupCard
				parts={parts}
				answered={options.answered ?? null}
				active={options.active ?? true}
			/>
		</ChatProvider>,
	);
	return send;
}

describe("AskGroupCard", () => {
	it("shows every question of the turn as one card", () => {
		renderGroup([askPart(1), askPart(2), askPart(3)]);
		for (const q of ["Q1?", "Q2?", "Q3?"]) {
			expect(screen.getByText(q)).toBeInTheDocument();
		}
		expect(
			screen.getAllByRole("button", { name: /Send answers/ }),
		).toHaveLength(1);
	});

	it("sends one message carrying all answers", () => {
		const send = renderGroup([askPart(1), askPart(2), askPart(3)]);
		fireEvent.click(screen.getByRole("button", { name: "A1" }));
		// A single click is not an answer for the whole batch.
		expect(send).not.toHaveBeenCalled();
		fireEvent.click(screen.getByRole("button", { name: /Send answers/ }));
		expect(send).toHaveBeenCalledTimes(1);
		expect(parseAskAnswers(String(send.mock.calls[0][0]))).toEqual([
			{ question: "Q1?", answer: "A1" },
			{ question: "Q2?", answer: null },
			{ question: "Q3?", answer: null },
		]);
	});

	it("keeps a lone question answering with one click", () => {
		const send = renderGroup([askPart(1)]);
		fireEvent.click(screen.getByRole("button", { name: "A1" }));
		expect(parseAskAnswers(String(send.mock.calls[0][0]))).toEqual([
			{ question: "Q1?", answer: "A1" },
		]);
	});

	it("renders the answers it already sent instead of a fresh card", () => {
		renderGroup([askPart(1), askPart(2)], {
			answered: [{ question: "Q1?", answer: "A1" }],
		});
		expect(screen.getByText("Q1? — A1")).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "A2" })).toBeNull();
		expect(screen.queryByRole("button", { name: /Send answers/ })).toBeNull();
	});

	it("locks the questions once the turn is no longer the answerable one", () => {
		renderGroup([askPart(1)], { active: false });
		expect(screen.getByRole("button", { name: "A1" })).toBeDisabled();
	});
});
