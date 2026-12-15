import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ImagePlus, Sparkles, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { SiteImageGenerateDialog } from "@/components/projects/sites/site-image-generate-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { notifyError } from "@/lib/notify";
import {
	deleteSiteImage,
	getSiteImageContent,
	type SiteImage,
	type SiteImageCrop,
	type SiteImageFocalPoint,
	siteImagesQueryOptions,
	sitesKey,
	updateSiteImageMetadata,
	uploadSiteImage,
} from "@/lib/site-api";

// The image library section of a site (growth-plan slice J, the astroadmin
// cherry-pick): the site's public/images files with their .metadata.json
// details — alt text, focal point and crop as percentages (astroadmin
// stores them the same way; applying crop/focal at render is the site's
// job). Uploads travel base64-encoded through the API (the service chunks
// them into the site's environment) and auto-commit when a repository is
// linked. Thumbnails ride the content endpoint — the browser has no route
// to the environment's filesystem.
const IMAGE_MIME: Record<string, string> = {
	jpg: "image/jpeg",
	jpeg: "image/jpeg",
	png: "image/png",
	gif: "image/gif",
	webp: "image/webp",
	svg: "image/svg+xml",
	avif: "image/avif",
};

function imageMime(name: string): string {
	const ext = name.slice(name.lastIndexOf(".") + 1).toLowerCase();
	return IMAGE_MIME[ext] ?? "application/octet-stream";
}

// The library's thumbnail for one image — the content endpoint hands the
// raw bytes as base64, the panel renders them as a data URL.
function ImageThumb({
	projectId,
	siteId,
	image,
}: {
	projectId: string;
	siteId: string;
	image: SiteImage;
}) {
	const { t } = useTranslation("projects");
	const contentQuery = useQuery({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"image-content",
			image.name,
		] as const,
		queryFn: () => getSiteImageContent(projectId, siteId, image.name),
	});
	const src = contentQuery.data
		? `data:${imageMime(image.name)};base64,${contentQuery.data}`
		: null;
	return (
		<div className="relative aspect-square w-full overflow-hidden rounded-md border bg-muted/30">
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
			{image.focalPoint && (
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

	const imagesQuery = useQuery(siteImagesQueryOptions(projectId, siteId));
	const images = imagesQuery.data ?? [];

	const [selected, setSelected] = useState<string | null>(null);
	const selectedImage = images.find((img) => img.name === selected) ?? null;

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
			selected ?? "",
		] as const,
		queryFn: () => getSiteImageContent(projectId, siteId, selected ?? ""),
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
			await uploadSiteImage(projectId, siteId, file.name, base64);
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
			await updateSiteImageMetadata(projectId, siteId, selectedImage.name, {
				alt: altDraft.trim().length > 0 ? altDraft.trim() : null,
				focalPoint: focalDraft,
				crop: cropDraft,
			});
		},
		onSuccess: () => invalidateImages(),
		onError: (error) => notifyError(error),
	});

	const deleteMutation = useMutation({
		mutationFn: async () => {
			if (!selectedImage) return;
			await deleteSiteImage(projectId, siteId, selectedImage.name);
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
					{t("sites.detail.images.empty")}
				</p>
			)}

			{images.length > 0 && (
				<div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
					{images.map((image) => (
						<button
							key={image.name}
							type="button"
							className="space-y-1 text-left"
							onClick={() =>
								setSelected(selected === image.name ? null : image.name)
							}
						>
							<ImageThumb projectId={projectId} siteId={siteId} image={image} />
							<span className="block truncate text-xs">{image.name}</span>
						</button>
					))}
				</div>
			)}

			{selectedImage && canWrite && (
				<div className="space-y-3 rounded-md border p-3">
					<div className="flex items-center justify-between">
						<span className="text-sm font-medium">{selectedImage.name}</span>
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
				open={genOpen}
				onOpenChange={setGenOpen}
				onGenerated={(image) => setSelected(image.name)}
			/>
		</div>
	);
}
