import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
	ArrowLeft,
	Check,
	Columns2,
	ListTree,
	Loader2,
	RotateCcw,
	Tag,
	Upload,
	WandSparkles,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useReducer, useState } from "react";
import { useTranslation } from "react-i18next";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { isForbiddenError } from "@/lib/api-error";
import {
	applyDocautoMarkupSuggestions,
	bindDocautoFieldPath,
	type DocautoField,
	type DocautoMarkupMap,
	type DocautoMarkupSuggestions,
	docautoFormQueryOptions,
	docautoMarkupQueryOptions,
	markDocautoField,
	markDocautoRepeat,
	publishDocautoForm,
	resetDocautoMarkup,
	suggestDocautoMarkup,
	unmarkDocautoField,
	unmarkDocautoRepeat,
	updateDocautoForm,
} from "@/lib/docauto-api";
import { collectJsonPaths } from "@/lib/docauto-json";
import {
	type DocautoTextSelection,
	initialMarkupState,
	markupCoverage,
	markupGaps,
	markupReducer,
} from "@/lib/docauto-markup";
import { notifyError } from "@/lib/notify";
import { AutoMarkupDialog } from "./AutoMarkupDialog";
import { FieldPanel } from "./FieldPanel";
import { JsonTreeEditor } from "./JsonTreeEditor";
import { StructureTree } from "./StructureTree";
import { selectionWithin } from "./selection";
import { TemplateCanvas } from "./TemplateCanvas";

const EMPTY_MAP: DocautoMarkupMap = {
	output_format: "docx",
	blocks: [],
	fields: [],
	repeats: [],
	preview: false,
	aligned: false,
};

/**
 * The markup Studio: one template, its blocks, and the draft's fields.
 *
 * Three panels, because marking up is three questions at once — where on the
 * page, which block exactly, and what the field is. Everything that rewrites the
 * file (a token, a repeat, a JSON path) is a request of its own; the field's
 * settings are saved as a draft. Publishing is refused here for the same reasons
 * the server refuses it.
 */
export function StudioShell({
	projectId,
	formId,
	canWrite,
}: {
	projectId: string;
	formId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const formQuery = useQuery(docautoFormQueryOptions(projectId, formId));
	const markupQuery = useQuery(docautoMarkupQueryOptions(projectId, formId));
	const [state, dispatch] = useReducer(
		markupReducer,
		EMPTY_MAP,
		initialMarkupState,
	);
	const [query, setQuery] = useState("");
	const [canvasFailed, setCanvasFailed] = useState<string | null>(null);
	const [published, setPublished] = useState<number | null>(null);
	const [missingTokens, setMissingTokens] = useState<string[]>([]);
	const [autoOpen, setAutoOpen] = useState(false);
	const [autoResult, setAutoResult] = useState<DocautoMarkupSuggestions | null>(
		null,
	);

	const markup = markupQuery.data;
	const form = formQuery.data;

	const refresh = useCallback(async () => {
		await queryClient.invalidateQueries({
			queryKey: ["projects", projectId, "docauto", "forms"],
		});
	}, [queryClient, projectId]);

	useEffect(() => {
		if (!markup) return;
		dispatch({ type: "reset" });
		const canDraw = markup.preview && markup.aligned && !canvasFailed;
		dispatch({ type: "mode", mode: canDraw ? "canvas" : "structure" });
	}, [markup, canvasFailed]);

	const onUnavailable = useCallback((message: string) => {
		setCanvasFailed(message);
	}, []);

	const mark = useMutation({
		mutationFn: (input: {
			fieldKey: string;
			blockId: string;
			offset: number;
			length: number;
		}) =>
			markDocautoField(projectId, formId, {
				field_key: input.fieldKey,
				block_id: input.blockId,
				offset: input.offset,
				length: input.length,
			}),
		onSuccess: async () => {
			dispatch({ type: "select", selection: null });
			await refresh();
		},
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.errors.action")),
	});

	const unmark = useMutation({
		mutationFn: (fieldKey: string) =>
			unmarkDocautoField(projectId, formId, fieldKey),
		onSuccess: refresh,
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.errors.action")),
	});

	const repeat = useMutation({
		mutationFn: (input: { group: string; blockId: string }) =>
			markDocautoRepeat(projectId, formId, input.group, input.blockId),
		onSuccess: refresh,
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.errors.action")),
	});

	const unrepeat = useMutation({
		mutationFn: (group: string) =>
			unmarkDocautoRepeat(projectId, formId, group),
		onSuccess: refresh,
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.errors.action")),
	});

	const bind = useMutation({
		mutationFn: (input: { fieldKey: string; path: string }) =>
			bindDocautoFieldPath(projectId, formId, input.fieldKey, input.path),
		onSuccess: refresh,
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.errors.action")),
	});

	const saveFields = useMutation({
		mutationFn: (fields: DocautoField[]) =>
			updateDocautoForm(projectId, formId, { fields }),
		onSuccess: refresh,
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.errors.action")),
	});

	const reset = useMutation({
		mutationFn: () => resetDocautoMarkup(projectId, formId),
		onSuccess: async () => {
			dispatch({ type: "reset" });
			await refresh();
		},
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.errors.reset")),
	});

	const publish = useMutation({
		mutationFn: () => publishDocautoForm(projectId, formId),
		onSuccess: async (version) => {
			setPublished(version.version);
			setMissingTokens(version.missing_template_tokens ?? []);
			await refresh();
		},
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.errors.publish")),
	});

	/** A read-only look at what the template gives away by itself. */
	const suggest = useMutation({
		mutationFn: () => suggestDocautoMarkup(projectId, formId),
		onSuccess: (result) => setAutoResult(result),
		onError: (error) => {
			setAutoOpen(false);
			notifyError(error, t("settings.docauto.studio.auto.error"));
		},
	});

	const applyAuto = useMutation({
		mutationFn: (fieldKeys: string[]) =>
			applyDocautoMarkupSuggestions(projectId, formId, fieldKeys),
		onSuccess: async () => {
			setAutoOpen(false);
			setAutoResult(null);
			await refresh();
		},
		onError: (error) =>
			notifyError(error, t("settings.docauto.studio.auto.error")),
	});

	const busy =
		// Every write below re-reads the map when it finishes, and an invalidation
		// that lands on an in-flight read is lost — so a read in flight counts as
		// busy, and no action starts against a map that is on its way.
		markupQuery.isFetching ||
		mark.isPending ||
		unmark.isPending ||
		repeat.isPending ||
		unrepeat.isPending ||
		bind.isPending ||
		saveFields.isPending ||
		reset.isPending ||
		suggest.isPending ||
		applyAuto.isPending;

	const fields = form?.fields ?? [];
	const blocks = markup?.blocks ?? [];
	const coverage = useMemo(
		() => markupCoverage(fields, blocks, markup?.output_format ?? "docx"),
		[fields, blocks, markup?.output_format],
	);
	const gaps = useMemo(
		() => (markup ? markupGaps(markup, fields, markup.repeats ?? []) : []),
		[markup, fields],
	);
	const activeBlock =
		blocks.find((block) => block.id === state.activeBlockId) ?? null;
	const jsonPaths = useMemo(
		() => collectJsonPaths(form?.json_template),
		[form?.json_template],
	);
	const isJson = (form?.output_format ?? markup?.output_format) === "json";
	const canDraw = Boolean(markup?.preview && markup?.aligned && !canvasFailed);

	const onSelectText = useCallback((selection: DocautoTextSelection | null) => {
		dispatch({ type: "select", selection });
	}, []);

	if (formQuery.isError && isForbiddenError(formQuery.error)) {
		return (
			<NoPermissionState
				icon={Columns2}
				title={t("settings.docauto.noPermission.title")}
				description={t("settings.docauto.noPermission.description")}
			/>
		);
	}

	const loading = formQuery.isPending || markupQuery.isPending;

	return (
		<div className="flex h-[calc(100vh-4rem)] min-h-0 flex-col">
			<div className="flex flex-wrap items-center gap-2 border-b px-4 py-2">
				<Link
					to="/projects/$projectId/settings"
					params={{ projectId }}
					aria-label={t("settings.docauto.studio.back")}
					title={t("settings.docauto.studio.back")}
					className={buttonVariants({ variant: "ghost", size: "icon-sm" })}
				>
					<ArrowLeft className="size-4" />
				</Link>
				<div className="min-w-0">
					<p className="truncate text-sm font-semibold">
						{form?.name ?? t("settings.docauto.studio.title")}
					</p>
					<p className="text-[11px] text-muted-foreground">
						{t("settings.docauto.studio.title")}
					</p>
				</div>
				<Badge variant="outline" className="shrink-0 text-[10px]">
					{(form?.output_format ?? "").toUpperCase()}
				</Badge>
				{form ? (
					<Badge
						variant={form.status === "published" ? "secondary" : "outline"}
						className="shrink-0 text-[10px]"
					>
						{t(`settings.docauto.status.${form.status}`)}
					</Badge>
				) : null}
				{form ? (
					<span className="text-[11px] text-muted-foreground">
						{t("settings.docauto.studio.fields.placedCount", {
							placed: coverage.placed.length + coverage.bound.length,
							total: fields.length,
						})}
					</span>
				) : null}

				<div className="ml-auto flex items-center gap-1.5">
					{canDraw ? (
						<div className="flex overflow-hidden rounded-lg border">
							<Button
								size="sm"
								variant={state.mode === "canvas" ? "secondary" : "ghost"}
								className="rounded-none"
								onClick={() => dispatch({ type: "mode", mode: "canvas" })}
							>
								<Columns2 className="size-3.5" />
								{t("settings.docauto.studio.modes.canvas")}
							</Button>
							<Button
								size="sm"
								variant={state.mode === "structure" ? "secondary" : "ghost"}
								className="rounded-none"
								onClick={() => dispatch({ type: "mode", mode: "structure" })}
							>
								<ListTree className="size-3.5" />
								{t("settings.docauto.studio.modes.structure")}
							</Button>
						</div>
					) : null}
					<Button
						size="sm"
						variant={state.showTokens ? "secondary" : "outline"}
						onClick={() =>
							dispatch({ type: "tokens", show: !state.showTokens })
						}
						title={t("settings.docauto.studio.modes.tokens")}
					>
						<Tag className="size-3.5" />
						{t("settings.docauto.studio.modes.tokens")}
					</Button>
					{canWrite ? (
						<>
							<Button
								size="sm"
								variant="outline"
								disabled={busy}
								onClick={() => {
									setAutoResult(null);
									setAutoOpen(true);
									suggest.mutate();
								}}
							>
								<WandSparkles className="size-3.5" />
								{t("settings.docauto.studio.auto.button")}
							</Button>
							<Button
								size="sm"
								variant="outline"
								disabled={busy}
								onClick={() => {
									if (
										window.confirm(t("settings.docauto.studio.resetConfirm"))
									) {
										reset.mutate();
									}
								}}
							>
								<RotateCcw className="size-3.5" />
								{t("settings.docauto.studio.reset")}
							</Button>
							<Button
								size="sm"
								disabled={busy || publish.isPending || gaps.length > 0}
								title={
									gaps.length > 0
										? t("settings.docauto.studio.publishBlocked")
										: undefined
								}
								onClick={() => publish.mutate()}
							>
								<Upload className="size-3.5" />
								{t("settings.docauto.studio.publish")}
							</Button>
						</>
					) : null}
				</div>
			</div>

			{gaps.length > 0 ? (
				<div className="flex flex-wrap items-center gap-1 border-b bg-amber-500/10 px-4 py-1.5 text-[11px] text-amber-700 dark:text-amber-400">
					<span className="font-semibold">
						{t("settings.docauto.studio.gapsTitle")}
					</span>
					{gaps.slice(0, 4).map((gap) => (
						<span key={gap} className="rounded-sm bg-amber-500/15 px-1">
							{gap}
						</span>
					))}
					{gaps.length > 4 ? <span>+{gaps.length - 4}</span> : null}
				</div>
			) : (
				<div className="flex items-center gap-1.5 border-b bg-emerald-500/10 px-4 py-1.5 text-[11px] text-emerald-700 dark:text-emerald-400">
					<Check className="size-3" />
					{t("settings.docauto.studio.ready")}
					{published ? (
						<span className="text-muted-foreground">
							{t("settings.docauto.editor.published.body", {
								version: published,
							})}
						</span>
					) : null}
				</div>
			)}

			{canvasFailed && !isJson ? (
				<div className="border-b bg-muted/40 px-4 py-1.5 text-[11px] text-muted-foreground">
					{t("settings.docauto.studio.previewUnavailable", {
						reason: canvasFailed,
					})}
				</div>
			) : null}
			{missingTokens.length > 0 ? (
				<div className="border-b bg-amber-500/10 px-4 py-1.5 text-[11px] text-amber-700 dark:text-amber-400">
					{t("settings.docauto.editor.published.missing", {
						tokens: missingTokens.join(", "),
					})}
				</div>
			) : null}

			{loading ? (
				<div className="flex flex-1 items-center justify-center text-muted-foreground">
					<Loader2 className="size-5 animate-spin" />
				</div>
			) : (
				<div className="grid min-h-0 flex-1 grid-cols-[minmax(220px,280px)_minmax(0,1fr)_minmax(300px,360px)]">
					<div className="min-h-0 border-r">
						<StructureTree
							blocks={blocks}
							fields={fields}
							activeBlockId={state.activeBlockId}
							showTokens={state.showTokens}
							query={query}
							onQuery={setQuery}
							onSelectBlock={(blockId) => dispatch({ type: "block", blockId })}
							onSelectText={onSelectText}
						/>
					</div>
					<div className="min-h-0">
						{isJson ? (
							<JsonTreeEditor
								jsonTemplate={form?.json_template}
								fields={fields}
								activeFieldKey={state.activeFieldKey}
								busy={busy}
								onBind={(fieldKey, path) => bind.mutate({ fieldKey, path })}
							/>
						) : state.mode === "canvas" && canDraw ? (
							<TemplateCanvas
								projectId={projectId}
								formId={formId}
								blocks={blocks}
								fields={fields}
								activeBlockId={state.activeBlockId}
								showTokens={state.showTokens}
								page={state.page}
								onPage={(page) => dispatch({ type: "page", page })}
								onSelectBlock={(blockId) =>
									dispatch({ type: "block", blockId })
								}
								onSelectText={onSelectText}
								onUnavailable={onUnavailable}
							/>
						) : (
							<div className="flex h-full flex-col gap-3 overflow-auto p-6">
								<p className="text-xs text-muted-foreground">
									{t("settings.docauto.studio.modes.structureHint")}
								</p>
								{activeBlock ? (
									<>
										<p className="font-mono text-[11px] text-muted-foreground">
											{activeBlock.id}
										</p>
										<p
											className="select-text text-base leading-relaxed"
											onMouseUp={(event) => {
												const selected = selectionWithin(
													event.currentTarget,
													activeBlock.text,
												);
												if (selected) {
													onSelectText({
														blockId: activeBlock.id,
														...selected,
													});
												}
											}}
										>
											{activeBlock.text}
										</p>
									</>
								) : (
									<p className="text-sm text-muted-foreground">
										{t("settings.docauto.studio.modes.pickBlock")}
									</p>
								)}
							</div>
						)}
					</div>
					<div className="min-h-0 border-l">
						<FieldPanel
							fields={fields}
							repeats={markup?.repeats ?? []}
							coverage={coverage}
							activeFieldKey={state.activeFieldKey}
							activeBlock={activeBlock}
							selection={state.selection}
							blocks={blocks}
							outputFormat={form?.output_format ?? "docx"}
							jsonPaths={jsonPaths}
							busy={busy || !canWrite}
							onActivate={(fieldKey) => dispatch({ type: "field", fieldKey })}
							onMark={(fieldKey, blockId, offset, length) =>
								mark.mutate({ fieldKey, blockId, offset, length })
							}
							onUnmark={(fieldKey) => unmark.mutate(fieldKey)}
							onSaveFields={(next) => saveFields.mutate(next)}
							onMarkRepeat={(group, blockId) =>
								repeat.mutate({ group, blockId })
							}
							onUnmarkRepeat={(group) => unrepeat.mutate(group)}
							onBindPath={(fieldKey, path) => bind.mutate({ fieldKey, path })}
						/>
					</div>
				</div>
			)}

			<AutoMarkupDialog
				open={autoOpen}
				fields={fields}
				result={autoResult}
				loading={suggest.isPending}
				applying={applyAuto.isPending}
				onOpenChange={(next) => {
					setAutoOpen(next);
					if (!next) setAutoResult(null);
				}}
				onApply={(fieldKeys) => applyAuto.mutate(fieldKeys)}
			/>
		</div>
	);
}
