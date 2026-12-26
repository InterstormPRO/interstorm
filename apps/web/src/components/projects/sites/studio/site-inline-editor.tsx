import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ImagePlus, Sparkles, Trash2, Upload, X } from "lucide-react";
import {
	type CSSProperties,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { useTranslation } from "react-i18next";
import { SiteImageGenerateDialog } from "@/components/projects/sites/site-image-generate-dialog";
import {
	type ActiveField,
	blankListItem,
	isBlankFieldValue,
	manifestKeyFor,
	parseFieldAddress,
	readFieldPath,
	writeFieldPath,
} from "@/components/projects/sites/studio/use-inline-field";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import {
	contentEntryQueryOptions,
	getSiteImageContent,
	type KitManifest,
	kitFieldLabel,
	type SiteImage,
	saveContentEntry,
	siteImagesQueryOptions,
	sitesKey,
	uploadSiteImage,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// Inline editing on the preview (sites studio plan, stage 3): the runtime the API
// injects into the site's dev server reports the marker the owner clicked, and
// this popover opens over it. Nothing is edited in the page itself — the popover
// patches the marker's content entry and PUTs it through the same endpoint the
// content tab uses, so the Zod schema in the environment, the workspace commit and
// the auto-publish queue all stay in charge of what lands.
//
// It is positioned inside the preview column instead of rendered in a portal: the
// editor has to sit next to the text it changes, and drifting away when the frame
// scrolls is the opposite of what someone typing expects.

/** Popover width, and how much room it wants below the field before it flips to
 * anchoring by its bottom edge. Layout constants — the body scrolls. */
const POPOVER_WIDTH = 340;
const POPOVER_ESTIMATED_HEIGHT = 260;

/** Library pictures offered as thumbnails: enough to choose from, and each one
 * costs a content request (the browser cannot reach the environment's files). */
const LIBRARY_THUMBS = 12;

const IMAGE_MIME: Record<string, string> = {
	jpg: "image/jpeg",
	jpeg: "image/jpeg",
	png: "image/png",
	gif: "image/gif",
	webp: "image/webp",
	svg: "image/svg+xml",
	avif: "image/avif",
};

function imageMime(name: string): string {
	const ext = name.slice(name.lastIndexOf(".") + 1).toLowerCase();
	return IMAGE_MIME[ext] ?? "application/octet-stream";
}

export function SiteInlineEditor({
	projectId,
	siteId,
	containerRef,
	active,
	manifest,
	locale,
	canWrite,
	onSaved,
	onClose,
	onFocusField,
}: {
	projectId: string;
	siteId: string;
	/** The preview column's box, which the popover is positioned inside. */
	containerRef: React.RefObject<HTMLDivElement | null>;
	active: ActiveField | null;
	/** The kit's field contract; absent for a site the kit never touched. */
	manifest: KitManifest | undefined;
	locale: string;
	canWrite: boolean;
	/** After a save: reload the frame and refresh the studio's own reads. */
	onSaved: () => void;
	onClose: () => void;
	/** Moves the preview to another marker — the "Заполнить" list. */
	onFocusField: (field: string) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const popoverRef = useRef<HTMLDivElement | null>(null);
	const uploadRef = useRef<HTMLInputElement | null>(null);
	const [genOpen, setGenOpen] = useState(false);
	const [pickOpen, setPickOpen] = useState(false);
	// The edit is an override of what the entry says, keyed by the field it belongs
	// to: clicking another marker drops it, and a refused save keeps the text the
	// owner typed instead of resetting to the server's copy.
	const [override, setOverride] = useState<{
		field: string;
		value: unknown;
	} | null>(null);
	const [box, setBox] = useState({ width: 0, height: 0 });

	const field = active?.field ?? "";
	const address = useMemo(
		() => (active ? parseFieldAddress(field) : null),
		[active, field],
	);
	const collection = address?.collection ?? "";
	const entryPath = address ? `${address.entry}.json` : "";
	const manifestKey = address ? manifestKeyFor(address) : "";
	const spec = manifestKey ? manifest?.fields?.[manifestKey] : undefined;
	// The marker says how the node renders, the manifest says how the schema stores
	// it; the manifest wins, because a kit re-apply can widen a text node into a
	// list without the page's HTML being rebuilt.
	const kind = spec?.kind ?? active?.kind ?? "text";
	// The caption is the manifest's label for the language, falling back to English
	// and then to the manifest path — which always reads as an address.
	const label = manifestKey
		? kitFieldLabel(manifest, manifestKey, locale)
		: field;

	const entryQuery = useQuery({
		...contentEntryQueryOptions(projectId, siteId, collection, entryPath),
		enabled: Boolean(address),
	});
	const entryData = (entryQuery.data?.data ?? {}) as Record<string, unknown>;
	const serverValue = address
		? readFieldPath(entryData, address.path)
		: undefined;
	const value =
		override && override.field === field ? override.value : serverValue;
	const setValue = (next: unknown) => setOverride({ field, value: next });

	// A marker whose path is absent from the entry AND absent from the manifest is a
	// stale page rather than an empty field: writing it would invent a key the
	// schema refuses, so the popover reports it instead of saving.
	const unknownPath =
		Boolean(address) &&
		!entryQuery.isPending &&
		!entryQuery.isError &&
		serverValue === undefined &&
		!spec;

	const saveMutation = useMutation({
		meta: { success: "saved", subject: "site" },
		mutationFn: () =>
			saveContentEntry(
				projectId,
				siteId,
				collection,
				entryPath,
				writeFieldPath(entryData, address?.path ?? "", value),
			),
		onSuccess: () => {
			// The entry this popover edits is stale, and so is the inventory that
			// reports the file's size; the studio reloads the frame on top.
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "content"],
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "pages"],
			});
			setOverride(null);
			onSaved();
			onClose();
		},
	});

	const uploadMutation = useMutation({
		meta: { silent: true },
		mutationFn: async (file: File) => {
			const base64 = await new Promise<string>((resolve, reject) => {
				const reader = new FileReader();
				reader.onerror = () => reject(reader.error);
				reader.onload = () => {
					const result = String(reader.result ?? "");
					resolve(result.slice(result.indexOf(",") + 1));
				};
				reader.readAsDataURL(file);
			});
			return uploadSiteImage(projectId, siteId, file.name, base64);
		},
		onSuccess: (image) => {
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "images"],
			});
			setValue(image.url);
			if (uploadRef.current) uploadRef.current.value = "";
		},
	});

	// The popover is measured against the frame column, not the window: the flip
	// above/below a field depends on how much preview is actually on screen.
	useEffect(() => {
		const el = containerRef.current;
		if (!el) return;
		const measure = () =>
			setBox({ width: el.clientWidth, height: el.clientHeight });
		measure();
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [containerRef]);

	// The frame reports a click that misses every marker, but a click on the chat or
	// the header never reaches it, so the popover watches its own outside clicks too.
	useEffect(() => {
		if (!active) return;
		const onPointerDown = (event: PointerEvent) => {
			// The generate dialog is a portal outside this tree: its clicks keep the
			// editor open, because the picture it lands is this field's answer.
			if (genOpen) return;
			const target = event.target as Node | null;
			if (target && popoverRef.current?.contains(target)) return;
			onClose();
		};
		const onKeyDown = (event: KeyboardEvent) => {
			if (event.key === "Escape") onClose();
		};
		document.addEventListener("pointerdown", onPointerDown, true);
		document.addEventListener("keydown", onKeyDown);
		return () => {
			document.removeEventListener("pointerdown", onPointerDown, true);
			document.removeEventListener("keydown", onKeyDown);
		};
	}, [active, genOpen, onClose]);

	// Required manifest fields of THIS entry that the site renders as nothing — the
	// "Заполнить" list. Scoped to the collection being edited so no second entry has
	// to be read to answer it.
	const missingRequired = useMemo(() => {
		if (!address || !manifest?.fields) return [];
		const prefix = `${collection}/`;
		return Object.entries(manifest.fields)
			.filter(
				([key, fieldSpec]) =>
					fieldSpec.required &&
					key.startsWith(prefix) &&
					!key.includes("*") &&
					isBlankFieldValue(readFieldPath(entryData, key.slice(prefix.length))),
			)
			.map(([key]) => ({
				key,
				target: `${collection}/${address.entry}/${key.slice(prefix.length)}`,
			}));
	}, [address, collection, entryData, manifest]);

	const style: CSSProperties = {
		width: POPOVER_WIDTH,
		maxHeight: box.height > 0 ? box.height - 16 : "calc(100% - 16px)",
	};
	if (active?.rect && box.width > 0) {
		const rect = active.rect;
		style.left = Math.min(
			Math.max(8, rect.x),
			Math.max(8, box.width - POPOVER_WIDTH - 8),
		);
		if (rect.y + rect.height + 8 + POPOVER_ESTIMATED_HEIGHT <= box.height) {
			style.top = rect.y + rect.height + 8;
		} else {
			style.bottom = Math.max(8, box.height - rect.y + 8);
		}
	} else {
		style.top = 12;
		style.right = 12;
	}

	if (!active) return null;
	const editable = Boolean(address) && canWrite;
	const canSave = editable && value !== serverValue && !saveMutation.isPending;

	return (
		<div
			ref={popoverRef}
			role="dialog"
			aria-label={label}
			style={style}
			className="absolute z-20 flex flex-col gap-3 overflow-y-auto rounded-xl border border-border/70 bg-card p-3 shadow-xl"
		>
			<div className="flex items-start gap-2">
				<div className="min-w-0 flex-1">
					<p className="text-sm font-medium truncate">{label}</p>
					<p className="text-[11px] font-mono text-muted-foreground truncate">
						{field}
					</p>
				</div>
				<Button
					variant="ghost"
					size="icon"
					className="size-6 shrink-0 text-muted-foreground hover:text-foreground"
					title={t("sites.studio.inline.close")}
					aria-label={t("sites.studio.inline.close")}
					onClick={onClose}
				>
					<X className="size-3.5" />
				</Button>
			</div>

			{!address ? (
				<p className="text-xs text-muted-foreground">
					{t("sites.studio.inline.notEditable")}
				</p>
			) : entryQuery.isPending ? (
				<div className="flex items-center gap-2 text-xs text-muted-foreground">
					<Spinner aria-hidden="true" className="size-3.5" />
					{t("sites.studio.inline.loading")}
				</div>
			) : entryQuery.isError ? (
				<p className="text-xs text-destructive">
					{t("sites.studio.inline.loadFailed")}
				</p>
			) : unknownPath ? (
				<p className="text-xs text-muted-foreground">
					{t("sites.studio.inline.notEditable")}
				</p>
			) : kind === "list" || Array.isArray(value) ? (
				<ListEditor
					value={value}
					onChange={setValue}
					manifest={manifest}
					address={address}
					locale={locale}
					disabled={!editable}
				/>
			) : kind === "image" ? (
				<ImageEditor
					projectId={projectId}
					siteId={siteId}
					value={typeof value === "string" ? value : ""}
					onChange={setValue}
					disabled={!editable}
					uploading={uploadMutation.isPending}
					onUpload={(file) => uploadMutation.mutate(file)}
					onGenerate={() => setGenOpen(true)}
					pickOpen={pickOpen}
					onTogglePick={() => setPickOpen((open) => !open)}
					uploadRef={uploadRef}
				/>
			) : (
				<TextEditor
					kind={kind}
					value={
						value === undefined || value === null
							? ""
							: typeof value === "string"
								? value
								: String(value)
					}
					placeholder={active.value}
					onChange={setValue}
					disabled={!editable}
				/>
			)}

			{missingRequired.length > 0 && (
				<div className="rounded-lg border border-border/60 bg-muted/30 px-2.5 py-2 space-y-1.5">
					<p className="text-[11px] font-medium text-muted-foreground">
						{t("sites.studio.inline.required.title")}
					</p>
					{missingRequired.map((row) => (
						<button
							key={row.key}
							type="button"
							onClick={() => onFocusField(row.target)}
							className="block w-full truncate text-left text-xs text-primary hover:underline"
						>
							{kitFieldLabel(manifest, row.key, locale)}
						</button>
					))}
				</div>
			)}

			{address && !unknownPath && !entryQuery.isError && (
				<Button
					size="sm"
					className="text-xs w-full"
					onClick={() => saveMutation.mutate()}
					disabled={!canSave}
				>
					{saveMutation.isPending ? (
						<>
							<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
							{t("sites.studio.inline.saving")}
						</>
					) : (
						t("sites.studio.inline.save")
					)}
				</Button>
			)}

			<SiteImageGenerateDialog
				projectId={projectId}
				siteId={siteId}
				open={genOpen}
				onOpenChange={setGenOpen}
				onGenerated={(image: SiteImage) => setValue(image.url)}
			/>
		</div>
	);
}

// ── text / multiline ────────────────────────────────────────────────────────────

// The marker's own text is the placeholder: what the site renders today, which for
// a localized page is often not what the entry's key says.
function TextEditor({
	kind,
	value,
	placeholder,
	onChange,
	disabled,
}: {
	kind: string;
	value: string;
	placeholder: string;
	onChange: (value: string) => void;
	disabled: boolean;
}) {
	if (kind === "multiline") {
		return (
			<Textarea
				rows={5}
				value={value}
				placeholder={placeholder}
				disabled={disabled}
				onChange={(event) => onChange(event.target.value)}
				autoFocus
			/>
		);
	}
	return (
		<Input
			value={value}
			placeholder={placeholder}
			disabled={disabled}
			onChange={(event) => onChange(event.target.value)}
			autoFocus
		/>
	);
}

// ── image ──────────────────────────────────────────────────────────────────────

// Every affordance writes the same field: an url typed by hand, a library picture,
// an upload that lands in the library first, a generation, or a cleared value. The
// kit renders an empty image field as a clickable slot, so clearing is a real
// answer rather than a broken page.
function ImageEditor({
	projectId,
	siteId,
	value,
	onChange,
	disabled,
	uploading,
	onUpload,
	onGenerate,
	pickOpen,
	onTogglePick,
	uploadRef,
}: {
	projectId: string;
	siteId: string;
	value: string;
	onChange: (value: string) => void;
	disabled: boolean;
	uploading: boolean;
	onUpload: (file: File) => void;
	onGenerate: () => void;
	pickOpen: boolean;
	onTogglePick: () => void;
	uploadRef: React.RefObject<HTMLInputElement | null>;
}) {
	const { t } = useTranslation("projects");
	const imagesQuery = useQuery({
		...siteImagesQueryOptions(projectId, siteId),
		enabled: pickOpen,
	});
	const images = (imagesQuery.data ?? []).slice(0, LIBRARY_THUMBS);

	return (
		<div className="space-y-2">
			<div className="flex items-center gap-2">
				<Input
					className="h-8 text-xs font-mono"
					value={value}
					placeholder={t("sites.studio.inline.urlPlaceholder")}
					disabled={disabled}
					onChange={(event) => onChange(event.target.value)}
				/>
				{value && (
					<Button
						variant="ghost"
						size="icon"
						className="size-7 shrink-0 text-muted-foreground hover:text-destructive"
						title={t("sites.studio.inline.image.clear")}
						aria-label={t("sites.studio.inline.image.clear")}
						disabled={disabled}
						onClick={() => onChange("")}
					>
						<Trash2 className="size-3.5" />
					</Button>
				)}
			</div>
			<div className="flex items-center gap-1.5">
				<Button
					variant="outline"
					size="sm"
					className="text-xs"
					disabled={disabled}
					onClick={onTogglePick}
				>
					<ImagePlus className="size-3.5 mr-1.5" />
					{t("sites.studio.inline.image.library")}
				</Button>
				<Button
					variant="outline"
					size="sm"
					className="text-xs"
					disabled={disabled || uploading}
					onClick={() => uploadRef.current?.click()}
				>
					{uploading ? (
						<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
					) : (
						<Upload className="size-3.5 mr-1.5" />
					)}
					{uploading
						? t("sites.studio.inline.image.uploading")
						: t("sites.studio.inline.image.upload")}
				</Button>
				<Button
					variant="outline"
					size="sm"
					className="text-xs"
					disabled={disabled}
					onClick={onGenerate}
				>
					<Sparkles className="size-3.5 mr-1.5" />
					{t("sites.studio.inline.image.generate")}
				</Button>
			</div>
			<input
				ref={uploadRef}
				type="file"
				accept="image/jpeg,image/png,image/gif,image/webp,image/svg+xml,image/avif"
				className="hidden"
				onChange={(event) => {
					const file = event.target.files?.[0];
					if (file) onUpload(file);
				}}
			/>
			{pickOpen && (
				<div className="grid grid-cols-4 gap-1.5 max-h-40 overflow-y-auto">
					{imagesQuery.isPending && (
						<p className="col-span-4 text-xs text-muted-foreground">
							{t("sites.studio.inline.loading")}
						</p>
					)}
					{!imagesQuery.isPending && images.length === 0 && (
						<p className="col-span-4 text-xs text-muted-foreground">
							{t("sites.studio.inline.image.empty")}
						</p>
					)}
					{images.map((image) => (
						<button
							key={`${image.page ?? ""}/${image.name}`}
							type="button"
							title={
								image.page ? `pages/${image.page}/${image.name}` : image.name
							}
							disabled={disabled}
							onClick={() => {
								onChange(image.url);
								onTogglePick();
							}}
							className={cn(
								"aspect-square overflow-hidden rounded-md border bg-muted/30 transition-colors",
								value === image.url
									? "border-primary"
									: "border-transparent hover:border-border",
							)}
						>
							<LibraryThumb
								projectId={projectId}
								siteId={siteId}
								image={image}
							/>
						</button>
					))}
				</div>
			)}
		</div>
	);
}

/** One library picture: base64 through the API, rendered as a data URL. */
function LibraryThumb({
	projectId,
	siteId,
	image,
}: {
	projectId: string;
	siteId: string;
	image: SiteImage;
}) {
	const { t } = useTranslation("projects");
	// A name is only unique inside its folder: the page's slug is part of both
	// the cache key and the request.
	const page = image.page ?? "";
	const contentQuery = useQuery({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"image-content",
			page,
			image.name,
		] as const,
		queryFn: () => getSiteImageContent(projectId, siteId, image.name, page),
		staleTime: 300_000,
	});
	const src = contentQuery.data
		? `data:${imageMime(image.name)};base64,${contentQuery.data}`
		: null;
	return src ? (
		<img
			src={src}
			alt={image.alt ?? image.name}
			className="h-full w-full object-cover"
			draggable={false}
		/>
	) : (
		<span className="flex h-full items-center justify-center text-[10px] text-muted-foreground">
			{contentQuery.isError ? t("sites.detail.images.loadFailed") : "…"}
		</span>
	);
}

// ── list (faq, features, menu, socials) ────────────────────────────────────────

/** A row's React key: content arrays have no id, so the position is paired with the
 * row's first text value. Typing keeps a row's identity (the value changed, not the
 * key), and two identical rows still key apart. */
function rowKey(item: unknown, index: number): string {
	const first =
		item && typeof item === "object"
			? Object.values(item as Record<string, unknown>).find(
					(value) => typeof value === "string",
				)
			: item;
	return `${index}:${typeof first === "string" ? first : String(first ?? "")}`;
}

// The compact editor for an array the kit marks as one field: edit every element's
// text, add an element shaped like the last one, remove an element. Order is
// whatever the owner drags the chat into later — adding a whole SECTION is layout
// work, which is why the hint under the list points at the chat.
function ListEditor({
	value,
	onChange,
	manifest,
	address,
	locale,
	disabled,
}: {
	value: unknown;
	onChange: (value: unknown) => void;
	manifest: KitManifest | undefined;
	address: { collection: string; entry: string; path: string } | null;
	locale: string;
	disabled: boolean;
}) {
	const { t } = useTranslation("projects");
	const items = Array.isArray(value) ? value : [];

	const write = (index: number, key: string, next: string) => {
		const copy = items.slice();
		const item = copy[index];
		copy[index] =
			item && typeof item === "object"
				? { ...(item as Record<string, unknown>), [key]: next }
				: next;
		onChange(copy);
	};

	const add = () => {
		const previous =
			items.length > 0 ? items[items.length - 1] : { label: "", href: "" };
		onChange([...items, blankListItem(previous)]);
	};

	const remove = (index: number) => {
		onChange(items.filter((_, i) => i !== index));
	};

	// A manifest label for one element key, or the key itself: the kit documents
	// "pages/sections.*.items.*.title", the owner sees "Заголовок".
	const labelFor = (key: string) => {
		if (!address) return key;
		const path = `${address.path}.*.${key}`;
		const labelled = kitFieldLabel(
			manifest,
			manifestKeyFor({ collection: address.collection, path }),
			locale,
		);
		return labelled === path ? key : labelled;
	};

	const scalarKeys = (item: Record<string, unknown>) =>
		Object.entries(item)
			.filter(
				([, field]) => typeof field === "string" || typeof field === "number",
			)
			.map(([key]) => key);

	return (
		<div className="space-y-2">
			{items.length === 0 && (
				<p className="text-xs text-muted-foreground">
					{t("sites.studio.inline.list.empty")}
				</p>
			)}
			{items.map((item, index) => (
				<div
					key={rowKey(item, index)}
					className="rounded-lg border border-border/60 px-2 py-2 space-y-1.5"
				>
					<div className="flex items-center justify-between">
						<p className="text-[11px] text-muted-foreground">
							{t("sites.studio.inline.list.item", { index: index + 1 })}
						</p>
						<Button
							variant="ghost"
							size="icon"
							className="size-6 shrink-0 text-muted-foreground hover:text-destructive"
							title={t("sites.studio.inline.list.remove")}
							aria-label={t("sites.studio.inline.list.remove")}
							disabled={disabled}
							onClick={() => remove(index)}
						>
							<Trash2 className="size-3.5" />
						</Button>
					</div>
					{item === null || typeof item !== "object" ? (
						<Input
							className="h-7 text-xs"
							value={String(item ?? "")}
							disabled={disabled}
							onChange={(event) => write(index, "", event.target.value)}
						/>
					) : (
						scalarKeys(item as Record<string, unknown>).map((key) => (
							<div key={key} className="space-y-1">
								<p className="text-[10px] text-muted-foreground">
									{labelFor(key)}
								</p>
								<Input
									className="h-7 text-xs"
									value={String((item as Record<string, unknown>)[key] ?? "")}
									disabled={disabled}
									onChange={(event) => write(index, key, event.target.value)}
								/>
							</div>
						))
					)}
				</div>
			))}
			<Button
				variant="outline"
				size="sm"
				className="text-xs w-full"
				disabled={disabled}
				onClick={add}
			>
				{t("sites.studio.inline.list.add")}
			</Button>
			<p className="text-[11px] text-muted-foreground">
				{t("sites.studio.inline.list.hint")}
			</p>
		</div>
	);
}
