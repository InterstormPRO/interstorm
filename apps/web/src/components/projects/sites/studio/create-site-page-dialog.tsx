import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FileText, Upload, X } from "lucide-react";
import { useRef, useState } from "react";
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
import { Textarea } from "@/components/ui/textarea";
import { notifyError } from "@/lib/notify";
import {
	createSitePage,
	isValidSitePageRoute,
	SITE_PAGE_DESCRIPTION_MAX_LENGTH,
	SITE_PAGE_SOURCE_EXTENSIONS,
	SITE_PAGE_SOURCE_MAX_BYTES,
	SITE_PAGE_TEMPLATES,
	SITE_PAGE_TITLE_MAX_LENGTH,
	type SitePage,
	type SitePageInput,
	type SitePageTemplate,
	sitePageSourceExtension,
	sitesKey,
	slugifySiteName,
	validateSitePageSource,
} from "@/lib/site-api";

type SourceProblem = "unsupported" | "tooLarge" | "empty" | "readFailed";

// Reads a picked file as text: Blob.text() when the runtime has it, and a
// FileReader for the older jsdom the tests run under.
function readFileText(file: File): Promise<string> {
	if (typeof file.text === "function") return file.text();
	return new Promise((resolve, reject) => {
		const reader = new FileReader();
		reader.onload = () => resolve(String(reader.result ?? ""));
		reader.onerror = () => reject(reader.error ?? new Error("read failed"));
		reader.readAsText(file);
	});
}

// The one page-creation form, shared by the studio's page strip and the
// developer view's page panel (sites studio plan, stage 1: the strip is the
// entry a user actually meets, the panel keeps the list). The route is seeded
// from the title and keeps following it until the user types into the field —
// the same posture the create-site dialog uses for its slug.
//
// Loading an existing source file flips the form from a kit template page to a
// custom one: the markup goes straight to src/pages/<route>.<ext>, so the
// template picker and the description step aside.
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
	// The loaded source file: its markup, name and extension keep the form on
	// the custom-page path until the user removes it.
	const [source, setSource] = useState("");
	const [sourceName, setSourceName] = useState("");
	const [sourceExt, setSourceExt] = useState("");
	const [sourceProblem, setSourceProblem] = useState<SourceProblem | null>(
		null,
	);
	const sourceInputRef = useRef<HTMLInputElement | null>(null);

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
		setSource("");
		setSourceName("");
		setSourceExt("");
		setSourceProblem(null);
	};

	const pickSource = async (file: File) => {
		const ext = sitePageSourceExtension(file.name);
		if (!ext) {
			setSourceProblem("unsupported");
			return;
		}
		if (file.size > SITE_PAGE_SOURCE_MAX_BYTES) {
			setSourceProblem("tooLarge");
			return;
		}
		let text = "";
		try {
			text = await readFileText(file);
		} catch {
			setSourceProblem("readFailed");
			return;
		}
		const problem = validateSitePageSource("", text);
		if (problem) {
			setSourceProblem(problem === "tooLarge" ? "tooLarge" : "empty");
			return;
		}
		setSource(text);
		setSourceName(file.name);
		setSourceExt(ext.replace(/^\./, ""));
		setSourceProblem(null);
	};

	const clearSource = () => {
		setSource("");
		setSourceName("");
		setSourceExt("");
		setSourceProblem(null);
		if (sourceInputRef.current) sourceInputRef.current.value = "";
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
	const hasSource = source !== "";
	const canSubmit =
		routeValid && titleValid && descriptionValid && !mutation.isPending;

	const submit = () => {
		if (!canSubmit) return;
		mutation.mutate({
			route,
			title: title.trim(),
			description: description.trim() || undefined,
			...(hasSource ? { source, source_ext: sourceExt } : { template }),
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

					{/* An existing source file turns the page into custom markup,
					    so the kit template has nothing to say for it. */}
					{!hasSource && (
						<div className="space-y-2">
							<Label>{t("sites.detail.pages.template")}</Label>
							<Select
								value={template}
								onValueChange={(value) =>
									setTemplate(value as SitePageTemplate)
								}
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
					)}

					<div className="space-y-2">
						<Label htmlFor="pages-create-source">
							{t("sites.detail.pages.sourceLabel")}
						</Label>
						<input
							ref={sourceInputRef}
							id="pages-create-source"
							type="file"
							accept={SITE_PAGE_SOURCE_EXTENSIONS.join(",")}
							className="hidden"
							onChange={(event) => {
								const input = event.target;
								const file = input.files?.[0];
								// Clear the picker so the same file can be chosen again
								// after a refusal.
								input.value = "";
								if (file) void pickSource(file);
							}}
						/>
						{hasSource ? (
							<div className="space-y-2">
								<div className="flex items-center gap-2 rounded-lg border border-border/60 bg-muted/30 px-2.5 py-2">
									<FileText className="size-3.5 shrink-0 text-muted-foreground" />
									<span className="text-xs font-mono truncate min-w-0 flex-1">
										{sourceName}
									</span>
									<Button
										variant="ghost"
										size="icon"
										className="size-6 shrink-0 text-muted-foreground hover:text-foreground"
										title={t("sites.detail.pages.sourceRemove")}
										onClick={clearSource}
									>
										<X className="size-3.5" />
									</Button>
								</div>
								<Textarea
									aria-label={t("sites.detail.pages.sourcePreviewLabel")}
									value={source}
									readOnly
									spellCheck={false}
									className="max-h-32 min-h-20 resize-none font-mono text-xs field-sizing-fixed"
								/>
							</div>
						) : (
							<div className="flex items-center gap-2">
								<Button
									size="sm"
									variant="outline"
									className="text-xs"
									onClick={() => sourceInputRef.current?.click()}
								>
									<Upload className="size-3.5 mr-1.5" />
									{t("sites.detail.pages.sourceChoose")}
								</Button>
								<p className="text-xs text-muted-foreground">
									{t("sites.detail.pages.sourceHint")}
								</p>
							</div>
						)}
						{sourceProblem && (
							<p className="text-xs text-destructive">
								{t(`sites.detail.pages.sourceProblems.${sourceProblem}`)}
							</p>
						)}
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
