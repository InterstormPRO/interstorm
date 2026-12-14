import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	createKnowledgeBase,
	type KnowledgeBase,
	knowledgeBasesQueryOptions,
	updateKnowledgeBase,
} from "@/lib/knowledge-api";

/** Mirrors the domain's chunking bounds (domain/knowledge/entity.go). */
const MIN_CHUNK_SIZE = 100;
const MAX_CHUNK_SIZE = 4000;
const DEFAULT_CHUNK_SIZE = 800;
const DEFAULT_CHUNK_OVERLAP = 150;

interface KnowledgeBaseDialogProps {
	/** The base being edited; omit to create one. */
	base?: KnowledgeBase;
	/** Set on a project screen: creates and edits go through the project's
	 * own routes, so the new base belongs to that project. */
	projectId?: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}

/**
 * Creates a base or edits its name, description and chunking. Chunk settings
 * are here rather than on the documents table because they are a property of
 * the base: every document uploaded to it is chunked the same way.
 */
export function KnowledgeBaseDialog({
	base,
	projectId,
	open,
	onOpenChange,
}: KnowledgeBaseDialogProps) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const isEdit = !!base;

	const [name, setName] = useState("");
	const [description, setDescription] = useState("");
	const [chunkSize, setChunkSize] = useState(String(DEFAULT_CHUNK_SIZE));
	const [chunkOverlap, setChunkOverlap] = useState(
		String(DEFAULT_CHUNK_OVERLAP),
	);
	const [error, setError] = useState<string | null>(null);

	// Re-seed whenever the dialog opens (create) or opens on another base.
	useEffect(() => {
		if (!open) return;
		setName(base?.name ?? "");
		setDescription(base?.description ?? "");
		setChunkSize(String(base?.chunk_size ?? DEFAULT_CHUNK_SIZE));
		setChunkOverlap(String(base?.chunk_overlap ?? DEFAULT_CHUNK_OVERLAP));
		setError(null);
	}, [open, base]);

	const parsedSize = Number.parseInt(chunkSize, 10);
	const parsedOverlap = Number.parseInt(chunkOverlap, 10);
	const chunkingValid =
		Number.isInteger(parsedSize) &&
		parsedSize >= MIN_CHUNK_SIZE &&
		parsedSize <= MAX_CHUNK_SIZE &&
		Number.isInteger(parsedOverlap) &&
		parsedOverlap >= 0 &&
		parsedOverlap < parsedSize;
	const nameValid = name.trim().length > 0 && name.trim().length <= 200;

	const mutation = useMutation({
		meta: { success: "saved", subject: "knowledgeBase" },
		mutationFn: () => {
			const payload = {
				name: name.trim(),
				description: description.trim(),
				chunk_size: parsedSize,
				chunk_overlap: parsedOverlap,
			};
			return base
				? updateKnowledgeBase(base.id, payload, projectId)
				: createKnowledgeBase(payload, projectId);
		},
		onSuccess: () => {
			void queryClient.invalidateQueries(knowledgeBasesQueryOptions(projectId));
			onOpenChange(false);
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.KnowledgeNameTaken:
					setError(t("settings.knowledge.formDialog.nameTaken"));
					break;
				case ApiErrorCode.BadRequest:
					setError(t("settings.knowledge.formDialog.invalidChunking"));
					break;
				case ApiErrorCode.KnowledgeNotFound:
					setError(t("settings.knowledge.formDialog.notFound"));
					break;
				default:
					setError(t("settings.knowledge.formDialog.generic"));
			}
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle>
						{isEdit
							? t("settings.knowledge.formDialog.editTitle")
							: t("settings.knowledge.formDialog.createTitle")}
					</DialogTitle>
					<DialogDescription>
						{isEdit
							? t("settings.knowledge.formDialog.editDescription")
							: t("settings.knowledge.formDialog.createDescription")}
					</DialogDescription>
				</DialogHeader>

				<form
					className="flex flex-col gap-4 py-2"
					onSubmit={(e) => {
						e.preventDefault();
						if (nameValid && chunkingValid && !mutation.isPending) {
							mutation.mutate();
						} else if (!nameValid) {
							setError(t("settings.knowledge.formDialog.invalidName"));
						} else {
							setError(t("settings.knowledge.formDialog.invalidChunking"));
						}
					}}
				>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="kb-name">
							{t("settings.knowledge.formDialog.nameLabel")}
						</Label>
						<Input
							id="kb-name"
							value={name}
							maxLength={200}
							placeholder={t("settings.knowledge.formDialog.namePlaceholder")}
							onChange={(e) => setName(e.target.value)}
						/>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="kb-description">
							{t("settings.knowledge.formDialog.descriptionLabel")}
						</Label>
						<Textarea
							id="kb-description"
							value={description}
							maxLength={2000}
							rows={3}
							placeholder={t(
								"settings.knowledge.formDialog.descriptionPlaceholder",
							)}
							onChange={(e) => setDescription(e.target.value)}
						/>
					</div>

					<div className="grid grid-cols-2 gap-3">
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="kb-chunk-size">
								{t("settings.knowledge.formDialog.chunkSizeLabel")}
							</Label>
							<Input
								id="kb-chunk-size"
								type="number"
								inputMode="numeric"
								min={MIN_CHUNK_SIZE}
								max={MAX_CHUNK_SIZE}
								value={chunkSize}
								onChange={(e) => setChunkSize(e.target.value)}
							/>
							<p className="text-xs text-muted-foreground">
								{t("settings.knowledge.formDialog.chunkSizeHint", {
									min: MIN_CHUNK_SIZE,
									max: MAX_CHUNK_SIZE,
								})}
							</p>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="kb-chunk-overlap">
								{t("settings.knowledge.formDialog.chunkOverlapLabel")}
							</Label>
							<Input
								id="kb-chunk-overlap"
								type="number"
								inputMode="numeric"
								min={0}
								value={chunkOverlap}
								onChange={(e) => setChunkOverlap(e.target.value)}
							/>
							<p className="text-xs text-muted-foreground">
								{t("settings.knowledge.formDialog.chunkOverlapHint")}
							</p>
						</div>
					</div>

					{error ? <p className="text-sm text-destructive">{error}</p> : null}

					<DialogFooter>
						<DialogClose
							render={
								<Button variant="outline" disabled={mutation.isPending} />
							}
						>
							{t("settings.knowledge.formDialog.cancel")}
						</DialogClose>
						<Button
							type="submit"
							disabled={mutation.isPending || !nameValid || !chunkingValid}
						>
							{mutation.isPending
								? t("settings.knowledge.formDialog.saving")
								: isEdit
									? t("settings.knowledge.formDialog.save")
									: t("settings.knowledge.formDialog.create")}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}
