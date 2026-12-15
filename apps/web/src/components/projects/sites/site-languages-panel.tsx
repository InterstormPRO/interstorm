import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Languages, Plus, Star, X } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	SITE_LOCALE_PATTERN,
	SITE_MAX_LOCALES,
	type Site,
	type SiteLanguagesResult,
	sitesKey,
	updateSiteLanguages,
} from "@/lib/site-api";

// The Languages section of a site (growth-plan slice L, decision 15). One
// site serves several languages through Astro's own i18n routing — the
// default at "/", the rest at "/<tag>/" — so this panel only edits the
// product's state: the language set and which one is the default. Saving
// asks the service to carry that set into the workspace too (the astro.config
// i18n block and the locale field of every content collection); the answer
// says whether both halves happened, because a site that is still
// provisioning keeps its choice and the provisioner replays the same pass
// before its initial commit. Nothing here writes files: like every other
// content step, the workspace is written inside the site's own environment.
export function SiteLanguagesPanel({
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

	// The stored set as one string, so a realtime refetch that carries the same
	// languages does not roll back what the user is typing.
	const stored = (site.locales ?? []).join(",");
	const storedDefault = site.default_locale || (site.locales ?? [])[0] || "";

	const [locales, setLocales] = useState<string[]>(
		stored ? stored.split(",") : [],
	);
	const [defaultLocale, setDefaultLocale] = useState(storedDefault);
	const [tag, setTag] = useState("");
	const [result, setResult] = useState<SiteLanguagesResult | null>(null);

	useEffect(() => {
		setLocales(stored ? stored.split(",") : []);
		setDefaultLocale(storedDefault);
		setResult(null);
	}, [stored, storedDefault]);

	const trimmed = tag.trim();
	const tagTaken =
		trimmed.length > 0 &&
		locales.some((l) => l.toLowerCase() === trimmed.toLowerCase());
	const tagBad = trimmed.length > 0 && !SITE_LOCALE_PATTERN.test(trimmed);
	const atLimit = locales.length >= SITE_MAX_LOCALES;
	const canAdd =
		canWrite && trimmed.length > 0 && !tagTaken && !tagBad && !atLimit;

	const addLocale = () => {
		if (!canAdd) return;
		setLocales([...locales, trimmed]);
		// The first language is the default until the user picks another, so a
		// set that had none gets one from the tag just added.
		if (!defaultLocale) setDefaultLocale(trimmed);
		setTag("");
	};

	const removeLocale = (what: string) => {
		const next = locales.filter((l) => l !== what);
		setLocales(next);
		if (defaultLocale === what) setDefaultLocale(next[0] ?? "");
	};

	const dirty =
		locales.join(",") !== stored ||
		(locales.length > 0 && defaultLocale !== storedDefault);

	const saveMutation = useMutation({
		// Both the refusal and the partial success are the panel's own
		// conversation with the user, so no toast on either side.
		meta: { silent: true },
		mutationFn: () =>
			updateSiteLanguages(projectId, siteId, {
				locales,
				default_locale: locales.length > 0 ? defaultLocale : "",
			}),
		onSuccess: (res) => {
			setResult(res);
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId],
			});
			// The pass rewrites the collection schemas, so the CMS forms and
			// everything workspace-backed under this site are stale.
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "content"],
			});
		},
	});

	const saveError = saveMutation.error
		? getApiErrorCode(saveMutation.error) === ApiErrorCode.SiteLanguagesInvalid
			? t("sites.detail.languages.errorInvalid")
			: t("sites.detail.languages.errorSave")
		: null;

	// What the last save did to the workspace — the write is split in two
	// halves, and the user is told which of them happened.
	const outcome = result
		? result.applied
			? { tone: "ok", text: t("sites.detail.languages.applied") }
			: result.reason === "not-ready"
				? {
						tone: "warn",
						text: t("sites.detail.languages.reasonNotReady"),
					}
				: result.reason === "no-workspace"
					? {
							tone: "warn",
							text: t("sites.detail.languages.reasonNoWorkspace"),
						}
					: {
							tone: "bad",
							text: t("sites.detail.languages.reasonWorkspace"),
						}
		: null;

	const defaultLabel = defaultLocale || (locales[0] ?? "");

	return (
		<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-3">
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.languages.description")}
			</p>

			{/* The set — chips in display order, the default starred */}
			<div className="space-y-1.5">
				<div className="flex flex-wrap items-center gap-1.5">
					<Languages className="size-4 text-muted-foreground" />
					{locales.length === 0 ? (
						<span className="text-xs text-muted-foreground">
							{t("sites.detail.languages.empty")}
						</span>
					) : (
						locales.map((locale) => (
							<Badge
								key={locale}
								variant={locale === defaultLabel ? "secondary" : "outline"}
								className="gap-1 pr-1"
							>
								{locale === defaultLabel && (
									<Star className="size-3 fill-current" />
								)}
								{locale}
								{canWrite && (
									<button
										type="button"
										aria-label={t("sites.detail.languages.removeLabel", {
											locale,
										})}
										onClick={() => removeLocale(locale)}
										className="rounded-sm p-0.5 text-muted-foreground hover:text-foreground"
									>
										<X className="size-3" />
									</button>
								)}
							</Badge>
						))
					)}
				</div>
				{locales.length > 1 && (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.languages.defaultHint", {
							locale: defaultLabel,
						})}
					</p>
				)}
			</div>

			{/* Add a language */}
			<div className="flex flex-wrap items-start gap-2">
				<div className="flex-1 min-w-48">
					<Label htmlFor="site-language-tag" className="text-xs">
						{t("sites.detail.languages.addLabel")}
					</Label>
					<Input
						id="site-language-tag"
						value={tag}
						onChange={(e) => setTag(e.target.value)}
						onKeyDown={(e) => {
							if (e.key === "Enter") {
								e.preventDefault();
								addLocale();
							}
						}}
						placeholder={t("sites.detail.languages.addPlaceholder")}
						disabled={!canWrite || atLimit}
						aria-invalid={tagBad || tagTaken}
						className="mt-1 h-8 text-xs"
					/>
				</div>
				<Button
					size="sm"
					variant="outline"
					className="mt-5"
					onClick={addLocale}
					disabled={!canAdd}
				>
					<Plus className="size-4 mr-1.5" />
					{t("sites.detail.languages.add")}
				</Button>
				{locales.length > 1 && (
					<div className="min-w-40">
						<Label htmlFor="site-language-default" className="text-xs">
							{t("sites.detail.languages.defaultLabel")}
						</Label>
						<Select
							value={defaultLabel}
							onValueChange={(value) => setDefaultLocale(String(value))}
						>
							<SelectTrigger
								id="site-language-default"
								className="mt-1 h-8 text-xs"
							>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								{locales.map((locale) => (
									<SelectItem key={locale} value={locale}>
										{locale}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
				)}
			</div>

			{(tagBad || tagTaken || atLimit) && (
				<p className="text-xs text-destructive">
					{tagBad
						? t("sites.detail.languages.tagInvalid")
						: tagTaken
							? t("sites.detail.languages.tagDuplicate")
							: t("sites.detail.languages.tagLimit", {
									max: SITE_MAX_LOCALES,
								})}
				</p>
			)}

			{/* Save — the whole set travels, so one write covers add/remove/reorder */}
			<div className="flex flex-wrap items-center gap-2">
				<Button
					size="sm"
					onClick={() => saveMutation.mutate()}
					disabled={!canWrite || !dirty || saveMutation.isPending}
				>
					{saveMutation.isPending ? (
						<>
							<Spinner aria-hidden="true" className="mr-1.5" />
							{t("sites.detail.languages.saving")}
						</>
					) : (
						t("sites.detail.languages.save")
					)}
				</Button>
				{dirty && (
					<Button
						size="sm"
						variant="ghost"
						onClick={() => {
							setLocales(stored ? stored.split(",") : []);
							setDefaultLocale(storedDefault);
							setResult(null);
						}}
					>
						{t("sites.detail.languages.reset")}
					</Button>
				)}
				{!canWrite && (
					<span className="text-xs text-muted-foreground">
						{t("sites.detail.languages.readOnly")}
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
