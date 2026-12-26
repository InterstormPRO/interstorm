import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Sparkles } from "lucide-react";
import { createContext, type ReactNode, useContext, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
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
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { generateSiteImage, type SiteImage, sitesKey } from "@/lib/site-api";

// Picture generation (growth-plan slice K, decision 14): one dialog shared by
// the image library and the content editor's image fields. It posts the
// site's generate route — the service draws through the instance's
// admin-managed provider and writes the bytes into the site's public/images
// library on the same staging path an upload uses, so the result is an
// ordinary library image the content can reference.

// The site the editor's fields belong to: the schema renderer is recursive
// and passes no per-site props down, so the image affordance reads them here.
export const SiteRefContext = createContext<{
	projectId: string;
	siteId: string;
} | null>(null);

/** Where the content editor tells its fields which site they edit. */
export function SiteImageScope({
	projectId,
	siteId,
	children,
}: {
	projectId: string;
	siteId: string;
	children: ReactNode;
}) {
	return (
		<SiteRefContext.Provider value={{ projectId, siteId }}>
			{children}
		</SiteRefContext.Provider>
	);
}

/** The current site, or null outside the content editor. */
export function useSiteRef() {
	return useContext(SiteRefContext);
}

// isImageField picks the string fields the picture button belongs on: a
// schema that says so (Astro's image() dumps carry the format), a field whose
// value is already a picture path, or a name the starters use for one.
const IMAGE_KEY_PATTERN =
	/(^|_)(image|img|photo|picture|avatar|banner|cover|hero|logo|thumbnail|thumb|background)(_|$)/i;
const IMAGE_VALUE_PATTERN = /\.(png|jpe?g|webp|gif|avif|svg)$/i;

export function isImageField(
	key: string,
	node: { format?: string; type?: string },
	value: unknown,
): boolean {
	if (node.type !== "string") return false;
	if (node.format === "image") return true;
	if (typeof value === "string" && IMAGE_VALUE_PATTERN.test(value.trim()))
		return true;
	return IMAGE_KEY_PATTERN.test(key);
}

export function SiteImageGenerateDialog({
	projectId,
	siteId,
	page = "",
	open,
	onOpenChange,
	onGenerated,
}: {
	projectId: string;
	siteId: string;
	/** The page's folder the picture is filed into ('' = the library's root). */
	page?: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onGenerated?: (image: SiteImage) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [prompt, setPrompt] = useState("");
	const [name, setName] = useState("");
	const [size, setSize] = useState("");

	const close = () => {
		setPrompt("");
		setName("");
		setSize("");
		onOpenChange(false);
	};

	const generateMutation = useMutation({
		// The failure is rendered inline below the form — no global toast on
		// top of it (see query-client.ts's silent opt-out).
		meta: { silent: true },
		mutationFn: () =>
			generateSiteImage(projectId, siteId, {
				prompt: prompt.trim(),
				...(name.trim() ? { name: name.trim() } : {}),
				...(size.trim() ? { size: size.trim() } : {}),
				...(page ? { page } : {}),
			}),
		onSuccess: (image) => {
			// The library is a live listing of the environment's files — refresh
			// it so the new picture shows up wherever the panel is open.
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "images"],
			});
			onGenerated?.(image);
			close();
		},
	});

	// The three failures have three different fixes, so each gets its own
	// sentence rather than one generic "generation failed".
	const errorMessage = generateMutation.error
		? (() => {
				switch (getApiErrorCode(generateMutation.error)) {
					case ApiErrorCode.ImageGenNotConfigured:
						return t("sites.detail.images.generate.notConfigured");
					case ApiErrorCode.SiteImageInvalid:
						return t("sites.detail.images.generate.nameInvalid");
					default:
						return t("sites.detail.images.generate.failed");
				}
			})()
		: null;

	return (
		<Dialog
			open={open}
			onOpenChange={(v) => (v ? onOpenChange(true) : close())}
		>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle className="text-sm font-semibold">
						{t("sites.detail.images.generate.title")}
					</DialogTitle>
					<DialogDescription className="text-xs">
						{t("sites.detail.images.generate.description")}
					</DialogDescription>
				</DialogHeader>

				<div className="space-y-3">
					<div className="space-y-1.5">
						<Label htmlFor="gen-image-prompt">
							{t("sites.detail.images.generate.promptLabel")}
						</Label>
						<Textarea
							id="gen-image-prompt"
							rows={3}
							value={prompt}
							onChange={(e) => setPrompt(e.target.value)}
							placeholder={t("sites.detail.images.generate.promptPlaceholder")}
						/>
					</div>
					<div className="grid grid-cols-2 gap-3">
						<div className="space-y-1.5">
							<Label htmlFor="gen-image-name">
								{t("sites.detail.images.generate.nameLabel")}
							</Label>
							<Input
								id="gen-image-name"
								className="h-8 text-xs font-mono"
								value={name}
								onChange={(e) => setName(e.target.value)}
								placeholder="hero.png"
							/>
						</div>
						<div className="space-y-1.5">
							<Label htmlFor="gen-image-size">
								{t("sites.detail.images.generate.sizeLabel")}
							</Label>
							<Input
								id="gen-image-size"
								className="h-8 text-xs font-mono"
								value={size}
								onChange={(e) => setSize(e.target.value)}
								placeholder="1024x1024"
							/>
						</div>
					</div>
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.images.generate.hint")}
					</p>

					{errorMessage && (
						<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
							{errorMessage}
						</p>
					)}
				</div>

				<DialogFooter>
					<Button
						variant="ghost"
						size="sm"
						onClick={close}
						className="text-muted-foreground"
					>
						{t("sites.detail.images.generate.cancel")}
					</Button>
					<Button
						size="sm"
						onClick={() => generateMutation.mutate()}
						disabled={!prompt.trim() || generateMutation.isPending}
					>
						{generateMutation.isPending ? (
							<>
								<Spinner aria-hidden="true" className="mr-1.5" />
								{t("sites.detail.images.generate.generating")}
							</>
						) : (
							<>
								<Sparkles className="size-4 mr-1.5" />
								{t("sites.detail.images.generate.submit")}
							</>
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
