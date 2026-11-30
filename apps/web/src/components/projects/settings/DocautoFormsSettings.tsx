import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
	FileSpreadsheet,
	FileText,
	Pencil,
	Plus,
	ScanLine,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { DocautoFormEditor } from "@/components/projects/docauto/DocautoFormEditor";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import {
	Empty,
	EmptyContent,
	EmptyDescription,
	EmptyHeader,
	EmptyMedia,
	EmptyTitle,
} from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "@/components/ui/table";
import { isForbiddenError } from "@/lib/api-error";
import { type DocautoForm, docautoFormsQueryOptions } from "@/lib/docauto-api";

function formatIcon(format: DocautoForm["output_format"]) {
	if (format === "xlsx") return FileSpreadsheet;
	if (format === "json") return FileText;
	return FileText;
}

/**
 * The forms the "Разобрать скан в форму" block writes into. A form is a
 * template plus the fields the scanner must find in the scan: the field list,
 * each field's mask/pattern, and the rules a filled document has to satisfy.
 * Only a published version is what a block runs.
 */
export function DocautoFormsSettings({
	projectId,
	canWrite,
}: {
	projectId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const { data, isPending, isError, error } = useQuery(
		docautoFormsQueryOptions(projectId),
	);
	const [editorOpen, setEditorOpen] = useState(false);
	const [editForm, setEditForm] = useState<DocautoForm | null>(null);

	const noPermission = isError && isForbiddenError(error);
	const forms = data ?? [];

	const openCreate = () => {
		setEditForm(null);
		setEditorOpen(true);
	};

	const openEdit = (form: DocautoForm) => {
		setEditForm(form);
		setEditorOpen(true);
	};

	return (
		<div className="space-y-4">
			<div className="flex items-start justify-between gap-4">
				<div>
					<h3 className="font-[Syne] text-base font-semibold">
						{t("settings.docauto.title")}
					</h3>
					<p className="mt-0.5 max-w-2xl text-xs text-muted-foreground">
						{t("settings.docauto.description")}
					</p>
				</div>
				{canWrite ? (
					<Button
						size="sm"
						variant="outline"
						className="shrink-0 gap-1.5 border-border/60"
						onClick={openCreate}
					>
						<Plus className="size-3.5" />
						{t("settings.docauto.newForm")}
					</Button>
				) : null}
			</div>

			{noPermission ? (
				<NoPermissionState
					icon={FileText}
					title={t("settings.docauto.noPermission.title")}
					description={t("settings.docauto.noPermission.description")}
				/>
			) : isPending ? (
				<div className="overflow-hidden rounded-xl border">
					{["f1", "f2", "f3"].map((key) => (
						<div
							key={key}
							className="flex items-center gap-4 border-b px-5 py-4 last:border-0"
						>
							<Skeleton className="size-4 rounded" />
							<Skeleton className="h-4 w-40" />
							<Skeleton className="ml-2 h-4 w-24" />
							<Skeleton className="ml-auto size-7 rounded-md" />
						</div>
					))}
				</div>
			) : forms.length === 0 ? (
				<Empty className="border border-dashed bg-muted/20 py-16">
					<EmptyHeader>
						<EmptyMedia variant="icon">
							<FileText className="size-6" />
						</EmptyMedia>
						<EmptyTitle>{t("settings.docauto.empty.title")}</EmptyTitle>
						<EmptyDescription>
							{t("settings.docauto.empty.description")}
						</EmptyDescription>
					</EmptyHeader>
					<EmptyContent>
						{canWrite ? (
							<Button size="sm" variant="outline" onClick={openCreate}>
								<Plus className="size-4" />
								{t("settings.docauto.empty.createForm")}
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
									{t("settings.docauto.table.name")}
								</TableHead>
								<TableHead className="px-5 text-xs font-semibold uppercase tracking-wide">
									{t("settings.docauto.table.format")}
								</TableHead>
								<TableHead className="px-5 text-xs font-semibold uppercase tracking-wide">
									{t("settings.docauto.table.fields")}
								</TableHead>
								<TableHead className="px-5 text-xs font-semibold uppercase tracking-wide">
									{t("settings.docauto.table.status")}
								</TableHead>
								<TableHead className="w-16 px-5" />
							</TableRow>
						</TableHeader>
						<TableBody>
							{forms.map((form) => {
								const Icon = formatIcon(form.output_format);
								return (
									<TableRow key={form.id} className="group">
										<TableCell className="px-5">
											<div className="flex flex-col">
												<span className="text-sm font-medium">{form.name}</span>
												{form.description ? (
													<span className="max-w-md truncate text-xs text-muted-foreground">
														{form.description}
													</span>
												) : null}
											</div>
										</TableCell>
										<TableCell className="px-5">
											<span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
												<Icon className="size-3.5" />
												{form.output_format.toUpperCase()}
											</span>
										</TableCell>
										<TableCell className="px-5 text-sm text-muted-foreground">
											{t("settings.docauto.table.fieldCount", {
												count: form.fields.length,
											})}
										</TableCell>
										<TableCell className="px-5">
											<Badge
												variant={
													form.status === "published" ? "secondary" : "outline"
												}
											>
												{t(`settings.docauto.status.${form.status}`)}
											</Badge>
										</TableCell>
										<TableCell className="px-5">
											<div className="flex items-center justify-end gap-0.5">
												<Link
													to="/projects/$projectId/settings/forms/$formId"
													params={{ projectId, formId: form.id }}
													title={t("settings.docauto.studio.open")}
													aria-label={t("settings.docauto.studio.open")}
													className={buttonVariants({
														variant: "ghost",
														size: "icon-sm",
													})}
												>
													<ScanLine className="size-3.5" />
												</Link>
												{canWrite ? (
													<Button
														variant="ghost"
														size="icon-sm"
														title={t("settings.docauto.editForm")}
														aria-label={t("settings.docauto.editForm")}
														onClick={() => openEdit(form)}
													>
														<Pencil className="size-3.5" />
													</Button>
												) : null}
											</div>
										</TableCell>
									</TableRow>
								);
							})}
						</TableBody>
					</Table>
				</div>
			)}

			{editorOpen ? (
				<DocautoFormEditor
					// Re-mount per form so the editor's state starts from that form.
					key={editForm?.id ?? "new"}
					projectId={projectId}
					form={editForm}
					open={editorOpen}
					onOpenChange={(next) => {
						setEditorOpen(next);
						if (!next) setEditForm(null);
					}}
				/>
			) : null}
		</div>
	);
}
