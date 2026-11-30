import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	createSqlConnection,
	SQL_DATABASE_MAX,
	SQL_DEFAULT_PORTS,
	SQL_HOST_MAX,
	SQL_NAME_MAX,
	type SqlConnection,
	type SqlEngine,
	type SqlTLSMode,
	sqlConnectionsQueryOptions,
	updateSqlConnection,
} from "@/lib/sql-connections-api";

const ENGINES: SqlEngine[] = ["postgresql", "mysql", "sqlserver"];

interface SqlConnectionDialogProps {
	/** The connection being edited; omit to create one. */
	connection?: SqlConnection;
	/** Set on a project screen: creates and edits go through the project's
	 * own routes, so the new row belongs to that project. */
	projectId?: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}

/**
 * Creates a connection or edits one. The password field starts empty on
 * purpose: the API never returns a stored password, so an empty field means
 * "keep what is stored" and only a typed value replaces it.
 *
 * Read-only is not a choice — the agent tools run one SELECT at a time and
 * refuse everything else — so it is shown ticked and disabled rather than
 * offered as a switch that could never be turned off.
 */
export function SqlConnectionDialog({
	connection,
	projectId,
	open,
	onOpenChange,
}: SqlConnectionDialogProps) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const isEdit = !!connection;

	const [name, setName] = useState("");
	const [engine, setEngine] = useState<SqlEngine>("postgresql");
	const [host, setHost] = useState("");
	const [port, setPort] = useState("");
	const [database, setDatabase] = useState("");
	const [username, setUsername] = useState("");
	const [password, setPassword] = useState("");
	const [tlsMode, setTlsMode] = useState<SqlTLSMode>("disable");
	const [error, setError] = useState<string | null>(null);

	// Re-seed whenever the dialog opens (create) or opens on another row.
	useEffect(() => {
		if (!open) return;
		setName(connection?.name ?? "");
		setEngine(connection?.engine ?? "postgresql");
		setHost(connection?.host ?? "");
		setPort(connection ? String(connection.port) : "");
		setDatabase(connection?.database ?? "");
		setUsername(connection?.username ?? "");
		setPassword("");
		setTlsMode(connection?.tls_mode ?? "disable");
		setError(null);
	}, [open, connection]);

	const trimmedName = name.trim();
	const trimmedHost = host.trim();
	const trimmedDatabase = database.trim();
	const trimmedUsername = username.trim();
	// An empty port means the engine's own default, which the API fills in.
	const parsedPort = port.trim() === "" ? 0 : Number.parseInt(port, 10);
	const portValid =
		parsedPort === 0 ||
		(Number.isInteger(parsedPort) && parsedPort >= 1 && parsedPort <= 65535);
	const valid =
		trimmedName.length > 0 &&
		trimmedName.length <= SQL_NAME_MAX &&
		trimmedHost.length > 0 &&
		trimmedHost.length <= SQL_HOST_MAX &&
		trimmedDatabase.length > 0 &&
		trimmedDatabase.length <= SQL_DATABASE_MAX &&
		trimmedUsername.length > 0 &&
		trimmedUsername.length <= SQL_DATABASE_MAX &&
		portValid;

	const mutation = useMutation({
		mutationFn: () => {
			const base = {
				name: trimmedName,
				engine,
				host: trimmedHost,
				port: parsedPort,
				database: trimmedDatabase,
				username: trimmedUsername,
				tls_mode: tlsMode,
			};
			if (connection) {
				// An untouched password field keeps the stored password, so only
				// a typed one is part of the patch.
				return updateSqlConnection(
					connection.id,
					password === "" ? base : { ...base, password },
					projectId,
				);
			}
			return createSqlConnection({ ...base, password }, projectId);
		},
		onSuccess: () => {
			void queryClient.invalidateQueries(sqlConnectionsQueryOptions(projectId));
			onOpenChange(false);
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.SqlConnectionNameTaken:
					setError(t("settings.connections.form.nameTaken"));
					break;
				case ApiErrorCode.SqlConnectionPasswordUnreadable:
					setError(t("settings.connections.form.passwordUnreadable"));
					break;
				case ApiErrorCode.SqlConnectionNotFound:
					setError(t("settings.connections.form.notFound"));
					break;
				case ApiErrorCode.SqlConnectionInvalid:
				case ApiErrorCode.BadRequest:
					setError(t("settings.connections.form.invalid"));
					break;
				default:
					setError(t("settings.connections.form.generic"));
			}
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-lg">
				<DialogHeader>
					<DialogTitle>
						{isEdit
							? t("settings.connections.form.editTitle")
							: t("settings.connections.form.createTitle")}
					</DialogTitle>
					<DialogDescription>
						{isEdit
							? t("settings.connections.form.editDescription")
							: t("settings.connections.form.createDescription")}
					</DialogDescription>
				</DialogHeader>

				<form
					className="flex flex-col gap-4 py-2"
					onSubmit={(e) => {
						e.preventDefault();
						if (mutation.isPending) return;
						if (!valid) {
							setError(t("settings.connections.form.invalid"));
							return;
						}
						mutation.mutate();
					}}
				>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="sql-name">
							{t("settings.connections.form.nameLabel")}
						</Label>
						<Input
							id="sql-name"
							value={name}
							maxLength={SQL_NAME_MAX}
							placeholder={t("settings.connections.form.namePlaceholder")}
							onChange={(e) => setName(e.target.value)}
						/>
					</div>

					<div className="grid grid-cols-2 gap-3">
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="sql-engine">
								{t("settings.connections.form.engineLabel")}
							</Label>
							<NativeSelect
								id="sql-engine"
								className="w-full"
								value={engine}
								onChange={(e) => setEngine(e.target.value as SqlEngine)}
							>
								{ENGINES.map((value) => (
									<NativeSelectOption key={value} value={value}>
										{t(`settings.connections.engines.${value}`)}
									</NativeSelectOption>
								))}
							</NativeSelect>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="sql-tls">
								{t("settings.connections.form.tlsLabel")}
							</Label>
							<NativeSelect
								id="sql-tls"
								className="w-full"
								value={tlsMode}
								onChange={(e) => setTlsMode(e.target.value as SqlTLSMode)}
							>
								<NativeSelectOption value="disable">
									{t("settings.connections.form.tlsDisable")}
								</NativeSelectOption>
								<NativeSelectOption value="require">
									{t("settings.connections.form.tlsRequire")}
								</NativeSelectOption>
							</NativeSelect>
						</div>
					</div>

					<div className="grid grid-cols-[1fr_7rem] gap-3">
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="sql-host">
								{t("settings.connections.form.hostLabel")}
							</Label>
							<Input
								id="sql-host"
								value={host}
								maxLength={SQL_HOST_MAX}
								placeholder={t("settings.connections.form.hostPlaceholder")}
								onChange={(e) => setHost(e.target.value)}
							/>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="sql-port">
								{t("settings.connections.form.portLabel")}
							</Label>
							<Input
								id="sql-port"
								type="number"
								inputMode="numeric"
								min={1}
								max={65535}
								value={port}
								placeholder={String(SQL_DEFAULT_PORTS[engine])}
								onChange={(e) => setPort(e.target.value)}
							/>
						</div>
					</div>
					{!portValid ? (
						<p className="text-xs text-destructive">
							{t("settings.connections.form.portInvalid")}
						</p>
					) : (
						<p className="text-xs text-muted-foreground">
							{t("settings.connections.form.portHint", {
								port: SQL_DEFAULT_PORTS[engine],
							})}
						</p>
					)}

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="sql-database">
							{t("settings.connections.form.databaseLabel")}
						</Label>
						<Input
							id="sql-database"
							value={database}
							maxLength={SQL_DATABASE_MAX}
							onChange={(e) => setDatabase(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.connections.form.databaseHint")}
						</p>
					</div>

					<div className="grid grid-cols-2 gap-3">
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="sql-username">
								{t("settings.connections.form.usernameLabel")}
							</Label>
							<Input
								id="sql-username"
								value={username}
								maxLength={SQL_DATABASE_MAX}
								autoComplete="off"
								onChange={(e) => setUsername(e.target.value)}
							/>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="sql-password">
								{t("settings.connections.form.passwordLabel")}
							</Label>
							<Input
								id="sql-password"
								type="password"
								value={password}
								autoComplete="new-password"
								placeholder={
									isEdit
										? t("settings.connections.form.passwordPlaceholderEdit")
										: t("settings.connections.form.passwordPlaceholderNew")
								}
								onChange={(e) => setPassword(e.target.value)}
							/>
						</div>
					</div>

					<div className="flex items-start gap-2 rounded-lg border border-border/60 p-3">
						<Checkbox id="sql-read-only" className="mt-0.5" checked disabled />
						<div className="flex flex-col gap-0.5">
							<label
								htmlFor="sql-read-only"
								className="text-xs font-medium text-foreground"
							>
								{t("settings.connections.form.readOnlyLabel")}
							</label>
							<p className="text-xs text-muted-foreground">
								{t("settings.connections.form.readOnlyNote")}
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
							{t("settings.connections.form.cancel")}
						</DialogClose>
						<Button type="submit" disabled={mutation.isPending || !valid}>
							{mutation.isPending
								? t("settings.connections.form.saving")
								: isEdit
									? t("settings.connections.form.save")
									: t("settings.connections.form.create")}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}
