import { Search } from "lucide-react";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";

import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import type { DocautoField, DocautoMarkupBlock } from "@/lib/docauto-api";
import { type DocautoTextSelection, tokenFieldKey } from "@/lib/docauto-markup";
import { selectionWithin } from "./selection";

const TOKEN_RE = /(\{\{[^{}]*\}\})/;

interface StructureTreeProps {
	blocks: DocautoMarkupBlock[];
	fields: DocautoField[];
	activeBlockId: string | null;
	showTokens: boolean;
	query: string;
	onQuery: (query: string) => void;
	onSelectBlock: (blockId: string | null) => void;
	onSelectText: (selection: DocautoTextSelection | null) => void;
}

/**
 * The template as an outline of its blocks.
 *
 * It is both the fallback — when the template could not be rendered, or the text
 * layer did not line up, the editor works here and nowhere else — and the
 * precise view: a paragraph inside a table cell is easy to tell apart here and
 * impossible to click on a page that drew it 6 points tall.
 */
export function StructureTree({
	blocks,
	fields,
	activeBlockId,
	showTokens,
	query,
	onQuery,
	onSelectBlock,
	onSelectText,
}: StructureTreeProps) {
	const { t } = useTranslation("projects");
	const fieldByKey = useMemo(
		() => new Map(fields.map((field) => [field.key, field])),
		[fields],
	);
	const needle = query.trim().toLocaleLowerCase("ru-RU");
	const visible = needle
		? blocks.filter((block) =>
				block.text.toLocaleLowerCase("ru-RU").includes(needle),
			)
		: blocks;

	let previousRow: string | null = null;
	return (
		<div className="flex h-full min-h-0 flex-col">
			<div className="border-b p-2">
				<div className="relative">
					<Search className="pointer-events-none absolute left-2 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
					<Input
						value={query}
						onChange={(event) => onQuery(event.target.value)}
						placeholder={t("settings.docauto.studio.tree.search")}
						className="h-8 pl-7 text-xs"
					/>
				</div>
			</div>
			<ScrollArea className="min-h-0 flex-1">
				<div className="space-y-0.5 p-2">
					{visible.length === 0 ? (
						<p className="px-2 py-6 text-center text-xs text-muted-foreground">
							{t("settings.docauto.studio.tree.empty")}
						</p>
					) : null}
					{visible.map((block) => {
						const keys = showTokens
							? (block.tokens ?? [])
									.map(tokenFieldKey)
									.filter((key): key is string => Boolean(key))
							: [];
						const active = block.id === activeBlockId;
						const rowHeader =
							block.row && block.row !== previousRow ? block.row : null;
						previousRow = block.row ?? null;
						return (
							<div key={block.id}>
								{rowHeader ? (
									<p className="mt-2 px-1 pb-1 text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
										{t("settings.docauto.studio.tree.row", { row: rowHeader })}
										{block.repeat
											? ` · ${t("settings.docauto.studio.tree.repeats", { group: block.repeat })}`
											: ""}
									</p>
								) : null}
								<button
									type="button"
									onClick={() => onSelectBlock(block.id)}
									className={`w-full rounded-md px-2 py-1.5 text-left text-xs transition-colors ${
										active
											? "bg-primary/10 ring-1 ring-primary/40"
											: "hover:bg-muted/60"
									}`}
								>
									<span className="mr-1.5 font-mono text-[10px] text-muted-foreground">
										{block.cell ?? block.id}
									</span>
									{keys.length > 0 ? (
										<span className="mr-1.5 rounded-sm bg-amber-500/15 px-1 text-[10px] font-medium text-amber-700 dark:text-amber-400">
											{keys
												.map((key) => fieldByKey.get(key)?.label || key)
												.join(" · ")}
										</span>
									) : null}
									{/* A span of its own: the selection offsets are counted
									    against the block's text, tokens included. */}
									{/* biome-ignore lint/a11y/noStaticElementInteractions: mouse up only reads the text range the browser selected */}
									<span
										className="select-text align-baseline"
										onMouseUp={(event) => {
											const selected = selectionWithin(
												event.currentTarget,
												block.text,
											);
											if (selected) {
												onSelectText({ blockId: block.id, ...selected });
											}
										}}
									>
										{block.text === "" ? (
											<span className="italic text-muted-foreground">
												{t("settings.docauto.studio.tree.blank")}
											</span>
										) : (
											block.text.split(TOKEN_RE).map((part, index) =>
												TOKEN_RE.test(part) ? (
													<span
														// biome-ignore lint/suspicious/noArrayIndexKey: the split has no stable ids
														key={index}
														className="rounded-sm bg-amber-500/20 px-0.5 font-mono text-[11px] text-amber-800 dark:text-amber-300"
													>
														{part}
													</span>
												) : (
													// biome-ignore lint/suspicious/noArrayIndexKey: the split has no stable ids
													<span key={index}>{part}</span>
												),
											)
										)}
									</span>
								</button>
							</div>
						);
					})}
				</div>
			</ScrollArea>
		</div>
	);
}
