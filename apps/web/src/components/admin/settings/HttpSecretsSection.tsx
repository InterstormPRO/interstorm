import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Copy, KeyRound, Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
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
import { Spinner } from "@/components/ui/spinner";
import { copyToClipboard } from "@/lib/clipboard";
import {
	deleteHttpSecret,
	type HttpSecret,
	httpSecretsQueryOptions,
} from "@/lib/http-secrets-api";

import { HttpSecretDialog } from "./HttpSecretDialog";

/**
 * The HTTP secrets an outbound automation block references instead of embedding.
 *
 * A call_api node used to keep its Authorization token in the workflow config,
 * which the builder round-trips to everyone who can read the workflow. This
 * table is where that token lives instead: the node stores only a
 * `secret:<uuid>` reference, and the value can be written but never read back —
 * which is why every row shows its name and reference and nothing else.
 *
 * Workspace rows are usable from every project but read-only inside one, the
 * same rule the 1C and drive sections follow. `canWrite` false renders the list
 * without create/edit/delete controls, for a member holding only
 * connections:read.
 */
export function HttpSecretsSection({
	projectId,
	canWrite = true,
}: {
	projectId?: string;
	canWrite?: boolean;
}) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const queryOptions = httpSecretsQueryOptions(projectId);
	const secretsQuery = useQuery(queryOptions);

	const [formOpen, setFormOpen] = useState(false);
	const [editing, setEditing] = useState<HttpSecret | null>(null);
	const [deleteTarget, setDeleteTarget] = useState<HttpSecret | null>(null);
	const [deleteError, setDeleteError] = useState<string | null>(null);
	const [copiedId, setCopiedId] = useState<string | null>(null);

	const secrets = secretsQuery.data ?? [];

	/** A workspace row is read-only in a project: only its owner may edit. */
	const ownedByScope = (secret: HttpSecret) =>
		projectId === undefined || secret.project_id === projectId;

	const editable = (secret: HttpSecret) => canWrite && ownedByScope(secret);

	const deleteMutation = useMutation({
		mutationFn: (secret: HttpSecret) => deleteHttpSecret(secret.id, projectId),
		onSuccess: () => {
			setDeleteTarget(null);
			void queryClient.invalidateQueries(queryOptions);
		},
		onError: () => setDeleteError(t("settings.secrets.deleteError")),
	});

	async function copyReference(secret: HttpSecret) {
		if (await copyToClipboard(secret.reference)) {
			setCopiedId(secret.id);
			window.setTimeout(() => setCopiedId(null), 2000);
		}
	}

	return (
		<div className="flex flex-col gap-4 border-t pt-4">
			<div className="flex flex-wrap items-start justify-between gap-3">
				<div>
					<h3 className="text-sm font-semibold text-foreground">
						{t("settings.secrets.title")}
					</h3>
					<p className="mt-0.5 max-w-2xl text-sm text-muted-foreground">
						{t("settings.secrets.description")}
					</p>
				</div>
				{canWrite ? (
					<Button
						size="sm"
						onClick={() => {
							setEditing(null);
							setFormOpen(true);
						}}
					>
						<Plus className="size-4" />
						{t("settings.secrets.newSecret")}
					</Button>
				) : null}
			</div>

			{secretsQuery.isPending ? (
				<div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
					<Spinner />
					{t("settings.secrets.loading")}
				</div>
			) : secretsQuery.isError ? (
				<InlineNotice tone="error">
					{t("settings.secrets.loadFailed")}
				</InlineNotice>
			) : secrets.length === 0 ? (
				<div className="rounded-xl border border-dashed p-8 text-center">
					<KeyRound className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium text-foreground">
						{t("settings.secrets.emptyTitle")}
					</p>
					<p className="mx-auto mt-1 max-w-md text-xs text-muted-foreground">
						{t("settings.secrets.emptyDescription")}
					</p>
				</div>
			) : (
				<ul className="flex flex-col gap-2">
					{secrets.map((secret) => (
						<li
							key={secret.id}
							className="flex flex-col gap-2 rounded-xl border p-3"
						>
							<div className="flex flex-wrap items-start justify-between gap-3">
								<div className="min-w-0">
									<div className="flex flex-wrap items-center gap-2">
										<span className="truncate text-sm font-medium text-foreground">
											{secret.name}
										</span>
										{projectId && secret.project_id === null ? (
											<Badge variant="outline">
												{t("settings.connections.sharedBadge")}
											</Badge>
										) : null}
									</div>
									{/* The reference is the only thing safe to show: it names the
									    row without carrying its value. */}
									<p className="mt-1 truncate font-mono text-xs text-muted-foreground">
										{secret.reference}
									</p>
									<p className="mt-1 text-xs text-muted-foreground">
										{t("settings.secrets.updated", {
											date: new Date(secret.updated_at).toLocaleString(),
										})}
									</p>
								</div>
								<div className="flex items-center gap-1">
									<Button
										variant="outline"
										size="sm"
										onClick={() => void copyReference(secret)}
									>
										{copiedId === secret.id ? (
											<Check className="size-3.5" />
										) : (
											<Copy className="size-3.5" />
										)}
										{copiedId === secret.id
											? t("settings.secrets.copied")
											: t("settings.secrets.copyReference")}
									</Button>
									<Button
										variant="outline"
										size="sm"
										onClick={() => {
											setEditing(secret);
											setFormOpen(true);
										}}
										disabled={!editable(secret)}
									>
										<Pencil className="size-3.5" />
										{t("settings.connections.edit")}
									</Button>
									<Button
										variant="ghost"
										size="icon-sm"
										className="text-destructive hover:bg-destructive/10 hover:text-destructive"
										title={t("settings.secrets.deleteTitle")}
										aria-label={t("settings.secrets.deleteTitle")}
										disabled={!editable(secret)}
										onClick={() => {
											setDeleteError(null);
											setDeleteTarget(secret);
										}}
									>
										<Trash2 className="size-4" />
									</Button>
								</div>
							</div>
						</li>
					))}
				</ul>
			)}

			<p className="text-xs text-muted-foreground">
				{t("settings.secrets.usageNote")}
			</p>

			<HttpSecretDialog
				open={formOpen}
				secret={editing ?? undefined}
				projectId={projectId}
				onOpenChange={(open) => {
					setFormOpen(open);
					if (!open) setEditing(null);
				}}
			/>

			<Dialog
				open={deleteTarget !== null}
				onOpenChange={(open) => {
					if (!open && !deleteMutation.isPending) setDeleteTarget(null);
				}}
			>
				<DialogContent className="sm:max-w-sm">
					<DialogHeader>
						<DialogTitle>{t("settings.secrets.deleteTitle")}</DialogTitle>
						<DialogDescription>
							{deleteTarget
								? t("settings.secrets.deleteDescription", {
										name: deleteTarget.name,
									})
								: null}
						</DialogDescription>
					</DialogHeader>
					{deleteError ? (
						<p className="text-sm text-destructive">{deleteError}</p>
					) : null}
					<DialogFooter>
						<DialogClose
							render={
								<Button variant="outline" disabled={deleteMutation.isPending} />
							}
						>
							{t("settings.connections.cancel")}
						</DialogClose>
						<Button
							variant="destructive"
							disabled={deleteMutation.isPending}
							onClick={() => {
								if (deleteTarget) deleteMutation.mutate(deleteTarget);
							}}
						>
							<Trash2 className="size-4" />
							{deleteMutation.isPending
								? t("settings.connections.deleting")
								: t("settings.secrets.deleteTitle")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
