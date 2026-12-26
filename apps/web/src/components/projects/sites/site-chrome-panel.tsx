import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { type ReactNode, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
	applySiteKit,
	collectionRelativeEntry,
	contentCollectionsQueryOptions,
	contentEntryQueryOptions,
	saveContentEntry,
	siteQueryOptions,
	sitesKey,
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
	contacts: { email: string; phone: string; address: string };
	socials: ChromeLink[];
	legal: string;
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
	return {
		name: str(source.name) || fallbackName,
		description: str(source.description),
		ogImage: str(source.ogImage),
		logo: str(source.logo),
		home: str(source.home),
		menu: links(source.menu),
		cta: {
			label: str(cta.label),
			href: str(cta.href),
			form: str(cta.form),
		},
		contacts: {
			email: str(contacts.email),
			phone: str(contacts.phone),
			address: str(contacts.address),
		},
		socials: links(source.socials),
		legal: str(source.legal),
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
		putGroup(next, "cta", {
			label: draft.cta.label,
			href: draft.cta.href,
			form: draft.cta.form,
		});
	} else {
		delete next.cta;
	}
	putGroup(next, "contacts", draft.contacts);
	putLinks(next, "socials", draft.socials);
	putString(next, "legal", draft.legal);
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
		mutationFn: () =>
			saveContentEntry(
				projectId,
				siteId,
				SITE_COLLECTION,
				entryPath,
				draftToPayload(stored ?? {}, view),
			),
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

	const set = (patch: Partial<ChromeDraft>) => setDraft({ ...view, ...patch });

	const saveError = saveMutation.error
		? t("sites.detail.chrome.saveFailed")
		: null;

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
						<Input
							id="chrome-logo"
							value={view.logo}
							placeholder="/images/logo.svg"
							disabled={!canWrite}
							onChange={(event) => set({ logo: event.target.value })}
						/>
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
