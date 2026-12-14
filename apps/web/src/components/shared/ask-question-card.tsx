import { CheckIcon, MessageCircleQuestionIcon } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
	type AskAnswer,
	type AskQuestion,
	formatAskAnswer,
} from "@/lib/ask-question";
import { cn } from "@/lib/utils";

interface AskQuestionCardProps {
	/** The whole batch of the turn: one question for the legacy calls, up to six
	 *  answered together. */
	asks: AskQuestion[];
	/** True once the batch has been answered (or can no longer be). */
	disabled?: boolean;
	/** The answers already sent, decoded from the conversation: rendered
	 *  read-only so the card survives a reload instead of going blank. */
	answered?: AskAnswer[] | null;
	/** Called with every question's answer; a skipped question sends null. */
	onAnswer: (answers: AskAnswer[]) => void | Promise<void>;
	className?: string;
}

/** Multiple-choice questions from an agent, answered together in one message,
 *  with a free-text escape hatch per question. */
export function AskQuestionCard({
	asks,
	disabled = false,
	answered = null,
	onAnswer,
	className,
}: AskQuestionCardProps) {
	const { t } = useTranslation("shared");
	const [picks, setPicks] = useState<Record<number, string[]>>({});
	const [others, setOthers] = useState<Record<number, string>>({});
	const [submitted, setSubmitted] = useState<AskAnswer[] | null>(null);

	if (asks.length === 0) return null;

	const locked = disabled || submitted !== null;
	// An empty `answered` means "no answers were sent for these questions", which
	// is the unanswered state rather than an answered one with no rows.
	const shown =
		submitted ?? (answered && answered.length > 0 ? answered : null);

	const answerFor = (index: number): string | null => {
		const parts = [...(picks[index] ?? []), (others[index] ?? "").trim()];
		const text = formatAskAnswer(parts.filter((p) => p));
		return text || null;
	};
	const answeredCount = asks.filter((_, i) => answerFor(i) !== null).length;

	const submit = async (answers: AskAnswer[]) => {
		if (locked || answers.every((a) => a.answer === null)) return;
		setSubmitted(answers);
		try {
			await onAnswer(answers);
		} catch {
			setSubmitted(null);
		}
	};

	const pick = (index: number, label: string) => {
		const question = asks[index];
		const next = question.multiSelect
			? (picks[index] ?? []).includes(label)
				? (picks[index] ?? []).filter((l) => l !== label)
				: [...(picks[index] ?? []), label]
			: [label];
		setPicks((prev) => ({ ...prev, [index]: next }));
		// One question on screen: a click is the whole answer, as before batching.
		if (asks.length === 1 && !question.multiSelect) {
			void submit([{ question: question.question, answer: label }]);
		}
	};

	const submitAll = () =>
		void submit(
			asks.map((question, index) => ({
				question: question.question,
				answer: answerFor(index),
			})),
		);

	return (
		<div
			data-slot="ask-question-card"
			className={cn(
				"flex w-full min-w-0 max-w-full flex-col gap-3 rounded-md border border-border/50 bg-muted/30 p-3 text-sm",
				className,
			)}
		>
			{shown ? (
				<ul className="flex flex-col gap-1">
					{asks.map((question) => {
						const picked =
							shown.find((a) => a.question === question.question)?.answer ??
							null;
						return (
							<li
								key={question.question}
								className="flex items-start gap-2 text-xs text-muted-foreground"
							>
								<CheckIcon className="mt-0.5 size-3.5 shrink-0 text-primary" />
								<span className="min-w-0 break-words">
									{t("askQuestion.answerLine", {
										question: question.question,
										answer: picked ?? t("askQuestion.skipped"),
									})}
								</span>
							</li>
						);
					})}
				</ul>
			) : (
				asks.map((question, index) => (
					<div key={question.question} className="flex flex-col gap-2">
						<p className="flex items-start gap-2 font-medium">
							<MessageCircleQuestionIcon className="mt-0.5 size-4 shrink-0 text-primary" />
							<span className="min-w-0 whitespace-pre-wrap break-words">
								{question.question}
							</span>
						</p>
						<div className="flex min-w-0 flex-col gap-1.5">
							{question.options.map((option) => {
								const isSelected = (picks[index] ?? []).includes(option.label);
								return (
									<Button
										key={option.label}
										type="button"
										size="sm"
										variant={isSelected ? "default" : "outline"}
										disabled={locked}
										aria-pressed={question.multiSelect ? isSelected : undefined}
										className="h-auto w-full min-w-0 items-start justify-start gap-2 py-1.5 text-start whitespace-normal active:scale-[0.99]"
										onClick={() => pick(index, option.label)}
									>
										{question.multiSelect && (
											<CheckIcon
												className={cn(
													"mt-0.5 size-3.5 shrink-0",
													!isSelected && "opacity-0",
												)}
											/>
										)}
										<span className="flex min-w-0 flex-1 flex-col">
											<span className="break-words">{option.label}</span>
											{option.description && (
												<span className="text-xs font-normal break-words opacity-70">
													{option.description}
												</span>
											)}
										</span>
									</Button>
								);
							})}
						</div>
						<div className="flex items-center gap-2">
							<Input
								value={others[index] ?? ""}
								onChange={(e) =>
									setOthers((prev) => ({ ...prev, [index]: e.target.value }))
								}
								disabled={locked}
								onKeyDown={(e) => {
									// Enter on the last field sends the batch; elsewhere it only
									// fills this answer in.
									if (e.key === "Enter" && index === asks.length - 1) {
										e.preventDefault();
										if (asks.length > 1) submitAll();
									}
								}}
								placeholder={t("askQuestion.otherPlaceholder")}
								className="h-8 min-w-0 flex-1 text-xs"
							/>
							{asks.length === 1 && (
								<Button
									type="button"
									size="sm"
									disabled={locked || answerFor(0) === null}
									onClick={() =>
										void submit([
											{
												question: question.question,
												answer: answerFor(0),
											},
										])
									}
									className="shrink-0"
								>
									{t("askQuestion.submit")}
								</Button>
							)}
						</div>
					</div>
				))
			)}
			{!shown && asks.length > 1 && (
				<Button
					type="button"
					size="sm"
					disabled={locked || answeredCount === 0}
					onClick={submitAll}
					className="self-start"
				>
					{t("askQuestion.submitAll", {
						answered: answeredCount,
						total: asks.length,
					})}
				</Button>
			)}
		</div>
	);
}
