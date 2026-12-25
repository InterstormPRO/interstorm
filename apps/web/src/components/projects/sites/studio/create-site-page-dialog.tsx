import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";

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
import { notifyError } from "@/lib/notify";
import {
	createSitePage,
	isValidSitePageRoute,
	SITE_PAGE_DESCRIPTION_MAX_LENGTH,
	SITE_PAGE_TEMPLATES,
	SITE_PAGE_TITLE_MAX_LENGTH,
	type SitePage,
	type SitePageInput,
	type SitePageTemplate,
	sitesKey,
	slugifySiteName,
} from "@/lib/site-api";

// The one page-creation form, shared by the studio's page strip and the
// developer view's page panel (sites studio plan, stage 1: the strip is the
// entry a user actually meets, the panel keeps the list). The route is seeded
// from the title and keeps following it until the user types into the field —
// the same posture the create-site dialog uses for its slug.
export function CreateSitePageDialog({
	projectId,
	siteId,
	open,
	onOpenChange,
	onCreated,
}: {
	projectId: string;
	siteId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	/** Reports the new page so the caller can switch the preview to its route. */
	onCreated?: (page: SitePage) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [title, setTitle] = useState("");
	const [route, setRoute] = useState("");
	const [routeTouched, setRouteTouched] = useState(false);
	const [description, setDescription] = useState("");
	const [template, setTemplate] = useState<SitePageTemplate>("page");
	const [addToMenu, setAddToMenu] = useState(false);

	const handleTitleChange = (next: string) => {
		setTitle(next);
		if (!routeTouched) setRoute(slugifySiteName(next));
	};

	const reset = () => {
		setTitle("");
		setRoute("");
		setRouteTouched(false);
		setDescription("");
		setTemplate("page");
		setAddToMenu(false);
	};

	const mutation = useMutation({
		meta: { success: "created", subject: "site" },
		mutationFn: (input: SitePageInput) =>
			createSitePage(projectId, siteId, input),
		onSuccess: (page) => {
			reset();
			onOpenChange(false);
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "pages"] as const,
			});
			onCreated?.(page);
		},
		onError: (error) => notifyError(error),
	});

	const routeValid = isValidSitePageRoute(route);
	const titleValid =
		title.trim().length > 0 && title.length <= SITE_PAGE_TITLE_MAX_LENGTH;
	const descriptionValid =
		description.length <= SITE_PAGE_DESCRIPTION_MAX_LENGTH;
	const canSubmit =
		routeValid && titleValid && descriptionValid && !mutation.isPending;

	const submit = () => {
		if (!canSubmit) return;
		mutation.mutate({
			route,
			title: title.trim(),
			description: description.trim() || undefined,
			template,
			add_to_menu: addToMenu,
		});
	};

	return (
		<Dialog
			open={open}
			onOpenChange={(next) => {
				if (!next) reset();
				onOpenChange(next);
			}}
		>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle>{t("sites.detail.pages.createTitle")}</DialogTitle>
					<DialogDescription>
						{t("sites.detail.pages.createDescription")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4">
					<div className="space-y-2">
						<Label htmlFor="pages-create-title">
							{t("sites.detail.pages.titleField")}
						</Label>
						<Input
							id="pages-create-title"
							value={title}
							maxLength={SITE_PAGE_TITLE_MAX_LENGTH}
							onChange={(event) => handleTitleChange(event.target.value)}
						/>
					</div>
					<div className="space-y-2">
						<Label htmlFor="pages-create-route">
							{t("sites.detail.pages.route")}
						</Label>
						<Input
							id="pages-create-route"
							value={route}
							className={!route && title ? "border-destructive" : undefined}
							onChange={(event) => {
								setRouteTouched(true);
								setRoute(event.target.value);
							}}
						/>
						<p
							className={
								routeTouched && !routeValid
									? "text-xs text-destructive"
									: "text-xs text-muted-foreground"
							}
						>
							{t("sites.detail.pages.routeHint")}
						</p>
					</div>
					<div className="space-y-2">
						<Label htmlFor="pages-create-description">
							{t("sites.detail.pages.descriptionField")}
						</Label>
						<Input
							id="pages-create-description"
							value={description}
							maxLength={SITE_PAGE_DESCRIPTION_MAX_LENGTH}
							onChange={(event) => setDescription(event.target.value)}
						/>
					</div>
					<div className="space-y-2">
						<Label>{t("sites.detail.pages.template")}</Label>
						<Select
							value={template}
							onValueChange={(value) => setTemplate(value as SitePageTemplate)}
						>
							<SelectTrigger className="w-full">
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								{SITE_PAGE_TEMPLATES.map((value) => (
									<SelectItem key={value} value={value}>
										{t(`sites.detail.pages.templates.${value}`)}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
					<label className="flex items-center gap-2 text-sm">
						<Checkbox
							checked={addToMenu}
							onCheckedChange={(checked) => setAddToMenu(checked === true)}
						/>
						{t("sites.detail.pages.addToMenu")}
					</label>
				</div>
				<DialogFooter>
					<Button size="sm" disabled={!canSubmit} onClick={submit}>
						{mutation.isPending
							? t("sites.detail.pages.creating")
							: t("sites.detail.pages.create")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
