import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	ArrowDown,
	ArrowUp,
	ImagePlus,
	Plus,
	Trash2,
	Upload,
} from "lucide-react";
import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import {
	imageLibraryRef,
	SiteImagePickerDialog,
	SiteImageThumb,
} from "@/components/projects/sites/site-image-picker";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import {
	applySiteKit,
	collectionRelativeEntry,
	contentCollectionsQueryOptions,
	contentEntryQueryOptions,
	type SitePage,
	type SitePageChromeInput,
	saveContentEntry,
	setSitePageChrome,
	sitePagesQueryOptions,
	siteQueryOptions,
	sitesKey,
	uploadSiteImage,
} from "@/lib/site-api";

// The chrome the owner edits as settings rather than as code (sites plan, slice B).
// The kit's SiteHeader/SiteFooter/SiteHead read every value they draw from one
// singleton entry — src/content/site/site.json in the `site` collection — so this
// panel is a second, opinionated door into that same file: the fields are laid out
// in the order they appear on the page (what the tab says, what the bar shows, what
// the footer holds), and the write travels through the content-entry API the CMS
// uses. Nothing new is stored: no table, no endpoint, no second copy of the truth.
//
// The entry stays the owner's file. The kit never rewrites it, the agent edits it
// through the same schema, and inline editing in the preview writes single fields
// of it. So the panel reads it whole, sends it whole and keeps the keys it does not
// render — a form that dropped what it cannot show would delete a setting the moment
// anyone pressed «Сохранить».

/** The collection the kit installs and the entry it seeds inside it. */
const SITE_COLLECTION = "site";
const SITE_ENTRY_PATH = "src/content/site/site.json";

/** One row of the header menu or the footer socials: the same two strings. */
interface ChromeLink {
	label: string;
	href: string;
}

/** Where the header button sends a visitor: a page link or a named lead form. */
type ChromeCtaTarget = "link" | "form";

/** The whole chrome as the form holds it: empty strings mean "not set", which is
 * how the kit's own defaults stay reachable. */
interface ChromeDraft {
	name: string;
	description: string;
	ogImage: string;
	logo: string;
	home: string;
	menu: ChromeLink[];
	cta: ChromeLink & { form: string };
	ctaTarget: ChromeCtaTarget;
	contacts: { email: string; phone: string; address: string };
	socials: ChromeLink[];
	legal: string;
	/** The global switches: hidden on every page, the `site` schema's own flags. */
	hideHeader: boolean;
	hideFooter: boolean;
}

/** Reads a file as bare base64 — the same posture the image library takes. */
function readFileBase64(file: File): Promise<string> {
	return new Promise<string>((resolve, reject) => {
		const reader = new FileReader();
		reader.onerror = () => reject(reader.error);
		reader.onload = () => {
			const result = reader.result as string;
			resolve(result.slice(result.indexOf(",") + 1));
		};
		reader.readAsDataURL(file);
	});
}

function str(value: unknown): string {
	return typeof value === "string" ? value : "";
}

/** A nested object read defensively: the file is the owner's, so a hand-written
 * shape that is not an object is simply "nothing set" rather than a crash. */
function obj(value: unknown): Record<string, unknown> {
	return value && typeof value === "object"
		? (value as Record<string, unknown>)
		: {};
}

function links(value: unknown): ChromeLink[] {
	if (!Array.isArray(value)) return [];
	return value.map((row) => ({
		label: str(obj(row).label),
		href: str(obj(row).href),
	}));
}

/** The stored entry in the shape the controls bind to. `fallbackName` only fills
 * the gap of an entry that has never been written — a saved empty name would be
 * shown as empty, because the schema requires one and the owner chose it. */
function entryToDraft(
	data: Record<string, unknown> | undefined,
	fallbackName: string,
): ChromeDraft {
	const source = data ?? {};
	const cta = obj(source.cta);
	const contacts = obj(source.contacts);
	const ctaHref = str(cta.href);
	const ctaForm = str(cta.form);
	return {
		name: str(source.name) || fallbackName,
		description: str(source.description),
		ogImage: str(source.ogImage),
		logo: str(source.logo),
		home: str(source.home),
		menu: links(source.menu),
		cta: {
			label: str(cta.label),
			href: ctaHref,
			form: ctaForm,
		},
		// A stored entry that names both is hand-written; the link wins unless
		// the form is the only target it carries.
		ctaTarget: ctaForm.trim() && !ctaHref.trim() ? "form" : "link",
		contacts: {
			email: str(contacts.email),
			phone: str(contacts.phone),
			address: str(contacts.address),
		},
		socials: links(source.socials),
		legal: str(source.legal),
		hideHeader: source.hideHeader === true,
		hideFooter: source.hideFooter === true,
	};
}

// An empty control writes nothing at all: the kit falls back to its own default
// where a key is absent («/» for the brand link, its own word for the skip link),
// while an empty string would print an empty headline or a dead menu item.
function putString(
	target: Record<string, unknown>,
	key: string,
	value: string,
) {
	const trimmed = value.trim();
	if (trimmed) target[key] = trimmed;
	else delete target[key];
}

function putLinks(
	target: Record<string, unknown>,
	key: string,
	rows: ChromeLink[],
) {
	const kept = rows
		.map((row) => ({ label: row.label.trim(), href: row.href.trim() }))
		// A half-filled row is noise the header would still render, so it goes.
		.filter((row) => row.label && row.href);
	if (kept.length) target[key] = kept;
	else delete target[key];
}

function putGroup(
	target: Record<string, unknown>,
	key: string,
	values: Record<string, string>,
) {
	const kept: Record<string, unknown> = {};
	for (const [name, value] of Object.entries(values)) {
		const trimmed = value.trim();
		if (trimmed) kept[name] = trimmed;
	}
	if (Object.keys(kept).length) target[key] = kept;
	else delete target[key];
}

/** The entry as it will be written: the stored file first, so a key this panel
 * does not render survives, then the chrome's own values over it. */
function draftToPayload(
	base: Record<string, unknown>,
	draft: ChromeDraft,
): Record<string, unknown> {
	const next: Record<string, unknown> = { ...base };
	// The one required field of the collection: an empty name is refused by the
	// schema, so the save button waits instead of sending it.
	next.name = draft.name.trim();
	putString(next, "description", draft.description);
	putString(next, "ogImage", draft.ogImage);
	putString(next, "logo", draft.logo);
	putString(next, "home", draft.home);
	putLinks(next, "menu", draft.menu);
	// A button without its label is no button at all — the schema requires the label
	// and the hint promises the button disappears when it is empty, so a half-filled
	// row is dropped rather than sent for a refusal.
	if (draft.cta.label.trim()) {
		const cta: Record<string, unknown> = { label: draft.cta.label.trim() };
		// Only the chosen target travels: the other one is an orphan the header
		// would never read, and keeping it would flip the button on the next open.
		if (draft.ctaTarget === "form") {
			if (draft.cta.form.trim()) cta.form = draft.cta.form.trim();
		} else if (draft.cta.href.trim()) {
			cta.href = draft.cta.href.trim();
		}
		next.cta = cta;
	} else {
		delete next.cta;
	}
	putGroup(next, "contacts", draft.contacts);
	putLinks(next, "socials", draft.socials);
	putString(next, "legal", draft.legal);
	// Global switches: an absent flag is "shown", so a switched-on chrome is
	// removed rather than stored — the file stays as the kit seeded it.
	if (draft.hideHeader) next.hideHeader = true;
	else delete next.hideHeader;
	if (draft.hideFooter) next.hideFooter = true;
	else delete next.hideFooter;
	return next;
}

function move<T>(rows: T[], at: number, delta: number): T[] {
	const to = at + delta;
	if (to < 0 || to >= rows.length) return rows;
	const next = [...rows];
	const [row] = next.splice(at, 1);
	next.splice(to, 0, row);
	return next;
}

export function SiteChromePanel({
	projectId,
	siteId,
	canWrite,
}: {
	projectId: string;
	siteId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();

	// The route already holds the site, so this read is a cache hit. It is only here
	// to name a brand-new entry: the collection requires a name, and an owner who
	// has never written the file should not have to type the site's own.
	const { data: site } = useQuery(siteQueryOptions(projectId, siteId));
	const nameFallback = site?.name ?? "";

	// The kit owns the collection, so its presence is the answer to "does this site
	// have chrome settings at all". The path is read from it rather than hardcoded:
	// the kit seeds site.json, but an agent may have named the file differently.
	const collectionsQuery = useQuery(
		contentCollectionsQueryOptions(projectId, siteId),
	);
	const siteCollection = useMemo(
		() =>
			(collectionsQuery.data ?? []).find(
				(collection) => collection.name === SITE_COLLECTION,
			),
		[collectionsQuery.data],
	);
	const entryPath = collectionRelativeEntry(
		// The dump reports project-relative paths while the entry API reads them
		// against the collection, so one of them has to be trimmed — passing a dump
		// value through as-is asks the server for src/content/site/src/content/site.
		siteCollection?.entry_paths.find((path) => path.endsWith(".json")) ??
			SITE_ENTRY_PATH,
		SITE_COLLECTION,
	);
	// The hide flags are a later kit release: a site whose schema does not name
	// them yet would have them stripped by the server's zod validation, so a save
	// applies the kit first instead of silently losing the switch.
	const staleKit = useMemo(() => {
		const schema = siteCollection?.schema;
		return !(schema?.properties && "hideHeader" in schema.properties);
	}, [siteCollection]);

	const entryQuery = useQuery({
		...contentEntryQueryOptions(projectId, siteId, SITE_COLLECTION, entryPath),
		enabled: Boolean(siteCollection),
	});
	const stored = entryQuery.data?.data;

	// The server's copy is the baseline; a local draft overrides it until it is
	// saved or discarded, and a refetch that brought the same bytes away keeps what
	// the owner is typing.
	const [draft, setDraft] = useState<ChromeDraft | null>(null);
	const baseline = useMemo(
		() => entryToDraft(stored, nameFallback),
		[stored, nameFallback],
	);
	// biome-ignore lint/correctness/useExhaustiveDependencies: the stored entry arriving is the signal to drop the local draft
	useEffect(() => {
		setDraft(null);
	}, [entryPath, stored]);

	const view = draft ?? baseline;
	const dirty = JSON.stringify(view) !== JSON.stringify(baseline);
	const set = (patch: Partial<ChromeDraft>) => setDraft({ ...view, ...patch });

	const invalidateChrome = () => {
		// Both content reads (the entry, and the list that now may hold a new file),
		// the workspace the file lives in and the publish queue that has to rebuild.
		void qc.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "content"],
		});
		void qc.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "publish-status"],
		});
	};

	const saveMutation = useMutation({
		// A refused payload carries the zod message the global toast cannot make
		// readable, so the panel says it in its own line.
		meta: { silent: true },
		mutationFn: async () => {
			if (staleKit) {
				await applySiteKit(projectId, siteId);
				void qc.invalidateQueries({
					queryKey: contentCollectionsQueryOptions(projectId, siteId).queryKey,
				});
			}
			return saveContentEntry(
				projectId,
				siteId,
				SITE_COLLECTION,
				entryPath,
				draftToPayload(stored ?? {}, view),
			);
		},
		onSuccess: (entry) => {
			qc.setQueryData(
				contentEntryQueryOptions(projectId, siteId, SITE_COLLECTION, entryPath)
					.queryKey,
				entry,
			);
			invalidateChrome();
		},
	});

	const kitMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => applySiteKit(projectId, siteId),
		onSuccess: () => {
			// The kit is what creates the collection and its entry file, so the
			// whole panel has to be read again.
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "content"],
			});
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId],
			});
		},
	});

	// The site's routes: the menu's autocomplete reads them, and the «Pages»
	// section toggles the chrome on each template page. Same cached walk the
	// pages panel uses.
	const pagesQuery = useQuery(sitePagesQueryOptions(projectId, siteId));
	const pages = useMemo(() => pagesQuery.data ?? [], [pagesQuery.data]);
	const toggleablePages = useMemo(
		() => pages.filter((page) => page.toggleable),
		[pages],
	);
	// The routes not yet in the menu — adding the same page twice is noise.
	const availablePages = useMemo(
		() =>
			pages.filter(
				(page) =>
					page.route !== "" &&
					!view.menu.some((row) => row.href.trim() === page.route),
			),
		[pages, view.menu],
	);

	const logoInputRef = useRef<HTMLInputElement | null>(null);
	const [logoPickerOpen, setLogoPickerOpen] = useState(false);
	const [pagePick, setPagePick] = useState("");

	// The logo lands in the library's root (page '') — the one folder every
	// page's images can see — and the field takes the url it comes back as.
	const logoMutation = useMutation({
		meta: { silent: true },
		mutationFn: async (file: File) =>
			uploadSiteImage(
				projectId,
				siteId,
				file.name,
				await readFileBase64(file),
				"",
			),
		onSuccess: (image) => {
			set({ logo: image.url });
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "images"],
			});
			if (logoInputRef.current) logoInputRef.current.value = "";
		},
	});

	// The per-page switches save the moment they flip — there is no «Save» for
	// them, and the response is the page as it now stands, so the list is
	// patched in place before it is read again.
	const chromeMutation = useMutation({
		meta: { silent: true },
		mutationFn: (input: SitePageChromeInput) =>
			setSitePageChrome(projectId, siteId, input),
		onSuccess: (updated) => {
			qc.setQueryData<SitePage[]>(
				sitePagesQueryOptions(projectId, siteId).queryKey,
				(previous) =>
					previous?.map((page) =>
						page.entry === updated.entry ? updated : page,
					),
			);
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "pages"],
			});
			invalidateChrome();
		},
	});

	if (collectionsQuery.isPending) {
		return (
			<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-3">
				<Skeleton className="h-4 w-40 rounded-md" />
				<Skeleton className="h-8 rounded-lg" />
				<Skeleton className="h-8 rounded-lg" />
				<Skeleton className="h-24 rounded-lg" />
			</div>
		);
	}

	if (collectionsQuery.isError) {
		return (
			<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
				{t("sites.detail.chrome.loadFailed")}
			</p>
		);
	}

	if (!siteCollection) {
		// A site older than the kit has no header settings to edit: the chrome is
		// the kit's components plus this collection, so the honest answer is the one
		// action that creates them.
		return (
			<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("sites.detail.chrome.noKit")}
				</p>
				{canWrite && (
					<Button
						size="sm"
						variant="outline"
						disabled={kitMutation.isPending}
						onClick={() => kitMutation.mutate()}
					>
						{kitMutation.isPending && (
							<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
						)}
						{kitMutation.isPending
							? t("sites.detail.chrome.applyKitSaving")
							: t("sites.detail.chrome.applyKit")}
					</Button>
				)}
				{kitMutation.error && (
					<p className="text-xs text-destructive">
						{t("sites.detail.chrome.applyKitFailed")}
					</p>
				)}
			</div>
		);
	}

	const saveError = saveMutation.error
		? t("sites.detail.chrome.saveFailed")
		: null;
	const logoRef = imageLibraryRef(view.logo);

	return (
		<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-5">
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.chrome.description")}
			</p>

			{/* A file that has never been written reads as an error; the form still
			    opens on the defaults, and the save is what creates it. */}
			{entryQuery.isError && (
				<p className="text-xs text-muted-foreground rounded-md bg-muted/40 px-3 py-2">
					{t("sites.detail.chrome.noEntry")}
				</p>
			)}

			{/* The live preview: the same values the controls hold, drawn the way the
			    header and the footer read them, so the result is visible before the
			    save — and the switches are visible too. */}
			<div
				data-testid="chrome-preview"
				className="rounded-lg border border-border/60 bg-background/60 px-3 py-2.5 space-y-2"
			>
				<p className="text-[11px] uppercase tracking-wide text-muted-foreground">
					{t("sites.detail.chrome.preview.title")}
				</p>
				{view.hideHeader ? (
					<p
						data-testid="chrome-preview-header-hidden"
						className="text-xs text-muted-foreground rounded-md border border-dashed border-border/60 px-2.5 py-2"
					>
						{t("sites.detail.chrome.preview.headerHidden")}
					</p>
				) : (
					<div
						data-testid="chrome-preview-header"
						className="flex flex-wrap items-center gap-2 rounded-md border border-border/60 px-2.5 py-2"
					>
						{logoRef ? (
							<SiteImageThumb
								projectId={projectId}
								siteId={siteId}
								image={{
									name: logoRef.name,
									page: logoRef.page,
									url: view.logo,
									size: 0,
									alt: t("sites.detail.chrome.logo.previewAlt"),
								}}
								className="size-6 shrink-0"
							/>
						) : view.logo.trim() ? (
							<img
								src={view.logo.trim()}
								alt={t("sites.detail.chrome.logo.previewAlt")}
								className="size-6 shrink-0 rounded-md object-contain"
							/>
						) : null}
						<span className="text-xs font-semibold truncate">
							{view.name.trim() || "—"}
						</span>
						{view.menu
							.filter((row) => row.label.trim())
							.map((row) => (
								<span
									key={`${row.href}|${row.label}`}
									className="text-[11px] text-muted-foreground"
								>
									{row.label.trim()}
								</span>
							))}
						{view.cta.label.trim() && (
							<span className="ml-auto rounded-full bg-primary px-2 py-0.5 text-[11px] text-primary-foreground">
								{view.cta.label.trim()}
							</span>
						)}
					</div>
				)}
				{view.hideFooter ? (
					<p
						data-testid="chrome-preview-footer-hidden"
						className="text-xs text-muted-foreground rounded-md border border-dashed border-border/60 px-2.5 py-2"
					>
						{t("sites.detail.chrome.preview.footerHidden")}
					</p>
				) : (
					<div
						data-testid="chrome-preview-footer"
						className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md border border-border/60 px-2.5 py-2 text-[11px] text-muted-foreground"
					>
						{[
							view.contacts.email.trim(),
							view.contacts.phone.trim(),
							view.contacts.address.trim(),
						]
							.filter(Boolean)
							.map((line) => (
								<span key={line}>{line}</span>
							))}
						{view.socials
							.filter((row) => row.label.trim())
							.map((row) => (
								<span key={`${row.href}|${row.label}`}>{row.label.trim()}</span>
							))}
						{view.legal.trim() && (
							<span className="ml-auto">{view.legal.trim()}</span>
						)}
					</div>
				)}
			</div>

			<div className="grid gap-2 sm:grid-cols-2">
				<div className="flex items-center justify-between gap-2 rounded-md border border-border/60 px-3 py-2">
					<Label htmlFor="chrome-hide-header" className="text-xs">
						{t("sites.detail.chrome.showHeader")}
					</Label>
					<Switch
						id="chrome-hide-header"
						aria-label={t("sites.detail.chrome.showHeader")}
						checked={!view.hideHeader}
						disabled={!canWrite}
						onCheckedChange={(checked) => set({ hideHeader: !checked })}
					/>
				</div>
				<div className="flex items-center justify-between gap-2 rounded-md border border-border/60 px-3 py-2">
					<Label htmlFor="chrome-hide-footer" className="text-xs">
						{t("sites.detail.chrome.showFooter")}
					</Label>
					<Switch
						id="chrome-hide-footer"
						aria-label={t("sites.detail.chrome.showFooter")}
						checked={!view.hideFooter}
						disabled={!canWrite}
						onCheckedChange={(checked) => set({ hideFooter: !checked })}
					/>
				</div>
			</div>

			<Section
				title={t("sites.detail.chrome.section.head")}
				hint={t("sites.detail.chrome.section.headHint")}
			>
				<div className="grid gap-3 sm:grid-cols-2">
					<Field
						id="chrome-name"
						label={t("sites.detail.chrome.field.name")}
						hint={t("sites.detail.chrome.hint.name")}
					>
						<Input
							id="chrome-name"
							value={view.name}
							disabled={!canWrite}
							aria-invalid={view.name.trim().length === 0}
							onChange={(event) => set({ name: event.target.value })}
						/>
					</Field>
					<Field
						id="chrome-home"
						label={t("sites.detail.chrome.field.home")}
						hint={t("sites.detail.chrome.hint.home")}
					>
						<Input
							id="chrome-home"
							value={view.home}
							placeholder="/"
							disabled={!canWrite}
							onChange={(event) => set({ home: event.target.value })}
						/>
					</Field>
					<div className="sm:col-span-2">
						<Field
							id="chrome-description"
							label={t("sites.detail.chrome.field.description")}
							hint={t("sites.detail.chrome.hint.description")}
						>
							<Input
								id="chrome-description"
								value={view.description}
								disabled={!canWrite}
								onChange={(event) => set({ description: event.target.value })}
							/>
						</Field>
					</div>
					<Field
						id="chrome-logo"
						label={t("sites.detail.chrome.field.logo")}
						hint={t("sites.detail.chrome.hint.logo")}
					>
						<div className="flex items-start gap-2">
							{view.logo.trim() && (
								<div className="size-10 shrink-0">
									{logoRef ? (
										<SiteImageThumb
											projectId={projectId}
											siteId={siteId}
											image={{
												name: logoRef.name,
												page: logoRef.page,
												url: view.logo,
												size: 0,
												alt: t("sites.detail.chrome.logo.previewAlt"),
											}}
											className="size-10"
										/>
									) : (
										<img
											src={view.logo.trim()}
											alt={t("sites.detail.chrome.logo.previewAlt")}
											className="size-10 rounded-md border object-contain"
										/>
									)}
								</div>
							)}
							<div className="flex-1 space-y-1.5">
								<Input
									id="chrome-logo"
									value={view.logo}
									placeholder="/images/logo.svg"
									disabled={!canWrite}
									onChange={(event) => set({ logo: event.target.value })}
								/>
								{canWrite && (
									<div className="flex flex-wrap items-center gap-1.5">
										<input
											ref={logoInputRef}
											type="file"
											accept="image/*"
											className="hidden"
											data-testid="chrome-logo-file"
											onChange={(event) => {
												const file = event.target.files?.[0];
												if (file) logoMutation.mutate(file);
											}}
										/>
										<Button
											size="sm"
											variant="outline"
											disabled={logoMutation.isPending}
											onClick={() => logoInputRef.current?.click()}
										>
											{logoMutation.isPending ? (
												<Spinner
													aria-hidden="true"
													className="mr-1.5 size-3.5"
												/>
											) : (
												<Upload className="size-3.5 mr-1.5" />
											)}
											{logoMutation.isPending
												? t("sites.detail.chrome.logo.uploading")
												: t("sites.detail.chrome.logo.upload")}
										</Button>
										<Button
											size="sm"
											variant="outline"
											disabled={logoMutation.isPending}
											onClick={() => setLogoPickerOpen(true)}
										>
											<ImagePlus className="size-3.5 mr-1.5" />
											{t("sites.detail.chrome.logo.library")}
										</Button>
										{view.logo.trim() && (
											<Button
												size="sm"
												variant="ghost"
												disabled={logoMutation.isPending}
												onClick={() => set({ logo: "" })}
											>
												<Trash2 className="size-3.5 mr-1.5" />
												{t("sites.detail.chrome.logo.remove")}
											</Button>
										)}
									</div>
								)}
								{logoMutation.error && (
									<p className="text-[11px] text-destructive">
										{t("sites.detail.chrome.logo.uploadFailed")}
									</p>
								)}
							</div>
						</div>
					</Field>
					<Field
						id="chrome-ogImage"
						label={t("sites.detail.chrome.field.ogImage")}
						hint={t("sites.detail.chrome.hint.ogImage")}
					>
						<Input
							id="chrome-ogImage"
							value={view.ogImage}
							placeholder="/images/og.png"
							disabled={!canWrite}
							onChange={(event) => set({ ogImage: event.target.value })}
						/>
					</Field>
				</div>
			</Section>

			<Section
				title={t("sites.detail.chrome.section.header")}
				hint={t("sites.detail.chrome.section.headerHint")}
			>
				<p className="text-xs font-medium">
					{t("sites.detail.chrome.field.menu")}
				</p>
				{view.menu.length === 0 && (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.chrome.emptyMenu")}
					</p>
				)}
				{view.menu.map((row, at) => (
					<LinkRow
						// The row's own position is what the controls address, and the
						// owner is editing both of its strings.
						// biome-ignore lint/suspicious/noArrayIndexKey: rows are positional
						key={at}
						labelPlaceholder={t("sites.detail.chrome.row.label")}
						hrefPlaceholder={t("sites.detail.chrome.row.href")}
						disabled={!canWrite}
						canUp={at > 0}
						canDown={at < view.menu.length - 1}
						row={row}
						onChange={(next) =>
							set({
								menu: view.menu.map((item, index) =>
									index === at ? next : item,
								),
							})
						}
						onMove={(delta) => set({ menu: move(view.menu, at, delta) })}
						onRemove={() =>
							set({ menu: view.menu.filter((_, index) => index !== at) })
						}
					/>
				))}
				<div className="flex flex-wrap items-center gap-2">
					<Button
						size="sm"
						variant="outline"
						disabled={!canWrite}
						onClick={() =>
							set({ menu: [...view.menu, { label: "", href: "/" }] })
						}
					>
						<Plus className="size-3.5 mr-1.5" />
						{t("sites.detail.chrome.addMenu")}
					</Button>
					{availablePages.length > 0 ? (
						<div className="flex items-center gap-1.5">
							<NativeSelect
								aria-label={t("sites.detail.chrome.menuFromPage")}
								value={pagePick}
								disabled={!canWrite}
								className="h-8 w-48 text-xs"
								onChange={(event) => setPagePick(event.target.value)}
							>
								<NativeSelectOption value="">
									{t("sites.detail.chrome.menuPagePlaceholder")}
								</NativeSelectOption>
								{availablePages.map((page) => (
									<NativeSelectOption key={page.route} value={page.route}>
										{`${page.title.trim() || page.route} (${page.route})`}
									</NativeSelectOption>
								))}
							</NativeSelect>
							<Button
								size="sm"
								variant="outline"
								disabled={!canWrite || pagePick === ""}
								onClick={() => {
									const picked = availablePages.find(
										(page) => page.route === pagePick,
									);
									if (!picked) return;
									set({
										menu: [
											...view.menu,
											{
												label: picked.title.trim() || picked.route,
												href: picked.route,
											},
										],
									});
									setPagePick("");
								}}
							>
								{t("sites.detail.chrome.menuAddPage")}
							</Button>
						</div>
					) : (
						pagesQuery.isSuccess &&
						view.menu.length === 0 && (
							<span className="text-xs text-muted-foreground">
								{t("sites.detail.chrome.menuNoPages")}
							</span>
						)
					)}
				</div>

				<div className="grid gap-3 sm:grid-cols-3 pt-1">
					<Field
						id="chrome-cta-label"
						label={t("sites.detail.chrome.field.ctaLabel")}
						hint={t("sites.detail.chrome.hint.ctaLabel")}
					>
						<Input
							id="chrome-cta-label"
							value={view.cta.label}
							disabled={!canWrite}
							onChange={(event) =>
								set({ cta: { ...view.cta, label: event.target.value } })
							}
						/>
					</Field>
					<Field
						id="chrome-cta-target"
						label={t("sites.detail.chrome.field.ctaTarget")}
						hint={t("sites.detail.chrome.hint.ctaTarget")}
					>
						<NativeSelect
							id="chrome-cta-target"
							value={view.ctaTarget}
							disabled={!canWrite}
							className="h-8 text-xs"
							onChange={(event) => {
								const target = event.target.value as ChromeCtaTarget;
								// Switching the target drops the other one's value: only the
								// chosen target travels, so a stale value would never show
								// but would come back the moment the target flips again.
								set({
									ctaTarget: target,
									cta:
										target === "form"
											? { ...view.cta, href: "" }
											: { ...view.cta, form: "" },
								});
							}}
						>
							<NativeSelectOption value="link">
								{t("sites.detail.chrome.field.ctaTargetLink")}
							</NativeSelectOption>
							<NativeSelectOption value="form">
								{t("sites.detail.chrome.field.ctaTargetForm")}
							</NativeSelectOption>
						</NativeSelect>
					</Field>
					{view.ctaTarget === "form" ? (
						<Field
							id="chrome-cta-form"
							label={t("sites.detail.chrome.field.ctaForm")}
							hint={t("sites.detail.chrome.hint.ctaForm")}
						>
							<Input
								id="chrome-cta-form"
								value={view.cta.form}
								disabled={!canWrite}
								onChange={(event) =>
									set({ cta: { ...view.cta, form: event.target.value } })
								}
							/>
						</Field>
					) : (
						<Field
							id="chrome-cta-href"
							label={t("sites.detail.chrome.field.ctaHref")}
							hint={t("sites.detail.chrome.hint.ctaHref")}
						>
							<Input
								id="chrome-cta-href"
								value={view.cta.href}
								placeholder="/pricing"
								disabled={!canWrite}
								onChange={(event) =>
									set({ cta: { ...view.cta, href: event.target.value } })
								}
							/>
						</Field>
					)}
				</div>
			</Section>

			<Section
				title={t("sites.detail.chrome.section.footer")}
				hint={t("sites.detail.chrome.section.footerHint")}
			>
				<div className="grid gap-3 sm:grid-cols-3">
					{(
						[
							["email", "chrome-contacts-email"],
							["phone", "chrome-contacts-phone"],
							["address", "chrome-contacts-address"],
						] as const
					).map(([key, id]) => (
						<Field
							key={key}
							id={id}
							label={t(`sites.detail.chrome.field.${key}`)}
							hint={t(`sites.detail.chrome.hint.${key}`)}
						>
							<Input
								id={id}
								value={view.contacts[key]}
								disabled={!canWrite}
								onChange={(event) =>
									set({
										contacts: { ...view.contacts, [key]: event.target.value },
									})
								}
							/>
						</Field>
					))}
				</div>

				<p className="text-xs font-medium pt-1">
					{t("sites.detail.chrome.field.socials")}
				</p>
				{view.socials.length === 0 && (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.chrome.emptySocials")}
					</p>
				)}
				{view.socials.map((row, at) => (
					<LinkRow
						// biome-ignore lint/suspicious/noArrayIndexKey: rows are positional
						key={at}
						labelPlaceholder={t("sites.detail.chrome.row.socialLabel")}
						hrefPlaceholder={t("sites.detail.chrome.row.href")}
						disabled={!canWrite}
						canUp={at > 0}
						canDown={at < view.socials.length - 1}
						row={row}
						onChange={(next) =>
							set({
								socials: view.socials.map((item, index) =>
									index === at ? next : item,
								),
							})
						}
						onMove={(delta) => set({ socials: move(view.socials, at, delta) })}
						onRemove={() =>
							set({
								socials: view.socials.filter((_, index) => index !== at),
							})
						}
					/>
				))}
				<Button
					size="sm"
					variant="outline"
					disabled={!canWrite}
					onClick={() =>
						set({ socials: [...view.socials, { label: "", href: "https://" }] })
					}
				>
					<Plus className="size-3.5 mr-1.5" />
					{t("sites.detail.chrome.addSocial")}
				</Button>

				<Field
					id="chrome-legal"
					label={t("sites.detail.chrome.field.legal")}
					hint={t("sites.detail.chrome.hint.legal")}
				>
					<Input
						id="chrome-legal"
						value={view.legal}
						disabled={!canWrite}
						onChange={(event) => set({ legal: event.target.value })}
					/>
				</Field>
			</Section>

			{/* Per-page switches: the flags live in each page's own entry, so a
			    single route can drop the chrome the rest of the site keeps. They
			    save the moment they flip — no «Save» button of their own. */}
			<Section
				title={t("sites.detail.chrome.section.pages")}
				hint={t("sites.detail.chrome.section.pagesHint")}
			>
				{pagesQuery.isPending ? (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.chrome.pages.loading")}
					</p>
				) : pagesQuery.isError ? (
					<p className="text-xs text-destructive">
						{t("sites.detail.chrome.pages.loadFailed")}
					</p>
				) : toggleablePages.length === 0 ? (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.chrome.pages.empty")}
					</p>
				) : (
					<div className="space-y-1.5">
						<div className="flex items-center gap-2 pl-1 text-[11px] text-muted-foreground">
							<span className="flex-1" />
							<span className="w-14 text-center">
								{t("sites.detail.chrome.pages.headerColumn")}
							</span>
							<span className="w-14 text-center">
								{t("sites.detail.chrome.pages.footerColumn")}
							</span>
						</div>
						{toggleablePages.map((page) => (
							<div
								key={page.entry}
								className="flex items-center gap-2 rounded-md border border-border/60 px-3 py-1.5"
							>
								<div className="min-w-0 flex-1">
									<p className="text-xs font-medium truncate">
										{page.title.trim() || page.route}
									</p>
									<p className="text-[11px] text-muted-foreground font-mono truncate">
										{page.route}
									</p>
								</div>
								<div className="flex w-14 justify-center">
									<Switch
										size="sm"
										aria-label={t("sites.detail.chrome.pages.showHeaderFor", {
											route: page.route,
										})}
										checked={!page.hide_header}
										disabled={!canWrite || chromeMutation.isPending}
										onCheckedChange={(checked) =>
											chromeMutation.mutate({
												entry: page.entry,
												hide_header: !checked,
												hide_footer: page.hide_footer,
											})
										}
									/>
								</div>
								<div className="flex w-14 justify-center">
									<Switch
										size="sm"
										aria-label={t("sites.detail.chrome.pages.showFooterFor", {
											route: page.route,
										})}
										checked={!page.hide_footer}
										disabled={!canWrite || chromeMutation.isPending}
										onCheckedChange={(checked) =>
											chromeMutation.mutate({
												entry: page.entry,
												hide_header: page.hide_header,
												hide_footer: !checked,
											})
										}
									/>
								</div>
							</div>
						))}
					</div>
				)}
				{chromeMutation.error && (
					<p className="text-xs text-destructive">
						{t("sites.detail.chrome.pages.saveFailed")}
					</p>
				)}
			</Section>

			<div className="flex flex-wrap items-center gap-2 border-t border-border/60 pt-3">
				<Button
					size="sm"
					disabled={
						!canWrite ||
						!dirty ||
						view.name.trim().length === 0 ||
						saveMutation.isPending
					}
					onClick={() => saveMutation.mutate()}
				>
					{saveMutation.isPending && (
						<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
					)}
					{saveMutation.isPending
						? t("sites.detail.chrome.saving")
						: t("sites.detail.chrome.save")}
				</Button>
				{dirty && (
					<Button size="sm" variant="ghost" onClick={() => setDraft(null)}>
						{t("sites.detail.chrome.reset")}
					</Button>
				)}
				{view.name.trim().length === 0 && (
					<span className="text-xs text-destructive">
						{t("sites.detail.chrome.nameRequired")}
					</span>
				)}
				<div className="flex-1" />
				{!canWrite && (
					<span className="text-xs text-muted-foreground">
						{t("sites.detail.chrome.readOnly")}
					</span>
				)}
			</div>

			{saveError && (
				<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
					{saveError}
				</p>
			)}

			<SiteImagePickerDialog
				projectId={projectId}
				siteId={siteId}
				page=""
				open={logoPickerOpen}
				onOpenChange={setLogoPickerOpen}
				onPicked={(image) => set({ logo: image.url })}
			/>
		</div>
	);
}

function Section({
	title,
	hint,
	children,
}: {
	title: string;
	hint?: string;
	children: ReactNode;
}) {
	return (
		<section className="space-y-2.5">
			<div className="space-y-0.5">
				<h3 className="text-sm font-medium">{title}</h3>
				{hint && <p className="text-xs text-muted-foreground">{hint}</p>}
			</div>
			{children}
		</section>
	);
}

function Field({
	id,
	label,
	hint,
	children,
}: {
	id: string;
	label: string;
	hint?: string;
	children: ReactNode;
}) {
	return (
		<div className="space-y-1">
			<Label htmlFor={id} className="text-xs text-muted-foreground">
				{label}
			</Label>
			{children}
			{hint && <p className="text-[11px] text-muted-foreground">{hint}</p>}
		</div>
	);
}

function LinkRow({
	row,
	labelPlaceholder,
	hrefPlaceholder,
	disabled,
	canUp,
	canDown,
	onChange,
	onMove,
	onRemove,
}: {
	row: ChromeLink;
	labelPlaceholder: string;
	hrefPlaceholder: string;
	disabled: boolean;
	canUp: boolean;
	canDown: boolean;
	onChange: (next: ChromeLink) => void;
	onMove: (delta: number) => void;
	onRemove: () => void;
}) {
	const { t } = useTranslation("projects");
	return (
		<div className="flex flex-wrap items-center gap-1.5">
			<Input
				aria-label={labelPlaceholder}
				value={row.label}
				placeholder={labelPlaceholder}
				disabled={disabled}
				className="h-8 w-full max-w-40 text-xs"
				onChange={(event) => onChange({ ...row, label: event.target.value })}
			/>
			<Input
				aria-label={hrefPlaceholder}
				value={row.href}
				placeholder={hrefPlaceholder}
				disabled={disabled}
				className="h-8 min-w-40 flex-1 font-mono text-xs"
				onChange={(event) => onChange({ ...row, href: event.target.value })}
			/>
			<Button
				variant="ghost"
				size="icon"
				className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
				title={t("sites.detail.chrome.moveUp")}
				aria-label={t("sites.detail.chrome.moveUp")}
				disabled={disabled || !canUp}
				onClick={() => onMove(-1)}
			>
				<ArrowUp className="size-3.5" />
			</Button>
			<Button
				variant="ghost"
				size="icon"
				className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
				title={t("sites.detail.chrome.moveDown")}
				aria-label={t("sites.detail.chrome.moveDown")}
				disabled={disabled || !canDown}
				onClick={() => onMove(1)}
			>
				<ArrowDown className="size-3.5" />
			</Button>
			<Button
				variant="ghost"
				size="icon"
				className="size-7 shrink-0 text-muted-foreground hover:text-destructive"
				title={t("sites.detail.chrome.removeRow")}
				aria-label={t("sites.detail.chrome.removeRow")}
				disabled={disabled}
				onClick={onRemove}
			>
				<Trash2 className="size-3.5" />
			</Button>
		</div>
	);
}
