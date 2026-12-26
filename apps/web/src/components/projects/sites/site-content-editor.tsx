import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	ArrowDown,
	ArrowUp,
	ChevronDown,
	ChevronRight,
	FilePlus2,
	FileText,
	Images,
	RefreshCw,
	Sparkles,
	Trash2,
} from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
	isImageField,
	SiteImageGenerateDialog,
	useSiteRef,
} from "@/components/projects/sites/site-image-generate-dialog";
import {
	imageLibraryRef,
	SiteImagePageScope,
	SiteImagePickerDialog,
	SiteImageThumb,
	useSiteImagePage,
} from "@/components/projects/sites/site-image-picker";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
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
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import {
	type ContentCollection,
	type ContentSchemaNode,
	collectionRelativeEntry,
	contentCollectionsQueryOptions,
	contentEntryQueryOptions,
	imagePageForEntry,
	refreshContentSchemas,
	saveContentEntry,
	sitesKey,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The CMS editor over a site's Astro content collections (slice B of the
// Astro Sites plan, extended by slice J of the growth plan): collection
// tabs, the entry file list and forms rendered from the dumped Zod schemas
// (JSON-Schema form — see site-api.ts's ContentSchemaNode). Saving validates
// inside the site's environment against the real schema and auto-commits when
// a Git repository is linked; a schema refusal surfaces as the global error
// toast (CONTENT_ENTRY_INVALID carries the zod message).
//
// Click-to-edit (slice J): every field carries its key as data-paca-field —
// the same marker the preview iframe's runtime reads — so clicking an element
// in the preview focuses the matching control here (focusedField), and
// focusing a control outlines the element in the preview.

export function SiteContentEditor({
	projectId,
	siteId,
	canWrite,
	focusedField,
	locales,
	defaultLocale,
	onTranslate,
}: {
	projectId: string;
	siteId: string;
	canWrite: boolean;
	/** The field a preview click reported — scrolled to and outlined. */
	focusedField?: string;
	/** The site's language set (slice L) — empty means one language. */
	locales?: string[];
	/** Which of them Astro serves without a URL prefix. */
	defaultLocale?: string;
	/** Hands a phrased request over to the site's «Edit with AI» panel. */
	onTranslate?: (instruction: string) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const formRef = useRef<HTMLDivElement | null>(null);
	const { data: collections, isLoading } = useQuery(
		contentCollectionsQueryOptions(projectId, siteId),
	);

	const [collectionName, setCollectionName] = useState<string>("");
	const [entryPath, setEntryPath] = useState<string>("");
	const [newOpen, setNewOpen] = useState(false);
	const [newPath, setNewPath] = useState("");
	// Multilingual site (slice L, decision 15): the language a new entry is
	// written in and the language an existing one is translated into. Both
	// fall back to the site's default, which is also what the schema's own
	// locale enum offers first.
	const languageSet = (locales ?? []).filter((l) => l.length > 0);
	const isMultilingual = languageSet.length > 1;
	const primaryLocale = defaultLocale || languageSet[0] || "";
	const [newLocale, setNewLocale] = useState("");
	const [translateLocale, setTranslateLocale] = useState("");

	const collection: ContentCollection | undefined =
		collections?.find((c) => c.name === collectionName) ?? collections?.[0];

	// Slice C: a page's own pictures live in public/images/pages/<slug>/, so the
	// image fields of a 'pages' record pick from (and file into) that record's
	// folder. Any other collection has no page of its own and keeps working on
	// the library's root.
	const imagePage =
		collection?.name === "pages" ? imagePageForEntry(entryPath) : "";

	// Keep the active collection in sync with the dump (a refresh can add
	// or rename collections).
	useEffect(() => {
		if (
			collections?.length &&
			!collections.some((c) => c.name === collectionName)
		) {
			setCollectionName(collections[0].name);
			setEntryPath("");
		}
	}, [collections, collectionName]);

	const entryQuery = useQuery(
		contentEntryQueryOptions(
			projectId,
			siteId,
			collection?.name ?? "",
			entryPath,
		),
	);

	const [values, setValues] = useState<Record<string, unknown>>({});
	// Autosave (growth-plan slice J, J5): the baseline tracks the last
	// loaded/saved serialization; a deviation from it schedules a debounced
	// save. The file is rewritten atomically with its key order, comments
	// and formatting preserved (see pacaSaveScript).
	const [baseline, setBaseline] = useState("{}");
	const valuesRef = useRef(values);
	valuesRef.current = values;
	useEffect(() => {
		if (entryQuery.data?.data) {
			setValues(entryQuery.data.data);
			setBaseline(JSON.stringify(entryQuery.data.data));
		}
	}, [entryQuery.data]);

	// Click-to-edit (preview -> editor): a preview click reported a field —
	// scroll its control into view and outline it briefly. The attribute
	// value is untrusted (it comes from the preview), so the match compares
	// the attribute directly instead of interpolating it into a selector.
	useEffect(() => {
		if (!focusedField) return;
		const root = formRef.current;
		if (!root) return;
		let target: HTMLElement | null = null;
		for (const el of root.querySelectorAll<HTMLElement>("[data-paca-field]")) {
			if (el.getAttribute("data-paca-field") === focusedField) {
				target = el;
				break;
			}
		}
		if (!target) return;
		target.scrollIntoView({ behavior: "smooth", block: "center" });
		target.classList.add("ring-2", "ring-primary", "rounded-lg");
		const timer = window.setTimeout(
			() => target?.classList.remove("ring-2", "ring-primary", "rounded-lg"),
			1500,
		);
		return () => window.clearTimeout(timer);
	}, [focusedField]);

	const saveMutation = useMutation({
		meta: { success: "saved", subject: "site" },
		mutationFn: async (payload: Record<string, unknown>) => {
			await saveContentEntry(
				projectId,
				siteId,
				collection?.name ?? "",
				entryPath,
				payload,
			);
			return payload;
		},
		onSuccess: (payload) => {
			setBaseline(JSON.stringify(payload));
			// The save refreshes the dump best-effort on the server side —
			// refetch both so the entry list (a new file appears) and the
			// schemas stay current.
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "content"],
			});
		},
	});

	// Autosave: only an entry that exists on disk (a brand-new path goes
	// through the explicit Save click), a short pause after the last edit.
	const dirty = JSON.stringify(values) !== baseline;
	// biome-ignore lint/correctness/useExhaustiveDependencies: the timer fires the save with the latest values on purpose
	useEffect(() => {
		if (!canWrite || !dirty || !entryQuery.isSuccess) return;
		const timer = window.setTimeout(() => {
			saveMutation.mutate(valuesRef.current);
		}, 1500);
		return () => window.clearTimeout(timer);
	}, [dirty, canWrite, entryQuery.isSuccess]);

	const refreshMutation = useMutation({
		mutationFn: () => refreshContentSchemas(projectId, siteId),
		onSuccess: () => {
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "content"],
			});
		},
	});

	if (isLoading) {
		return (
			<div className="space-y-3">
				<Skeleton className="h-8 w-48 rounded-lg" />
				<Skeleton className="h-64 rounded-xl" />
			</div>
		);
	}

	if (!collections?.length) {
		return (
			<div className="rounded-xl border border-border/60 bg-card px-5 py-4">
				<p className="text-sm text-muted-foreground">
					{t("sites.detail.content.noCollections")}
				</p>
			</div>
		);
	}

	const active = collection?.name ?? "";

	// entryPath is collection-relative — the shape read/save take — while the
	// entry list labels files by their workspace path, so the form header
	// rebuilds the full path instead of showing a bare stem.
	const entryDisplay = entryPath ? `src/content/${active}/${entryPath}` : "";

	// Which language the open entry is written in: what its data declares,
	// else the language its folder names, else the site's default. The
	// translation target is then anything else the site serves.
	const declaredLocale =
		typeof values.locale === "string" ? values.locale.trim() : "";
	const folderLocale = languageSet.find(
		(locale) => entryPath.split("/")[0]?.toLowerCase() === locale.toLowerCase(),
	);
	const entryLocale = declaredLocale || folderLocale || primaryLocale;
	const translateTargets = languageSet.filter(
		(locale) => locale.toLowerCase() !== entryLocale.toLowerCase(),
	);
	const translateTarget =
		translateLocale && translateTargets.includes(translateLocale)
			? translateLocale
			: (translateTargets[0] ?? "");

	return (
		<div className="rounded-xl border border-border/60 bg-card">
			{/* Header: collection tabs + actions */}
			<div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/50 px-4 py-3">
				<div className="flex flex-wrap items-center gap-1.5">
					{collections.map((c) => (
						<Button
							key={c.name}
							variant={c.name === active ? "secondary" : "ghost"}
							size="sm"
							className="h-7 text-xs"
							onClick={() => {
								setCollectionName(c.name);
								setEntryPath("");
							}}
						>
							{c.name}
							<span className="ml-1 text-muted-foreground">
								{c.entry_paths.length}
							</span>
						</Button>
					))}
				</div>
				<div className="flex items-center gap-1.5">
					{canWrite && (
						<Button
							variant="outline"
							size="sm"
							className="h-7 text-xs"
							onClick={() => {
								setNewLocale("");
								setNewOpen(true);
							}}
						>
							<FilePlus2 className="size-3.5 mr-1.5" />
							{t("sites.detail.content.newEntry")}
						</Button>
					)}
					{canWrite && (
						<Button
							variant="outline"
							size="sm"
							className="h-7 text-xs"
							disabled={refreshMutation.isPending}
							onClick={() => refreshMutation.mutate()}
						>
							{refreshMutation.isPending ? (
								<Spinner className="size-3.5 mr-1.5" />
							) : (
								<RefreshCw className="size-3.5 mr-1.5" />
							)}
							{t("sites.detail.content.refresh")}
						</Button>
					)}
				</div>
			</div>

			<div className="grid gap-0 md:grid-cols-[220px_1fr]">
				{/* Entry list */}
				<div className="border-b border-border/50 md:border-b-0 md:border-r p-2 max-h-[420px] overflow-y-auto">
					{collection?.entry_paths.length ? (
						<ul className="space-y-0.5">
							{collection.entry_paths.map((p) => (
								<li key={p}>
									<button
										type="button"
										className={cn(
											"w-full truncate rounded-md px-2 py-1.5 text-left text-xs transition-colors",
											collectionRelativeEntry(p, collection.name) === entryPath
												? "bg-primary/10 text-foreground"
												: "text-muted-foreground hover:bg-muted/50 hover:text-foreground",
										)}
										onClick={() =>
											setEntryPath(collectionRelativeEntry(p, collection.name))
										}
									>
										<FileText className="size-3 inline mr-1.5 align-[-2px]" />
										{p}
									</button>
								</li>
							))}
						</ul>
					) : (
						<p className="px-2 py-3 text-xs text-muted-foreground">
							{t("sites.detail.content.noEntries")}
						</p>
					)}
				</div>

				{/* Form */}
				<div className="p-4">
					{!entryPath ? (
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.content.selectEntry")}
						</p>
					) : entryQuery.isLoading ? (
						<div className="space-y-3">
							<Skeleton className="h-8 rounded-lg" />
							<Skeleton className="h-8 w-2/3 rounded-lg" />
						</div>
					) : (
						<div className="space-y-4" ref={formRef}>
							<p className="text-xs font-mono text-muted-foreground truncate">
								{entryDisplay}
							</p>
							<SiteImagePageScope page={imagePage}>
								<SchemaFields
									schema={collection?.schema}
									values={values}
									disabled={!canWrite}
									onChange={setValues}
								/>
							</SiteImagePageScope>
							{canWrite && (
								<div className="flex items-center gap-2">
									<Button
										size="sm"
										disabled={saveMutation.isPending}
										onClick={() => saveMutation.mutate(values)}
									>
										{saveMutation.isPending
											? t("sites.detail.content.saving")
											: t("sites.detail.content.save")}
									</Button>
									{dirty && !saveMutation.isPending && (
										<span className="text-xs text-muted-foreground">
											{t("sites.detail.content.unsaved")}
										</span>
									)}
								</div>
							)}
							{/* «Translate with AI» (slice L, decision 15): the
							    product never translates by itself — it phrases the
							    request and hands it to the site's agent, which
							    edits the real workspace and commits through
							    commit_site, exactly as «Edit with AI» does. */}
							{isMultilingual && onTranslate && (
								<div className="flex flex-wrap items-center gap-2 border-t border-border/40 pt-3">
									<Label className="text-xs text-muted-foreground">
										{t("sites.detail.content.translateLabel")}
									</Label>
									<Select
										value={translateTarget}
										onValueChange={(value) => setTranslateLocale(String(value))}
									>
										<SelectTrigger className="h-8 w-32 text-xs">
											<SelectValue />
										</SelectTrigger>
										<SelectContent>
											{translateTargets.map((locale) => (
												<SelectItem key={locale} value={locale}>
													{locale}
												</SelectItem>
											))}
										</SelectContent>
									</Select>
									<Button
										size="sm"
										variant="outline"
										disabled={!translateTarget}
										onClick={() =>
											onTranslate(
												t("sites.detail.content.translatePrompt", {
													collection: active,
													path: entryPath,
													from: entryLocale,
													to: translateTarget,
												}),
											)
										}
									>
										<Sparkles className="size-3.5 mr-1.5" />
										{t("sites.detail.content.translate")}
									</Button>
									<span className="text-xs text-muted-foreground">
										{t("sites.detail.content.translateHint", {
											locale: entryLocale,
										})}
									</span>
								</div>
							)}
						</div>
					)}
				</div>
			</div>

			{/* New entry dialog */}
			<Dialog open={newOpen} onOpenChange={setNewOpen}>
				<DialogContent>
					<DialogHeader>
						<DialogTitle>{t("sites.detail.content.newEntryTitle")}</DialogTitle>
						<DialogDescription>
							{t("sites.detail.content.newEntryDescription", {
								collection: active,
							})}
						</DialogDescription>
					</DialogHeader>
					<div className="space-y-2">
						{isMultilingual && (
							<div className="space-y-1.5">
								<Label htmlFor="site-content-new-locale">
									{t("sites.detail.content.localeLabel")}
								</Label>
								<Select
									value={newLocale || primaryLocale}
									onValueChange={(value) => setNewLocale(String(value))}
								>
									<SelectTrigger
										id="site-content-new-locale"
										className="h-8 text-xs w-full"
									>
										<SelectValue />
									</SelectTrigger>
									<SelectContent>
										{languageSet.map((locale) => (
											<SelectItem key={locale} value={locale}>
												{locale}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
								<p className="text-xs text-muted-foreground">
									{t("sites.detail.content.localeHint", {
										locale: newLocale || primaryLocale,
									})}
								</p>
							</div>
						)}
						<Label htmlFor="site-content-new-path">
							{t("sites.detail.content.pathLabel")}
						</Label>
						<Input
							id="site-content-new-path"
							value={newPath}
							placeholder="hello-world.json"
							onChange={(e) => setNewPath(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.content.pathHint")}
						</p>
					</div>
					<DialogFooter>
						<Button
							size="sm"
							disabled={!newPath.trim()}
							onClick={() => {
								const locale = newLocale || primaryLocale;
								const raw = newPath.trim();
								// Two languages sharing a slug must not fight over
								// one file, so a non-default language is filed under
								// its own tag. The schema's locale field stays the
								// source of truth — the folder is only collision
								// insurance for hand-written content.
								const path =
									locale &&
									locale !== primaryLocale &&
									!raw.startsWith(`${locale}/`)
										? `${locale}/${raw}`
										: raw;
								const seed = defaultValuesFor(collection?.schema);
								if (collection?.schema?.properties?.locale) {
									seed.locale = locale;
								}
								setNewOpen(false);
								setNewPath("");
								setNewLocale("");
								setCollectionName(active);
								setEntryPath(path);
								setValues(seed);
							}}
						>
							{t("sites.detail.content.create")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}

// defaultValuesFor seeds a new entry's form from the schema: required
// strings start empty, booleans false, numbers 0, string arrays [].
function defaultValuesFor(
	schema: ContentSchemaNode | undefined,
): Record<string, unknown> {
	const out: Record<string, unknown> = {};
	for (const [key, node] of Object.entries(schema?.properties ?? {})) {
		out[key] = defaultValueFor(node);
	}
	return out;
}

function defaultValueFor(node: ContentSchemaNode): unknown {
	// A const field (a discriminated union's type marker) carries its value.
	if (node.const !== undefined) return node.const;
	switch (node.type) {
		case "string":
			return node.enum?.[0] ?? "";
		case "number":
		case "integer":
			return 0;
		case "boolean":
			return false;
		case "array":
			return [];
		case "object":
			return defaultValuesFor(node);
		default:
			return "";
	}
}

// SchemaFields renders the form from the dumped schema — one field per
// property, nested objects recurse one level per fieldset, anything the
// renderer doesn't understand (unions, records) falls back to a raw JSON
// textarea so no field is ever unreachable.
function SchemaFields({
	schema,
	values,
	disabled,
	onChange,
}: {
	schema: ContentSchemaNode | undefined;
	values: Record<string, unknown>;
	disabled: boolean;
	onChange: (values: Record<string, unknown>) => void;
}) {
	const { t } = useTranslation("projects");
	const required = new Set(schema?.required ?? []);
	const set = (key: string, value: unknown) =>
		onChange({ ...values, [key]: value });

	const entries = Object.entries(schema?.properties ?? {});
	if (!entries.length) {
		return (
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.content.noFields")}
			</p>
		);
	}

	return (
		<div className="space-y-3">
			{entries.map(([key, node]) => {
				const isRequired = required.has(key);
				const label = (
					<Label key={key} className="text-xs">
						{key}
						{isRequired && <span className="text-destructive ml-0.5">*</span>}
					</Label>
				);
				return (
					<div key={key} className="space-y-1.5" data-paca-field={key}>
						{label}
						{node.description && (
							<p className="text-xs text-muted-foreground">
								{node.description}
							</p>
						)}
						<SchemaField
							node={node}
							fieldKey={key}
							value={values[key]}
							disabled={disabled}
							onChange={(v) => set(key, v)}
						/>
					</div>
				);
			})}
		</div>
	);
}

function SchemaField({
	node,
	fieldKey,
	value,
	disabled,
	onChange,
}: {
	node: ContentSchemaNode;
	/** The property name — only the picture affordance reads it. */
	fieldKey?: string;
	value: unknown;
	disabled: boolean;
	onChange: (value: unknown) => void;
}) {
	// The site whose content is edited (set by SiteImageScope at the editor's
	// root); without it the image affordance simply isn't offered.
	const siteRef = useSiteRef();
	if (node.type === "boolean") {
		return (
			<Checkbox
				checked={value === true}
				disabled={disabled}
				onCheckedChange={(checked) => onChange(checked === true)}
			/>
		);
	}
	if (node.type === "number" || node.type === "integer") {
		return (
			<Input
				type="number"
				className="h-8 text-xs"
				value={value == null ? "" : String(value)}
				disabled={disabled}
				onChange={(e) =>
					onChange(e.target.value === "" ? undefined : Number(e.target.value))
				}
			/>
		);
	}
	if (node.type === "array") {
		// Only string arrays get the friendly editor; anything else falls
		// through to the JSON textarea below.
		const isStringArray =
			node.items?.type === "string" && !node.items.enum && !node.items.anyOf;
		if (isStringArray) {
			const list = Array.isArray(value) ? value.map(String) : [];
			return (
				<Textarea
					className="min-h-20 text-xs font-mono"
					value={list.join("\n")}
					disabled={disabled}
					onChange={(e) =>
						onChange(
							e.target.value
								.split("\n")
								.map((s) => s.trim())
								.filter(Boolean),
						)
					}
				/>
			);
		}
		// Blocks (slice J): an array of discriminated unions edits as a
		// block list — add per type, reorder, per-variant field forms
		// (astroadmin's blocks-container, ported to React).
		const itemsUnion = node.items ? unionVariants(node.items) : null;
		if (itemsUnion) {
			return (
				<BlocksEditor
					{...itemsUnion}
					value={value}
					disabled={disabled}
					onChange={onChange}
				/>
			);
		}
	}
	// A single discriminated-union object field: a type picker plus the
	// chosen variant's field form.
	if (node.anyOf) {
		const union = unionVariants(node);
		if (union) {
			return (
				<VariantObjectEditor
					{...union}
					value={value}
					disabled={disabled}
					onChange={onChange}
				/>
			);
		}
	}
	if (node.type === "object" && node.properties) {
		return (
			<div className="rounded-lg border border-border/50 p-3 space-y-3">
				<SchemaFields
					schema={node}
					values={
						value && typeof value === "object"
							? (value as Record<string, unknown>)
							: {}
					}
					disabled={disabled}
					onChange={onChange}
				/>
			</div>
		);
	}
	if (node.type === "string" && node.enum?.length) {
		return (
			<Select
				value={value == null ? "" : String(value)}
				onValueChange={(v) => onChange(v)}
				disabled={disabled}
			>
				<SelectTrigger className="h-8 w-full max-w-xs text-xs">
					<SelectValue placeholder="…" />
				</SelectTrigger>
				<SelectContent>
					{node.enum.map((opt) => (
						<SelectItem key={opt} value={opt}>
							{opt}
						</SelectItem>
					))}
				</SelectContent>
			</Select>
		);
	}
	if (node.type === "string") {
		// An image() field (or a field that clearly holds a picture path) gets
		// the library affordance: a preview of the file it names, a pick from
		// this record's own picture folder, and the generate button that draws
		// a new picture straight into it (slice C).
		const isImage = siteRef && isImageField(fieldKey ?? "", node, value);
		const control = (
			<Input
				className={cn("h-8 text-xs", isImage && "flex-1")}
				value={value == null ? "" : String(value)}
				disabled={disabled}
				onChange={(e) => onChange(e.target.value)}
			/>
		);
		if (!isImage || !siteRef) return control;
		return (
			<ImageFieldControls
				siteRef={siteRef}
				disabled={disabled}
				value={value == null ? "" : String(value)}
				onChange={onChange}
				control={control}
			/>
		);
	}
	// Fallback: raw JSON editing for anything the renderer doesn't model
	// (unions, records, literals without a type).
	const json = value == null ? "" : JSON.stringify(value, null, 2);
	return (
		<Textarea
			className="min-h-24 text-xs font-mono"
			value={json}
			disabled={disabled}
			placeholder="{}"
			onChange={(e) => {
				try {
					onChange(e.target.value ? JSON.parse(e.target.value) : undefined);
				} catch {
					// Keep the last valid value while the user is still typing.
				}
			}}
		/>
	);
}

// ── Picture affordance (growth-plan slice K, slice C's picker) ───────────────

// ImageFieldControls sits around an image field's text input: it previews the
// library file the url names, opens the picker over the record's own picture
// folder («Choose», which also uploads and generates into that folder), and
// writes the picked url back into the field, so the content always references a
// file that exists. A url pointing outside the library keeps the text control
// and simply has no preview.
function ImageFieldControls({
	siteRef,
	disabled,
	value,
	onChange,
	control,
}: {
	siteRef: { projectId: string; siteId: string };
	disabled: boolean;
	value: string;
	onChange: (value: unknown) => void;
	control: ReactNode;
}) {
	const { t } = useTranslation("projects");
	const page = useSiteImagePage();
	const [pickOpen, setPickOpen] = useState(false);
	const [genOpen, setGenOpen] = useState(false);
	const libraryRef = imageLibraryRef(value);
	return (
		<div className="space-y-1.5">
			<div className="flex items-center gap-1.5">
				{control}
				<Button
					type="button"
					variant="outline"
					size="sm"
					className="h-8 shrink-0 px-2 text-xs"
					disabled={disabled}
					onClick={() => setPickOpen(true)}
					title={t("sites.detail.picker.title")}
				>
					<Images className="size-3.5 mr-1" />
					{t("sites.detail.picker.action")}
				</Button>
				<Button
					type="button"
					variant="outline"
					size="sm"
					className="h-8 shrink-0 px-2"
					disabled={disabled}
					onClick={() => setGenOpen(true)}
					title={t("sites.detail.images.generate.title")}
					aria-label={t("sites.detail.images.generate.title")}
				>
					<Sparkles className="size-3.5" />
				</Button>
			</div>
			{libraryRef && (
				<SiteImageThumb
					projectId={siteRef.projectId}
					siteId={siteRef.siteId}
					image={{
						name: libraryRef.name,
						page: libraryRef.page,
						url: value,
						size: 0,
					}}
					className="h-24 w-24"
				/>
			)}
			<SiteImagePickerDialog
				projectId={siteRef.projectId}
				siteId={siteRef.siteId}
				page={page}
				open={pickOpen}
				onOpenChange={setPickOpen}
				onPicked={(image) => onChange(image.url)}
			/>
			<SiteImageGenerateDialog
				projectId={siteRef.projectId}
				siteId={siteRef.siteId}
				page={page}
				open={genOpen}
				onOpenChange={setGenOpen}
				onGenerated={(image) => onChange(image.url)}
			/>
		</div>
	);
}

// ── Blocks (discriminated unions — growth-plan slice J) ──────────────────────
// unionVariants derives the discriminator of a dumped Zod union: every
// option is an object whose shared const-string property names the variant
// (the dump keeps ZodLiteral as {const}). Anything looser returns null and
// the field keeps the raw JSON fallback. The field is named discKey, not
// key, so spreading the result never shadows React's reserved prop.
type BlockVariant = { value: string; schema: ContentSchemaNode };

function unionVariants(
	node: ContentSchemaNode | undefined,
): { discKey: string; variants: BlockVariant[] } | null {
	const opts = node?.anyOf;
	if (!opts || opts.length < 2) return null;
	let shared: string[] | null = null;
	for (const opt of opts) {
		if (opt.type !== "object" || !opt.properties) return null;
		const constKeys = Object.entries(opt.properties)
			.filter(([, p]) => typeof p.const === "string")
			.map(([k]) => k);
		shared =
			shared === null
				? constKeys
				: constKeys.filter((k) => (shared as string[]).includes(k));
	}
	if (!shared?.length) return null;
	const discKey = shared[0];
	const variants: BlockVariant[] = [];
	for (const opt of opts) {
		const value = opt.properties?.[discKey]?.const;
		if (typeof value !== "string") return null;
		variants.push({ value, schema: opt });
	}
	return { discKey, variants };
}

// withoutField drops the discriminator from a variant's schema — the block
// header shows the type, the body edits the remaining fields.
function withoutField(
	schema: ContentSchemaNode,
	drop: string,
): ContentSchemaNode {
	const properties = Object.fromEntries(
		Object.entries(schema.properties ?? {}).filter(([k]) => k !== drop),
	);
	const required = (schema.required ?? []).filter((k) => k !== drop);
	return { type: "object", properties, required };
}

// BlocksEditor renders an array of discriminated unions as a block list
// (astroadmin's blocks-container): a type badge, collapse, reorder and
// delete per row, the variant's field form inside, and an add picker.
function BlocksEditor({
	discKey,
	variants,
	value,
	disabled,
	onChange,
}: {
	discKey: string;
	variants: BlockVariant[];
	value: unknown;
	disabled: boolean;
	onChange: (value: unknown) => void;
}) {
	const { t } = useTranslation("projects");
	const blocks = Array.isArray(value) ? value : [];
	const [expanded, setExpanded] = useState<Set<number>>(new Set());

	const toggle = (index: number) =>
		setExpanded((prev) => {
			const next = new Set(prev);
			if (next.has(index)) next.delete(index);
			else next.add(index);
			return next;
		});
	const replace = (index: number, block: Record<string, unknown>) =>
		onChange(blocks.map((b, j) => (j === index ? block : b)));
	const move = (index: number, dir: -1 | 1) => {
		const target = index + dir;
		if (target < 0 || target >= blocks.length) return;
		const next = [...blocks];
		const tmp = next[index];
		next[index] = next[target];
		next[target] = tmp;
		onChange(next);
	};
	const remove = (index: number) =>
		onChange(blocks.filter((_, j) => j !== index));
	const add = (variant: BlockVariant) => {
		const seed: Record<string, unknown> = {
			...defaultValuesFor(withoutField(variant.schema, discKey)),
			[discKey]: variant.value,
		};
		onChange([...blocks, seed]);
		setExpanded((prev) => new Set(prev).add(blocks.length));
	};

	return (
		<div className="space-y-2">
			{blocks.map((block, index) => {
				const record =
					block && typeof block === "object"
						? (block as Record<string, unknown>)
						: {};
				const type =
					typeof record[discKey] === "string"
						? (record[discKey] as string)
						: "";
				const variant = variants.find((v) => v.value === type);
				return (
					// biome-ignore lint/suspicious/noArrayIndexKey: row state is fully controlled by the block data
					<div key={index} className="rounded-lg border border-border/50">
						<div className="flex items-center gap-1 px-2 py-1.5">
							<button
								type="button"
								aria-label={type || discKey}
								className="rounded-md p-1 text-muted-foreground hover:bg-muted/60 hover:text-foreground"
								onClick={() => toggle(index)}
							>
								{expanded.has(index) ? (
									<ChevronDown className="size-3.5" />
								) : (
									<ChevronRight className="size-3.5" />
								)}
							</button>
							<span className="rounded-md bg-primary/10 px-1.5 py-0.5 font-mono text-xs">
								{type || "?"}
							</span>
							{!variant && (
								<span className="text-xs text-destructive">
									{t("sites.detail.content.blocks.unknown")}
								</span>
							)}
							<div className="ml-auto flex items-center gap-0.5">
								<Button
									size="icon"
									variant="ghost"
									className="size-6"
									disabled={disabled || index === 0}
									aria-label={t("sites.detail.content.blocks.up")}
									onClick={() => move(index, -1)}
								>
									<ArrowUp className="size-3.5" />
								</Button>
								<Button
									size="icon"
									variant="ghost"
									className="size-6"
									disabled={disabled || index === blocks.length - 1}
									aria-label={t("sites.detail.content.blocks.down")}
									onClick={() => move(index, 1)}
								>
									<ArrowDown className="size-3.5" />
								</Button>
								<Button
									size="icon"
									variant="ghost"
									className="size-6 text-destructive hover:text-destructive"
									disabled={disabled}
									aria-label={t("sites.detail.content.blocks.remove")}
									onClick={() => remove(index)}
								>
									<Trash2 className="size-3.5" />
								</Button>
							</div>
						</div>
						{expanded.has(index) &&
							(variant ? (
								<div className="border-t border-border/50 p-3">
									<SchemaFields
										schema={withoutField(variant.schema, discKey)}
										values={record}
										disabled={disabled}
										onChange={(v) =>
											replace(index, { ...v, [discKey]: variant.value })
										}
									/>
								</div>
							) : (
								// Unknown block type: raw JSON so the data stays reachable.
								<div className="border-t border-border/50 p-3">
									<Textarea
										className="min-h-24 text-xs font-mono"
										value={JSON.stringify(record, null, 2)}
										disabled={disabled}
										onChange={(e) => {
											try {
												replace(
													index,
													e.target.value ? JSON.parse(e.target.value) : {},
												);
											} catch {
												// Keep the last valid value while typing.
											}
										}}
									/>
								</div>
							))}
					</div>
				);
			})}
			{!disabled && (
				<Select
					value=""
					onValueChange={(v) => {
						const variant = variants.find((x) => x.value === v);
						if (variant) add(variant);
					}}
				>
					<SelectTrigger className="h-8 w-full max-w-xs text-xs">
						<SelectValue placeholder={t("sites.detail.content.blocks.add")} />
					</SelectTrigger>
					<SelectContent>
						{variants.map((v) => (
							<SelectItem key={v.value} value={v.value}>
								{v.value}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
			)}
		</div>
	);
}

// VariantObjectEditor renders a single discriminated-union object field:
// the type picker replaces the value with the variant's defaults, the
// body edits the chosen variant's fields.
function VariantObjectEditor({
	discKey,
	variants,
	value,
	disabled,
	onChange,
}: {
	discKey: string;
	variants: BlockVariant[];
	value: unknown;
	disabled: boolean;
	onChange: (value: unknown) => void;
}) {
	const { t } = useTranslation("projects");
	const record =
		value && typeof value === "object"
			? (value as Record<string, unknown>)
			: null;
	const type =
		record && typeof record[discKey] === "string"
			? (record[discKey] as string)
			: "";
	const variant = variants.find((v) => v.value === type);
	return (
		<div className="space-y-2">
			<Select
				value={type}
				disabled={disabled}
				onValueChange={(v) => {
					const next = variants.find((x) => x.value === v);
					if (!next) return;
					onChange({
						...defaultValuesFor(withoutField(next.schema, discKey)),
						[discKey]: v,
					});
				}}
			>
				<SelectTrigger className="h-8 w-full max-w-xs text-xs">
					<SelectValue
						placeholder={t("sites.detail.content.blocks.pickType")}
					/>
				</SelectTrigger>
				<SelectContent>
					{variants.map((v) => (
						<SelectItem key={v.value} value={v.value}>
							{v.value}
						</SelectItem>
					))}
				</SelectContent>
			</Select>
			{variant && (
				<div className="rounded-lg border border-border/50 p-3">
					<SchemaFields
						schema={withoutField(variant.schema, discKey)}
						values={record ?? {}}
						disabled={disabled}
						onChange={(v) => onChange({ ...v, [discKey]: variant.value })}
					/>
				</div>
			)}
		</div>
	);
}
