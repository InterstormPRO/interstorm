import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Globe, ImagePlus, Link2, Palette, Trash2, Wand2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { ColorSwatchPicker } from "@/components/ui/color-swatch-picker";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	clearSiteFavicon,
	EMPTY_SITE_BRANDING,
	proposeSiteBranding,
	SITE_FAVICON_MAX_BYTES,
	type Site,
	type SiteBranding,
	type SiteBrandingProposal,
	type SiteBrandingResult,
	setSiteFaviconFromURL,
	sitesKey,
	updateSiteBranding,
	uploadSiteFavicon,
} from "@/lib/site-api";

// The Branding & themes section of a site (migration 000144): the five
// identity colors, the theme switch and the favicon. Like the languages
// panel, the row is the source of truth — saving carries the set into the
// workspace through brand.mjs (a staged favicon copy included) and answers
// whether that pass happened, because a site that is still provisioning
// keeps its choice and the provisioner replays the pass before the first
// commit. The "propose from link" flow renders the URL inside the site's
// environment and only fills the form — nothing is stored until Save.
const HEX_PATTERN = /^#[0-9a-fA-F]{6}$/;

// The five identity colors in display order — the keys mirror
// sitedom.SiteBranding's json shape one-for-one.
const COLOR_FIELDS: { key: keyof SiteBranding }[] = [
	{ key: "background" },
	{ key: "surface" },
	{ key: "text" },
	{ key: "brand" },
	{ key: "brand_secondary" },
];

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

	// The stored set as one key, so a realtime refetch that carries the same
	// branding does not roll back what the user is typing. The favicon lives
	// on its own endpoints — changing it must not touch the color drafts.
	const storedBranding = JSON.stringify(site.branding ?? EMPTY_SITE_BRANDING);
	const storedThemes = site.themes_enabled;

	const [draft, setDraft] = useState<SiteBranding>({
		...(site.branding ?? EMPTY_SITE_BRANDING),
	});
	const [themes, setThemes] = useState(storedThemes);
	const [result, setResult] = useState<SiteBrandingResult | null>(null);

	// The favicon "take by link" input and the shared error line of the
	// favicon/suggest actions (they are independent writes, one message).
	const [faviconUrl, setFaviconUrl] = useState("");
	const [actionError, setActionError] = useState<string | null>(null);

	// The proposal — rendered in its own block until «Apply» fills the form.
	const [proposeUrl, setProposeUrl] = useState("");
	const [proposal, setProposal] = useState<SiteBrandingProposal | null>(null);

	useEffect(() => {
		setDraft(JSON.parse(storedBranding) as SiteBranding);
		setThemes(storedThemes);
		setResult(null);
	}, [storedBranding, storedThemes]);

	const setColor = (key: keyof SiteBranding, value: string) => {
		setDraft((prev) => ({ ...prev, [key]: value }));
	};

	// Typed i18n wants literal keys, so the five colour labels live here
	// rather than in a labelKey field on COLOR_FIELDS.
	const colorLabel = (key: keyof SiteBranding) =>
		key === "background"
			? t("sites.detail.branding.colorBackground")
			: key === "surface"
				? t("sites.detail.branding.colorSurface")
				: key === "text"
					? t("sites.detail.branding.colorText")
					: key === "brand"
						? t("sites.detail.branding.colorBrand")
						: t("sites.detail.branding.colorBrandSecondary");

	const colorInvalid = COLOR_FIELDS.some(
		(f) => draft[f.key] !== "" && !HEX_PATTERN.test(draft[f.key]),
	);
	const dirty =
		JSON.stringify(draft) !== storedBranding || themes !== storedThemes;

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
			await uploadSiteFavicon(projectId, siteId, {
				name: file.name,
				content_base64: base64,
				content_type: file.type || undefined,
			});
		},
		onSuccess: () => {
			setActionError(null);
			invalidateSite();
			if (faviconInputRef.current) faviconInputRef.current.value = "";
		},
		onError: (error) => {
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
		onSuccess: () => {
			setActionError(null);
			setFaviconUrl("");
			invalidateSite();
		},
		onError: (error) => setActionError(faviconErrorFor(error)),
	});

	const clearFaviconMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => clearSiteFavicon(projectId, siteId),
		onSuccess: () => {
			setActionError(null);
			invalidateSite();
		},
		onError: (error) => setActionError(faviconErrorFor(error)),
	});

	const faviconBusy =
		uploadFaviconMutation.isPending ||
		faviconUrlMutation.isPending ||
		clearFaviconMutation.isPending;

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
							src={site.favicon_url}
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
									setDraft({ ...proposal.colors });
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
							setDraft(JSON.parse(storedBranding) as SiteBranding);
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
