import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ImagePlus, LayoutGrid } from "lucide-react";
import {
	createContext,
	type ReactNode,
	useContext,
	useRef,
	useState,
} from "react";
import { useTranslation } from "react-i18next";

import { SiteImageGenerateDialog } from "@/components/projects/sites/site-image-generate-dialog";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Spinner } from "@/components/ui/spinner";
import { notifyError } from "@/lib/notify";
import {
	filterSiteImagesByPage,
	getSiteImageContent,
	type SiteImage,
	siteImagesQueryOptions,
	sitesKey,
	uploadSiteImage,
} from "@/lib/site-api";

// The picture picker (slice C of the sites plan): a dialog over the site's
// image library that a content field can pick from. One page's own pictures
// live in public/images/pages/<slug>/, so the dialog opens on the folder of
// the record being edited, offers the whole library as a fallback, uploads
// straight into that folder and hands the chosen file's url back to the field.
// The library thumbnail lives here too — the panel and the picker read the same
// bytes through the same endpoint, and a name is only unique inside its folder.

const IMAGE_MIME: Record<string, string> = {
	jpg: "image/jpeg",
	jpeg: "image/jpeg",
	png: "image/png",
	gif: "image/gif",
	webp: "image/webp",
	svg: "image/svg+xml",
	avif: "image/avif",
};

export function imageMime(name: string): string {
	const ext = name.slice(name.lastIndexOf(".") + 1).toLowerCase();
	return IMAGE_MIME[ext] ?? "application/octet-stream";
}

// imageLibraryRef reads a stored url back into the library file behind it.
// Only this site's own library resolves — a remote url has no bytes to fetch
// through the environment, so it returns null and the caller draws nothing.
export function imageLibraryRef(
	url: unknown,
): { name: string; page: string } | null {
	if (typeof url !== "string") return null;
	const path = url.trim();
	if (!path.startsWith("/images/")) return null;
	const parts = path.slice("/images/".length).split("/").filter(Boolean);
	if (parts.length === 0) return null;
	const name = parts[parts.length - 1];
	if (parts[0] === "pages" && parts.length >= 3) {
		return { name, page: parts[1] };
	}
	if (parts.length === 1) return { name, page: "" };
	// A folder of the library's own (public/images/og/) is not addressable.
	return null;
}

// imageKey names one library file across the two tiers, so a selection never
// confuses hero.png in the root with hero.png inside a page's folder.
export function imageKey(image: SiteImage): string {
	return `${image.page ?? ""}/${image.name}`;
}

// ── The page the edited record belongs to ────────────────────────────────────

// The schema renderer is recursive and passes no per-record props down, so the
// editor publishes the picture folder of the record it has open the same way it
// publishes the site (SiteImageScope). Empty means "no page": reads and writes
// go to the library's root.
const SiteImagePageContext = createContext<string>("");

export function SiteImagePageScope({
	page,
	children,
}: {
	page: string;
	children: ReactNode;
}) {
	return (
		<SiteImagePageContext.Provider value={page}>
			{children}
		</SiteImagePageContext.Provider>
	);
}

/** The folder the record's pictures live in ('' for the library's root). */
export function useSiteImagePage() {
	return useContext(SiteImagePageContext);
}

// ── Thumbnail ────────────────────────────────────────────────────────────────

// The library's thumbnail for one image: the content endpoint hands the raw
// bytes as base64 (the browser has no route to the environment's filesystem),
// the caller renders them as a data URL. `showFocal` marks the stored focal
// point over the picture, which is what the library panel wants.
export function SiteImageThumb({
	projectId,
	siteId,
	image,
	showFocal = false,
	className = "aspect-square w-full",
}: {
	projectId: string;
	siteId: string;
	image: SiteImage;
	showFocal?: boolean;
	className?: string;
}) {
	const { t } = useTranslation("projects");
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
	});
	const src = contentQuery.data
		? `data:${imageMime(image.name)};base64,${contentQuery.data}`
		: null;
	return (
		<div
			className={`relative overflow-hidden rounded-md border bg-muted/30 ${className}`}
		>
			{src ? (
				<img
					src={src}
					alt={image.alt ?? image.name}
					className="h-full w-full object-cover"
					draggable={false}
				/>
			) : (
				<div className="flex h-full items-center justify-center text-xs text-muted-foreground">
					{contentQuery.isError ? t("sites.detail.images.loadFailed") : "…"}
				</div>
			)}
			{showFocal && image.focalPoint && (
				<span
					className="absolute h-3 w-3 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-white bg-red-500 shadow"
					style={{
						left: `${image.focalPoint.x}%`,
						top: `${image.focalPoint.y}%`,
					}}
				/>
			)}
		</div>
	);
}

// ── The picker dialog ────────────────────────────────────────────────────────

export function SiteImagePickerDialog({
	projectId,
	siteId,
	page,
	open,
	onOpenChange,
	onPicked,
}: {
	projectId: string;
	siteId: string;
	/** The record's folder; '' when the record has no page of its own. */
	page: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onPicked: (image: SiteImage) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const fileInputRef = useRef<HTMLInputElement | null>(null);
	// Browsing "all" is a view, not a destination: an upload still lands in the
	// record's own folder, which is why the picker takes `page` rather than
	// editing it.
	const [showAll, setShowAll] = useState(false);
	const [genOpen, setGenOpen] = useState(false);

	const imagesQuery = useQuery(siteImagesQueryOptions(projectId, siteId));
	const images = filterSiteImagesByPage(
		imagesQuery.data ?? [],
		showAll ? "" : page,
	);

	const close = () => onOpenChange(false);
	const pick = (image: SiteImage) => {
		onPicked(image);
		close();
	};

	const invalidateImages = () => {
		void qc.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "images"],
		});
	};

	const uploadMutation = useMutation({
		mutationFn: async (file: File) => {
			const base64 = await new Promise<string>((resolve, reject) => {
				const reader = new FileReader();
				reader.onerror = () => reject(reader.error);
				reader.onload = () => {
					const result = reader.result as string;
					resolve(result.slice(result.indexOf(",") + 1));
				};
				reader.readAsDataURL(file);
			});
			return uploadSiteImage(projectId, siteId, file.name, base64, page);
		},
		onSuccess: (image) => {
			invalidateImages();
			if (fileInputRef.current) fileInputRef.current.value = "";
			pick(image);
		},
		onError: (error) => notifyError(error),
	});

	return (
		<Dialog
			open={open}
			onOpenChange={(v) => (v ? onOpenChange(true) : close())}
		>
			<DialogContent className="sm:max-w-2xl">
				<DialogHeader>
					<DialogTitle className="text-sm font-semibold">
						{t("sites.detail.picker.title")}
					</DialogTitle>
					<DialogDescription className="text-xs">
						{showAll || page === ""
							? t("sites.detail.picker.descriptionAll")
							: t("sites.detail.picker.description", { page })}
					</DialogDescription>
				</DialogHeader>

				<div className="flex items-center gap-2">
					<input
						ref={fileInputRef}
						type="file"
						accept="image/jpeg,image/png,image/gif,image/webp,image/svg+xml,image/avif"
						className="hidden"
						onChange={(event) => {
							const file = event.target.files?.[0];
							if (file) uploadMutation.mutate(file);
						}}
					/>
					<Button
						size="sm"
						variant="outline"
						disabled={uploadMutation.isPending}
						onClick={() => fileInputRef.current?.click()}
					>
						{uploadMutation.isPending ? (
							<Spinner aria-hidden="true" className="mr-1.5" />
						) : (
							<ImagePlus className="mr-1.5 size-3.5" />
						)}
						{t("sites.detail.picker.upload")}
					</Button>
					<Button size="sm" variant="outline" onClick={() => setGenOpen(true)}>
						{t("sites.detail.images.generateAction")}
					</Button>
					{page !== "" && (
						<Button
							size="sm"
							variant="ghost"
							className="ml-auto text-xs text-muted-foreground"
							onClick={() => setShowAll((prev) => !prev)}
						>
							<LayoutGrid className="mr-1.5 size-3.5" />
							{showAll
								? t("sites.detail.picker.showPage", { page })
								: t("sites.detail.picker.showAll")}
						</Button>
					)}
				</div>

				<div className="max-h-[60vh] overflow-y-auto">
					{imagesQuery.isLoading && (
						<p className="text-sm text-muted-foreground">…</p>
					)}
					{imagesQuery.isError && (
						<p className="text-sm text-destructive">
							{t("sites.detail.images.loadFailed")}
						</p>
					)}
					{!imagesQuery.isLoading && images.length === 0 && (
						<p className="text-sm text-muted-foreground">
							{t("sites.detail.picker.empty")}
						</p>
					)}
					{images.length > 0 && (
						<div className="grid grid-cols-3 gap-2 sm:grid-cols-4">
							{images.map((image) => (
								<button
									key={imageKey(image)}
									type="button"
									className="space-y-1 text-left"
									onClick={() => pick(image)}
								>
									<SiteImageThumb
										projectId={projectId}
										siteId={siteId}
										image={image}
									/>
									<span className="block truncate text-xs">{image.name}</span>
								</button>
							))}
						</div>
					)}
				</div>

				<DialogFooter>
					<Button variant="ghost" size="sm" onClick={close}>
						{t("sites.detail.picker.cancel")}
					</Button>
				</DialogFooter>

				<SiteImageGenerateDialog
					projectId={projectId}
					siteId={siteId}
					page={page}
					open={genOpen}
					onOpenChange={setGenOpen}
					onGenerated={(image) => pick(image)}
				/>
			</DialogContent>
		</Dialog>
	);
}
