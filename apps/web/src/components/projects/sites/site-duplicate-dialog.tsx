import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CopyPlus } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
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
	duplicateSite,
	duplicateSlug,
	isReservedSiteSlug,
	isValidSiteSlug,
	SITE_NAME_MAX_LENGTH,
	SITE_SLUG_MAX_LENGTH,
	type Site,
	slugifySiteName,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// Duplicate Site dialog — the UI half of the shared duplication entry (the
// `duplicate_site` MCP tool posts the same route; growth-plan slice L,
// decision 12). Structured after site-create-dialog.tsx minus the starter
// picker: the copy keeps the source's starter, so the only decisions here are
// the new name, the new slug and which pre-created repository (if any) the
// copy should push its first commit to.
//
// The notice under the fields is the contract the service implements: the new
// site owns its environment, its domain slot and its lead intake — nothing
// here forks the original's public address or its form routing.
export function SiteDuplicateDialog({
	projectId,
	site,
	open,
	onOpenChange,
	onDuplicated,
}: {
	projectId: string;
	site: Site;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onDuplicated?: (copy: Site) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [name, setName] = useState("");
	const [slug, setSlug] = useState("");
	// Once the user types a slug by hand, the name no longer drives it.
	const [slugTouched, setSlugTouched] = useState(false);
	const [repositoryId, setRepositoryId] = useState<string>("");
	const { data: repositories } = useQuery(
		gitRepositoriesQueryOptions(projectId),
	);

	// The dialog stays mounted with the page, so the fields are reseeded on
	// every open: an abandoned edit must not leak into the next duplicate,
	// and the default name follows the source site's current name.
	useEffect(() => {
		if (!open) return;
		// The slug is seeded from the source's slug, never from the localized
		// name: the copy's address should look like the original's, and a
		// Cyrillic name would slugify to nothing anyway.
		setName(t("sites.duplicateDialog.defaultName", { name: site.name }));
		setSlug(duplicateSlug(site.slug));
		setSlugTouched(false);
		setRepositoryId("");
	}, [open, site.name, site.slug, t]);

	const reset = () => {
		setName("");
		setSlug("");
		setSlugTouched(false);
		setRepositoryId("");
	};

	const handleClose = (v: boolean) => {
		if (!v) reset();
		onOpenChange(v);
	};

	function handleNameChange(next: string) {
		setName(next);
		if (!slugTouched) setSlug(slugifySiteName(next));
	}

	// A slug is a DNS label and a host label of the instance at once: shape,
	// length and the reserved names are all checked before the dialog submits.
	const slugValid = isValidSiteSlug(slug) && !isReservedSiteSlug(slug);
	const slugHintKey = !slugValid
		? isReservedSiteSlug(slug)
			? "sites.duplicateDialog.slugReserved"
			: slug.length === 0 && name.trim().length > 0
				? "sites.duplicateDialog.slugNeeded"
				: "sites.duplicateDialog.slugInvalid"
		: "sites.duplicateDialog.slugHint";

	const duplicateMutation = useMutation({
		meta: { success: "created", subject: "site", silent: true },
		mutationFn: () =>
			duplicateSite(projectId, site.id, {
				name: name.trim(),
				slug,
				...(repositoryId ? { repository_id: repositoryId } : {}),
			}),
		onSuccess: (copy) => {
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "sites"],
			});
			handleClose(false);
			onDuplicated?.(copy);
		},
	});

	const canSubmit = !!name.trim() && slugValid && !duplicateMutation.isPending;

	// Same short-circuit posture as the create dialog: the service validates
	// the name and the slug too, but a collision or an unfinished source
	// deserves its own message instead of the generic fallback.
	const errorMessage = duplicateMutation.isError
		? (() => {
				switch (getApiErrorCode(duplicateMutation.error)) {
					case ApiErrorCode.SiteSlugTaken:
						return t("sites.duplicateDialog.slugTaken");
					case ApiErrorCode.SiteSlugInvalid:
						return t("sites.duplicateDialog.slugInvalid");
					case ApiErrorCode.SiteNameInvalid:
						return t("sites.duplicateDialog.nameInvalid");
					case ApiErrorCode.SiteNotReady:
						return t("sites.duplicateDialog.sourceNotReady");
					default:
						return t("sites.duplicateDialog.duplicateFailed");
				}
			})()
		: null;

	return (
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
							<CopyPlus className="size-5 text-primary" />
						</div>
						<div>
							<DialogTitle className="text-sm font-semibold">
								{t("sites.duplicateDialog.title")}
							</DialogTitle>
							<DialogDescription className="text-xs text-muted-foreground mt-0.5">
								{t("sites.duplicateDialog.description", {
									name: site.name,
								})}
							</DialogDescription>
						</div>
					</div>
				</div>

				<div className="px-6 py-5 space-y-4">
					<div className="space-y-1.5">
						<Label htmlFor="duplicate-site-name">
							{t("sites.duplicateDialog.nameLabel")}{" "}
							<span className="text-destructive">*</span>
						</Label>
						<Input
							id="duplicate-site-name"
							placeholder={t("sites.duplicateDialog.namePlaceholder")}
							value={name}
							onChange={(e) => handleNameChange(e.target.value)}
							maxLength={SITE_NAME_MAX_LENGTH}
							autoFocus
						/>
					</div>

					<div className="space-y-1.5">
						<Label htmlFor="duplicate-site-slug">
							{t("sites.duplicateDialog.slugLabel")}{" "}
							<span className="text-destructive">*</span>
						</Label>
						<Input
							id="duplicate-site-slug"
							placeholder={t("sites.duplicateDialog.slugPlaceholder")}
							value={slug}
							onChange={(e) => {
								setSlugTouched(true);
								setSlug(e.target.value);
							}}
							maxLength={SITE_SLUG_MAX_LENGTH}
							className="font-mono text-xs"
							aria-invalid={!slugValid}
						/>
						<p
							className={cn(
								"text-xs",
								slugValid ? "text-muted-foreground" : "text-destructive",
							)}
						>
							{t(slugHintKey)}
						</p>
					</div>

					<div className="space-y-1.5">
						<Label>{t("sites.duplicateDialog.repositoryLabel")}</Label>
						<Select
							value={repositoryId}
							onValueChange={(v) => setRepositoryId(v && v !== "none" ? v : "")}
						>
							<SelectTrigger className="w-full">
								<SelectValue
									placeholder={t("sites.duplicateDialog.repositoryPlaceholder")}
								/>
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="none">
									{t("sites.duplicateDialog.repositoryNone")}
								</SelectItem>
								{(repositories ?? []).map((repo) => (
									<SelectItem key={repo.id} value={repo.id}>
										{repo.full_path}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
						<p className="text-xs text-muted-foreground">
							{t("sites.duplicateDialog.repositoryHint")}
						</p>
					</div>

					{/* What the copy does not inherit — the part of decision 12
					    the user has to know before they hit the button. */}
					<p className="rounded-md border border-border/60 bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
						{t("sites.duplicateDialog.notice")}
					</p>

					{errorMessage && (
						<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
							{errorMessage}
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
						{t("sites.duplicateDialog.cancel")}
					</Button>
					<Button
						size="sm"
						onClick={() => duplicateMutation.mutate()}
						disabled={!canSubmit}
					>
						{duplicateMutation.isPending ? (
							<>
								<Spinner aria-hidden="true" className="mr-1.5" />
								{t("sites.duplicateDialog.duplicating")}
							</>
						) : (
							<>
								<CopyPlus className="size-4 mr-1.5" />
								{t("sites.duplicateDialog.duplicate")}
							</>
						)}
					</Button>
				</div>
			</DialogContent>
		</Dialog>
	);
}
