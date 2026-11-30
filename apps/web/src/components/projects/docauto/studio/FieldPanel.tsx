import { AlertTriangle, Check, MapPin, Sparkles, Trash2 } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Textarea } from "@/components/ui/textarea";
import type {
	DocautoField,
	DocautoFieldType,
	DocautoMarkupBlock,
	DocautoOutputFormat,
	DocautoRepeat,
} from "@/lib/docauto-api";
import type { JsonPathLeaf } from "@/lib/docauto-json";
import {
	type DocautoTextSelection,
	fieldToken,
	type MarkupCoverage,
	rowAnchorId,
	tokenFieldKey,
} from "@/lib/docauto-markup";
import { maskFromSample, normalizeWithMask } from "@/lib/docauto-mask";

interface FieldPanelProps {
	fields: DocautoField[];
	repeats: DocautoRepeat[];
	coverage: MarkupCoverage;
	activeFieldKey: string | null;
	activeBlock: DocautoMarkupBlock | null;
	selection: DocautoTextSelection | null;
	blocks: DocautoMarkupBlock[];
	outputFormat: DocautoOutputFormat;
	jsonPaths: JsonPathLeaf[];
	busy: boolean;
	onActivate: (fieldKey: string) => void;
	onMark: (
		fieldKey: string,
		blockId: string,
		offset: number,
		length: number,
	) => void;
	onUnmark: (fieldKey: string) => void;
	onSaveFields: (fields: DocautoField[]) => void;
	onMarkRepeat: (group: string, blockId: string) => void;
	onUnmarkRepeat: (group: string) => void;
	onBindPath: (fieldKey: string, path: string) => void;
}

const FIELD_TYPES: DocautoFieldType[] = ["text", "number", "date", "bool"];

function statusOf(
	key: string,
	coverage: MarkupCoverage,
): "placed" | "missing" | "duplicated" | "bound" {
	if (coverage.duplicated.includes(key)) return "duplicated";
	if (coverage.bound.includes(key)) return "bound";
	if (coverage.placed.includes(key)) return "placed";
	return "missing";
}

/**
 * The right-hand panel: which fields the draft has, and everything about the one
 * the user is working on.
 *
 * Placement (the token, the JSON path) is saved by its own request the moment it
 * happens, because it rewrites the file; the field's own settings — label, type,
 * mask, anchor, group — are a draft the user saves once, because they are one row
 * of the form.
 */
export function FieldPanel({
	fields,
	repeats,
	coverage,
	activeFieldKey,
	activeBlock,
	selection,
	blocks,
	outputFormat,
	jsonPaths,
	busy,
	onActivate,
	onMark,
	onUnmark,
	onSaveFields,
	onMarkRepeat,
	onUnmarkRepeat,
	onBindPath,
}: FieldPanelProps) {
	const { t } = useTranslation("projects");
	const active = fields.find((field) => field.key === activeFieldKey) ?? null;
	const [draft, setDraft] = useState<DocautoField | null>(active);
	const [sample, setSample] = useState("");
	const [repeatGroup, setRepeatGroup] = useState("");

	useEffect(() => {
		setDraft(active);
		setSample("");
	}, [active]);

	const token = active ? fieldToken(active) : "";
	const status = active ? statusOf(active.key, coverage) : "missing";
	const dirty =
		draft !== null &&
		active !== null &&
		JSON.stringify({ ...draft, key: active.key }) !==
			JSON.stringify({ ...active, key: active.key });

	const repeatRowId = activeBlock ? rowAnchorId(blocks, activeBlock.id) : null;
	const rowGroup =
		blocks.find((block) => block.id === repeatRowId)?.repeat ?? "";

	useEffect(() => {
		setRepeatGroup(rowGroup || draft?.repeat || "");
	}, [rowGroup, draft?.repeat]);

	const repeatOptions = useMemo(() => {
		const names = repeats.map((repeat) => repeat.name);
		if (draft?.repeat && !names.includes(draft.repeat))
			names.push(draft.repeat);
		return names;
	}, [repeats, draft?.repeat]);

	const update = (patch: Partial<DocautoField>) => {
		setDraft((current) => (current ? { ...current, ...patch } : current));
	};

	const save = () => {
		if (!draft) return;
		onSaveFields(
			fields.map((field) => (field.key === draft.key ? { ...draft } : field)),
		);
	};

	const maskPreview = draft?.mask
		? normalizeWithMask(draft.mask, sample || selection?.text || "")
		: null;

	return (
		<div className="flex h-full min-h-0 flex-col">
			<div className="border-b px-3 py-2">
				<div className="flex items-center justify-between">
					<h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">
						{t("settings.docauto.studio.fields.title")}
					</h3>
					<span className="text-xs tabular-nums text-muted-foreground">
						{t("settings.docauto.studio.fields.placedCount", {
							placed: coverage.placed.length + coverage.bound.length,
							total: fields.length,
						})}
					</span>
				</div>
			</div>

			<ScrollArea className="min-h-0 flex-1">
				<div className="divide-y">
					<ul className="max-h-56 overflow-auto">
						{fields.map((field) => {
							const state = statusOf(field.key, coverage);
							const isActive = field.key === activeFieldKey;
							return (
								<li key={field.key}>
									<button
										type="button"
										onClick={() => onActivate(field.key)}
										className={`flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs transition-colors ${
											isActive ? "bg-primary/10" : "hover:bg-muted/60"
										}`}
									>
										<span
											className={`size-1.5 shrink-0 rounded-full ${
												state === "missing"
													? "bg-muted-foreground/40"
													: state === "duplicated"
														? "bg-red-500"
														: "bg-emerald-500"
											}`}
										/>
										<span className="truncate font-medium">
											{field.label || field.key}
										</span>
										<span className="ml-auto shrink-0 font-mono text-[10px] text-muted-foreground">
											{field.repeat ? `${field.repeat}` : ""}
										</span>
									</button>
								</li>
							);
						})}
					</ul>

					{!active || !draft ? (
						<p className="px-3 py-6 text-center text-xs text-muted-foreground">
							{t("settings.docauto.studio.fields.pickField")}
						</p>
					) : (
						<div className="space-y-3 px-3 py-3">
							<div className="flex items-center justify-between gap-2">
								<div className="min-w-0">
									<p className="truncate text-sm font-semibold">
										{active.label || active.key}
									</p>
									<p className="truncate font-mono text-[11px] text-muted-foreground">
										{outputFormat === "json" ? (active.path ?? "—") : token}
									</p>
								</div>
								<Badge
									variant={status === "missing" ? "outline" : "secondary"}
									className="shrink-0"
								>
									{t(`settings.docauto.studio.fields.status.${status}`)}
								</Badge>
							</div>

							{/* Placement */}
							<div className="rounded-lg border bg-muted/20 p-2">
								<p className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
									{t("settings.docauto.studio.place.title")}
								</p>
								{selection ? (
									<p className="mb-1.5 text-xs text-muted-foreground">
										{t("settings.docauto.studio.place.selection", {
											text: selection.text.slice(0, 60),
										})}
									</p>
								) : (
									<p className="mb-1.5 text-xs text-muted-foreground">
										{t("settings.docauto.studio.place.hint")}
									</p>
								)}
								<div className="flex flex-wrap gap-1.5">
									{outputFormat === "json" ? (
										<span className="text-xs text-muted-foreground">
											{t("settings.docauto.studio.place.useJsonTree")}
										</span>
									) : (
										<>
											{selection ? (
												<Button
													size="sm"
													variant="outline"
													disabled={busy}
													onClick={() =>
														onMark(
															active.key,
															selection.blockId,
															selection.offset,
															selection.length,
														)
													}
												>
													<MapPin className="size-3.5" />
													{t("settings.docauto.studio.place.selectionAction")}
												</Button>
											) : null}
											{activeBlock ? (
												<Button
													size="sm"
													variant="outline"
													disabled={busy}
													onClick={() =>
														onMark(
															active.key,
															activeBlock.id,
															0,
															[...activeBlock.text].length,
														)
													}
												>
													<MapPin className="size-3.5" />
													{t("settings.docauto.studio.place.blockAction")}
												</Button>
											) : null}
											{status !== "missing" ? (
												<Button
													size="sm"
													variant="ghost"
													disabled={busy}
													onClick={() => onUnmark(active.key)}
												>
													<Trash2 className="size-3.5" />
													{t("settings.docauto.studio.place.remove")}
												</Button>
											) : null}
										</>
									)}
								</div>
							</div>

							{/* Field settings */}
							<div className="grid grid-cols-2 gap-2">
								<div className="col-span-2">
									<Label className="text-[11px]">
										{t("settings.docauto.studio.fields.label")}
									</Label>
									<Input
										className="h-8"
										value={draft.label ?? ""}
										onChange={(event) => update({ label: event.target.value })}
									/>
								</div>
								<div>
									<Label className="text-[11px]">
										{t("settings.docauto.studio.fields.type")}
									</Label>
									<NativeSelect
										size="sm"
										className="w-full"
										value={draft.type ?? "text"}
										onChange={(event) =>
											update({ type: event.target.value as DocautoFieldType })
										}
									>
										{FIELD_TYPES.map((type) => (
											<NativeSelectOption key={type} value={type}>
												{t(`settings.docauto.studio.fields.types.${type}`)}
											</NativeSelectOption>
										))}
									</NativeSelect>
								</div>
								<div className="flex items-end gap-2 pb-1">
									<Checkbox
										checked={draft.required ?? false}
										onCheckedChange={(checked) =>
											update({ required: checked === true })
										}
									/>
									<Label className="text-[11px]">
										{t("settings.docauto.studio.fields.required")}
									</Label>
								</div>
								<div className="col-span-2">
									<Label className="text-[11px]">
										{t("settings.docauto.studio.fields.hint")}
									</Label>
									<Textarea
										className="min-h-14 text-xs"
										value={draft.hint ?? ""}
										onChange={(event) => update({ hint: event.target.value })}
									/>
								</div>
							</div>

							{/* Mask from a sample */}
							<div className="rounded-lg border p-2">
								<div className="mb-1.5 flex items-center justify-between">
									<p className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
										{t("settings.docauto.studio.mask.title")}
									</p>
									<Button
										size="sm"
										variant="ghost"
										className="h-6 gap-1 px-1.5 text-[11px]"
										onClick={() => update({ mask: maskFromSample(sample) })}
										disabled={sample.trim() === ""}
									>
										<Sparkles className="size-3" />
										{t("settings.docauto.studio.mask.fromSample")}
									</Button>
								</div>
								<Input
									className="h-8 font-mono text-xs"
									placeholder={t(
										"settings.docauto.studio.mask.samplePlaceholder",
									)}
									value={sample}
									onChange={(event) => setSample(event.target.value)}
								/>
								<Input
									className="mt-1.5 h-8 font-mono text-xs"
									placeholder={t(
										"settings.docauto.studio.mask.maskPlaceholder",
									)}
									value={draft.mask ?? ""}
									onChange={(event) => update({ mask: event.target.value })}
								/>
								{maskPreview ? (
									<p
										className={`mt-1.5 text-[11px] ${maskPreview.ok ? "text-muted-foreground" : "text-amber-600 dark:text-amber-400"}`}
									>
										{maskPreview.ok
											? t("settings.docauto.studio.mask.preview", {
													value: maskPreview.value,
												})
											: t("settings.docauto.studio.mask.short", {
													filled: maskPreview.filled,
													total: maskPreview.total,
												})}
									</p>
								) : (
									<p className="mt-1.5 text-[11px] text-muted-foreground">
										{t("settings.docauto.studio.mask.letters")}
									</p>
								)}
							</div>

							{/* Anchor */}
							<div className="rounded-lg border p-2">
								<p className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
									{t("settings.docauto.studio.anchor.title")}
								</p>
								<div className="flex gap-1.5">
									<Input
										className="h-8 text-xs"
										placeholder={t(
											"settings.docauto.studio.anchor.labelPlaceholder",
										)}
										value={draft.anchor?.label ?? ""}
										onChange={(event) =>
											update({
												anchor: {
													label: event.target.value,
													direction: draft.anchor?.direction,
													max_distance: draft.anchor?.max_distance,
												},
											})
										}
									/>
									<NativeSelect
										size="sm"
										value={draft.anchor?.direction ?? "right"}
										onChange={(event) =>
											update({
												anchor: {
													label: draft.anchor?.label ?? "",
													direction: event.target.value as "right" | "below",
													max_distance: draft.anchor?.max_distance,
												},
											})
										}
									>
										<NativeSelectOption value="right">
											{t("settings.docauto.studio.anchor.right")}
										</NativeSelectOption>
										<NativeSelectOption value="below">
											{t("settings.docauto.studio.anchor.below")}
										</NativeSelectOption>
									</NativeSelect>
								</div>
								<p className="mt-1.5 text-[11px] text-muted-foreground">
									{t("settings.docauto.studio.anchor.hint")}
								</p>
							</div>

							{/* Repeat group of the field */}
							{outputFormat !== "json" ? (
								<div className="rounded-lg border p-2">
									<p className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
										{t("settings.docauto.studio.repeat.title")}
									</p>
									<div className="flex gap-1.5">
										<NativeSelect
											size="sm"
											className="min-w-0 flex-1"
											value={draft.repeat ?? ""}
											onChange={(event) =>
												update({ repeat: event.target.value })
											}
										>
											<NativeSelectOption value="">
												{t("settings.docauto.studio.repeat.none")}
											</NativeSelectOption>
											{repeatOptions.map((name) => (
												<NativeSelectOption key={name} value={name}>
													{name}
												</NativeSelectOption>
											))}
										</NativeSelect>
									</div>
									{activeBlock ? (
										<div className="mt-2 space-y-1.5">
											<Input
												className="h-8 font-mono text-xs"
												placeholder={t(
													"settings.docauto.studio.repeat.groupPlaceholder",
												)}
												value={repeatGroup}
												onChange={(event) => setRepeatGroup(event.target.value)}
											/>
											<div className="flex flex-wrap gap-1.5">
												<Button
													size="sm"
													variant="outline"
													disabled={busy || repeatGroup.trim() === ""}
													onClick={() =>
														repeatRowId &&
														onMarkRepeat(repeatGroup.trim(), repeatRowId)
													}
												>
													<Sparkles className="size-3.5" />
													{t("settings.docauto.studio.repeat.markRow")}
												</Button>
												{rowGroup ? (
													<Button
														size="sm"
														variant="ghost"
														disabled={busy}
														onClick={() => onUnmarkRepeat(rowGroup)}
													>
														<Trash2 className="size-3.5" />
														{t("settings.docauto.studio.repeat.clearRow")}
													</Button>
												) : null}
											</div>
											<p className="text-[11px] text-muted-foreground">
												{t("settings.docauto.studio.repeat.hint")}
											</p>
										</div>
									) : null}
								</div>
							) : null}

							{/* JSON path */}
							{outputFormat === "json" ? (
								<div className="rounded-lg border p-2">
									<p className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
										{t("settings.docauto.studio.json.path")}
									</p>
									<Input
										className="h-8 font-mono text-xs"
										placeholder="invoice.number"
										value={draft.path ?? ""}
										onChange={(event) => update({ path: event.target.value })}
									/>
									<Button
										size="sm"
										variant="outline"
										className="mt-1.5"
										disabled={busy || !(draft.path ?? "").trim()}
										onClick={() =>
											onBindPath(active.key, (draft.path ?? "").trim())
										}
									>
										<Check className="size-3.5" />
										{t("settings.docauto.studio.json.bind")}
									</Button>
									{jsonPaths.length > 0 ? (
										<p className="mt-1.5 text-[11px] text-muted-foreground">
											{t("settings.docauto.studio.json.available", {
												count: jsonPaths.length,
											})}
										</p>
									) : null}
								</div>
							) : null}

							{coverage.orphanTokens.length > 0 ? (
								<p className="flex items-start gap-1.5 text-[11px] text-amber-600 dark:text-amber-400">
									<AlertTriangle className="mt-0.5 size-3 shrink-0" />
									{t("settings.docauto.studio.fields.orphans", {
										tokens: coverage.orphanTokens.join(", "),
									})}
								</p>
							) : null}

							<Separator />
							<div className="flex items-center justify-between">
								<span className="font-mono text-[11px] text-muted-foreground">
									{activeBlock
										? activeBlock.id
										: t("settings.docauto.studio.fields.noBlock")}
								</span>
								<Button size="sm" disabled={busy || !dirty} onClick={save}>
									<Check className="size-3.5" />
									{t("settings.docauto.studio.fields.save")}
								</Button>
							</div>
							<p className="text-[11px] text-muted-foreground">
								{t("settings.docauto.studio.fields.tokenHint", {
									token: token || `{{${active.key}}}`,
								})}
							</p>
							{tokenFieldKey(token) === null && outputFormat !== "json" ? (
								<p className="text-[11px] text-amber-600 dark:text-amber-400">
									{t("settings.docauto.studio.fields.placeholderWarning")}
								</p>
							) : null}
						</div>
					)}
				</div>
			</ScrollArea>
		</div>
	);
}
