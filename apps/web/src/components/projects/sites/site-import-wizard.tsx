import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import {
	AlertTriangle,
	ArrowLeft,
	ArrowRight,
	CheckCircle2,
	Download,
	Globe,
	ListChecks,
	Sparkles,
} from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	contentCollectionsQueryOptions,
	discoverSiteImport,
	getSiteImport,
	SITE_IMPORT_MAX_PAGES,
	type SiteImport,
	type SiteImportMode,
	type SiteImportPage,
	type SiteImportPageResult,
	sitesKey,
	startSiteImport,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The import wizard (sites studio plan, stage 4): the same contract the dev tab's
// panel drives — discover, choose, move, report — walked one step at a time, so a
// site that was just created can be filled with the owner's real pages before the
// studio ever opens. Nothing here is a second API: discovery, the ledger row and the
// polled pass are the endpoints slice L already exposes, and the pass still writes
// through the site's collections.
//
// Steps: «Источник → Что нашли → Перенос → Готово», with «Открыть в студии» as the
// last action. A source that announces no sitemap is not a dead end — the found step
// falls back to a hand-written page list, exactly as the panel does.

const AUTO_COLLECTION = "__auto";

type WizardStep = "source" | "found" | "move" | "done";

const STEP_ORDER: WizardStep[] = ["source", "found", "move", "done"];

function isInFlight(row: SiteImport | undefined): boolean {
	return row?.status === "pending" || row?.status === "running";
}

/** The newest page the pass reported without an error: the only progress a running
 * import can honestly show. */
function lastWritten(row: SiteImport | undefined): string {
	if (!row) return "";
	for (let i = row.pages.length - 1; i >= 0; i -= 1) {
		const page = row.pages[i];
		if (page && !page.error) return pageLabel(page);
	}
	return "";
}

/** A page's own address in the report: the route when the kit's pages import
 * sets one, the collection entry otherwise. */
function pageLabel(page: SiteImportPageResult): string {
	return page.route || page.entry_path || page.source_url;
}

export function SiteImportWizard({
	projectId,
	siteId,
	open,
	onOpenChange,
	canWrite = true,
}: {
	projectId: string;
	siteId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	/** sites:write decides whether the wizard can move anything at all. */
	canWrite?: boolean;
}) {
	const { t } = useTranslation("projects");
	const navigate = useNavigate();
	const queryClient = useQueryClient();

	const [step, setStep] = useState<WizardStep>("source");
	const [source, setSource] = useState("");
	const [tree, setTree] = useState<SiteImportPage[] | null>(null);
	const [selected, setSelected] = useState<Set<string>>(new Set());
	const [manualMode, setManualMode] = useState(false);
	const [manualList, setManualList] = useState("");
	const [mode, setMode] = useState<SiteImportMode>("content");
	const [collection, setCollection] = useState<string>(AUTO_COLLECTION);
	const [importId, setImportId] = useState<string | null>(null);

	// Closing the wizard starts it over: a half-finished choice of pages is not
	// something to silently carry into the next run.
	const close = (next: boolean) => {
		onOpenChange(next);
		if (!next) {
			setStep("source");
			setTree(null);
			setSelected(new Set());
			setManualMode(false);
			setManualList("");
			setImportId(null);
		}
	};

	const collectionsQuery = useQuery({
		...contentCollectionsQueryOptions(projectId, siteId),
		enabled: open && step === "move",
	});
	const collections = collectionsQuery.data ?? [];
	// The kit's `pages` collection means the site's pages are the kit's own
	// template pages, not entries of a blog: content import writes them as
	// pages JSON and there is no collection to pick.
	const kitSite = collections.some((item) => item.name === "pages");

	const manualPages = manualList
		.split("\n")
		.map((line) => line.trim())
		.filter((line) => line.length > 0);
	// Tree order rather than click order, so the ledger report reads like the site.
	const orderedSelection = (tree ?? [])
		.filter((page) => selected.has(page.url))
		.map((page) => page.url);
	const pages = manualMode ? manualPages : orderedSelection;
	const overLimit = pages.length > SITE_IMPORT_MAX_PAGES;

	const discoverMutation = useMutation({
		// Every refusal belongs to the source, so the wizard answers it inline
		// instead of with a toast the user would have to remember.
		meta: { silent: true },
		mutationFn: () => discoverSiteImport(projectId, siteId, source.trim()),
		onSuccess: (found) => {
			setTree(found);
			setSelected(new Set());
			setManualMode(false);
			setStep("found");
		},
		onError: (error) => {
			// "Nothing announced" is the one refusal with a way forward the wizard
			// can offer on the same step.
			if (getApiErrorCode(error) === ApiErrorCode.SiteImportNothingDiscovered) {
				setTree([]);
				setManualMode(true);
				setStep("found");
			}
		},
	});

	const startMutation = useMutation({
		meta: { silent: true },
		mutationFn: () =>
			startSiteImport(projectId, siteId, {
				source_url: source.trim(),
				pages,
				...(mode === "html" ? { mode } : {}),
				...(collection === AUTO_COLLECTION || mode === "html" || kitSite
					? {}
					: { collection }),
			}),
		onSuccess: (row) => {
			setImportId(row.id);
			setStep("done");
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "imports"],
			});
		},
	});

	// The pass runs off the request path, so the wizard polls its own row until it
	// settles and then refreshes every workspace-backed read the pages touched.
	const rowQuery = useQuery({
		queryKey: [...sitesKey(projectId), siteId, "import", importId ?? ""],
		queryFn: () => getSiteImport(projectId, siteId, importId ?? ""),
		enabled: Boolean(importId),
		refetchInterval: (query) => (isInFlight(query.state.data) ? 2000 : false),
	});
	const row = importId ? rowQuery.data : undefined;
	const running = isInFlight(row);

	useEffect(() => {
		if (!row || row.id !== importId || isInFlight(row)) return;
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "content"],
		});
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "images"],
		});
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "pages"],
		});
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "publish-status"],
		});
	}, [row, importId, queryClient, projectId, siteId]);

	const discoverError = discoverMutation.error
		? (() => {
				switch (getApiErrorCode(discoverMutation.error)) {
					case ApiErrorCode.SiteImportURLInvalid:
						return t("sites.detail.import.errorUrl");
					case ApiErrorCode.SiteImportUnreachable:
						return t("sites.detail.import.errorUnreachable");
					case ApiErrorCode.SiteImportRobotsBlocked:
						return t("sites.detail.import.errorRobots");
					case ApiErrorCode.SiteImportNothingDiscovered:
						return t("sites.detail.import.errorNothing");
					default:
						return t("sites.detail.import.errorDiscover");
				}
			})()
		: null;

	const startError = startMutation.error
		? (() => {
				switch (getApiErrorCode(startMutation.error)) {
					case ApiErrorCode.SiteImportModeInvalid:
						return t("sites.detail.import.errorMode");
					case ApiErrorCode.SiteImportPagesInvalid:
						return t("sites.detail.import.errorPages");
					case ApiErrorCode.SiteImportInProgress:
						return t("sites.detail.import.errorInFlight");
					case ApiErrorCode.SiteImportRobotsBlocked:
						return t("sites.detail.import.errorRobots");
					case ApiErrorCode.SiteImportUnreachable:
						return t("sites.detail.import.errorUnreachable");
					case ApiErrorCode.SiteNotReady:
						return t("sites.detail.import.errorNotReady");
					default:
						return t("sites.detail.import.errorStart");
				}
			})()
		: null;

	// Checking a catalog checks the branch and what hangs under it: how much of a
	// blog moves in is the owner's call, and one click is its honest unit.
	const toggleNode = (node: SiteImportPage) => {
		const next = new Set(selected);
		const group =
			node.kind === "catalog" && node.path
				? (tree ?? []).filter(
						(page) =>
							page.path === node.path || page.path.startsWith(`${node.path}/`),
					)
				: [node];
		const allOn = group.every((page) => next.has(page.url));
		for (const page of group) {
			if (allOn) next.delete(page.url);
			else next.add(page.url);
		}
		setSelected(next);
	};

	const selectAll = () => {
		const next = new Set<string>();
		for (const page of tree ?? []) {
			if (next.size >= SITE_IMPORT_MAX_PAGES) break;
			next.add(page.url);
		}
		setSelected(next);
	};

	const openStudio = () => {
		close(false);
		void navigate({
			to: "/projects/$projectId/sites/$siteId",
			params: { projectId, siteId },
		});
	};

	const failedPages = (row?.pages ?? []).filter((page) => page.error);
	const createdPages = (row?.pages ?? []).filter((page) => !page.error);

	return (
		<Dialog open={open} onOpenChange={close}>
			<DialogContent className="sm:max-w-lg p-0 gap-0 overflow-hidden">
				<div className="flex items-center gap-3 border-b border-border/50 px-5 py-4">
					<div className="flex size-9 items-center justify-center rounded-xl bg-primary/10 ring-1 ring-primary/20">
						<Globe className="size-4.5 text-primary" />
					</div>
					<div className="min-w-0">
						<DialogTitle className="text-sm font-semibold">
							{t("sites.wizard.title")}
						</DialogTitle>
						<DialogDescription className="text-xs text-muted-foreground mt-0.5">
							{t("sites.detail.import.description")}
						</DialogDescription>
					</div>
				</div>

				{/* The step rail: where the wizard is, in the order it walks. */}
				<div className="flex items-center gap-1 border-b border-border/40 px-5 py-2">
					{STEP_ORDER.map((item, index) => (
						<span
							key={item}
							className={cn(
								"flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] transition-colors",
								step === item
									? "bg-primary/10 text-foreground font-medium"
									: "text-muted-foreground",
							)}
						>
							<span className="tabular-nums">{index + 1}</span>
							{t(`sites.wizard.step.${item}`)}
						</span>
					))}
				</div>

				<div className="px-5 py-4 space-y-3 max-h-[60vh] overflow-y-auto">
					{step === "source" && (
						<div className="space-y-1.5">
							<Label htmlFor="wizard-source">
								{t("sites.detail.import.sourceLabel")}
							</Label>
							<div className="flex items-start gap-2">
								<Input
									id="wizard-source"
									value={source}
									onChange={(event) => setSource(event.target.value)}
									placeholder={t("sites.detail.import.sourcePlaceholder")}
									disabled={!canWrite}
									className="flex-1"
									autoFocus
								/>
								<Button
									size="sm"
									variant="outline"
									onClick={() => discoverMutation.mutate()}
									disabled={
										!canWrite ||
										source.trim().length === 0 ||
										discoverMutation.isPending
									}
								>
									{discoverMutation.isPending ? (
										<>
											<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
											{t("sites.detail.import.discovering")}
										</>
									) : (
										<>
											<Globe className="size-4 mr-1.5" />
											{t("sites.detail.import.discover")}
										</>
									)}
								</Button>
							</div>
							<p className="text-xs text-muted-foreground">
								{t("sites.detail.import.sourceHint")}
							</p>
							{discoverError && (
								<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
									{discoverError}
								</p>
							)}
						</div>
					)}

					{step === "found" && (
						<div className="space-y-2">
							{manualMode ? (
								<div className="space-y-1.5">
									<Label htmlFor="wizard-manual">
										{t("sites.detail.import.manualLabel")}
									</Label>
									<Textarea
										id="wizard-manual"
										rows={8}
										value={manualList}
										onChange={(event) => setManualList(event.target.value)}
										placeholder={t("sites.detail.import.manualPlaceholder")}
										disabled={!canWrite}
									/>
									<p className="text-xs text-muted-foreground">
										{t("sites.detail.import.manualHint")}
									</p>
									<Button
										size="sm"
										variant="ghost"
										disabled={discoverMutation.isPending}
										onClick={() => discoverMutation.mutate()}
									>
										{t("sites.detail.import.manualBack")}
									</Button>
								</div>
							) : (
								<div className="space-y-1.5">
									<div className="flex items-center justify-between gap-3">
										<p className="text-xs text-muted-foreground">
											{t("sites.detail.import.treeHint", {
												count: tree?.length ?? 0,
											})}
										</p>
										<div className="flex items-center gap-1">
											<Button
												size="sm"
												variant="ghost"
												onClick={selectAll}
												disabled={!canWrite}
											>
												{t("sites.detail.import.selectAll")}
											</Button>
											<Button
												size="sm"
												variant="ghost"
												onClick={() => setSelected(new Set())}
												disabled={!canWrite}
											>
												{t("sites.detail.import.clear")}
											</Button>
										</div>
									</div>
									<div className="max-h-72 overflow-y-auto rounded-md border border-border/60 divide-y divide-border/40">
										{(tree ?? []).map((page) => (
											<label
												key={page.url}
												className="flex items-center gap-2 px-3 py-1.5 text-sm cursor-pointer hover:bg-muted/40"
												style={{
													paddingLeft: `${12 + page.depth * 16}px`,
												}}
											>
												<Checkbox
													checked={selected.has(page.url)}
													disabled={!canWrite}
													onCheckedChange={() => toggleNode(page)}
												/>
												<span className="truncate">
													{page.title ||
														page.path ||
														t("sites.detail.import.rootNode")}
												</span>
												{page.kind === "catalog" && (
													<span className="text-xs text-muted-foreground shrink-0">
														{t("sites.detail.import.catalogTag")}
													</span>
												)}
												<span className="ml-auto text-xs text-muted-foreground truncate">
													{page.path || "/"}
												</span>
											</label>
										))}
									</div>
								</div>
							)}
							<p
								className={cn(
									"text-xs",
									overLimit ? "text-destructive" : "text-muted-foreground",
								)}
							>
								{overLimit
									? t("sites.detail.import.overLimit", {
											count: pages.length,
											max: SITE_IMPORT_MAX_PAGES,
										})
									: t("sites.detail.import.selectionHint", {
											count: pages.length,
											max: SITE_IMPORT_MAX_PAGES,
										})}
							</p>
						</div>
					)}

					{step === "move" && (
						<div className="space-y-3">
							<div className="grid gap-2 sm:grid-cols-2">
								<div className="space-y-1.5">
									<Label htmlFor="wizard-mode">
										{t("sites.detail.import.modeLabel")}
									</Label>
									<Select
										value={mode}
										onValueChange={(value) =>
											setMode(value === "html" ? "html" : "content")
										}
										items={[
											{
												value: "content",
												label: t(
													kitSite
														? "sites.detail.import.modePages"
														: "sites.detail.import.modeContent",
												),
											},
											{
												value: "html",
												label: t("sites.detail.import.modeHtml"),
											},
										]}
									>
										<SelectTrigger id="wizard-mode" className="w-full">
											<SelectValue />
										</SelectTrigger>
										<SelectContent>
											<SelectItem value="content">
												{t(
													kitSite
														? "sites.detail.import.modePages"
														: "sites.detail.import.modeContent",
												)}
											</SelectItem>
											<SelectItem value="html">
												{t("sites.detail.import.modeHtml")}
											</SelectItem>
										</SelectContent>
									</Select>
								</div>
								{mode === "content" && !kitSite && (
									<div className="space-y-1.5">
										<Label htmlFor="wizard-collection">
											{t("sites.detail.import.collectionLabel")}
										</Label>
										<Select
											value={collection}
											onValueChange={(value) =>
												setCollection(value ?? AUTO_COLLECTION)
											}
										>
											<SelectTrigger id="wizard-collection" className="w-full">
												<SelectValue
													placeholder={t("sites.detail.import.collectionAuto")}
												/>
											</SelectTrigger>
											<SelectContent>
												<SelectItem value={AUTO_COLLECTION}>
													{t("sites.detail.import.collectionAuto")}
												</SelectItem>
												{collections.map((item) => (
													<SelectItem key={item.name} value={item.name}>
														{item.name}
													</SelectItem>
												))}
											</SelectContent>
										</Select>
									</div>
								)}
							</div>
							{mode === "html" && (
								<div className="flex items-start gap-2 rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-xs text-warning">
									<AlertTriangle className="size-4 mt-0.5 shrink-0" />
									<span>{t("sites.detail.import.htmlWarning")}</span>
								</div>
							)}
							{startError && (
								<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
									{startError}
								</p>
							)}
							{running && row && (
								<div className="space-y-1 rounded-md border border-border/60 px-3 py-2">
									<div className="flex items-center gap-2 text-sm">
										<Spinner aria-hidden="true" className="size-3.5" />
										{t("sites.wizard.running")}
										<span className="ml-auto text-xs text-muted-foreground">
											{t("sites.detail.import.counts", {
												imported: row.imported_count,
												total: row.total_count,
											})}
										</span>
									</div>
									{lastWritten(row) && (
										<p className="text-xs text-muted-foreground truncate">
											{t("sites.detail.import.lastPage", {
												page: lastWritten(row),
											})}
										</p>
									)}
								</div>
							)}
						</div>
					)}

					{step === "done" && (
						<div className="space-y-2">
							{!row ? (
								<p className="text-xs text-muted-foreground">
									{t("sites.detail.import.loading")}
								</p>
							) : (
								<>
									<div className="flex items-center gap-2 text-sm">
										{row.status === "success" ? (
											<CheckCircle2 className="size-4 text-success" />
										) : (
											<AlertTriangle className="size-4 text-warning" />
										)}
										{t("sites.wizard.doneTitle")}
										<span className="ml-auto text-xs text-muted-foreground">
											{t("sites.detail.import.counts", {
												imported: row.imported_count,
												total: row.total_count,
											})}
										</span>
									</div>
									{row.error_message && (
										<p className="text-xs text-destructive">
											{row.error_message}
										</p>
									)}
									{createdPages.length > 0 && (
										<div className="space-y-0.5">
											<p className="text-xs font-medium text-muted-foreground">
												{t("sites.detail.import.createdTitle")}
											</p>
											<ul className="space-y-0.5 text-xs">
												{createdPages.map((page) => (
													<li
														key={`${page.source_url}-${page.route ?? page.entry_path ?? ""}`}
														className="flex items-center gap-2 min-w-0"
													>
														<CheckCircle2 className="size-3 shrink-0 text-success" />
														<span className="font-mono shrink-0">
															{pageLabel(page)}
														</span>
														{page.title && (
															<span className="truncate text-muted-foreground">
																{page.title}
															</span>
														)}
													</li>
												))}
											</ul>
										</div>
									)}
									{failedPages.length > 0 && (
										<ul className="space-y-0.5 text-xs text-muted-foreground">
											{failedPages.map((page) => (
												<li
													key={`${page.source_url}-${page.error ?? ""}`}
													className="truncate"
												>
													{t("sites.detail.import.pageFailed", {
														error: page.error ?? "",
													})}{" "}
													{pageLabel(page)}
												</li>
											))}
										</ul>
									)}
								</>
							)}
						</div>
					)}
				</div>

				<div className="border-t border-border/50 bg-muted/20 px-5 py-3 flex items-center gap-2">
					{step !== "source" && step !== "done" && !running && (
						<Button
							variant="ghost"
							size="sm"
							className="text-muted-foreground"
							onClick={() =>
								setStep(
									STEP_ORDER[
										Math.max(0, STEP_ORDER.indexOf(step) - 1)
									] as WizardStep,
								)
							}
						>
							<ArrowLeft className="size-4 mr-1.5" />
							{t("sites.wizard.back")}
						</Button>
					)}
					{step === "done" && (
						<Button
							variant="ghost"
							size="sm"
							className="text-muted-foreground"
							onClick={() => {
								setImportId(null);
								setStep("source");
							}}
						>
							{t("sites.wizard.again")}
						</Button>
					)}
					<div className="flex-1" />
					{step === "source" && (
						<Button
							size="sm"
							variant="outline"
							onClick={() => close(false)}
							disabled={discoverMutation.isPending}
						>
							{t("sites.createDialog.cancel")}
						</Button>
					)}
					{step === "found" && (
						<Button
							size="sm"
							onClick={() => setStep("move")}
							disabled={!canWrite || pages.length === 0 || overLimit}
						>
							{t("sites.wizard.next")}
							<ArrowRight className="size-4 ml-1.5" />
						</Button>
					)}
					{step === "move" && (
						<Button
							size="sm"
							onClick={() => startMutation.mutate()}
							disabled={
								!canWrite ||
								running ||
								startMutation.isPending ||
								pages.length === 0 ||
								overLimit
							}
						>
							{startMutation.isPending ? (
								<>
									<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
									{t("sites.detail.import.starting")}
								</>
							) : (
								<>
									<Download className="size-4 mr-1.5" />
									{t("sites.detail.import.start", { count: pages.length })}
								</>
							)}
						</Button>
					)}
					{step === "done" && (
						<Button size="sm" onClick={openStudio}>
							<Sparkles className="size-4 mr-1.5" />
							{running
								? t("sites.wizard.running")
								: t("sites.wizard.openStudio")}
						</Button>
					)}
				</div>

				{/* The ledger stays reachable: a wizard run is one row of it. */}
				{step === "source" && (
					<p className="px-5 pb-4 -mt-1 flex items-center gap-1.5 text-[11px] text-muted-foreground">
						<ListChecks className="size-3.5" />
						{t("sites.wizard.sourceNote")}
					</p>
				)}
			</DialogContent>
		</Dialog>
	);
}
