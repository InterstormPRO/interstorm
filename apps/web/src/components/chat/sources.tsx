"use client";

import { BookOpenIcon, ExternalLinkIcon } from "lucide-react";
import {
	createContext,
	type FC,
	type ReactNode,
	useCallback,
	useContext,
	useMemo,
	useState,
} from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	TraceCollapsible,
	TraceCollapsibleContent,
	TraceCollapsibleTrigger,
	TraceIcon,
	TraceLine,
	TraceTitle,
} from "@/components/ui/trace";
import type { ChatSource } from "@/lib/chat-sources";
import { cn } from "@/lib/utils";

type SourcesContextValue = {
	sources: readonly ChatSource[];
	open: (index: number) => void;
};

const SourcesContext = createContext<SourcesContextValue | null>(null);

/**
 * Holds one message's sources and the passage preview they open. Both the
 * markers inside the reply and the "Sources" block below it read from here, so
 * they always agree on what `[2]` means.
 */
export const SourcesProvider: FC<{
	sources: readonly ChatSource[];
	children: ReactNode;
}> = ({ sources, children }) => {
	// Kept apart from `open`: closing animates out, and the dialog still needs
	// the passage it was showing while it does.
	const [preview, setPreview] = useState<ChatSource | null>(null);
	const [open, setOpen] = useState(false);

	const openSource = useCallback(
		(index: number) => {
			const hit = sources.find((s) => s.index === index);
			if (!hit) return;
			setPreview(hit);
			setOpen(true);
		},
		[sources],
	);

	const value = useMemo(
		() => ({ sources, open: openSource }),
		[sources, openSource],
	);

	return (
		<SourcesContext.Provider value={value}>
			{children}
			<SourcePreviewDialog
				source={preview}
				open={open}
				onOpenChange={setOpen}
			/>
		</SourcesContext.Provider>
	);
};

function useSources(): SourcesContextValue | null {
	return useContext(SourcesContext);
}

/**
 * A `[n]` marker inside a reply. Clicking it previews the passage. Outside a
 * SourcesProvider (a reply rendered elsewhere, or one without sources) it
 * degrades to plain text instead of pretending to be clickable.
 */
export const SourceCitation: FC<{ index: number }> = ({ index }) => {
	const { t } = useTranslation("projects");
	const sources = useSources();
	const label = t("agents.thread.sources.citation", { index });
	if (!sources) {
		return <span className="text-xs text-muted-foreground">[{index}]</span>;
	}
	return (
		<sup>
			<button
				type="button"
				aria-label={label}
				title={label}
				onClick={() => sources.open(index)}
				className="mx-0.5 cursor-pointer rounded-sm px-0.5 align-super text-[0.7em] leading-none font-semibold text-primary underline-offset-2 outline-none hover:bg-primary/10 hover:underline focus-visible:ring-2 focus-visible:ring-ring/50"
			>
				[{index}]
			</button>
		</sup>
	);
};

/** The "Sources (3)" block: what this reply drew on, in citation order. */
export const SourcesBlock: FC<{ sources: readonly ChatSource[] }> = ({
	sources,
}) => {
	const { t } = useTranslation("projects");
	const context = useSources();
	if (sources.length === 0) return null;

	return (
		<TraceCollapsible className="mt-3">
			<TraceCollapsibleTrigger>
				<TraceLine>
					<TraceIcon>
						<BookOpenIcon />
					</TraceIcon>
					<TraceTitle>
						{t("agents.thread.sources.title", { count: sources.length })}
					</TraceTitle>
				</TraceLine>
			</TraceCollapsibleTrigger>
			<TraceCollapsibleContent>
				<ul className="flex flex-col gap-0.5">
					{sources.map((source) => (
						<li key={source.chunkId}>
							<button
								type="button"
								onClick={() => context?.open(source.index)}
								aria-label={t("agents.thread.sources.preview", {
									name: source.sourceName,
								})}
								className="flex w-full min-w-0 items-start gap-2 rounded-md px-1.5 py-1 text-left outline-none hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring/50"
							>
								<span className="shrink-0 text-xs font-semibold text-primary tabular-nums">
									[{source.index}]
								</span>
								<span className="min-w-0 flex-1">
									<span className="block truncate text-sm text-foreground">
										{source.sourceName}
									</span>
									<span className="block truncate text-xs text-muted-foreground/80">
										{source.heading
											? `${source.kbName} · ${source.heading}`
											: source.kbName}
									</span>
								</span>
								<ScoreChip score={source.score} className="mt-0.5 shrink-0" />
							</button>
						</li>
					))}
				</ul>
			</TraceCollapsibleContent>
		</TraceCollapsible>
	);
};

function ScoreChip({
	score,
	className,
}: {
	score: number;
	className?: string;
}) {
	const { t } = useTranslation("projects");
	const percent = Math.round(Math.max(0, Math.min(1, score)) * 100);
	const label = t("agents.thread.sources.score", { percent });
	return (
		<Badge
			variant="outline"
			title={label}
			aria-label={label}
			className={cn("tabular-nums", className)}
		>
			{percent}%
		</Badge>
	);
}

/**
 * The passage behind a citation. The text is the part the model was given for
 * this turn — truncated where it was truncated in the prompt — so the reader
 * sees exactly what the answer was built from.
 */
const SourcePreviewDialog: FC<{
	source: ChatSource | null;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}> = ({ source, open, onOpenChange }) => {
	const { t } = useTranslation("projects");

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-2xl">
				{source ? (
					<>
						<DialogHeader>
							<DialogTitle className="flex min-w-0 items-center gap-2">
								<span className="shrink-0 text-muted-foreground tabular-nums">
									[{source.index}]
								</span>
								<span className="min-w-0 truncate">{source.sourceName}</span>
								<ScoreChip score={source.score} className="shrink-0" />
							</DialogTitle>
							<DialogDescription className="truncate">
								{t("agents.thread.sources.previewDescription", {
									kb: source.kbName,
									chunk: source.chunkIndex + 1,
								})}
							</DialogDescription>
						</DialogHeader>

						{source.heading ? (
							<p className="text-sm font-medium text-foreground">
								{source.heading}
							</p>
						) : null}
						<div className="max-h-[55vh] overflow-auto rounded-lg border bg-muted/30 p-3 text-sm leading-relaxed whitespace-pre-wrap text-foreground">
							{source.content}
						</div>

						<DialogFooter>
							{source.sourceUrl ? (
								<a
									href={source.sourceUrl}
									target="_blank"
									rel="noreferrer noopener"
									className={buttonVariants({ variant: "ghost" })}
								>
									<ExternalLinkIcon />
									{t("agents.thread.sources.openOriginal")}
								</a>
							) : null}
							<DialogClose render={<Button variant="outline" />}>
								{t("agents.thread.sources.close")}
							</DialogClose>
						</DialogFooter>
					</>
				) : null}
			</DialogContent>
		</Dialog>
	);
};
