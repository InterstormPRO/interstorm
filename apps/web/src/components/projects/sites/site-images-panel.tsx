import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ImagePlus, Sparkles, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { SiteImageGenerateDialog } from "@/components/projects/sites/site-image-generate-dialog";
import {
	imageKey,
	imageMime,
	SiteImageThumb,
} from "@/components/projects/sites/site-image-picker";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { notifyError } from "@/lib/notify";
import {
	deleteSiteImage,
	filterSiteImagesByPage,
	getSiteImageContent,
	imagePageForSitePage,
	type SiteImageCrop,
	type SiteImageFocalPoint,
	siteImagesQueryOptions,
	sitePagesQueryOptions,
	sitesKey,
	updateSiteImageMetadata,
	uploadSiteImage,
} from "@/lib/site-api";

// The image library section of a site (growth-plan slice J, the astroadmin
// cherry-pick, plus slice C's per-page folders): the library's files with their
// .metadata.json details — alt text, focal point and crop as percentages
// (astroadmin stores them the same way; applying crop/focal at render is the
// site's job). One page's own pictures live in public/images/pages/<slug>/, so
// the panel opens on a folder: the selector names it, and uploads, generation,
// details and deletes all work inside it. "All pages" shows the whole library
// and files a new upload in public/images itself, where the starter's files
// already are. Uploads travel base64-encoded through the API (the service
// chunks them into the site's environment) and auto-commit when a repository is
// linked. Thumbnails ride the content endpoint — the browser has no route to the
// environment's filesystem.
export function SiteImagesPanel({
	projectId,
	siteId,
	canWrite,
}: {
	projectId: string;
	siteId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const fileInputRef = useRef<HTMLInputElement | null>(null);

	// The whole library is one listing (the server caches the entire walk), so
	// switching folders filters here instead of fetching again.
	const imagesQuery = useQuery(siteImagesQueryOptions(projectId, siteId));
	const allImages = imagesQuery.data ?? [];
	// '' is "All pages": every folder, with a write landing in the root.
	const [page, setPage] = useState("");
	const images = filterSiteImagesByPage(allImages, page);

	// The selector lists the site's routes, spelled the way their picture
	// folders are named, plus every folder the library already carries — an
	// imported page is browsable before the pages walk has ever been opened.
	const pagesQuery = useQuery(sitePagesQueryOptions(projectId, siteId));
	const pageOptions = (() => {
		const bySlug = new Map<string, string>();
		for (const item of pagesQuery.data ?? []) {
			const slug = imagePageForSitePage(item);
			if (slug !== "" && !bySlug.has(slug)) {
				bySlug.set(slug, item.route || slug);
			}
		}
		for (const image of allImages) {
			const slug = image.page ?? "";
			if (slug !== "" && !bySlug.has(slug)) bySlug.set(slug, slug);
		}
		return [...bySlug.entries()].sort((a, b) => a[0].localeCompare(b[0]));
	})();

	const [selected, setSelected] = useState<string | null>(null);
	const selectedImage =
		allImages.find((img) => imageKey(img) === selected) ?? null;
	const selectedPage = selectedImage?.page ?? "";

	// The details editor's drafts — initialized from the selected image's
	// stored details and saved back as a whole (an empty draft clears one).
	const [altDraft, setAltDraft] = useState("");
	const [focalDraft, setFocalDraft] = useState<SiteImageFocalPoint | null>(
		null,
	);
	const [cropDraft, setCropDraft] = useState<SiteImageCrop | null>(null);
	const [confirmDelete, setConfirmDelete] = useState(false);
	// "Generate" (growth-plan slice K): the shared dialog draws a picture
	// through the instance's image provider and files it in this library.
	const [genOpen, setGenOpen] = useState(false);

	useEffect(() => {
		setAltDraft(selectedImage?.alt ?? "");
		setFocalDraft(selectedImage?.focalPoint ?? null);
		setCropDraft(selectedImage?.crop ?? null);
		setConfirmDelete(false);
	}, [selectedImage]);

	const invalidateImages = () => {
		void qc.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "images"],
		});
	};

	// The focal-pick stage shows the selected image — the same cached
	// content the grid thumbnail renders.
	const selectedContent = useQuery({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"image-content",
			selectedPage,
			selected ?? "",
		] as const,
		queryFn: () =>
			getSiteImageContent(
				projectId,
				siteId,
				selectedImage?.name ?? "",
				selectedPage,
			),
		enabled: selected !== null,
	});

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
			await uploadSiteImage(projectId, siteId, file.name, base64, page);
		},
		onSuccess: () => {
			invalidateImages();
			if (fileInputRef.current) fileInputRef.current.value = "";
		},
		onError: (error) => notifyError(error),
	});

	const saveMutation = useMutation({
		mutationFn: async () => {
			if (!selectedImage) return;
			const crop = cropDraft;
			if (
				crop &&
				(crop.width <= 0 ||
					crop.height <= 0 ||
					crop.x < 0 ||
					crop.y < 0 ||
					crop.x + crop.width > 100 ||
					crop.y + crop.height > 100)
			) {
				throw new Error(t("sites.detail.images.cropInvalid"));
			}
			await updateSiteImageMetadata(
				projectId,
				siteId,
				selectedImage.name,
				{
					alt: altDraft.trim().length > 0 ? altDraft.trim() : null,
					focalPoint: focalDraft,
					crop: cropDraft,
				},
				selectedPage,
			);
		},
		onSuccess: () => invalidateImages(),
		onError: (error) => notifyError(error),
	});

	const deleteMutation = useMutation({
		mutationFn: async () => {
			if (!selectedImage) return;
			await deleteSiteImage(
				projectId,
				siteId,
				selectedImage.name,
				selectedPage,
			);
		},
		onSuccess: () => {
			setSelected(null);
			invalidateImages();
		},
		onError: (error) => notifyError(error),
	});

	// Focal-point picking: a click on the thumbnail's stage records the
	// percentage inside the image (astroadmin's focal-point semantics).
	const onPickFocal = (event: React.MouseEvent<HTMLButtonElement>) => {
		// Keyboard-activated clicks carry no coordinates — nothing to pick.
		if (event.detail === 0) return;
		const rect = event.currentTarget.getBoundingClientRect();
		const x = Math.min(
			100,
			Math.max(0, Math.round(((event.clientX - rect.left) / rect.width) * 100)),
		);
		const y = Math.min(
			100,
			Math.max(0, Math.round(((event.clientY - rect.top) / rect.height) * 100)),
		);
		setFocalDraft({ x, y });
	};

	const onCropChange = (key: keyof SiteImageCrop, value: string) => {
		const parsed = Number(value);
		setCropDraft((prev) => {
			const base = prev ?? { x: 0, y: 0, width: 100, height: 100 };
			return { ...base, [key]: Number.isFinite(parsed) ? parsed : 0 };
		});
	};

	return (
		<div className="space-y-3">
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.images.description")}
			</p>

			<div className="flex items-center gap-2">
				<Label htmlFor="site-image-page" className="shrink-0 text-xs">
					{t("sites.detail.images.pageLabel")}
				</Label>
				<NativeSelect
					id="site-image-page"
					size="sm"
					className="min-w-40"
					value={page}
					onChange={(event) => {
						setPage(event.target.value);
						setSelected(null);
					}}
				>
					<NativeSelectOption value="">
						{t("sites.detail.images.pageAll")}
					</NativeSelectOption>
					{pageOptions.map(([slug, route]) => (
						<NativeSelectOption key={slug} value={slug}>
							{route}
						</NativeSelectOption>
					))}
				</NativeSelect>
				{page !== "" && (
					<span className="truncate text-xs text-muted-foreground">
						public/images/pages/{page}/
					</span>
				)}
			</div>

			{canWrite && (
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
						<ImagePlus className="mr-1 h-4 w-4" />
						{uploadMutation.isPending
							? t("sites.detail.images.uploading")
							: t("sites.detail.images.upload")}
					</Button>
					<Button size="sm" variant="outline" onClick={() => setGenOpen(true)}>
						<Sparkles className="mr-1 h-4 w-4" />
						{t("sites.detail.images.generateAction")}
					</Button>
				</div>
			)}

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
					{page === ""
						? t("sites.detail.images.empty")
						: t("sites.detail.images.emptyPage", { page })}
				</p>
			)}

			{images.length > 0 && (
				<div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
					{images.map((image) => (
						<button
							key={imageKey(image)}
							type="button"
							className="space-y-1 text-left"
							onClick={() =>
								setSelected(
									selected === imageKey(image) ? null : imageKey(image),
								)
							}
						>
							<SiteImageThumb
								projectId={projectId}
								siteId={siteId}
								image={image}
								showFocal
							/>
							<span className="block truncate text-xs">{image.name}</span>
							{/* In the whole-library view the folder is what tells two
							    same-named files apart. */}
							{page === "" && (image.page ?? "") !== "" && (
								<span className="block truncate text-[10px] text-muted-foreground">
									{image.page}
								</span>
							)}
						</button>
					))}
				</div>
			)}

			{selectedImage && canWrite && (
				<div className="space-y-3 rounded-md border p-3">
					<div className="flex items-center justify-between">
						<span className="text-sm font-medium">
							{selectedImage.name}
							{(selectedImage.page ?? "") !== "" && (
								<span className="ml-1.5 text-xs font-normal text-muted-foreground">
									public/images/pages/{selectedImage.page}/
								</span>
							)}
						</span>
						<Button size="sm" variant="ghost" onClick={() => setSelected(null)}>
							✕
						</Button>
					</div>

					<div className="space-y-1">
						<Label htmlFor="site-image-alt">
							{t("sites.detail.images.alt")}
						</Label>
						<Input
							id="site-image-alt"
							value={altDraft}
							placeholder={t("sites.detail.images.altPlaceholder")}
							onChange={(event) => setAltDraft(event.target.value)}
						/>
					</div>

					<div className="space-y-1">
						<Label>{t("sites.detail.images.focalPoint")}</Label>
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.images.focalHint")}
						</p>
						<button
							type="button"
							aria-label={t("sites.detail.images.focalPoint")}
							className="relative aspect-video w-full max-w-xs cursor-crosshair overflow-hidden rounded-md border bg-muted/30"
							onClick={onPickFocal}
						>
							{selectedImage && selectedContent.data && (
								<img
									src={`data:${imageMime(selectedImage.name)};base64,${selectedContent.data}`}
									alt={selectedImage.alt ?? selectedImage.name}
									className="h-full w-full object-contain opacity-90"
									draggable={false}
								/>
							)}
							{focalDraft && (
								<span
									className="absolute h-3 w-3 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-white bg-red-500 shadow"
									style={{
										left: `${focalDraft.x}%`,
										top: `${focalDraft.y}%`,
									}}
								/>
							)}
						</button>
						{focalDraft && (
							<Button
								size="sm"
								variant="ghost"
								onClick={() => setFocalDraft(null)}
							>
								{t("sites.detail.images.clear")}
							</Button>
						)}
					</div>

					<div className="space-y-1">
						<Label>{t("sites.detail.images.crop")}</Label>
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.images.cropHint")}
						</p>
						<div className="grid grid-cols-4 gap-2">
							{(
								[
									{ key: "x", label: t("sites.detail.images.cropX") },
									{ key: "y", label: t("sites.detail.images.cropY") },
									{ key: "width", label: t("sites.detail.images.cropWidth") },
									{ key: "height", label: t("sites.detail.images.cropHeight") },
								] as const
							).map(({ key, label }) => (
								<div key={key} className="space-y-1">
									<span className="text-xs text-muted-foreground">{label}</span>
									<Input
										type="number"
										value={cropDraft?.[key] ?? 0}
										onChange={(event) => onCropChange(key, event.target.value)}
									/>
								</div>
							))}
						</div>
						{cropDraft && (
							<Button
								size="sm"
								variant="ghost"
								onClick={() => setCropDraft(null)}
							>
								{t("sites.detail.images.clear")}
							</Button>
						)}
					</div>

					<div className="flex items-center gap-2">
						<Button
							size="sm"
							disabled={saveMutation.isPending}
							onClick={() => saveMutation.mutate()}
						>
							{saveMutation.isPending
								? t("sites.detail.images.saving")
								: t("sites.detail.images.save")}
						</Button>
						{confirmDelete ? (
							<>
								<Button
									size="sm"
									variant="destructive"
									disabled={deleteMutation.isPending}
									onClick={() => deleteMutation.mutate()}
								>
									{t("sites.detail.images.deleteConfirm")}
								</Button>
								<Button
									size="sm"
									variant="ghost"
									onClick={() => setConfirmDelete(false)}
								>
									{t("sites.detail.images.cancel")}
								</Button>
							</>
						) : (
							<Button
								size="sm"
								variant="ghost"
								onClick={() => setConfirmDelete(true)}
							>
								<Trash2 className="mr-1 h-4 w-4" />
								{t("sites.detail.images.delete")}
							</Button>
						)}
					</div>
				</div>
			)}

			{/* Selecting the fresh image drops straight into its details form,
			    where a generated picture usually wants an alt text. */}
			<SiteImageGenerateDialog
				projectId={projectId}
				siteId={siteId}
				page={page}
				open={genOpen}
				onOpenChange={setGenOpen}
				onGenerated={(image) => setSelected(imageKey(image))}
			/>
		</div>
	);
}
