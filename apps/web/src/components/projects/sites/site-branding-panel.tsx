import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	Globe,
	ImagePlus,
	Link2,
	Palette,
	Search,
	Trash2,
	Type,
	Upload,
	Wand2,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { ColorSwatchPicker } from "@/components/ui/color-swatch-picker";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	NativeSelect,
	NativeSelectOptGroup,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { ApiErrorCode, getApiErrorCode, getHttpStatus } from "@/lib/api-error";
import {
	addGoogleFont,
	clearSiteFavicon,
	deleteSiteFont,
	EMPTY_SITE_BRANDING,
	EMPTY_SITE_FONTS,
	type FontSearchItem,
	fetchStdFontStacks,
	proposeSiteBranding,
	SITE_FAVICON_MAX_BYTES,
	SITE_FONT_ARCHIVE_MAX_BYTES,
	SITE_FONT_MAX_BYTES,
	type Site,
	type SiteBranding,
	type SiteBrandingProposal,
	type SiteBrandingResult,
	type SiteFaviconResult,
	type SiteFonts,
	type StdFontStack,
	searchGoogleFonts,
	setSiteFaviconFromURL,
	sitesKey,
	updateSiteBranding,
	uploadSiteFavicon,
	uploadSiteFonts,
} from "@/lib/site-api";

// The Branding & themes section of a site (migration 000144): the five
// identity colors, the typography set, the theme switch and the favicon. Like
// the languages panel, the row is the source of truth — saving carries the set
// into the workspace through brand.mjs (a staged favicon and font-file copy
// included) and answers whether that pass happened, because a site that is
// still provisioning keeps its choice and the provisioner replays the pass
// before the first commit. The "propose from link" flow renders the URL inside
// the site's environment and only fills the form — nothing is stored until
// Save. The fonts are the exception: the family collection is written by its
// own endpoints (upload, catalog import, delete) the moment the user acts,
// while the three slot choices travel with the ordinary Save.
const HEX_PATTERN = /^#[0-9a-fA-F]{6}$/;

// The five identity colors in display order — the keys mirror
// sitedom.SiteBranding's json shape one-for-one.
type ColorField =
	| "background"
	| "surface"
	| "text"
	| "brand"
	| "brand_secondary";

const COLOR_FIELDS: { key: ColorField }[] = [
	{ key: "background" },
	{ key: "surface" },
	{ key: "text" },
	{ key: "brand" },
	{ key: "brand_secondary" },
];

// The three typography roles the panel offers, in the order it renders them.
const FONT_SLOTS = ["body", "headings", "mono"] as const;
type FontSlot = (typeof FONT_SLOTS)[number];

// The weights the catalog import can ask for; css2 answers one file per
// weight and subset, so the ceiling is the family's face cap, not this list.
const FONT_WEIGHTS = [100, 200, 300, 400, 500, 600, 700, 800, 900];

// How many face files one upload call may carry — the dto's `max=32`.
const FONT_UPLOAD_MAX_FILES = 32;

// A .zip is unpacked by the service, so its own size is bounded by the
// site-wide font budget, not by the single-face ceiling.
function isFontArchive(name: string): boolean {
	return name.toLowerCase().endsWith(".zip");
}

/** Reads a file as bare base64 — the same posture the image library takes. */
function fileToBase64(file: File): Promise<string> {
	return new Promise((resolve, reject) => {
		const reader = new FileReader();
		reader.onerror = () => reject(reader.error);
		reader.onload = () => {
			const result = reader.result as string;
			resolve(result.slice(result.indexOf(",") + 1));
		};
		reader.readAsDataURL(file);
	});
}

// The row's JSON omits an empty typography set (and every empty slot inside
// it), so the panel always works on a filled-in copy — comparing those copies
// is what keeps the «dirty» signal from firing on a site nobody styled.
type NormalizedBranding = Omit<SiteBranding, "fonts"> & { fonts: SiteFonts };

function normalizeBrandingFonts(branding: SiteBranding): NormalizedBranding {
	const fonts = branding.fonts ?? EMPTY_SITE_FONTS;
	return {
		...branding,
		fonts: {
			body: fonts.body ?? "",
			headings: fonts.headings ?? "",
			mono: fonts.mono ?? "",
			families: fonts.families ?? [],
		},
	};
}

// A drafted slot survives a row refresh only while it still names something
// that exists: a family deletion clears the slot server-side, and reviving it
// here would only make the next Save fail.
function fontSlotSurvives(slot: string, fonts: SiteFonts): boolean {
	if (slot === "" || slot.startsWith("std:")) return true;
	return fonts.families.some((family) => family.id === slot);
}

// The CSS the slot's own preview renders with. A standard stack is a real
// font list the browser can resolve here; a collected family names a file the
// panel never loads, so its preview falls back to the surrounding UI font —
// the name, not the typeface, is what the row shows for those.
function fontSlotPreview(
	slot: string,
	stacks: StdFontStack[],
	families: SiteFonts["families"],
): string | undefined {
	if (slot.startsWith("std:")) {
		return stacks.find((s) => `std:${s.id}` === slot)?.stack;
	}
	const family = families.find((f) => f.id === slot);
	return family ? `"${family.name}", sans-serif` : undefined;
}

// The import always asks for latin and cyrillic; a catalog family without a
// cyrillic subset still imports, the panel just says what it will not cover.
function fontSearchLacksCyrillic(item: FontSearchItem): boolean {
	return !(item.subsets ?? []).includes("cyrillic");
}

export function SiteBrandingPanel({
	projectId,
	siteId,
	site,
	canWrite,
}: {
	projectId: string;
	siteId: string;
	site: Site;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const faviconInputRef = useRef<HTMLInputElement | null>(null);
	const fontInputRef = useRef<HTMLInputElement | null>(null);

	// The stored set as one key, so a realtime refetch that carries the same
	// branding does not roll back what the user is typing. The favicon and the
	// font collection live on their own endpoints — changing them must not
	// touch the color drafts.
	const storedBranding = JSON.stringify(site.branding ?? EMPTY_SITE_BRANDING);
	const storedThemes = site.themes_enabled;

	const [draft, setDraft] = useState<NormalizedBranding>(() =>
		normalizeBrandingFonts(site.branding ?? EMPTY_SITE_BRANDING),
	);
	const [themes, setThemes] = useState(storedThemes);
	const [result, setResult] = useState<SiteBrandingResult | null>(null);
	// The favicon's own workspace outcome — the upload/from-url/clear answer
	// says whether the workspace copy followed, like the branding save does.
	const [faviconResult, setFaviconResult] = useState<SiteFaviconResult | null>(
		null,
	);

	// The favicon "take by link" input and the shared error line of the
	// favicon/suggest actions (they are independent writes, one message).
	const [faviconUrl, setFaviconUrl] = useState("");
	const [actionError, setActionError] = useState<string | null>(null);
	// Font errors live next to the typography controls — a failed package
	// upload must speak where the user clicked, not up by the favicon.
	const [fontError, setFontError] = useState<string | null>(null);

	// The open-catalog search: the typed text, the debounced query the network
	// sees, and the family whose weight picker is currently expanded.
	const [fontSearchText, setFontSearchText] = useState("");
	const [fontSearchArgs, setFontSearchArgs] = useState("");
	const [fontImport, setFontImport] = useState<string | null>(null);
	const [fontWeights, setFontWeights] = useState<number[]>([400, 700]);
	const [fontItalic, setFontItalic] = useState(false);

	// What the row held on the previous arrival, so a font call that rewrote
	// only the typography can be told from a save that moved the colors.
	const previousStored = useRef(storedBranding);

	// The proposal — rendered in its own block until «Apply» fills the form.
	const [proposeUrl, setProposeUrl] = useState("");
	const [proposal, setProposal] = useState<SiteBrandingProposal | null>(null);

	useEffect(() => {
		const next = normalizeBrandingFonts(
			JSON.parse(storedBranding) as SiteBranding,
		);
		const previous = normalizeBrandingFonts(
			JSON.parse(previousStored.current) as SiteBranding,
		);
		previousStored.current = storedBranding;
		setDraft((current) => {
			// Only the typography moved (an upload, an import, a deletion):
			// adopt the server's family collection, keep the colors the user
			// has not saved yet and the slots that still name something.
			const colorsUnmoved = COLOR_FIELDS.every(
				(field) => previous[field.key] === next[field.key],
			);
			if (!colorsUnmoved) return next;
			const fonts: SiteFonts = { ...next.fonts };
			for (const slot of FONT_SLOTS) {
				const drafted = current.fonts[slot];
				if (fontSlotSurvives(drafted, next.fonts)) {
					fonts[slot] = drafted;
				}
			}
			return {
				...next,
				background: current.background,
				surface: current.surface,
				text: current.text,
				brand: current.brand,
				brand_secondary: current.brand_secondary,
				fonts,
			};
		});
		setThemes(storedThemes);
		setResult(null);
		setFaviconResult(null);
	}, [storedBranding, storedThemes]);

	const setColor = (key: ColorField, value: string) => {
		setDraft((prev) => ({ ...prev, [key]: value }));
	};

	// The slot picks are drafts too — the set only lands in the row (and the
	// workspace) through the ordinary Save below.
	const setFontSlot = (slot: FontSlot, value: string) => {
		setDraft((prev) => ({ ...prev, fonts: { ...prev.fonts, [slot]: value } }));
	};

	// Typed i18n wants literal keys, so the five colour labels live here
	// rather than in a labelKey field on COLOR_FIELDS.
	const colorLabel = (key: ColorField) =>
		key === "background"
			? t("sites.detail.branding.colorBackground")
			: key === "surface"
				? t("sites.detail.branding.colorSurface")
				: key === "text"
					? t("sites.detail.branding.colorText")
					: key === "brand"
						? t("sites.detail.branding.colorBrand")
						: t("sites.detail.branding.colorBrandSecondary");

	const slotLabel = (slot: FontSlot) =>
		slot === "body"
			? t("sites.detail.branding.fonts.slotBody")
			: slot === "headings"
				? t("sites.detail.branding.fonts.slotHeadings")
				: t("sites.detail.branding.fonts.slotMono");

	const slotHint = (slot: FontSlot) =>
		slot === "body"
			? t("sites.detail.branding.fonts.slotBodyHint")
			: slot === "headings"
				? t("sites.detail.branding.fonts.slotHeadingsHint")
				: t("sites.detail.branding.fonts.slotMonoHint");

	// The six built-in stacks read as names, not as CSS, in every language.
	const stdStackLabel = (id: string) =>
		id === "system"
			? t("sites.detail.branding.fonts.stdSystem")
			: id === "arial"
				? t("sites.detail.branding.fonts.stdArial")
				: id === "georgia"
					? t("sites.detail.branding.fonts.stdGeorgia")
					: id === "times"
						? t("sites.detail.branding.fonts.stdTimes")
						: id === "courier"
							? t("sites.detail.branding.fonts.stdCourier")
							: id === "mono"
								? t("sites.detail.branding.fonts.stdMono")
								: id;

	const colorInvalid = COLOR_FIELDS.some(
		(f) => draft[f.key] !== "" && !HEX_PATTERN.test(draft[f.key]),
	);
	// The row's copy in the shape the draft carries, so an omitted typography
	// set never reads as an edit.
	const storedNormalized = useMemo(
		() =>
			JSON.stringify(
				normalizeBrandingFonts(site.branding ?? EMPTY_SITE_BRANDING),
			),
		[site.branding],
	);
	const dirty =
		JSON.stringify(draft) !== storedNormalized || themes !== storedThemes;

	// ── Save (the whole set travels, colors and theme switch alike) ────────

	const saveMutation = useMutation({
		// Both the refusal and the partial success are the panel's own
		// conversation with the user, so no toast on either side.
		meta: { silent: true },
		mutationFn: () =>
			updateSiteBranding(projectId, siteId, {
				branding: draft,
				themes_enabled: themes,
			}),
		onSuccess: (res) => {
			setResult(res);
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId],
			});
			// The pass rewrites the head markers of every page, so the CMS
			// preview and everything workspace-backed under this site are
			// stale.
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "content"],
			});
		},
	});

	const saveError = saveMutation.error
		? getApiErrorCode(saveMutation.error) === ApiErrorCode.SiteBrandingInvalid
			? t("sites.detail.branding.errorInvalid")
			: t("sites.detail.branding.errorSave")
		: null;

	// What the last save did to the workspace — the same three-half story the
	// languages panel tells (row always written; files only when possible).
	const outcome = result
		? result.applied
			? { tone: "ok", text: t("sites.detail.branding.applied") }
			: result.reason === "not-ready"
				? {
						tone: "warn",
						text: t("sites.detail.branding.reasonNotReady"),
					}
				: result.reason === "no-workspace"
					? {
							tone: "warn",
							text: t("sites.detail.branding.reasonNoWorkspace"),
						}
					: {
							tone: "bad",
							text: t("sites.detail.branding.reasonWorkspace"),
						}
		: null;

	// ── Favicon (upload / take by link / remove) ───────────────────────────

	const faviconErrorFor = (error: unknown): string => {
		switch (getApiErrorCode(error)) {
			case ApiErrorCode.SiteFaviconTooLarge:
				return t("sites.detail.branding.errorFaviconTooLarge");
			case ApiErrorCode.SiteStorageUnavailable:
				return t("sites.detail.branding.errorStorageUnavailable");
			case ApiErrorCode.SiteImportURLInvalid:
				return t("sites.detail.branding.errorUrlInvalid");
			default:
				return t("sites.detail.branding.errorFaviconInvalid");
		}
	};

	const invalidateSite = () => {
		void qc.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId],
		});
	};

	const uploadFaviconMutation = useMutation({
		meta: { silent: true },
		mutationFn: async (file: File) => {
			if (file.size > SITE_FAVICON_MAX_BYTES) {
				throw new Error("too-large");
			}
			const base64 = await fileToBase64(file);
			return uploadSiteFavicon(projectId, siteId, {
				name: file.name,
				content_base64: base64,
				content_type: file.type || undefined,
			});
		},
		onSuccess: (res) => {
			setFaviconResult(res);
			setActionError(null);
			invalidateSite();
			if (faviconInputRef.current) faviconInputRef.current.value = "";
		},
		onError: (error) => {
			setFaviconResult(null);
			setActionError(
				error instanceof Error && error.message === "too-large"
					? t("sites.detail.branding.errorFaviconTooLarge")
					: faviconErrorFor(error),
			);
		},
	});

	const faviconUrlMutation = useMutation({
		meta: { silent: true },
		mutationFn: (url: string) => setSiteFaviconFromURL(projectId, siteId, url),
		onSuccess: (res) => {
			setFaviconResult(res);
			setActionError(null);
			setFaviconUrl("");
			invalidateSite();
		},
		onError: (error) => {
			setFaviconResult(null);
			setActionError(faviconErrorFor(error));
		},
	});

	const clearFaviconMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => clearSiteFavicon(projectId, siteId),
		onSuccess: (res) => {
			setFaviconResult(res);
			setActionError(null);
			invalidateSite();
		},
		onError: (error) => {
			setFaviconResult(null);
			setActionError(faviconErrorFor(error));
		},
	});

	const faviconBusy =
		uploadFaviconMutation.isPending ||
		faviconUrlMutation.isPending ||
		clearFaviconMutation.isPending;

	// The favicon write answers whether the workspace copy followed; when it
	// did not, the row still holds the icon and the warning says why the site
	// files show the old one (or none yet).
	const faviconWarning =
		faviconResult && !faviconResult.applied
			? faviconResult.reason === "not-ready"
				? t("sites.detail.branding.faviconReasonNotReady")
				: faviconResult.reason === "no-workspace"
					? t("sites.detail.branding.faviconReasonNoWorkspace")
					: t("sites.detail.branding.faviconReasonWorkspace")
			: null;

	// ── Fonts (package upload, open-catalog import, removal, three slots) ───

	const fontErrorFor = (error: unknown): string => {
		// A 413 means the request body never made it past the edge (or the
		// API's own body cap) — the package is simply too big.
		if (getHttpStatus(error) === 413) {
			return t("sites.detail.branding.fonts.errorPackageTooLarge");
		}
		switch (getApiErrorCode(error)) {
			case ApiErrorCode.SiteFontTooLarge:
				return t("sites.detail.branding.fonts.errorTooLarge");
			case ApiErrorCode.SiteFontLimit:
				return t("sites.detail.branding.fonts.errorLimit");
			case ApiErrorCode.SiteFontNotFound:
				return t("sites.detail.branding.fonts.errorNotFound");
			case ApiErrorCode.SiteFontSearchFailed:
				return t("sites.detail.branding.fonts.errorSearchFailed");
			case ApiErrorCode.SiteStorageUnavailable:
				return t("sites.detail.branding.errorStorageUnavailable");
			default:
				return t("sites.detail.branding.fonts.errorInvalid");
		}
	};

	// The built-in stacks come from the domain, not from a copy here, so a new
	// stack needs no web change; the list is static enough to cache per site.
	const stdStacksQuery = useQuery({
		queryKey: [...sitesKey(projectId), siteId, "fonts-standard"] as const,
		queryFn: () => fetchStdFontStacks(projectId, siteId),
		staleTime: Infinity,
	});

	// One keystroke per 400 ms reaches the catalog, not one per character.
	useEffect(() => {
		const timer = window.setTimeout(
			() => setFontSearchArgs(fontSearchText.trim()),
			400,
		);
		return () => window.clearTimeout(timer);
	}, [fontSearchText]);

	const fontSearchQuery = useQuery({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"fonts-search",
			fontSearchArgs,
		] as const,
		queryFn: () => searchGoogleFonts(projectId, siteId, fontSearchArgs),
		enabled: fontSearchArgs !== "",
		staleTime: 5 * 60 * 1000,
	});

	// What the two queries answered — the selects and the result list render
	// from these, empty while a request is still on the wire.
	const stdStacks = stdStacksQuery.data ?? [];
	const fontResults = fontSearchQuery.data ?? [];

	const uploadFontsMutation = useMutation({
		meta: { silent: true },
		mutationFn: async (files: File[]) => {
			if (files.length === 0 || files.length > FONT_UPLOAD_MAX_FILES) {
				throw new Error("too-many-files");
			}
			// The 4 MB ceiling applies to a single font face; an archive is
			// unpacked by the service and carries many faces at once, so it is
			// bounded by the total package budget instead.
			const totalBytes = files.reduce((sum, file) => sum + file.size, 0);
			if (totalBytes > SITE_FONT_ARCHIVE_MAX_BYTES) {
				throw new Error("package-too-large");
			}
			if (
				files.some(
					(file) =>
						!isFontArchive(file.name) && file.size > SITE_FONT_MAX_BYTES,
				)
			) {
				throw new Error("too-large");
			}
			const payload = await Promise.all(
				files.map(async (file) => ({
					name: file.name,
					content_base64: await fileToBase64(file),
				})),
			);
			await uploadSiteFonts(projectId, siteId, payload);
		},
		onMutate: () => setFontError(null),
		onSuccess: () => {
			setFontError(null);
			if (fontInputRef.current) fontInputRef.current.value = "";
			invalidateSite();
		},
		onError: (error) => {
			setFontError(
				error instanceof Error && error.message === "too-large"
					? t("sites.detail.branding.fonts.errorTooLarge")
					: error instanceof Error && error.message === "package-too-large"
						? t("sites.detail.branding.fonts.errorPackageTooLarge")
						: error instanceof Error && error.message === "too-many-files"
							? t("sites.detail.branding.fonts.errorLimit")
							: fontErrorFor(error),
			);
		},
	});

	const addGoogleFontMutation = useMutation({
		meta: { silent: true },
		mutationFn: (family: string) =>
			addGoogleFont(projectId, siteId, {
				family,
				weights: [...fontWeights].sort((a, b) => a - b),
				include_italic: fontItalic,
			}),
		onMutate: () => setFontError(null),
		onSuccess: () => {
			setFontError(null);
			setFontImport(null);
			invalidateSite();
		},
		onError: (error) => setFontError(fontErrorFor(error)),
	});

	const deleteFontMutation = useMutation({
		meta: { silent: true },
		mutationFn: (familyId: string) =>
			deleteSiteFont(projectId, siteId, familyId),
		onMutate: () => setFontError(null),
		onSuccess: () => {
			setFontError(null);
			invalidateSite();
		},
		onError: (error) => setFontError(fontErrorFor(error)),
	});

	const fontBusy =
		uploadFontsMutation.isPending ||
		addGoogleFontMutation.isPending ||
		deleteFontMutation.isPending;

	const toggleFontWeight = (weight: number) => {
		setFontWeights((prev) =>
			prev.includes(weight)
				? prev.filter((w) => w !== weight)
				: [...prev, weight].sort((a, b) => a - b),
		);
	};

	// The families the row holds, keyed for the «already added» marker.
	const addedFamilies = new Set(
		draft.fonts.families.map((family) => family.name.toLowerCase()),
	);

	// ── Propose from link (renders inside the site's environment) ──────────

	const proposeMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => proposeSiteBranding(projectId, siteId, proposeUrl),
		onSuccess: (res) => {
			setActionError(null);
			setProposal(res);
		},
		onError: (error) =>
			setActionError(
				getApiErrorCode(error) === ApiErrorCode.SiteNotReady
					? t("sites.detail.branding.errorProposeNotReady")
					: t("sites.detail.branding.errorProposeFailed"),
			),
	});

	const trimmedPropose = proposeUrl.trim();

	return (
		<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-5">
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.branding.description")}
			</p>

			{/* Favicon — the preview, the three ways to set it, the removal */}
			<div className="space-y-2">
				<div className="flex flex-wrap items-center gap-3">
					{site.favicon_url ? (
						<img
							src={`${site.favicon_url}?v=${encodeURIComponent(site.updated_at)}`}
							alt=""
							className="size-9 rounded-md border border-border/50 bg-white object-contain p-0.5"
						/>
					) : (
						<span className="flex size-9 items-center justify-center rounded-md border border-dashed border-border/60">
							<Globe className="size-4 text-muted-foreground/50" />
						</span>
					)}
					<div className="min-w-0 flex-1">
						<p className="text-xs font-medium">
							{t("sites.detail.branding.faviconTitle")}
						</p>
						<p className="text-xs text-muted-foreground">
							{site.favicon_url
								? t("sites.detail.branding.faviconSet")
								: t("sites.detail.branding.faviconNone")}
						</p>
					</div>
					{canWrite && (
						<div className="flex items-center gap-2">
							<input
								ref={faviconInputRef}
								type="file"
								accept="image/png,image/x-icon,image/vnd.microsoft.icon,image/svg+xml,image/webp"
								className="hidden"
								onChange={(event) => {
									const file = event.target.files?.[0];
									if (file) uploadFaviconMutation.mutate(file);
								}}
							/>
							<Button
								size="sm"
								variant="outline"
								onClick={() => faviconInputRef.current?.click()}
								disabled={faviconBusy}
							>
								{uploadFaviconMutation.isPending ? (
									<>
										<Spinner aria-hidden="true" className="mr-1.5" />
										{t("sites.detail.branding.faviconUploading")}
									</>
								) : (
									<>
										<ImagePlus className="size-4 mr-1.5" />
										{t("sites.detail.branding.faviconUpload")}
									</>
								)}
							</Button>
							<Button
								size="sm"
								variant="ghost"
								className="text-muted-foreground hover:text-foreground"
								onClick={() => clearFaviconMutation.mutate()}
								disabled={!site.favicon_url || faviconBusy}
							>
								{clearFaviconMutation.isPending ? (
									<Spinner aria-hidden="true" className="mr-1.5" />
								) : (
									<Trash2 className="size-4 mr-1.5" />
								)}
								{t("sites.detail.branding.faviconRemove")}
							</Button>
						</div>
					)}
				</div>
				{canWrite && (
					<div className="flex flex-wrap items-center gap-2">
						<Input
							value={faviconUrl}
							onChange={(e) => setFaviconUrl(e.target.value)}
							placeholder={t("sites.detail.branding.faviconFromUrlPlaceholder")}
							disabled={faviconBusy}
							className="h-8 flex-1 min-w-56 text-xs"
						/>
						<Button
							size="sm"
							variant="outline"
							onClick={() => faviconUrlMutation.mutate(faviconUrl.trim())}
							disabled={!faviconUrl.trim() || faviconUrlMutation.isPending}
						>
							{faviconUrlMutation.isPending ? (
								<Spinner aria-hidden="true" className="mr-1.5" />
							) : (
								<Link2 className="size-4 mr-1.5" />
							)}
							{t("sites.detail.branding.faviconFromUrl")}
						</Button>
					</div>
				)}
				{actionError && (
					<p className="text-xs text-destructive">{actionError}</p>
				)}
				{faviconWarning && (
					<p className="text-xs text-amber-600">
						{faviconWarning}
						{faviconResult?.detail ? ` — ${faviconResult.detail}` : ""}
					</p>
				)}
			</div>

			{/* Colors — picker + hex input per identity color, plus the strip */}
			<div className="space-y-2">
				<div className="flex items-center gap-2">
					<Palette className="size-4 text-muted-foreground" />
					<p className="text-xs font-medium">
						{t("sites.detail.branding.colorsTitle")}
					</p>
				</div>
				{/* The palette strip — what the site will look like, empty
				    slots showing the starter's own color as a dashed chip. */}
				<div className="flex h-6 overflow-hidden rounded-md border border-border/50">
					{COLOR_FIELDS.map((field) => (
						<div
							key={field.key}
							className="flex-1"
							style={
								draft[field.key]
									? { backgroundColor: draft[field.key] }
									: undefined
							}
							title={colorLabel(field.key)}
						>
							{!draft[field.key] && (
								<span className="flex h-full items-center justify-center text-[10px] text-muted-foreground/60">
									—
								</span>
							)}
						</div>
					))}
				</div>
				<div className="grid gap-2 sm:grid-cols-2">
					{COLOR_FIELDS.map((field) => {
						const value = draft[field.key];
						const bad = value !== "" && !HEX_PATTERN.test(value);
						return (
							<div key={field.key} className="flex items-center gap-2">
								<ColorSwatchPicker
									value={value || null}
									onChange={(color) => setColor(field.key, color ?? "")}
									triggerLabel={colorLabel(field.key)}
									customColorTitle={t("sites.detail.branding.colorPick")}
									clearLabel={t("sites.detail.branding.colorClear")}
								/>
								<div className="min-w-0 flex-1">
									<Label htmlFor={`branding-${field.key}`} className="text-xs">
										{colorLabel(field.key)}
									</Label>
									<Input
										id={`branding-${field.key}`}
										value={value}
										onChange={(e) => setColor(field.key, e.target.value)}
										placeholder={t("sites.detail.branding.colorEmptyHint")}
										disabled={!canWrite}
										aria-invalid={bad}
										className="mt-0.5 h-7 font-mono text-xs"
									/>
								</div>
							</div>
						);
					})}
				</div>
				{colorInvalid && (
					<p className="text-xs text-destructive">
						{t("sites.detail.branding.colorInvalid")}
					</p>
				)}
			</div>

			{/* Fonts — the three slots, the collected families, a package
			    upload and the open-catalog import. The slots travel with
			    Save; the collection is written by its own call at once. */}
			<div className="space-y-2">
				<div className="flex items-center gap-2">
					<Type className="size-4 text-muted-foreground" />
					<p className="text-xs font-medium">
						{t("sites.detail.branding.fonts.title")}
					</p>
				</div>
				<p className="text-xs text-muted-foreground">
					{t("sites.detail.branding.fonts.hint")}
				</p>
				<div className="grid gap-2 sm:grid-cols-3">
					{FONT_SLOTS.map((slot) => {
						const value = draft.fonts[slot];
						const preview = fontSlotPreview(
							value,
							stdStacks,
							draft.fonts.families,
						);
						return (
							<div key={slot} className="min-w-0">
								<Label htmlFor={`branding-font-${slot}`} className="text-xs">
									{slotLabel(slot)}
								</Label>
								<NativeSelect
									id={`branding-font-${slot}`}
									value={value}
									onChange={(event) => setFontSlot(slot, event.target.value)}
									disabled={!canWrite}
									style={preview ? { fontFamily: preview } : undefined}
									className="mt-0.5 w-full"
								>
									<NativeSelectOption value="">
										{t("sites.detail.branding.fonts.slotDefault")}
									</NativeSelectOption>
									{stdStacks.length > 0 && (
										<NativeSelectOptGroup
											label={t("sites.detail.branding.fonts.groupStandard")}
										>
											{stdStacks.map((stack) => (
												<NativeSelectOption
													key={stack.id}
													value={`std:${stack.id}`}
													style={{ fontFamily: stack.stack }}
												>
													{stdStackLabel(stack.id)}
												</NativeSelectOption>
											))}
										</NativeSelectOptGroup>
									)}
									{draft.fonts.families.length > 0 && (
										<NativeSelectOptGroup
											label={t("sites.detail.branding.fonts.groupSite")}
										>
											{draft.fonts.families.map((family) => (
												<NativeSelectOption
													key={family.id}
													value={family.id}
													style={{
														fontFamily: `"${family.name}", sans-serif`,
													}}
												>
													{family.name}
												</NativeSelectOption>
											))}
										</NativeSelectOptGroup>
									)}
								</NativeSelect>
								<p className="mt-0.5 text-[11px] text-muted-foreground">
									{slotHint(slot)}
								</p>
							</div>
						);
					})}
				</div>

				{/* The collected families — where each came from, how many
				    faces it carries, and the way out of the collection. */}
				{draft.fonts.families.length > 0 && (
					<div className="space-y-1">
						{draft.fonts.families.map((family) => (
							<div
								key={family.id}
								className="flex items-center gap-2 rounded-md border border-border/50 px-2 py-1"
							>
								<span className="min-w-0 flex-1 truncate text-xs font-medium">
									{family.name}
								</span>
								<Badge variant="outline" className="text-[10px]">
									{family.source === "google"
										? t("sites.detail.branding.fonts.sourceGoogle")
										: t("sites.detail.branding.fonts.sourceUpload")}
								</Badge>
								<span className="text-[11px] text-muted-foreground">
									{t("sites.detail.branding.fonts.faces", {
										count: family.files.length,
									})}
								</span>
								{canWrite && (
									<Button
										size="sm"
										variant="ghost"
										className="h-6 px-2 text-[11px] text-muted-foreground hover:text-destructive"
										onClick={() => deleteFontMutation.mutate(family.id)}
										disabled={fontBusy}
									>
										<Trash2 className="size-3.5 mr-1" />
										{t("sites.detail.branding.fonts.remove")}
									</Button>
								)}
							</div>
						))}
					</div>
				)}

				{canWrite && (
					<div className="flex flex-wrap items-center gap-2">
						<input
							ref={fontInputRef}
							type="file"
							multiple
							accept=".zip,.woff2,.woff,.ttf,.otf"
							className="hidden"
							onChange={(event) => {
								const input = event.target;
								const files = input.files ? Array.from(input.files) : [];
								// Clear the picker so the same file can be chosen
								// again after a refusal.
								input.value = "";
								if (files.length > 0) uploadFontsMutation.mutate(files);
							}}
						/>
						<Button
							size="sm"
							variant="outline"
							onClick={() => fontInputRef.current?.click()}
							disabled={fontBusy}
						>
							{uploadFontsMutation.isPending ? (
								<>
									<Spinner aria-hidden="true" className="mr-1.5" />
									{t("sites.detail.branding.fonts.uploading")}
								</>
							) : (
								<>
									<Upload className="size-4 mr-1.5" />
									{t("sites.detail.branding.fonts.upload")}
								</>
							)}
						</Button>
						<p className="text-[11px] text-muted-foreground">
							{t("sites.detail.branding.fonts.uploadHint")}
						</p>
					</div>
				)}

				{fontError && <p className="text-xs text-destructive">{fontError}</p>}

				{/* Open fonts — the catalog search, the weight picker, the
				    import. Nothing is fetched until a debounced query exists. */}
				{canWrite && (
					<div className="space-y-2 rounded-lg border border-border/50 bg-muted/20 px-3 py-3">
						<p className="text-xs font-medium">
							{t("sites.detail.branding.fonts.searchTitle")}
						</p>
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.branding.fonts.searchHint")}
						</p>
						<div className="flex flex-wrap items-center gap-2">
							<Input
								value={fontSearchText}
								onChange={(event) => setFontSearchText(event.target.value)}
								placeholder={t("sites.detail.branding.fonts.searchPlaceholder")}
								aria-label={t("sites.detail.branding.fonts.searchTitle")}
								disabled={fontSearchQuery.isFetching}
								className="h-8 flex-1 min-w-56 text-xs"
							/>
							{fontSearchQuery.isFetching && (
								<Spinner aria-hidden="true" className="size-4" />
							)}
						</div>
						{fontSearchQuery.isError && (
							<p className="text-xs text-destructive">
								{fontErrorFor(fontSearchQuery.error)}
							</p>
						)}
						{!fontSearchQuery.isError &&
							!fontSearchQuery.isFetching &&
							fontSearchArgs !== "" &&
							fontResults.length === 0 && (
								<p className="text-xs text-muted-foreground">
									{t("sites.detail.branding.fonts.searchEmpty")}
								</p>
							)}
						{fontResults.length > 0 && (
							<div className="max-h-64 space-y-1 overflow-y-auto">
								{fontResults.map((item, index) => (
									<div
										key={item.family}
										className="rounded-md border border-border/50"
									>
										<Button
											size="sm"
											variant="ghost"
											className="w-full justify-between px-2 py-1 text-xs"
											onClick={() =>
												setFontImport(
													fontImport === item.family ? null : item.family,
												)
											}
										>
											<span className="min-w-0 truncate">{item.family}</span>
											<span className="flex items-center gap-2 text-[11px] text-muted-foreground">
												{item.category && <span>{item.category}</span>}
												{addedFamilies.has(item.family.toLowerCase()) && (
													<Badge variant="secondary" className="text-[10px]">
														{t("sites.detail.branding.fonts.added")}
													</Badge>
												)}
											</span>
										</Button>
										{fontImport === item.family && (
											<div className="space-y-2 border-t border-border/50 px-2 py-2">
												<div className="flex flex-wrap gap-x-3 gap-y-1.5">
													{FONT_WEIGHTS.map((weight) => (
														<label
															key={weight}
															htmlFor={`branding-font-weight-${index}-${weight}`}
															className="flex items-center gap-1.5 text-[11px]"
														>
															<Checkbox
																id={`branding-font-weight-${index}-${weight}`}
																checked={fontWeights.includes(weight)}
																onCheckedChange={() => toggleFontWeight(weight)}
															/>
															{weight}
														</label>
													))}
													<label
														htmlFor={`branding-font-italic-${index}`}
														className="flex items-center gap-1.5 text-[11px]"
													>
														<Checkbox
															id={`branding-font-italic-${index}`}
															checked={fontItalic}
															onCheckedChange={(checked) =>
																setFontItalic(checked === true)
															}
														/>
														{t("sites.detail.branding.fonts.italic")}
													</label>
												</div>
												<div className="flex items-center gap-2">
													<Button
														size="sm"
														onClick={() =>
															addGoogleFontMutation.mutate(item.family)
														}
														disabled={fontWeights.length === 0 || fontBusy}
													>
														{addGoogleFontMutation.isPending ? (
															<>
																<Spinner
																	aria-hidden="true"
																	className="mr-1.5"
																/>
																{t("sites.detail.branding.fonts.adding")}
															</>
														) : (
															<>
																<Search className="size-4 mr-1.5" />
																{t("sites.detail.branding.fonts.add")}
															</>
														)}
													</Button>
													{fontSearchLacksCyrillic(item) && (
														<p className="text-[11px] text-muted-foreground">
															{t("sites.detail.branding.fonts.noCyrillic")}
														</p>
													)}
												</div>
											</div>
										)}
									</div>
								))}
							</div>
						)}
					</div>
				)}
			</div>

			{/* Propose from link — the probe renders the URL and suggests;
			    nothing is stored until the form is applied and saved. */}
			{canWrite && (
				<div className="space-y-2 rounded-lg border border-border/50 bg-muted/20 px-3 py-3">
					<div className="flex items-center gap-2">
						<Wand2 className="size-4 text-muted-foreground" />
						<p className="text-xs font-medium">
							{t("sites.detail.branding.proposeTitle")}
						</p>
					</div>
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.branding.proposeHint")}
					</p>
					<div className="flex flex-wrap items-center gap-2">
						<Input
							value={proposeUrl}
							onChange={(e) => setProposeUrl(e.target.value)}
							placeholder={t("sites.detail.branding.proposePlaceholder")}
							disabled={proposeMutation.isPending}
							className="h-8 flex-1 min-w-56 text-xs"
						/>
						<Button
							size="sm"
							variant="outline"
							onClick={() => proposeMutation.mutate()}
							disabled={!trimmedPropose || proposeMutation.isPending}
						>
							{proposeMutation.isPending ? (
								<>
									<Spinner aria-hidden="true" className="mr-1.5" />
									{t("sites.detail.branding.proposing")}
								</>
							) : (
								<>
									<Wand2 className="size-4 mr-1.5" />
									{t("sites.detail.branding.proposeAction")}
								</>
							)}
						</Button>
					</div>
					{proposal && (
						<div className="space-y-2 pt-1">
							<p className="text-xs text-muted-foreground">
								{t("sites.detail.branding.proposeSource", {
									url: proposal.source_url,
								})}
							</p>
							{COLOR_FIELDS.some((f) => proposal.colors[f.key]) ? (
								<div className="flex flex-wrap items-center gap-2">
									{COLOR_FIELDS.filter((f) => proposal.colors[f.key]).map(
										(field) => (
											<span
												key={field.key}
												className="flex items-center gap-1.5 rounded-full border border-border/50 py-0.5 pl-0.5 pr-2"
											>
												<span
													className="size-4 rounded-full border border-border/40"
													style={{
														backgroundColor: proposal.colors[field.key],
													}}
												/>
												<code className="text-[10px] font-mono">
													{proposal.colors[field.key]}
												</code>
											</span>
										),
									)}
								</div>
							) : (
								<p className="text-xs text-muted-foreground">
									{t("sites.detail.branding.proposeNothing")}
								</p>
							)}
							{proposal.favicon_urls.length > 0 && (
								<div className="space-y-1">
									<p className="text-xs text-muted-foreground">
										{t("sites.detail.branding.proposeFavicons")}
									</p>
									<div className="flex flex-wrap items-center gap-2">
										{proposal.favicon_urls.map((url) => (
											<Button
												key={url}
												size="sm"
												variant="outline"
												className="h-7 max-w-64 text-xs"
												onClick={() => faviconUrlMutation.mutate(url)}
												disabled={faviconBusy}
											>
												<Link2 className="size-3.5 mr-1.5 shrink-0" />
												<span className="truncate">{url}</span>
											</Button>
										))}
									</div>
								</div>
							)}
							<Button
								size="sm"
								variant="outline"
								onClick={() => {
									// The probe reads colors only — the
									// picked typography stays as it was.
									setDraft((prev) => ({
										...prev,
										background: proposal.colors.background,
										surface: proposal.colors.surface,
										text: proposal.colors.text,
										brand: proposal.colors.brand,
										brand_secondary: proposal.colors.brand_secondary,
									}));
									setProposal(null);
								}}
							>
								{t("sites.detail.branding.proposeApply")}
							</Button>
						</div>
					)}
				</div>
			)}

			{/* Themes — the auto/light/dark switch the site renders */}
			<div className="flex items-center justify-between gap-3">
				<div className="min-w-0">
					<Label htmlFor="branding-themes" className="text-xs font-medium">
						{t("sites.detail.branding.themesTitle")}
					</Label>
					<p className="text-xs text-muted-foreground mt-0.5">
						{t("sites.detail.branding.themesHint")}
					</p>
				</div>
				<Switch
					id="branding-themes"
					checked={themes}
					onCheckedChange={setThemes}
					disabled={!canWrite}
				/>
			</div>

			{/* Save — the whole set travels, so one write covers colors and
			    the theme switch alike */}
			<div className="flex flex-wrap items-center gap-2">
				<Button
					size="sm"
					onClick={() => saveMutation.mutate()}
					disabled={
						!canWrite || !dirty || colorInvalid || saveMutation.isPending
					}
				>
					{saveMutation.isPending ? (
						<>
							<Spinner aria-hidden="true" className="mr-1.5" />
							{t("sites.detail.branding.saving")}
						</>
					) : (
						t("sites.detail.branding.save")
					)}
				</Button>
				{dirty && (
					<Button
						size="sm"
						variant="ghost"
						onClick={() => {
							setDraft(
								normalizeBrandingFonts(
									JSON.parse(storedBranding) as SiteBranding,
								),
							);
							setThemes(storedThemes);
							setResult(null);
						}}
					>
						{t("sites.detail.branding.reset")}
					</Button>
				)}
				{!canWrite && (
					<span className="text-xs text-muted-foreground">
						{t("sites.detail.branding.readOnly")}
					</span>
				)}
			</div>

			{saveError && (
				<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
					{saveError}
				</p>
			)}

			{outcome && (
				<p
					className={
						outcome.tone === "ok"
							? "text-xs text-emerald-600"
							: outcome.tone === "warn"
								? "text-xs text-amber-600"
								: "text-xs text-destructive"
					}
				>
					{outcome.text}
					{outcome.tone === "bad" && result?.detail
						? ` — ${result.detail}`
						: ""}
				</p>
			)}
		</div>
	);
}
