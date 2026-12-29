import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	Download,
	Globe,
	ListChecks,
	RotateCcw,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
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
	SITE_IMPORT_MAX_PAGES,
	type SiteImport,
	type SiteImportMode,
	type SiteImportPage,
	type SiteImportPageReport,
	type SiteImportPageResult,
	siteImportsQueryOptions,
	sitesKey,
	startSiteImport,
} from "@/lib/site-api";

// Import by URL (growth-plan slice L, decision 13): the product reads the
// source's robots.txt and sitemaps, offers what it found as a checkbox tree,
// and migrates the ticked pages into one of this site's content collections —
// text, structure and pictures, as drafts the CMS and «Edit with AI» then
// finish. Discovery is synchronous and cheap; the crawl runs off the request
// path over a site_imports row this panel polls, the same shape the deploy
// ledger uses.
const AUTO_COLLECTION = "__auto";

function isInFlight(row: SiteImport): boolean {
	return row.status === "pending" || row.status === "running";
}

// The pass reports a page only once it is done with it, so a running row carries no
// "page being fetched" at all: the newest entry with no error is the last page that
// landed, and that is the progress the panel can show without inventing one.
function lastWrittenPage(row: SiteImport): SiteImportPageResult | null {
	for (let i = row.pages.length - 1; i >= 0; i -= 1) {
		const page = row.pages[i];
		if (page && !page.error) return page;
	}
	return null;
}

/** A page's own address in the report: the route when the kit's pages import
 * sets one, the collection entry otherwise. */
function pageLabel(page: SiteImportPageResult): string {
	return page.route || page.entry_path || page.source_url;
}

export function SiteImportPanel({
	projectId,
	siteId,
	canWrite,
}: {
	projectId: string;
	siteId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();

	const [source, setSource] = useState("");
	const [tree, setTree] = useState<SiteImportPage[] | null>(null);
	// Selection is keyed by the absolute source URL: it is what the service
	// accepts and the only thing stable across a re-discovery of the same host.
	const [selected, setSelected] = useState<Set<string>>(new Set());
	// A site with no sitemap still has pages the user can name, so the
	// refusal to discover turns the panel into a plain list editor.
	const [manualMode, setManualMode] = useState(false);
	const [manualList, setManualList] = useState("");
	const [collection, setCollection] = useState<string>(AUTO_COLLECTION);
	// The import mode (migration 000145): "content" migrates the pages into a
	// collection under the starter's design, "html" lands each page as a
	// static .html file with its scripts and localized assets — the way a
	// page that must keep working as-is moves in.
	const [mode, setMode] = useState<SiteImportMode>("content");
	const [expanded, setExpanded] = useState<string | null>(null);

	const collectionsQuery = useQuery(
		contentCollectionsQueryOptions(projectId, siteId),
	);
	const collections = collectionsQuery.data ?? [];
	// The kit's `pages` collection means the site's pages are the kit's own
	// template pages, not entries of a blog: content import writes them as
	// pages JSON and there is no collection to pick.
	const kitSite = collections.some((item) => item.name === "pages");

	const importsQuery = useQuery({
		...siteImportsQueryOptions(projectId, siteId),
		// A pass only reports through its row, so the history list is polled
		// while something is in flight and goes quiet after (the pass itself
		// has a ten-minute budget, so the interval stays gentle).
		refetchInterval: (query) =>
			(query.state.data ?? []).some(isInFlight) ? 2000 : false,
	});
	const history = importsQuery.data ?? [];
	const inFlight = history.find(isInFlight) ?? null;

	// The pass runs off the request path, so a pass that has just settled leaves
	// every workspace-backed read stale — pages, entries, pictures and the
	// publish state — until they are refreshed.
	const inFlightId = inFlight?.id ?? null;
	const settledRef = useRef<string | null>(null);
	useEffect(() => {
		if (settledRef.current && settledRef.current !== inFlightId) {
			for (const key of ["content", "images", "pages", "publish-status"]) {
				void queryClient.invalidateQueries({
					queryKey: [...sitesKey(projectId), siteId, key],
				});
			}
		}
		settledRef.current = inFlightId;
	}, [inFlightId, queryClient, projectId, siteId]);

	const manualPages = manualList
		.split("\n")
		.map((line) => line.trim())
		.filter((line) => line.length > 0);
	// Tree order, not click order: the ledger report should read like the site.
	const orderedSelection = (tree ?? [])
		.filter((page) => selected.has(page.url))
		.map((page) => page.url);
	const pages = manualMode ? manualPages : orderedSelection;
	const overLimit = pages.length > SITE_IMPORT_MAX_PAGES;

	const discoverMutation = useMutation({
		// Every failure is rendered inline — the source's refusal is the
		// panel's own conversation with the user, not a toast.
		meta: { silent: true },
		mutationFn: () => discoverSiteImport(projectId, siteId, source.trim()),
		onSuccess: (pages) => {
			setManualMode(false);
			setTree(pages);
			setSelected(new Set());
		},
		onError: (error) => {
			// "Nothing announced" is the one refusal with a way forward the
			// panel can offer directly.
			if (getApiErrorCode(error) === ApiErrorCode.SiteImportNothingDiscovered) {
				setTree([]);
				setManualMode(true);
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
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "imports"],
			});
			// The pass writes entries and pictures and commits once, so the
			// workspace-backed panels are stale the moment it is queued.
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "content"],
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "images"],
			});
			setTree(null);
			setSelected(new Set());
			setManualMode(false);
			setManualList("");
		},
	});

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

	// A repeat of a failed pass is a request the panel can already make, so «Retry»
	// only refills the wizard: source, target collection and the page list the old
	// attempt reported. That list is kept as it is, skipped and failed pages
	// included — they are the ones worth another try, and a fresh discovery would not
	// necessarily offer them again.
	const panelRef = useRef<HTMLDivElement | null>(null);
	const retryRow = (row: SiteImport) => {
		const urls: string[] = [];
		for (const page of row.pages) {
			if (page.source_url && !urls.includes(page.source_url)) {
				urls.push(page.source_url);
			}
		}
		setSource(row.source_url);
		setCollection(row.collection || AUTO_COLLECTION);
		setMode(row.mode ?? "content");
		setExpanded(null);
		if (urls.length === 0) {
			// The pass died before it reported a single page, so there is no list to
			// bring back — only the source, which is still the half worth refilling.
			setTree(null);
			setSelected(new Set());
			return;
		}
		setManualMode(true);
		setManualList(urls.join("\n"));
		panelRef.current?.scrollIntoView({ behavior: "smooth", block: "start" });
	};

	// Checking a catalog checks the index and the pages under it: the plan's
	// "catalog links included, not the whole catalog" is the user's call to
	// make per branch, and one click is the honest unit of that call.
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

	return (
		<div
			ref={panelRef}
			className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-3"
		>
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.import.description")}
			</p>

			{/* Step 1 — the source */}
			<div className="space-y-1.5">
				<Label htmlFor="site-import-source">
					{t("sites.detail.import.sourceLabel")}
				</Label>
				<div className="flex items-start gap-2">
					<Input
						id="site-import-source"
						value={source}
						onChange={(e) => setSource(e.target.value)}
						placeholder={t("sites.detail.import.sourcePlaceholder")}
						disabled={!canWrite || !!inFlight}
						className="flex-1"
					/>
					<Button
						size="sm"
						variant="outline"
						onClick={() => discoverMutation.mutate()}
						disabled={!canWrite || !!inFlight || source.trim().length === 0}
					>
						{discoverMutation.isPending ? (
							<>
								<Spinner aria-hidden="true" className="mr-1.5" />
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
			</div>

			{discoverError && (
				<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
					{discoverError}
				</p>
			)}

			{/* Step 2 — the selection: the discovered tree, or the manual list */}
			{manualMode && (
				<div className="space-y-1.5">
					<Label htmlFor="site-import-manual">
						{t("sites.detail.import.manualLabel")}
					</Label>
					<Textarea
						id="site-import-manual"
						rows={6}
						value={manualList}
						onChange={(e) => setManualList(e.target.value)}
						placeholder={t("sites.detail.import.manualPlaceholder")}
						disabled={!canWrite || !!inFlight}
					/>
					<div className="flex items-center justify-between gap-3">
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.import.manualHint")}
						</p>
						<Button
							size="sm"
							variant="ghost"
							onClick={() => setManualMode(false)}
							disabled={!canWrite}
						>
							{t("sites.detail.import.manualBack")}
						</Button>
					</div>
				</div>
			)}

			{!manualMode && tree && tree.length > 0 && (
				<div className="space-y-1.5">
					<div className="flex items-center justify-between gap-3">
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.import.treeHint", {
								count: tree.length,
							})}
						</p>
						<div className="flex items-center gap-1">
							<Button
								size="sm"
								variant="ghost"
								onClick={selectAll}
								disabled={!canWrite || !!inFlight}
							>
								{t("sites.detail.import.selectAll")}
							</Button>
							<Button
								size="sm"
								variant="ghost"
								onClick={() => setSelected(new Set())}
								disabled={!canWrite || !!inFlight}
							>
								{t("sites.detail.import.clear")}
							</Button>
						</div>
					</div>
					<div className="max-h-72 overflow-y-auto rounded-md border border-border/60 divide-y divide-border/40">
						{tree.map((page) => (
							<label
								key={page.url}
								className="flex items-center gap-2 px-3 py-1.5 text-sm cursor-pointer hover:bg-muted/40"
								style={{ paddingLeft: `${12 + page.depth * 16}px` }}
							>
								<Checkbox
									checked={selected.has(page.url)}
									disabled={!canWrite || !!inFlight}
									onCheckedChange={() => toggleNode(page)}
								/>
								{/* The source's own title when the sitemap carried
								    one, the path otherwise. */}
								<span className="truncate">
									{page.title || page.path || t("sites.detail.import.rootNode")}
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

			{/* Step 3 — how it lands, where and the queued pass */}
			<div className="flex flex-wrap items-end gap-3">
				<div className="space-y-1.5 min-w-48">
					<Label htmlFor="site-import-mode">
						{t("sites.detail.import.modeLabel")}
					</Label>
					<Select
						value={mode}
						onValueChange={(v) => setMode(v === "html" ? "html" : "content")}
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
						<SelectTrigger id="site-import-mode" className="w-full">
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
					<div className="space-y-1.5 min-w-48">
						<Label htmlFor="site-import-collection">
							{t("sites.detail.import.collectionLabel")}
						</Label>
						<Select
							value={collection}
							onValueChange={(v) => setCollection(v ?? AUTO_COLLECTION)}
						>
							<SelectTrigger id="site-import-collection" className="w-full">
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
				<div className="flex-1" />
				<Button
					size="sm"
					onClick={() => startMutation.mutate()}
					disabled={
						!canWrite ||
						!!inFlight ||
						source.trim().length === 0 ||
						pages.length === 0 ||
						overLimit ||
						startMutation.isPending
					}
				>
					{startMutation.isPending ? (
						<>
							<Spinner aria-hidden="true" className="mr-1.5" />
							{t("sites.detail.import.starting")}
						</>
					) : (
						<>
							<Download className="size-4 mr-1.5" />
							{t("sites.detail.import.start", {
								count: pages.length,
							})}
						</>
					)}
				</Button>
			</div>

			{mode === "html" && (
				<div className="flex items-start gap-2 rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-xs text-warning">
					<AlertTriangle className="size-4 mt-0.5 shrink-0" />
					<span>{t("sites.detail.import.htmlWarning")}</span>
				</div>
			)}

			<div className="flex items-center justify-between gap-3">
				<p className="text-xs text-muted-foreground">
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

			{startError && (
				<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
					{startError}
				</p>
			)}

			{/* History — the ledger, with the report the pass fills in */}
			<div className="space-y-1.5 pt-1">
				<p className="text-xs font-medium">
					{t("sites.detail.import.historyTitle")}
				</p>
				{importsQuery.isPending && (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.import.loading")}
					</p>
				)}
				{!importsQuery.isPending && history.length === 0 && (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.import.historyEmpty")}
					</p>
				)}
				{history.map((row) => {
					const lastPage = isInFlight(row) ? lastWrittenPage(row) : null;
					return (
						<div
							key={row.id}
							className="rounded-md border border-border/60 px-3 py-2"
						>
							<div className="flex flex-wrap items-center gap-2 text-sm">
								<ListChecks className="size-4 text-muted-foreground" />
								<span className="truncate">{row.source_url}</span>
								<span className={STATUS_CLASS[row.status]}>
									{t(`sites.detail.import.status.${row.status}`)}
								</span>
								<span className="text-xs text-muted-foreground">
									{t("sites.detail.import.counts", {
										imported: row.imported_count,
										total: row.total_count,
									})}
								</span>
								{lastPage && (
									<span className="text-xs text-muted-foreground truncate max-w-56">
										{t("sites.detail.import.lastPage", {
											page: pageLabel(lastPage),
										})}
									</span>
								)}
								{row.mode === "html" && (
									<span className="text-xs text-muted-foreground">
										{t("sites.detail.import.modeHtmlTag")}
									</span>
								)}
								{row.collection && (
									<span className="text-xs text-muted-foreground">
										{row.collection}
									</span>
								)}
								<span className="ml-auto text-xs text-muted-foreground">
									{new Date(row.created_at).toLocaleString()}
								</span>
								{/* A failed pass is repeatable from what its own row already
								    knows, so the history offers it: retyping an address and
								    re-ticking forty pages is what makes a retry not happen. */}
								{canWrite && row.status === "failed" && (
									<Button
										size="sm"
										variant="ghost"
										onClick={() => retryRow(row)}
										disabled={!!inFlight}
									>
										<RotateCcw className="size-3.5 mr-1" />
										{t("sites.detail.import.retry")}
									</Button>
								)}
								{row.pages.length > 0 && (
									<Button
										size="sm"
										variant="ghost"
										onClick={() =>
											setExpanded(expanded === row.id ? null : row.id)
										}
									>
										{expanded === row.id
											? t("sites.detail.import.hidePages")
											: t("sites.detail.import.showPages")}
									</Button>
								)}
							</div>
							{row.error_message && (
								<p className="mt-1 text-xs text-destructive whitespace-pre-wrap break-words">
									{row.error_message}
								</p>
							)}
							{expanded === row.id && (
								<ul className="mt-2 space-y-1">
									{row.pages.map((page) => (
										<li key={page.source_url} className="space-y-1">
											<div className="text-xs flex flex-wrap items-center gap-2">
												<span className="truncate">{pageLabel(page)}</span>
												{page.route && page.entry_path && (
													<span className="text-muted-foreground font-mono">
														{page.entry_path}
													</span>
												)}
												{page.html_path && (
													<span className="text-muted-foreground font-mono">
														{page.html_path}
													</span>
												)}
												{page.rendered && (
													<span className="text-muted-foreground">
														{t("sites.detail.import.pageRendered")}
													</span>
												)}
												{page.images ? (
													<span className="text-muted-foreground">
														{t("sites.detail.import.pageImages", {
															count: page.images,
														})}
													</span>
												) : null}
												{page.error ? (
													<span className="text-destructive">
														{t("sites.detail.import.pageFailed", {
															error: page.error,
														})}
													</span>
												) : page.warning ? (
													<span className="text-amber-600">{page.warning}</span>
												) : null}
											</div>
											{page.report && (
												<ImportPageDiagnostics report={page.report} />
											)}
										</li>
									))}
								</ul>
							)}
						</div>
					);
				})}
			</div>
		</div>
	);
}

// The render diagnosis of one imported page (slice D, decision D5): what the
// headless browser found — whether the source served the page or its JavaScript
// built it, which scripts ran, which hosts the page still calls, what it
// complained about and what it looks like. Deliberately no screenshot: the
// report is text the studio reads and the operator diffs.
function ImportPageDiagnostics({ report }: { report: SiteImportPageReport }) {
	const { t } = useTranslation("projects");
	const colors = report.tokens?.colors ?? {};
	const palette = report.tokens?.palette ?? [];
	const cssVars = report.tokens?.css_vars ?? {};
	const swatches = Array.from(
		new Set([...Object.values(colors), ...palette]),
	).filter((value) => /^#[0-9a-f]{6}$/i.test(value));
	const fonts = (report.tokens?.fonts ?? []).slice(0, 3);
	// The same complaint arrives once per retry, and a list that repeats it twice
	// says nothing the first line did not.
	const seenErrors = new Set<string>();
	const errors = (report.errors ?? []).filter((issue) => {
		const id = `${issue.type}\u0000${issue.text}`;
		if (seenErrors.has(id)) {
			return false;
		}
		seenErrors.add(id);
		return true;
	});
	return (
		<div className="space-y-1 rounded-md border border-border/60 bg-muted/30 px-2 py-1.5 text-[11px] text-muted-foreground">
			<div className="flex flex-wrap items-center gap-2">
				<span>
					{report.mode === "client"
						? t("sites.detail.import.pageModeClient")
						: t("sites.detail.import.pageModeServer")}
				</span>
				{report.render_failed && (
					<span className="text-amber-600">
						{t("sites.detail.import.pageRenderFailed")}
					</span>
				)}
				{report.scripts?.length ? (
					<span>
						{t("sites.detail.import.pageScripts", {
							count: report.scripts.length,
						})}
					</span>
				) : null}
				{report.external_origins?.length ? (
					<span>
						{t("sites.detail.import.pageOrigins", {
							count: report.external_origins.length,
						})}
					</span>
				) : null}
				{report.api_origins?.length ? (
					<span className="text-amber-600">
						{t("sites.detail.import.pageApiOrigins", {
							count: report.api_origins.length,
						})}
					</span>
				) : null}
				{errors.length ? (
					<span className="text-destructive">
						{t("sites.detail.import.pageErrors", { count: errors.length })}
					</span>
				) : null}
				{Object.keys(cssVars).length ? (
					<span>
						{t("sites.detail.import.pageCssVars", {
							count: Object.keys(cssVars).length,
						})}
					</span>
				) : null}
				{fonts.length ? (
					<span className="font-mono">{fonts.join(" · ")}</span>
				) : null}
				{swatches.length ? (
					<span className="flex items-center gap-1">
						{swatches.slice(0, 8).map((color) => (
							<span
								key={color}
								title={color}
								className="size-3 rounded-full border border-border/60"
								style={{ backgroundColor: color }}
							/>
						))}
					</span>
				) : null}
			</div>
			{report.api_origins?.length ? (
				<p className="font-mono break-words">
					{report.api_origins.join(" · ")}
				</p>
			) : null}
			{errors.length ? (
				<ul className="space-y-0.5">
					{errors.slice(0, 3).map((issue) => (
						<li
							key={`${issue.type}\u0000${issue.text}`}
							className="break-words"
						>
							<span className="font-mono">{issue.type}</span>: {issue.text}
						</li>
					))}
				</ul>
			) : null}
			{report.warning && (
				<p className="text-amber-600 break-words">{report.warning}</p>
			)}
		</div>
	);
}

const STATUS_CLASS: Record<SiteImport["status"], string> = {
	pending: "text-amber-500",
	running: "text-amber-500",
	success: "text-emerald-500",
	failed: "text-destructive",
};
