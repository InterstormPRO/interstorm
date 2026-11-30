import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	Cloud,
	Loader2,
	LogIn,
	Pencil,
	Plug,
	Plus,
	Trash2,
} from "lucide-react";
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
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	type DriveConnection,
	type DriveConnectionTestResult,
	deleteDriveConnection,
	driveConnectionsQueryOptions,
	followDriveOAuth,
	startDriveConnectionOAuth,
	testDriveConnection,
} from "@/lib/drive-api";

import { DriveConnectionDialog } from "./DriveConnectionDialog";

/** What one "проверить" click left behind: the provider's answer, or a request
 * that never reached the server. */
type TestState =
	| { kind: "pending" }
	| { kind: "answered"; result: DriveConnectionTestResult }
	| { kind: "failed" };

/**
 * The cloud-drive connectors: workspace-wide ones every project can read, plus
 * the ones the project in scope owns.
 *
 * Two things are deliberately absent here. A member's own account is personal,
 * so it is connected and revoked in the account area, not by an admin. And a
 * connector's credential is only ever written, never shown: a stored token is
 * replaced by typing a new one, never read back.
 *
 * `canWrite` false renders the list without any create/edit/delete controls,
 * for a project member who only holds connections:read.
 */
export function DriveConnectionsSection({
	projectId,
	canWrite = true,
}: {
	projectId?: string;
	canWrite?: boolean;
}) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const queryOptions = driveConnectionsQueryOptions(projectId);
	const connectionsQuery = useQuery(queryOptions);

	const [formOpen, setFormOpen] = useState(false);
	const [editing, setEditing] = useState<DriveConnection | null>(null);
	const [deleteTarget, setDeleteTarget] = useState<DriveConnection | null>(
		null,
	);
	const [deleteError, setDeleteError] = useState<string | null>(null);
	const [tests, setTests] = useState<Record<string, TestState>>({});
	const [signInError, setSignInError] = useState<string | null>(null);

	const connections = connectionsQuery.data ?? [];

	/** A workspace row is read-only in a project: only its owner may edit. */
	const ownedByScope = (connection: DriveConnection) =>
		projectId === undefined || connection.project_id === projectId;

	/** The row is editable only for a writer, and only by its owning scope. */
	const editable = (connection: DriveConnection) =>
		canWrite && ownedByScope(connection);

	const deleteMutation = useMutation({
		mutationFn: (connection: DriveConnection) =>
			deleteDriveConnection(connection.id, projectId),
		onSuccess: () => {
			setDeleteTarget(null);
			void queryClient.invalidateQueries(queryOptions);
		},
		onError: () => setDeleteError(t("settings.drive.deleteError")),
	});

	async function runTest(connection: DriveConnection) {
		setTests((current) => ({
			...current,
			[connection.id]: { kind: "pending" },
		}));
		try {
			const result = await testDriveConnection(connection.id, projectId);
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

	/** Fills an oauth connector's credential: the browser leaves for the
	 * provider's consent screen and comes back to this section. */
	async function signIn(connection: DriveConnection) {
		setSignInError(null);
		try {
			const start = await startDriveConnectionOAuth(connection.id, projectId);
			followDriveOAuth(
				start,
				window.location.pathname + window.location.search,
			);
		} catch (err) {
			setSignInError(
				getApiErrorCode(err) === ApiErrorCode.DriveOAuthNotConfigured
					? t("settings.drive.oauthNotConfigured")
					: t("settings.drive.signInFailed"),
			);
		}
	}

	return (
		<div className="flex flex-col gap-4 border-t pt-4">
			<div className="flex flex-wrap items-start justify-between gap-3">
				<div>
					<h3 className="text-sm font-semibold text-foreground">
						{t("settings.drive.title")}
					</h3>
					<p className="mt-0.5 max-w-2xl text-sm text-muted-foreground">
						{t("settings.drive.description")}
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
						{t("settings.drive.newConnection")}
					</Button>
				) : null}
			</div>

			{signInError ? (
				<InlineNotice tone="error">{signInError}</InlineNotice>
			) : null}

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
					<Cloud className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium text-foreground">
						{t("settings.drive.emptyTitle")}
					</p>
					<p className="mx-auto mt-1 max-w-md text-xs text-muted-foreground">
						{t("settings.drive.emptyDescription")}
					</p>
				</div>
			) : (
				<ul className="flex flex-col gap-2">
					{connections.map((connection) => {
						const state = tests[connection.id];
						const needsSignIn =
							connection.credential_kind === "oauth" &&
							!connection.has_credential;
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
												{t(`settings.drive.providers.${connection.provider}`)}
											</Badge>
											<Badge variant="outline">
												{connection.credential_kind === "oauth"
													? t("settings.drive.kindOauth")
													: t("settings.drive.kindToken")}
											</Badge>
											{projectId && connection.project_id === null ? (
												<Badge variant="outline">
													{t("settings.connections.sharedBadge")}
												</Badge>
											) : null}
										</div>
										<p className="mt-1 truncate text-xs text-muted-foreground">
											{needsSignIn
												? t("settings.drive.needsSignIn")
												: connection.account_login ||
													t("settings.drive.accountUnknown")}
										</p>
									</div>
									<div className="flex items-center gap-1">
										{needsSignIn && editable(connection) ? (
											<Button
												variant="outline"
												size="sm"
												onClick={() => void signIn(connection)}
											>
												<LogIn className="size-3.5" />
												{t("settings.drive.signIn")}
											</Button>
										) : null}
										{!needsSignIn && canWrite ? (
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
										) : null}
										<Button
											variant="outline"
											size="sm"
											onClick={() => {
												setEditing(connection);
												setFormOpen(true);
											}}
											disabled={!editable(connection)}
										>
											<Pencil className="size-3.5" />
											{t("settings.connections.edit")}
										</Button>
										<Button
											variant="ghost"
											size="icon-sm"
											className="text-destructive hover:bg-destructive/10 hover:text-destructive"
											title={t("settings.drive.deleteTitle")}
											aria-label={t("settings.drive.deleteTitle")}
											disabled={!editable(connection)}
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
											{t("settings.drive.testOk", {
												login: state.result.account_login,
											})}
										</InlineNotice>
									) : (
										<InlineNotice tone="error">
											{t("settings.drive.testFailed", {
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
				{t("settings.drive.bindingNote")}
			</p>

			<DriveConnectionDialog
				open={formOpen}
				connection={editing ?? undefined}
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
						<DialogTitle>{t("settings.drive.deleteTitle")}</DialogTitle>
						<DialogDescription>
							{deleteTarget
								? t("settings.drive.deleteDescription", {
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
								: t("settings.drive.deleteTitle")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
