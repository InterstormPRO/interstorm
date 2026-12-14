import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
	ArrowDown,
	ArrowUp,
	FileText,
	Lock,
	Pencil,
	Plus,
	Star,
	Trash2,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	Empty,
	EmptyContent,
	EmptyDescription,
	EmptyHeader,
	EmptyMedia,
	EmptyTitle,
} from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import {
	ApiErrorCode,
	getApiErrorCode,
	isForbiddenError,
} from "@/lib/api-error";
import {
	createProtocolTemplate,
	deleteProtocolTemplate,
	type MeetingProtocolTemplate,
	type MeetingProtocolTemplateInput,
	type ProtocolTemplateSection,
	protocolTemplatesQueryOptions,
	setDefaultProtocolTemplate,
	updateProtocolTemplate,
	useProtocolTemplates,
} from "@/lib/meeting-api";

/** The server caps sections at 12; mirror it so the add button stops there. */
const MAX_SECTIONS = 12;

/**
 * A section while the form is open. The key is local to the editor: it keeps
 * React state with the row when the sections are reordered.
 */
type SectionDraft = ProtocolTemplateSection & { key: string };

function toDrafts(sections?: ProtocolTemplateSection[]): SectionDraft[] {
	return (sections ?? []).map((section) => ({
		...section,
		key: crypto.randomUUID(),
	}));
}

/**
 * Protocol templates of a project. A protocol is written by the configured
 * chat provider from the meeting transcript, following one of these
 * templates: an instruction plus the ordered sections the answer must
 * contain. The built-in base template lives in the API's code, so it is listed
 * read-only and can't be edited or deleted.
 */
export function ProtocolTemplatesSettings({
	projectId,
	canWrite,
}: {
	projectId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { data, isPending, isError, error } = useProtocolTemplates(projectId);
	const [createOpen, setCreateOpen] = useState(false);
	const [editTemplate, setEditTemplate] =
		useState<MeetingProtocolTemplate | null>(null);
	const [deleteTemplate, setDeleteTemplate] =
		useState<MeetingProtocolTemplate | null>(null);

	// The templates are part of the project's configuration, so a role without
	// projects.write sees a "no permission" state rather than failing buttons.
	const noPermission = isError && isForbiddenError(error);
	const templates = data?.items ?? [];
	const builtIn = templates.find((template) => template.built_in);
	const ownTemplates = templates.filter((template) => !template.built_in);

	const setDefaultMutation = useMutation({
		meta: { success: "updated", subject: "defaultProtocolTemplate" },
		mutationFn: (templateId: string) =>
			setDefaultProtocolTemplate(projectId, templateId),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: protocolTemplatesQueryOptions(projectId).queryKey,
			});
		},
	});

	return (
		<div className="space-y-4">
			<div className="flex items-start justify-between gap-4">
				<div>
					<h3 className="font-[Syne] text-base font-semibold">
						{t("settings.protocolTemplates.title")}
					</h3>
					<p className="mt-0.5 max-w-2xl text-xs text-muted-foreground">
						{t("settings.protocolTemplates.description")}
					</p>
				</div>
				{canWrite ? (
					<Button
						size="sm"
						variant="outline"
						className="shrink-0 gap-1.5 border-border/60"
						onClick={() => setCreateOpen(true)}
					>
						<Plus className="size-3.5" />
						{t("settings.protocolTemplates.newTemplate")}
					</Button>
				) : null}
			</div>

			{noPermission ? (
				<NoPermissionState
					icon={Lock}
					title={t("settings.protocolTemplates.noPermission.title")}
					description={t("settings.protocolTemplates.noPermission.description")}
				/>
			) : isPending ? (
				<div className="rounded-xl border overflow-hidden">
					{["p1", "p2"].map((key) => (
						<div
							key={key}
							className="flex items-center gap-4 border-b px-5 py-4 last:border-0"
						>
							<Skeleton className="h-4 w-40" />
							<Skeleton className="h-4 w-56" />
							<Skeleton className="ml-auto size-7 rounded-md" />
						</div>
					))}
				</div>
			) : (
				<>
					{builtIn ? (
						<div className="rounded-xl border border-border/60 bg-muted/20 p-4">
							<div className="flex items-start gap-3">
								<div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-muted">
									<FileText className="size-4 text-muted-foreground" />
								</div>
								<div className="min-w-0">
									<div className="flex items-center gap-2">
										<span className="text-sm font-medium">
											{t("settings.protocolTemplates.builtInName")}
										</span>
										<span className="rounded-full bg-muted px-2 py-0.5 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
											{t("settings.protocolTemplates.builtIn")}
										</span>
									</div>
									<p className="mt-1 text-xs text-muted-foreground">
										{t("settings.protocolTemplates.builtInDescription")}
									</p>
								</div>
							</div>
						</div>
					) : null}

					{!ownTemplates.length ? (
						<Empty className="border border-dashed bg-muted/20 py-12">
							<EmptyHeader>
								<EmptyMedia variant="icon">
									<FileText className="size-6" />
								</EmptyMedia>
								<EmptyTitle>
									{t("settings.protocolTemplates.empty.title")}
								</EmptyTitle>
								<EmptyDescription>
									{t("settings.protocolTemplates.empty.description")}
								</EmptyDescription>
							</EmptyHeader>
							<EmptyContent>
								{canWrite ? (
									<Button
										size="sm"
										variant="outline"
										onClick={() => setCreateOpen(true)}
									>
										<Plus className="size-4" />
										{t("settings.protocolTemplates.empty.createTemplate")}
									</Button>
								) : null}
							</EmptyContent>
						</Empty>
					) : (
						<div className="overflow-x-auto rounded-xl border">
							<Table>
								<TableHeader>
									<TableRow className="bg-muted/40 hover:bg-muted/40">
										<TableHead className="px-5 text-xs font-semibold uppercase tracking-wide">
											{t("settings.protocolTemplates.table.name")}
										</TableHead>
										<TableHead className="px-5 text-xs font-semibold uppercase tracking-wide">
											{t("settings.protocolTemplates.table.description")}
										</TableHead>
										<TableHead className="px-5 text-xs font-semibold uppercase tracking-wide">
											{t("settings.protocolTemplates.table.sections")}
										</TableHead>
										<TableHead className="w-32 px-5 text-xs font-semibold uppercase tracking-wide" />
									</TableRow>
								</TableHeader>
								<TableBody>
									{ownTemplates.map((template) => (
										<TableRow key={template.id} className="group">
											<TableCell className="px-5">
												<div className="flex items-center gap-2">
													<span className="text-sm font-medium">
														{template.name}
													</span>
													{template.is_default ? (
														<span className="inline-flex items-center gap-1 rounded-full bg-warning/10 px-2 py-0.5 text-xs font-medium text-warning">
															<Star className="size-3 fill-current" />
															{t("settings.protocolTemplates.default")}
														</span>
													) : null}
												</div>
											</TableCell>
											<TableCell className="px-5 max-w-xs truncate text-sm text-muted-foreground">
												{template.description || (
													<span className="italic opacity-50">—</span>
												)}
											</TableCell>
											<TableCell className="px-5 text-sm text-muted-foreground">
												{t("settings.protocolTemplates.sectionCount", {
													count: template.sections.length,
												})}
											</TableCell>
											<TableCell className="px-5">
												{canWrite ? (
													<div className="flex items-center justify-end gap-0.5 opacity-100 transition-opacity sm:opacity-0 sm:group-hover:opacity-100">
														{!template.is_default ? (
															<Button
																variant="ghost"
																size="icon-sm"
																disabled={setDefaultMutation.isPending}
																title={t(
																	"settings.protocolTemplates.setAsDefault",
																)}
																aria-label={t(
																	"settings.protocolTemplates.setAsDefault",
																)}
																onClick={() =>
																	setDefaultMutation.mutate(template.id)
																}
															>
																<Star className="size-3.5" />
															</Button>
														) : null}
														<Button
															variant="ghost"
															size="icon-sm"
															title={t(
																"settings.protocolTemplates.editTemplate",
															)}
															aria-label={t(
																"settings.protocolTemplates.editTemplate",
															)}
															onClick={() => setEditTemplate(template)}
														>
															<Pencil className="size-3.5" />
														</Button>
														<Button
															variant="ghost"
															size="icon-sm"
															className="text-destructive hover:bg-destructive/10 hover:text-destructive"
															title={t(
																"settings.protocolTemplates.deleteTemplate",
															)}
															aria-label={t(
																"settings.protocolTemplates.deleteTemplate",
															)}
															onClick={() => setDeleteTemplate(template)}
														>
															<Trash2 className="size-3.5" />
														</Button>
													</div>
												) : null}
											</TableCell>
										</TableRow>
									))}
								</TableBody>
							</Table>
						</div>
					)}
				</>
			)}

			<ProtocolTemplateDialog
				projectId={projectId}
				open={createOpen}
				onOpenChange={setCreateOpen}
			/>
			{editTemplate ? (
				<ProtocolTemplateDialog
					projectId={projectId}
					template={editTemplate}
					open={!!editTemplate}
					onOpenChange={(open) => {
						if (!open) setEditTemplate(null);
					}}
				/>
			) : null}
			{deleteTemplate ? (
				<DeleteProtocolTemplateDialog
					projectId={projectId}
					template={deleteTemplate}
					open={!!deleteTemplate}
					onOpenChange={(open) => {
						if (!open) setDeleteTemplate(null);
					}}
				/>
			) : null}
		</div>
	);
}

/** The editor. Sections are ordered the way the model must emit them. */
function ProtocolTemplateDialog({
	projectId,
	template,
	open,
	onOpenChange,
}: {
	projectId: string;
	template?: MeetingProtocolTemplate;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const isEdit = !!template;

	const [name, setName] = useState(template?.name ?? "");
	const [description, setDescription] = useState(template?.description ?? "");
	const [instruction, setInstruction] = useState(template?.instruction ?? "");
	const [sections, setSections] = useState<SectionDraft[]>(() =>
		toDrafts(template?.sections),
	);
	const [isDefault, setIsDefault] = useState(template?.is_default ?? false);
	const [nameError, setNameError] = useState<string | null>(null);
	const [error, setError] = useState<string | null>(null);

	const reset = () => {
		setName(template?.name ?? "");
		setDescription(template?.description ?? "");
		setInstruction(template?.instruction ?? "");
		setSections(toDrafts(template?.sections));
		setIsDefault(template?.is_default ?? false);
		setNameError(null);
		setError(null);
	};

	const mutation = useMutation({
		meta: { success: "saved", subject: "protocolTemplate" },
		mutationFn: () => {
			const payload: MeetingProtocolTemplateInput = {
				name: name.trim(),
				description: description.trim(),
				instruction: instruction.trim(),
				// Blank rows are dropped: an empty heading would ask the model for
				// a section nobody named.
				sections: sections
					.map((section) => ({
						title: section.title.trim(),
						hint: section.hint.trim(),
					}))
					.filter((section) => section.title.length > 0),
				is_default: isDefault,
			};
			if (isEdit && template) {
				return updateProtocolTemplate(projectId, template.id, payload);
			}
			return createProtocolTemplate(projectId, payload);
		},
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: protocolTemplatesQueryOptions(projectId).queryKey,
			});
			onOpenChange(false);
			reset();
		},
		onError: (err: unknown) => {
			const code = getApiErrorCode(err);
			if (code === ApiErrorCode.MeetingProtocolTemplateNameTaken) {
				setNameError(t("settings.protocolTemplates.form.errors.nameTaken"));
				return;
			}
			if (
				code === ApiErrorCode.MeetingInvalid ||
				code === ApiErrorCode.BadRequest
			) {
				setError(t("settings.protocolTemplates.form.errors.invalid"));
				return;
			}
			setError(t("settings.protocolTemplates.form.errors.saveFailed"));
		},
	});

	function updateSection(
		index: number,
		patch: Partial<ProtocolTemplateSection>,
	) {
		setSections((current) =>
			current.map((section, position) =>
				position === index ? { ...section, ...patch } : section,
			),
		);
	}

	function moveSection(index: number, offset: number) {
		setSections((current) => {
			const next = [...current];
			const target = index + offset;
			if (target < 0 || target >= next.length) return current;
			const [moved] = next.splice(index, 1);
			next.splice(target, 0, moved);
			return next;
		});
	}

	const canSubmit =
		name.trim().length > 0 &&
		instruction.trim().length > 0 &&
		!mutation.isPending;

	return (
		<Dialog
			open={open}
			onOpenChange={(next) => {
				onOpenChange(next);
				if (!next) reset();
			}}
		>
			<DialogContent className="sm:max-w-2xl">
				<DialogHeader>
					<DialogTitle>
						{isEdit
							? t("settings.protocolTemplates.form.editTitle")
							: t("settings.protocolTemplates.form.createTitle")}
					</DialogTitle>
					<DialogDescription>
						{t("settings.protocolTemplates.form.description")}
					</DialogDescription>
				</DialogHeader>

				<div className="max-h-[60vh] space-y-4 overflow-y-auto py-1 pr-1">
					<div className="space-y-1.5">
						<Label htmlFor="protocol-template-name">
							{t("settings.protocolTemplates.form.nameLabel")}
						</Label>
						<Input
							id="protocol-template-name"
							value={name}
							autoFocus
							placeholder={t("settings.protocolTemplates.form.namePlaceholder")}
							className={
								nameError
									? "border-destructive focus-visible:ring-destructive/30"
									: ""
							}
							onChange={(event) => {
								setName(event.target.value);
								setNameError(null);
							}}
						/>
						{nameError ? (
							<p className="text-xs text-destructive">{nameError}</p>
						) : null}
					</div>

					<div className="space-y-1.5">
						<Label htmlFor="protocol-template-description">
							{t("settings.protocolTemplates.form.descriptionLabel")}{" "}
							<span className="font-normal text-muted-foreground">
								{t("settings.protocolTemplates.form.optional")}
							</span>
						</Label>
						<Input
							id="protocol-template-description"
							value={description}
							placeholder={t(
								"settings.protocolTemplates.form.descriptionPlaceholder",
							)}
							onChange={(event) => setDescription(event.target.value)}
						/>
					</div>

					<div className="space-y-1.5">
						<Label htmlFor="protocol-template-instruction">
							{t("settings.protocolTemplates.form.instructionLabel")}
						</Label>
						<Textarea
							id="protocol-template-instruction"
							value={instruction}
							rows={4}
							placeholder={t(
								"settings.protocolTemplates.form.instructionPlaceholder",
							)}
							onChange={(event) => setInstruction(event.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.protocolTemplates.form.instructionHint")}
						</p>
					</div>

					<div className="space-y-2">
						<div className="flex items-center justify-between">
							<Label>
								{t("settings.protocolTemplates.form.sectionsLabel")}
							</Label>
							<Button
								type="button"
								size="sm"
								variant="ghost"
								disabled={sections.length >= MAX_SECTIONS}
								onClick={() =>
									setSections((current) => [
										...current,
										{ key: crypto.randomUUID(), title: "", hint: "" },
									])
								}
							>
								<Plus className="size-3.5" />
								{t("settings.protocolTemplates.form.addSection")}
							</Button>
						</div>
						<p className="text-xs text-muted-foreground">
							{t("settings.protocolTemplates.form.sectionsHint")}
						</p>
						<div className="space-y-2">
							{sections.map((section, index) => (
								<div
									key={section.key}
									className="flex items-start gap-2 rounded-lg border border-border/60 bg-muted/20 p-2"
								>
									<div className="flex flex-col gap-1">
										<Button
											type="button"
											size="icon-sm"
											variant="ghost"
											disabled={index === 0}
											title={t("settings.protocolTemplates.form.moveUp")}
											aria-label={t("settings.protocolTemplates.form.moveUp")}
											onClick={() => moveSection(index, -1)}
										>
											<ArrowUp className="size-3.5" />
										</Button>
										<Button
											type="button"
											size="icon-sm"
											variant="ghost"
											disabled={index === sections.length - 1}
											title={t("settings.protocolTemplates.form.moveDown")}
											aria-label={t("settings.protocolTemplates.form.moveDown")}
											onClick={() => moveSection(index, 1)}
										>
											<ArrowDown className="size-3.5" />
										</Button>
									</div>
									<div className="flex-1 space-y-1.5">
										<Input
											value={section.title}
											placeholder={t(
												"settings.protocolTemplates.form.sectionTitlePlaceholder",
											)}
											onChange={(event) =>
												updateSection(index, { title: event.target.value })
											}
										/>
										<Input
											value={section.hint}
											placeholder={t(
												"settings.protocolTemplates.form.sectionHintPlaceholder",
											)}
											onChange={(event) =>
												updateSection(index, { hint: event.target.value })
											}
										/>
									</div>
									<Button
										type="button"
										size="icon-sm"
										variant="ghost"
										className="text-destructive hover:bg-destructive/10 hover:text-destructive"
										title={t("settings.protocolTemplates.form.removeSection")}
										aria-label={t(
											"settings.protocolTemplates.form.removeSection",
										)}
										onClick={() =>
											setSections((current) =>
												current.filter((_, position) => position !== index),
											)
										}
									>
										<Trash2 className="size-3.5" />
									</Button>
								</div>
							))}
						</div>
					</div>

					<label
						htmlFor="protocol-template-default"
						className="flex items-start gap-2 rounded-lg border border-border/60 p-3"
					>
						<Checkbox
							id="protocol-template-default"
							checked={isDefault}
							onCheckedChange={(checked) => setIsDefault(checked === true)}
						/>
						<span className="space-y-0.5">
							<span className="block text-sm font-medium">
								{t("settings.protocolTemplates.form.defaultLabel")}
							</span>
							<span className="block text-xs text-muted-foreground">
								{t("settings.protocolTemplates.form.defaultHint")}
							</span>
						</span>
					</label>
				</div>

				{error ? (
					<p className="rounded-lg bg-destructive/10 px-3 py-2 text-xs text-destructive">
						{error}
					</p>
				) : null}

				<DialogFooter>
					<DialogClose
						render={
							<Button
								variant="outline"
								size="sm"
								disabled={mutation.isPending}
							/>
						}
					>
						{t("settings.protocolTemplates.form.cancel")}
					</DialogClose>
					<Button
						size="sm"
						disabled={!canSubmit}
						onClick={() => mutation.mutate()}
					>
						{mutation.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : null}
						{isEdit
							? t("settings.protocolTemplates.form.save")
							: t("settings.protocolTemplates.form.create")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

function DeleteProtocolTemplateDialog({
	projectId,
	template,
	open,
	onOpenChange,
}: {
	projectId: string;
	template: MeetingProtocolTemplate;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [error, setError] = useState<string | null>(null);

	const mutation = useMutation({
		meta: { success: "deleted", subject: "protocolTemplate" },
		mutationFn: () => deleteProtocolTemplate(projectId, template.id),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: protocolTemplatesQueryOptions(projectId).queryKey,
			});
			onOpenChange(false);
		},
		onError: (err: unknown) => {
			if (
				getApiErrorCode(err) === ApiErrorCode.MeetingProtocolTemplateNotFound
			) {
				onOpenChange(false);
				return;
			}
			setError(t("settings.protocolTemplates.deleteDialog.deleteFailed"));
		},
	});

	return (
		<Dialog
			open={open}
			onOpenChange={(next) => {
				onOpenChange(next);
				if (!next) setError(null);
			}}
		>
			<DialogContent className="sm:max-w-sm">
				<DialogHeader>
					<div className="mb-2 flex size-10 items-center justify-center rounded-full bg-destructive/10">
						<Trash2 className="size-5 text-destructive" />
					</div>
					<DialogTitle>
						{t("settings.protocolTemplates.deleteDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("settings.protocolTemplates.deleteDialog.confirmPrefix")}{" "}
						<span className="font-semibold text-foreground">
							&ldquo;{template.name}&rdquo;
						</span>
						{t("settings.protocolTemplates.deleteDialog.confirmSuffix")}
					</DialogDescription>
				</DialogHeader>

				{template.is_default ? (
					<p className="rounded-lg bg-muted px-3 py-2 text-xs text-muted-foreground">
						{t("settings.protocolTemplates.deleteDialog.defaultHint")}
					</p>
				) : null}

				{error ? (
					<p className="rounded-lg bg-destructive/10 px-3 py-2 text-xs text-destructive">
						{error}
					</p>
				) : null}

				<DialogFooter>
					<DialogClose
						render={
							<Button
								variant="outline"
								size="sm"
								disabled={mutation.isPending}
							/>
						}
					>
						{t("settings.protocolTemplates.deleteDialog.cancel")}
					</DialogClose>
					<Button
						variant="destructive"
						size="sm"
						disabled={mutation.isPending}
						onClick={() => mutation.mutate()}
					>
						{mutation.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : (
							<Trash2 className="size-3.5" />
						)}
						{t("settings.protocolTemplates.deleteDialog.delete")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
