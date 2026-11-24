import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Database, Loader2, Pencil, Plug, Plus, Trash2 } from "lucide-react";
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
import {
	deleteSqlConnection,
	type SqlConnection,
	type SqlConnectionTestResult,
	sqlConnectionsQueryOptions,
	testSqlConnection,
} from "@/lib/sql-connections-api";

import { OnecConnectionsSection } from "./OnecConnectionsSection";
import { SqlConnectionDialog } from "./SqlConnectionDialog";

/** What one "test" click left behind: a driver answer, or a request that never
 * reached the server. */
type TestState =
	| { kind: "pending" }
	| { kind: "answered"; result: SqlConnectionTestResult }
	| { kind: "failed" };

/**
 * The workspace's read-only database connections: one entity shared by every
 * agent bound to it. Binding happens on the agent (its "Knowledge and data"
 * tab), not here — a connection does not know which agents use it, exactly as
 * a knowledge base does not.
 */
export function ConnectionsSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const connectionsQuery = useQuery(sqlConnectionsQueryOptions);

	const [formOpen, setFormOpen] = useState(false);
	const [editing, setEditing] = useState<SqlConnection | null>(null);
	const [deleteTarget, setDeleteTarget] = useState<SqlConnection | null>(null);
	const [deleteError, setDeleteError] = useState<string | null>(null);
	const [tests, setTests] = useState<Record<string, TestState>>({});

	const connections = connectionsQuery.data ?? [];

	const deleteMutation = useMutation({
		mutationFn: (connection: SqlConnection) =>
			deleteSqlConnection(connection.id),
		onSuccess: () => {
			setDeleteTarget(null);
			void queryClient.invalidateQueries(sqlConnectionsQueryOptions);
		},
		onError: () => setDeleteError(t("settings.connections.deleteError")),
	});

	async function runTest(connection: SqlConnection) {
		setTests((current) => ({
			...current,
			[connection.id]: { kind: "pending" },
		}));
		try {
			const result = await testSqlConnection(connection.id);
			setTests((current) => ({
				...current,
				[connection.id]: { kind: "answered", result },
			}));
		} catch {
			setTests((current) => ({
				...current,
				[connection.id]: { kind: "failed" },
			}));
		}
	}

	return (
		<div className="flex flex-col gap-4">
			<div className="flex flex-wrap items-start justify-between gap-3">
				<div>
					<h2 className="text-base font-semibold text-foreground">
						{t("settings.connections.title")}
					</h2>
					<p className="mt-0.5 max-w-2xl text-sm text-muted-foreground">
						{t("settings.connections.description")}
					</p>
				</div>
				<Button
					size="sm"
					onClick={() => {
						setEditing(null);
						setFormOpen(true);
					}}
				>
					<Plus className="size-4" />
					{t("settings.connections.newConnection")}
				</Button>
			</div>

			{connectionsQuery.isPending ? (
				<div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
					<Spinner />
					{t("settings.connections.loading")}
				</div>
			) : connectionsQuery.isError ? (
				<InlineNotice tone="error">
					{t("settings.connections.loadFailed")}
				</InlineNotice>
			) : connections.length === 0 ? (
				<div className="rounded-xl border border-dashed p-8 text-center">
					<Database className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium text-foreground">
						{t("settings.connections.emptyTitle")}
					</p>
					<p className="mx-auto mt-1 max-w-md text-xs text-muted-foreground">
						{t("settings.connections.emptyDescription")}
					</p>
				</div>
			) : (
				<ul className="flex flex-col gap-2">
					{connections.map((connection) => {
						const state = tests[connection.id];
						return (
							<li
								key={connection.id}
								className="flex flex-col gap-2 rounded-xl border p-3"
							>
								<div className="flex flex-wrap items-start justify-between gap-3">
									<div className="min-w-0">
										<div className="flex flex-wrap items-center gap-2">
											<span className="truncate text-sm font-medium text-foreground">
												{connection.name}
											</span>
											<Badge variant="secondary">
												{t(`settings.connections.engines.${connection.engine}`)}
											</Badge>
											<Badge variant="outline">
												{t("settings.connections.readOnlyBadge")}
											</Badge>
										</div>
										<p className="mt-1 text-xs text-muted-foreground">
											{connection.host}:{connection.port} ·{" "}
											{connection.database} · {connection.username}
										</p>
									</div>
									<div className="flex items-center gap-1">
										<Button
											variant="outline"
											size="sm"
											disabled={state?.kind === "pending"}
											onClick={() => void runTest(connection)}
										>
											{state?.kind === "pending" ? (
												<Loader2 className="size-3.5 animate-spin" />
											) : (
												<Plug className="size-3.5" />
											)}
											{state?.kind === "pending"
												? t("settings.connections.testing")
												: t("settings.connections.test")}
										</Button>
										<Button
											variant="outline"
											size="sm"
											onClick={() => {
												setEditing(connection);
												setFormOpen(true);
											}}
										>
											<Pencil className="size-3.5" />
											{t("settings.connections.edit")}
										</Button>
										<Button
											variant="ghost"
											size="icon-sm"
											className="text-destructive hover:bg-destructive/10 hover:text-destructive"
											title={t("settings.connections.deleteTitle")}
											aria-label={t("settings.connections.deleteTitle")}
											onClick={() => {
												setDeleteError(null);
												setDeleteTarget(connection);
											}}
										>
											<Trash2 className="size-4" />
										</Button>
									</div>
								</div>

								{state?.kind === "answered" ? (
									state.result.ok ? (
										<InlineNotice tone="info">
											{state.result.server_version
												? t("settings.connections.testOk", {
														ms: state.result.latency_ms,
														version: state.result.server_version,
													})
												: t("settings.connections.testOkNoVersion", {
														ms: state.result.latency_ms,
													})}
										</InlineNotice>
									) : (
										<InlineNotice tone="error">
											{t("settings.connections.testFailed", {
												error: state.result.error ?? "",
											})}
										</InlineNotice>
									)
								) : state?.kind === "failed" ? (
									<InlineNotice tone="error">
										{t("settings.connections.testRequestFailed")}
									</InlineNotice>
								) : null}
							</li>
						);
					})}
				</ul>
			)}

			<p className="text-xs text-muted-foreground">
				{t("settings.connections.bindingNote")}
			</p>

			<OnecConnectionsSection />

			<SqlConnectionDialog
				open={formOpen}
				connection={editing ?? undefined}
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
						<DialogTitle>{t("settings.connections.deleteTitle")}</DialogTitle>
						<DialogDescription>
							{deleteTarget
								? t("settings.connections.deleteDescription", {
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
								: t("settings.connections.confirmDelete")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
