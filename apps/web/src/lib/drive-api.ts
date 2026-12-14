import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** The providers this build speaks. Yandex Disk is the only one for now —
 * Google Drive joins the same shapes when its client is written. */
export type DriveProvider = "yandex_disk";

/** oauth: a refresh token stored by the consent round trip. token: a pasted
 * access token, valid until the provider expires it. */
export type DriveCredentialKind = "oauth" | "token";

/** How a node reads a folder: by its public link, through a connector that
 * holds a dedicated account, or as the member the node was bound to. */
export type DriveAccessMode = "public" | "connection" | "personal";

/**
 * One drive account a project or the workspace reads with: workspace-wide when
 * `project_id` is null, owned by that project otherwise. The credential itself
 * is never part of it — `has_credential` is false while an oauth connector
 * still waits for its consent round trip.
 */
export interface DriveConnection {
	id: string;
	project_id: string | null;
	provider: DriveProvider;
	name: string;
	credential_kind: DriveCredentialKind;
	has_credential: boolean;
	/** The provider's label for the account ("ivan.petrov"), empty until the
	 * credential was verified once. */
	account_login: string;
	token_expires_at: string | null;
	status: string;
	created_at: string;
	updated_at: string;
}

/** A member's own drive account — the node's "личный" access mode reads
 * through it, and only its owner can see or delete it. */
export interface DriveAccount {
	id: string;
	provider: DriveProvider;
	name: string;
	credential_kind: DriveCredentialKind;
	has_credential: boolean;
	account_login: string;
	token_expires_at: string | null;
	status: string;
	created_at: string;
	updated_at: string;
}

/** The answer to "проверить": a credential the provider refused is ok=false
 * with its message, not an HTTP error. */
export interface DriveConnectionTestResult {
	ok: boolean;
	account_login: string;
	error?: string;
}

/** Where the browser has to go to grant read access. `state` is what the
 * finish call carries back. */
export interface DriveOAuthStart {
	url: string;
	state: string;
}

/** Which row the consent round trip filled in. */
export interface DriveOAuthResult {
	account_id?: string;
	connection_id?: string;
	account_login: string;
}

/** One folder or file of a listing. `path` is the provider's own identifier
 * and is what the node stores. */
export interface DriveEntry {
	path: string;
	name: string;
	is_dir: boolean;
	checksum: string;
	size: number;
	modified: string;
}

export interface CreateDriveConnectionInput {
	name: string;
	provider?: DriveProvider;
	credential_kind: DriveCredentialKind;
	/** The pasted token for the token kind; an oauth connector is created
	 * without one and fills it in through the consent round trip. */
	credential?: string;
}

/** A partial update. Omit credential to keep the stored one. */
export type UpdateDriveConnectionInput = Partial<CreateDriveConnectionInput>;

/** Whose eyes a listing is read with — mirrors the node's access block. */
export interface DriveAccessQuery {
	mode: DriveAccessMode;
	public_key?: string;
	connection_id?: string;
	account_id?: string;
}

/** The provider this build speaks. The API names it "yandex_disk" and rejects
 * anything else, so the panel never lets a person pick another one yet. */
export const DRIVE_PROVIDER: DriveProvider = "yandex_disk";

/** Limits mirrored from the API's domain so forms refuse early. */
export const DRIVE_NAME_MAX = 100;
export const DRIVE_PATH_MAX = 1024;
export const DRIVE_EXTENSIONS_MAX = 20;
export const DRIVE_PORTION_DEFAULT = 10;
export const DRIVE_PORTION_MAX = 50;
export const DRIVE_MAX_FILE_MB_DEFAULT = 50;
export const DRIVE_MAX_FILE_MB_LIMIT = 1024;

// ── Connections ─────────────────────────────────────────────────────────────

/** The workspace list, or the project's combined workspace + own list. */
function connectionsBase(projectId?: string): string {
	return projectId
		? `/projects/${projectId}/drive-connections`
		: "/drive/connections";
}

export async function listDriveConnections(
	projectId?: string,
): Promise<DriveConnection[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: DriveConnection[] }>
	>(connectionsBase(projectId));
	return data.data.items;
}

export function driveConnectionsQueryOptions(projectId?: string) {
	return queryOptions({
		queryKey: ["drive-connections", projectId ?? "workspace"],
		queryFn: () => listDriveConnections(projectId),
	});
}

export async function createDriveConnection(
	input: CreateDriveConnectionInput,
	projectId?: string,
): Promise<DriveConnection> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DriveConnection>
	>(connectionsBase(projectId), input);
	return data.data;
}

export async function updateDriveConnection(
	connectionId: string,
	patch: UpdateDriveConnectionInput,
	projectId?: string,
): Promise<DriveConnection> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<DriveConnection>
	>(`${connectionsBase(projectId)}/${connectionId}`, patch);
	return data.data;
}

export async function deleteDriveConnection(
	connectionId: string,
	projectId?: string,
): Promise<void> {
	await apiClient.instance.delete(
		`${connectionsBase(projectId)}/${connectionId}`,
	);
}

/** Lists the connector's root and reports which account it reads as. A
 * refused credential answers 200 with ok=false. */
export async function testDriveConnection(
	connectionId: string,
	projectId?: string,
): Promise<DriveConnectionTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DriveConnectionTestResult>
	>(`${connectionsBase(projectId)}/${connectionId}/test`);
	return data.data;
}

/** The consent link that fills an existing connector's credential. */
export async function startDriveConnectionOAuth(
	connectionId: string,
	projectId?: string,
): Promise<DriveOAuthStart> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DriveOAuthStart>
	>(`${connectionsBase(projectId)}/${connectionId}/oauth`, {});
	return data.data;
}

// ── The member's own accounts ───────────────────────────────────────────────

export async function listDriveAccounts(): Promise<DriveAccount[]> {
	const { data } =
		await apiClient.instance.get<SuccessEnvelope<{ items: DriveAccount[] }>>(
			"/drive/accounts",
		);
	return data.data.items;
}

export function driveAccountsQueryOptions() {
	return queryOptions({
		queryKey: ["drive-accounts"],
		queryFn: listDriveAccounts,
	});
}

/** Stores a pasted access token as the caller's own account. */
export async function connectDriveAccount(input: {
	name?: string;
	token: string;
}): Promise<DriveAccount> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<DriveAccount>>(
		"/drive/accounts",
		input,
	);
	return data.data;
}

export async function deleteDriveAccount(accountId: string): Promise<void> {
	await apiClient.instance.delete(`/drive/accounts/${accountId}`);
}

/** The consent link for a new account of the caller's. */
export async function startDriveAccountOAuth(
	name?: string,
): Promise<DriveOAuthStart> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DriveOAuthStart>
	>("/drive/accounts/oauth", { name });
	return data.data;
}

/** Exchanges the callback's code for a credential on whichever row the signed
 * state names. The state is what authorizes it, so no other permission is
 * checked. */
export async function finishDriveOAuth(
	state: string,
	code: string,
): Promise<DriveOAuthResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DriveOAuthResult>
	>("/drive/oauth/finish", { state, code });
	return data.data;
}

// ── Folder browsing ─────────────────────────────────────────────────────────

/** Lists one folder for the node panel's folder picker. Without `path` the
 * listing starts at the folder itself (a public link) or the account's root. */
export async function browseDrive(
	access: DriveAccessQuery,
	path: string,
	projectId?: string,
): Promise<DriveEntry[]> {
	const base = projectId
		? `/projects/${projectId}/drive/browse`
		: "/drive/browse";
	const query = new URLSearchParams({ access_mode: access.mode });
	if (access.public_key) query.set("public_key", access.public_key);
	if (access.connection_id) query.set("connection_id", access.connection_id);
	if (access.account_id) query.set("account_id", access.account_id);
	if (path) query.set("path", path);
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: DriveEntry[] }>
	>(`${base}?${query.toString()}`);
	return data.data.items;
}

/** A picker's listing keyed by access + folder, so switching back to a folder
 * does not re-list it. */
export function driveBrowseQueryOptions(
	access: DriveAccessQuery,
	path: string,
	projectId: string | undefined,
	enabled: boolean,
) {
	return queryOptions({
		queryKey: ["drive-browse", projectId ?? "workspace", access, path],
		queryFn: () => browseDrive(access, path, projectId),
		enabled,
	});
}

// ── The consent round trip's way back ───────────────────────────────────────

/**
 * Where the browser returns after the provider's consent screen: the route the
 * callback page lands on, which finishes the exchange and then sends the user
 * back to the page the flow started from.
 */
export const DRIVE_OAUTH_CALLBACK_PATH = "/drive/setup/callback";

/** Where a finished or failed round trip lands when the starting page did not
 * say (a browser that lost its note): the "Данные" section. */
export const DRIVE_SETTINGS_PATH = "/admin/settings?section=connections";

const RETURN_KEY = "interstorm.drive.oauth.return";

/** Remembers the page that started a consent flow, keyed by its state, so the
 * callback can go back there. Memory-only: a note that outlived the tab would
 * send the next flow somewhere unrelated. */
export function rememberDriveReturn(state: string, path: string): void {
	try {
		window.sessionStorage.setItem(`${RETURN_KEY}:${state}`, path);
	} catch {
		// Private mode without storage: the callback falls back to the section.
	}
}

/** Reads and forgets the remembered page for `state`. */
export function takeDriveReturn(state: string): string | null {
	try {
		const key = `${RETURN_KEY}:${state}`;
		const path = window.sessionStorage.getItem(key);
		window.sessionStorage.removeItem(key);
		return path;
	} catch {
		return null;
	}
}

/** Sends the browser to the provider's consent screen, remembering where to
 * come back to. A popup blocker cannot stop a full-page navigation. */
export function followDriveOAuth(
	start: DriveOAuthStart,
	returnPath: string,
): void {
	rememberDriveReturn(start.state, returnPath);
	window.location.assign(start.url);
}
