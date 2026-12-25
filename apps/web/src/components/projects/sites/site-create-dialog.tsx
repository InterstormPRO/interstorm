import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Globe, Plus, Sparkles, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { SiteImportWizard } from "@/components/projects/sites/site-import-wizard";
import { Badge } from "@/components/ui/badge";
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
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { gitRepositoriesQueryOptions } from "@/lib/git-api";
import {
	createSite,
	isReservedSiteSlug,
	isValidSiteSlug,
	SITE_LOCALE_PATTERN,
	SITE_MAX_LOCALES,
	SITE_NAME_MAX_LENGTH,
	SITE_SLUG_MAX_LENGTH,
	SITE_STARTERS,
	type Site,
	type SiteStarter,
	slugifySiteName,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// Create Site dialog — the UI half of the shared creation entry (the agent
// API and MCP tools post the same endpoint, see site-api.ts's createSite).
// Structured after environment-create-dialog.tsx (gradient header, dialog
// footer actions, mutation-driven submit): name → starter → optional
// repository link, with the slug derived from the name until the user
// edits it by hand.
export function SiteCreateDialog({
	projectId,
	open,
	onOpenChange,
	onCreated,
}: {
	projectId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onCreated?: (site: Site) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [name, setName] = useState("");
	const [slug, setSlug] = useState("");
	// Once the user types a slug by hand, the name no longer drives it.
	const [slugTouched, setSlugTouched] = useState(false);
	const [starter, setStarter] = useState<SiteStarter>("minimal");
	const [repositoryId, setRepositoryId] = useState<string>("");
	// Languages and themes at creation (the same choice the detail's panels
	// edit afterwards): Russian is the default and locked, English optional,
	// the rest by hand; the theme switch ships on.
	const [locales, setLocales] = useState<string[]>(["ru"]);
	const [defaultLocale, setDefaultLocale] = useState("ru");
	const [localeTag, setLocaleTag] = useState("");
	const [themesEnabled, setThemesEnabled] = useState(true);
	// «Перенести существующий сайт» (stage 4): the site is created first, because
	// discovery and the pass are both addressed to a site — so the tick only decides
	// whether the wizard opens on the fresh site instead of the studio.
	const [migrate, setMigrate] = useState(false);
	const [importSite, setImportSite] = useState<Site | null>(null);
	const { data: repositories } = useQuery(
		gitRepositoriesQueryOptions(projectId),
	);

	const reset = () => {
		setName("");
		setSlug("");
		setSlugTouched(false);
		setStarter("minimal");
		setRepositoryId("");
		setLocales(["ru"]);
		setDefaultLocale("ru");
		setLocaleTag("");
		setThemesEnabled(true);
		setMigrate(false);
	};

	const handleClose = (v: boolean) => {
		if (!v) reset();
		onOpenChange(v);
	};

	function handleNameChange(next: string) {
		setName(next);
		if (!slugTouched) setSlug(slugifySiteName(next));
	}

	// The locale helpers mirror the languages panel's semantics: the first
	// language is the default until another is picked, and removing the
	// default falls back to what remains.
	const toggleLocale = (tag: string, checked: boolean) => {
		const next = checked ? [...locales, tag] : locales.filter((l) => l !== tag);
		setLocales(next);
		if (!checked && defaultLocale === tag) {
			setDefaultLocale(next[0] ?? "");
		}
	};

	const trimmedTag = localeTag.trim();
	const tagTaken =
		trimmedTag.length > 0 &&
		locales.some((l) => l.toLowerCase() === trimmedTag.toLowerCase());
	const tagBad = trimmedTag.length > 0 && !SITE_LOCALE_PATTERN.test(trimmedTag);
	const atLimit = locales.length >= SITE_MAX_LOCALES;
	const canAddTag = trimmedTag.length > 0 && !tagTaken && !tagBad && !atLimit;

	const addTag = () => {
		if (!canAddTag) return;
		setLocales([...locales, trimmedTag]);
		if (!defaultLocale) setDefaultLocale(trimmedTag);
		setLocaleTag("");
	};

	// A slug is a DNS label and a host label of the instance at once: shape,
	// length and the reserved names are all checked before the dialog submits.
	const slugValid = isValidSiteSlug(slug) && !isReservedSiteSlug(slug);
	// An untouched form is not an error: red text appears only once there is a
	// name whose transliteration produced nothing, or a hand-typed bad slug.
	const slugEmpty = slug.length === 0;
	const slugMuted = slugValid || (slugEmpty && name.trim().length === 0);
	const slugHintKey = !slugMuted
		? isReservedSiteSlug(slug)
			? "sites.createDialog.slugReserved"
			: slugEmpty
				? "sites.createDialog.slugNeeded"
				: "sites.createDialog.slugInvalid"
		: "sites.createDialog.slugHint";

	const createMutation = useMutation({
		meta: { success: "created", subject: "site", silent: true },
		mutationFn: () =>
			createSite(projectId, {
				name: name.trim(),
				slug,
				starter,
				locales,
				default_locale: locales.length > 0 ? defaultLocale : "",
				themes_enabled: themesEnabled,
				...(repositoryId ? { repository_id: repositoryId } : {}),
			}),
		onSuccess: (site) => {
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "sites"],
			});
			// A ticked migration hands the owner to the wizard rather than to an
			// empty studio: the real pages arrive before the chat starts.
			if (migrate) {
				setImportSite(site);
				reset();
				onOpenChange(false);
				return;
			}
			handleClose(false);
			onCreated?.(site);
		},
	});

	const canSubmit = !!name.trim() && slugValid && !createMutation.isPending;

	// A slug collision or a hand-edited invalid slug deserves its own
	// message rather than the generic fallback — the service validates the
	// same shape server-side, this only short-circuits the round-trip.
	const createErrorMessage = createMutation.isError
		? (() => {
				switch (getApiErrorCode(createMutation.error)) {
					case ApiErrorCode.SiteSlugTaken:
						return t("sites.createDialog.slugTaken");
					case ApiErrorCode.SiteSlugInvalid:
						return t("sites.createDialog.slugInvalid");
					case ApiErrorCode.SiteNameInvalid:
						return t("sites.createDialog.nameInvalid");
					case ApiErrorCode.StarterUnsupported:
						return t("sites.createDialog.starterUnsupported");
					default:
						return t("sites.createDialog.createFailed");
				}
			})()
		: null;

	return (
		<>
			<Dialog open={open} onOpenChange={handleClose}>
				<DialogContent className="sm:max-w-md p-0 gap-0 overflow-hidden">
					<div className="relative overflow-hidden border-b border-border/50">
						<div
							className="pointer-events-none absolute inset-0 opacity-[0.35]"
							style={{
								backgroundImage:
									"radial-gradient(circle, color-mix(in oklch, var(--color-primary) 14%, transparent) 1px, transparent 1px)",
								backgroundSize: "16px 16px",
							}}
						/>
						<div className="relative flex items-center gap-3 px-6 pt-5 pb-4">
							<div className="flex size-10 items-center justify-center rounded-xl bg-primary/10 ring-1 ring-primary/20 shadow-sm">
								<Globe className="size-5 text-primary" />
							</div>
							<div>
								<DialogTitle className="text-sm font-semibold">
									{t("sites.createDialog.title")}
								</DialogTitle>
								<DialogDescription className="text-xs text-muted-foreground mt-0.5">
									{t("sites.createDialog.description")}
								</DialogDescription>
							</div>
						</div>
					</div>

					<div className="px-6 py-5 space-y-4">
						<div className="space-y-1.5">
							<Label htmlFor="site-name">
								{t("sites.createDialog.nameLabel")}{" "}
								<span className="text-destructive">*</span>
							</Label>
							<Input
								id="site-name"
								placeholder={t("sites.createDialog.namePlaceholder")}
								value={name}
								onChange={(e) => handleNameChange(e.target.value)}
								maxLength={SITE_NAME_MAX_LENGTH}
								autoFocus
							/>
						</div>

						<div className="space-y-1.5">
							<Label htmlFor="site-slug">
								{t("sites.createDialog.slugLabel")}{" "}
								<span className="text-destructive">*</span>
							</Label>
							<Input
								id="site-slug"
								placeholder={t("sites.createDialog.slugPlaceholder")}
								value={slug}
								onChange={(e) => {
									setSlugTouched(true);
									setSlug(e.target.value);
								}}
								maxLength={SITE_SLUG_MAX_LENGTH}
								className="font-mono text-xs"
								aria-invalid={!slugMuted}
							/>
							<p
								className={cn(
									"text-xs",
									slugMuted ? "text-muted-foreground" : "text-destructive",
								)}
							>
								{t(slugHintKey)}
							</p>
						</div>

						<div className="space-y-1.5">
							<Label>{t("sites.createDialog.starterLabel")}</Label>
							<div className="grid grid-cols-2 gap-2">
								{SITE_STARTERS.map((s) => (
									<button
										key={s}
										type="button"
										onClick={() => setStarter(s)}
										className={cn(
											"rounded-lg border px-3 py-2 text-left text-xs font-medium transition-colors",
											starter === s
												? "border-primary bg-primary/10 text-primary"
												: "border-border/60 text-muted-foreground hover:border-border hover:text-foreground",
										)}
									>
										{t(`sites.starter.${s}`)}
									</button>
								))}
							</div>
						</div>

						{/* Languages at creation — Russian is the default and locked,
					    English optional, the rest by hand (the same set and
					    validation the detail's languages panel uses). */}
						<div className="space-y-1.5">
							<Label>{t("sites.createDialog.languagesLabel")}</Label>
							<div className="space-y-1">
								<label className="flex items-center gap-2 text-xs">
									<Checkbox
										checked
										disabled
										aria-label={t("sites.createDialog.localeRuLocked")}
									/>
									{t("sites.createDialog.localeRu")}
								</label>
								<label className="flex items-center gap-2 text-xs">
									<Checkbox
										checked={locales.includes("en")}
										onCheckedChange={(checked) =>
											toggleLocale("en", checked === true)
										}
									/>
									{t("sites.createDialog.localeEn")}
								</label>
								{locales
									.filter((l) => l !== "ru" && l !== "en")
									.map((locale) => (
										<span
											key={locale}
											className="flex items-center gap-2 text-xs"
										>
											<Badge variant="outline" className="gap-1 pr-1">
												{locale}
												<button
													type="button"
													aria-label={t("sites.createDialog.localeRemove", {
														locale,
													})}
													onClick={() => toggleLocale(locale, false)}
													className="rounded-sm p-0.5 text-muted-foreground hover:text-foreground"
												>
													<X className="size-3" />
												</button>
											</Badge>
										</span>
									))}
							</div>
							<div className="flex flex-wrap items-center gap-2">
								<div className="flex-1 min-w-40">
									<Input
										value={localeTag}
										onChange={(e) => setLocaleTag(e.target.value)}
										onKeyDown={(e) => {
											if (e.key === "Enter") {
												e.preventDefault();
												addTag();
											}
										}}
										placeholder={t("sites.createDialog.localeAddPlaceholder")}
										disabled={atLimit}
										aria-invalid={tagBad || tagTaken}
										className="h-8 text-xs"
									/>
								</div>
								<Button
									size="sm"
									variant="outline"
									onClick={addTag}
									disabled={!canAddTag}
								>
									<Plus className="size-4 mr-1.5" />
									{t("sites.createDialog.localeAdd")}
								</Button>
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
							{locales.length > 1 && (
								<Select
									value={defaultLocale}
									onValueChange={(value) => setDefaultLocale(String(value))}
								>
									<SelectTrigger className="h-8 text-xs">
										<SelectValue
											placeholder={t("sites.createDialog.localeDefaultLabel")}
										/>
									</SelectTrigger>
									<SelectContent>
										{locales.map((locale) => (
											<SelectItem key={locale} value={locale}>
												{locale}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							)}
						</div>

						{/* Themes at creation — the auto/light/dark switch ships
					    on; the branding panel can turn it off later. */}
						<div className="flex items-center justify-between gap-3">
							<div className="min-w-0">
								<Label htmlFor="site-create-themes" className="text-xs">
									{t("sites.createDialog.themesLabel")}
								</Label>
								<p className="text-xs text-muted-foreground mt-0.5">
									{t("sites.createDialog.themesHint")}
								</p>
							</div>
							<Checkbox
								id="site-create-themes"
								checked={themesEnabled}
								onCheckedChange={(checked) =>
									setThemesEnabled(checked === true)
								}
							/>
						</div>

						{/* Carrying an existing site over (stage 4): the wizard needs a site
					    to write into, so it opens on the row this dialog creates. */}
						<div className="flex items-center justify-between gap-3">
							<div className="min-w-0">
								<Label htmlFor="site-create-migrate" className="text-xs">
									{t("sites.wizard.entry")}
								</Label>
								<p className="text-xs text-muted-foreground mt-0.5">
									{t("sites.wizard.entryHint")}
								</p>
							</div>
							<Checkbox
								id="site-create-migrate"
								checked={migrate}
								onCheckedChange={(checked) => setMigrate(checked === true)}
							/>
						</div>

						<div className="space-y-1.5">
							<Label>{t("sites.createDialog.repositoryLabel")}</Label>
							<Select
								value={repositoryId}
								onValueChange={(v) =>
									setRepositoryId(v && v !== "none" ? v : "")
								}
							>
								<SelectTrigger className="w-full">
									<SelectValue
										placeholder={t("sites.createDialog.repositoryPlaceholder")}
									/>
								</SelectTrigger>
								<SelectContent>
									<SelectItem value="none">
										{t("sites.createDialog.repositoryNone")}
									</SelectItem>
									{(repositories ?? []).map((repo) => (
										<SelectItem key={repo.id} value={repo.id}>
											{repo.full_path}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
							<p className="text-xs text-muted-foreground">
								{t("sites.createDialog.repositoryHint")}
							</p>
						</div>

						{createErrorMessage && (
							<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
								{createErrorMessage}
							</p>
						)}
					</div>

					<div className="border-t border-border/50 bg-muted/20 px-6 py-4 flex items-center justify-end gap-2">
						<Button
							variant="ghost"
							size="sm"
							onClick={() => handleClose(false)}
							className="text-muted-foreground"
						>
							{t("sites.createDialog.cancel")}
						</Button>
						<Button
							size="sm"
							onClick={() => createMutation.mutate()}
							disabled={!canSubmit}
						>
							{createMutation.isPending ? (
								<>
									<Spinner aria-hidden="true" className="mr-1.5" />
									{t("sites.createDialog.creating")}
								</>
							) : (
								<>
									<Sparkles className="size-4 mr-1.5" />
									{t("sites.createDialog.create")}
								</>
							)}
						</Button>
					</div>
				</DialogContent>
			</Dialog>
			{importSite && (
				// The wizard is the first thing the new site gets: when it closes, the
				// studio opens on pages that are already there.
				<SiteImportWizard
					projectId={projectId}
					siteId={importSite.id}
					open
					onOpenChange={(next) => {
						if (next) return;
						const created = importSite;
						setImportSite(null);
						onCreated?.(created);
					}}
				/>
			)}
		</>
	);
}
