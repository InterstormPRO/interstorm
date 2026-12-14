import {
	infiniteQueryOptions,
	type QueryClient,
	queryOptions,
	useInfiniteQuery,
	useQuery,
} from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

export type MeetingStatus = "scheduled" | "live" | "ended" | "cancelled";
export type MeetingFilter = "upcoming" | "live" | "past" | "cancelled";
export type RecordingStatus =
	| "idle"
	| "starting"
	| "recording"
	| "processing"
	| "ready"
	| "failed"
	| "expired";
export type TranscriptionStatus = "pending" | "processing" | "ready" | "failed";
export type ProtocolAttachmentStatus =
	| "pending"
	| "ready"
	| "failed"
	| "not_needed";
/** Generation is manual: the panel shows "none" until someone asks for one. */
export type ProtocolGenerationStatus =
	| "none"
	| "queued"
	| "running"
	| "ready"
	| "failed";

export interface Meeting {
	id: string;
	project_id: string;
	title: string;
	description: string;
	scheduled_at: string;
	duration_minutes: number;
	source_task_id?: string | null;
	created_by?: string | null;
	room_name: string;
	status: MeetingStatus;
	recording_status: RecordingStatus;
	transcription_status: TranscriptionStatus;
	protocol_attachment_status: ProtocolAttachmentStatus;
	protocol_template_id?: string | null;
	protocol_generation_status: ProtocolGenerationStatus;
	protocol_generation_notice?: string;
	actual_started_at?: string | null;
	actual_ended_at?: string | null;
	recording_started_at?: string | null;
	recording_ended_at?: string | null;
	processing_attempts: number;
	last_error?: string | null;
	created_at: string;
	updated_at: string;
}

export interface MeetingListPage {
	items: Meeting[];
	next_cursor?: string | null;
}

export interface MeetingCapabilities {
	enabled: boolean;
	can_write: boolean;
	recording_enabled: boolean;
	transcription_enabled: boolean;
	/** The transcription provider is configured, so recording can be turned into text. */
	stt_ready: boolean;
	/** The protocol provider is configured; without it a protocol falls back to the built-in base. */
	llm_ready: boolean;
}

export interface MeetingJoinResult {
	token: string;
	server_url: string;
	room_name: string;
	recording_active: boolean;
}

export interface MeetingParticipant {
	id: string;
	account_id?: string | null;
	invite_id?: string | null;
	display_name: string;
	role: "host" | "participant" | "guest";
	joined_at?: string | null;
	left_at?: string | null;
}

export type MeetingInviteKind = "member" | "guest" | "guest_link";

export interface MeetingInvite {
	id: string;
	kind: MeetingInviteKind;
	member_id?: string | null;
	member_name?: string;
	can_respond?: boolean;
	guest_name?: string | null;
	guest_email?: string | null;
	label?: string;
	max_uses?: number | null;
	used_count?: number;
	/** Guests currently holding a seat on a shared link. */
	active_count?: number;
	status: "invited" | "accepted" | "declined" | "revoked";
	expires_at?: string | null;
	responded_at?: string | null;
	created_at: string;
	token?: string;
}

export interface MeetingTranscript {
	text: string;
	segments: Array<{ start: number; end: number; text: string }>;
}

export interface MeetingProtocolView {
	markdown: string;
	template_id?: string | null;
	template_name: string;
	generation_status: ProtocolGenerationStatus;
	/** Set when the built-in base protocol was used instead of the provider. */
	notice: string;
	updated_at?: string | null;
}

export interface ProtocolTemplateSection {
	title: string;
	hint: string;
}

export interface MeetingProtocolTemplate {
	/** Zero UUID for the built-in base template. */
	id: string;
	name: string;
	description: string;
	instruction: string;
	sections: ProtocolTemplateSection[];
	is_default: boolean;
	built_in: boolean;
	created_at?: string;
	updated_at?: string;
}

export interface MeetingProtocolTemplateInput {
	name: string;
	description?: string;
	instruction: string;
	sections: ProtocolTemplateSection[];
	is_default?: boolean;
}

export interface MeetingProtocolAttachment {
	id: string;
	task_id: string;
	protocol_file_id: string;
	audio_file_id?: string | null;
	comment_id?: string | null;
	created_at: string;
	updated_at: string;
}

export interface GuestMeetingInvite {
	title: string;
	scheduled_at: string;
	duration_minutes: number;
	organizer: string;
	guest_name: string;
	status: string;
	meeting_status?: string;
	expires_at?: string | null;
	live: boolean;
	recording_active: boolean;
	is_shared?: boolean;
	uses_left?: number | null;
}

export interface CreateMeetingPayload {
	title: string;
	description?: string;
	scheduled_at?: string | null;
	duration_minutes?: number;
	source_task_id?: string | null;
}

const basePath = (projectId: string) => `/projects/${projectId}/meetings`;
const meetingPath = (projectId: string, meetingId: string) =>
	`${basePath(projectId)}/${meetingId}`;

async function unwrap<T>(
	request: Promise<{ data: SuccessEnvelope<T> }>,
): Promise<T> {
	const { data } = await request;
	return data.data;
}

export const meetingQueryKeys = {
	all: (projectId: string) => ["projects", projectId, "meetings"] as const,
	capabilities: (projectId: string) =>
		["projects", projectId, "meetings", "capabilities"] as const,
	detail: (projectId: string, meetingId: string) =>
		["projects", projectId, "meetings", meetingId] as const,
	/** Cross-project home-page feed. Prefix of the per-window keys, so
	 *  invalidating it refreshes every cached month at once. */
	myFeed: ["users", "me", "meetings"] as const,
};

export function meetingCapabilitiesQueryOptions(projectId: string) {
	return queryOptions({
		queryKey: meetingQueryKeys.capabilities(projectId),
		queryFn: () =>
			unwrap<MeetingCapabilities>(
				apiClient.instance.get(`${basePath(projectId)}/capabilities`),
			),
		staleTime: 60_000,
		retry: false,
	});
}

export function useMeetingCapabilities(projectId: string) {
	return useQuery({
		...meetingCapabilitiesQueryOptions(projectId),
		enabled: !!projectId,
	});
}

export function meetingsInfiniteQueryOptions(
	projectId: string,
	filter: MeetingFilter | "all" = "upcoming",
	sourceTaskId?: string,
) {
	return infiniteQueryOptions({
		queryKey: [
			...meetingQueryKeys.all(projectId),
			"list",
			filter,
			sourceTaskId ?? null,
		],
		queryFn: ({ pageParam }) =>
			unwrap<MeetingListPage>(
				apiClient.instance.get(`${basePath(projectId)}/`, {
					params: {
						filter,
						source_task_id: sourceTaskId,
						limit: 30,
						cursor: pageParam,
					},
				}),
			),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (last) => last.next_cursor ?? undefined,
	});
}

export function useMeetings(
	projectId: string,
	filter: MeetingFilter | "all",
	sourceTaskId?: string,
) {
	return useInfiniteQuery({
		...meetingsInfiniteQueryOptions(projectId, filter, sourceTaskId),
		enabled: !!projectId,
	});
}

/** One page of the cross-project home feed. `enabled` rides along so the calendar
 *  learns whether meetings are switched on without a second round-trip to a
 *  project's capabilities endpoint. */
export interface MyMeetingListPage {
	items: Meeting[];
	page_size: number;
	next_cursor?: string | null;
	enabled: boolean;
}

export const MY_MEETINGS_PAGE_SIZE = 200;

/** The caller's meetings across every project inside the inclusive window.
 *  `from`/`to` are RFC3339 instants: the calendar sends browser-local day
 *  boundaries, and an instant keeps them exact instead of rounding to UTC. */
export async function listMyMeetings(opts: {
	from: string;
	to: string;
	cursor?: string;
	pageSize?: number;
}): Promise<MyMeetingListPage> {
	return unwrap<MyMeetingListPage>(
		apiClient.instance.get("/users/me/meetings", {
			params: {
				from: opts.from,
				to: opts.to,
				cursor: opts.cursor,
				page_size: opts.pageSize ?? MY_MEETINGS_PAGE_SIZE,
			},
		}),
	);
}

export function myMeetingsInfiniteQueryOptions(from: string, to: string) {
	return infiniteQueryOptions({
		queryKey: [...meetingQueryKeys.myFeed, from, to] as const,
		queryFn: ({ pageParam }) => listMyMeetings({ from, to, cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (last) => last.next_cursor ?? undefined,
	});
}

/** Every write that can move a meeting off or onto the home calendar has to clear
 *  both the project's own list and the cross-project feed, or the home page keeps
 *  a stale month until reload. */
export function invalidateMeetingFeeds(
	queryClient: QueryClient,
	projectId: string,
): Promise<void> {
	return queryClient.invalidateQueries({
		predicate: (query) => {
			const [root, second, third] = query.queryKey;
			return (
				(root === "projects" && second === projectId && third === "meetings") ||
				(root === "users" && second === "me" && third === "meetings")
			);
		},
	});
}

export function meetingQueryOptions(projectId: string, meetingId: string) {
	return queryOptions({
		queryKey: meetingQueryKeys.detail(projectId, meetingId),
		queryFn: () =>
			unwrap<Meeting>(
				apiClient.instance.get(meetingPath(projectId, meetingId)),
			),
	});
}

export function useMeeting(projectId: string, meetingId: string) {
	return useQuery({
		...meetingQueryOptions(projectId, meetingId),
		enabled: !!projectId && !!meetingId,
		refetchInterval: (query) => {
			const status = query.state.data?.recording_status;
			return status === "starting" ||
				status === "recording" ||
				status === "processing"
				? 5_000
				: false;
		},
	});
}

export function meetingParticipantsQueryOptions(
	projectId: string,
	meetingId: string,
) {
	return queryOptions({
		queryKey: [
			...meetingQueryKeys.detail(projectId, meetingId),
			"participants",
		],
		queryFn: () =>
			unwrap<{ items: MeetingParticipant[] }>(
				apiClient.instance.get(
					`${meetingPath(projectId, meetingId)}/participants`,
				),
			),
	});
}

export function meetingInvitesQueryOptions(
	projectId: string,
	meetingId: string,
) {
	return queryOptions({
		queryKey: [...meetingQueryKeys.detail(projectId, meetingId), "invites"],
		queryFn: () =>
			unwrap<{ items: MeetingInvite[] }>(
				apiClient.instance.get(`${meetingPath(projectId, meetingId)}/invites`),
			),
	});
}

export function meetingAttachmentsQueryOptions(
	projectId: string,
	meetingId: string,
) {
	return queryOptions({
		queryKey: [...meetingQueryKeys.detail(projectId, meetingId), "attachments"],
		queryFn: () =>
			unwrap<{ items: MeetingProtocolAttachment[] }>(
				apiClient.instance.get(
					`${meetingPath(projectId, meetingId)}/protocol-attachments`,
				),
			),
	});
}

export function meetingTranscriptQueryOptions(
	projectId: string,
	meetingId: string,
) {
	return queryOptions({
		queryKey: [...meetingQueryKeys.detail(projectId, meetingId), "transcript"],
		queryFn: () =>
			unwrap<MeetingTranscript>(
				apiClient.instance.get(
					`${meetingPath(projectId, meetingId)}/transcript`,
				),
			),
		enabled: false,
	});
}

export function meetingProtocolQueryOptions(
	projectId: string,
	meetingId: string,
) {
	return queryOptions({
		queryKey: [...meetingQueryKeys.detail(projectId, meetingId), "protocol"],
		queryFn: () =>
			unwrap<MeetingProtocolView>(
				apiClient.instance.get(`${meetingPath(projectId, meetingId)}/protocol`),
			),
	});
}

/**
 * The protocol panel's query. Generation runs in a worker, so a queued or
 * running protocol is polled until it settles.
 */
export function useMeetingProtocol(
	projectId: string,
	meetingId: string,
	enabled: boolean,
) {
	return useQuery({
		...meetingProtocolQueryOptions(projectId, meetingId),
		enabled: enabled && !!projectId && !!meetingId,
		refetchInterval: (query) => {
			const status = query.state.data?.generation_status;
			return status === "queued" || status === "running" ? 3_000 : false;
		},
	});
}

export function protocolTemplatesQueryOptions(projectId: string) {
	return queryOptions({
		queryKey: [...meetingQueryKeys.all(projectId), "protocol-templates"],
		queryFn: () =>
			unwrap<{ items: MeetingProtocolTemplate[] }>(
				apiClient.instance.get(
					`/projects/${projectId}/meeting-protocol-templates`,
				),
			),
	});
}

export function useProtocolTemplates(projectId: string, enabled = true) {
	return useQuery({
		...protocolTemplatesQueryOptions(projectId),
		enabled: enabled && !!projectId,
	});
}

export async function generateMeetingProtocol(
	projectId: string,
	meetingId: string,
	templateId?: string | null,
): Promise<Meeting> {
	return unwrap<Meeting>(
		apiClient.instance.post(
			`${meetingPath(projectId, meetingId)}/protocol/generate`,
			{ template_id: templateId || null },
		),
	);
}

export async function createProtocolTemplate(
	projectId: string,
	input: MeetingProtocolTemplateInput,
): Promise<MeetingProtocolTemplate> {
	return unwrap<MeetingProtocolTemplate>(
		apiClient.instance.post(
			`/projects/${projectId}/meeting-protocol-templates`,
			input,
		),
	);
}

export async function updateProtocolTemplate(
	projectId: string,
	templateId: string,
	input: MeetingProtocolTemplateInput,
): Promise<MeetingProtocolTemplate> {
	return unwrap<MeetingProtocolTemplate>(
		apiClient.instance.patch(
			`/projects/${projectId}/meeting-protocol-templates/${templateId}`,
			input,
		),
	);
}

export async function deleteProtocolTemplate(
	projectId: string,
	templateId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/meeting-protocol-templates/${templateId}`,
	);
}

export async function setDefaultProtocolTemplate(
	projectId: string,
	templateId: string,
): Promise<void> {
	await apiClient.instance.post(
		`/projects/${projectId}/meeting-protocol-templates/${templateId}/default`,
	);
}

export function guestMeetingInviteQueryOptions(token: string) {
	return queryOptions({
		queryKey: ["meeting-invites", token],
		queryFn: () =>
			unwrap<GuestMeetingInvite>(
				apiClient.instance.get(`/meeting-invites/${encodeURIComponent(token)}`),
			),
		retry: false,
	});
}

export async function createMeeting(
	projectId: string,
	payload: CreateMeetingPayload,
): Promise<Meeting> {
	return unwrap<Meeting>(apiClient.instance.post(basePath(projectId), payload));
}

export async function updateMeeting(
	projectId: string,
	meetingId: string,
	payload: Partial<CreateMeetingPayload>,
): Promise<Meeting> {
	return unwrap<Meeting>(
		apiClient.instance.patch(meetingPath(projectId, meetingId), payload),
	);
}

export async function cancelMeeting(
	projectId: string,
	meetingId: string,
): Promise<void> {
	await apiClient.instance.post(`${meetingPath(projectId, meetingId)}/cancel`);
}

export async function deleteMeeting(
	projectId: string,
	meetingId: string,
): Promise<void> {
	await apiClient.instance.delete(meetingPath(projectId, meetingId));
}

export async function joinMeeting(
	projectId: string,
	meetingId: string,
	displayName: string,
): Promise<MeetingJoinResult> {
	return unwrap<MeetingJoinResult>(
		apiClient.instance.post(`${meetingPath(projectId, meetingId)}/join`, {
			display_name: displayName,
		}),
	);
}

export async function joinGuestMeeting(
	token: string,
	displayName: string,
): Promise<MeetingJoinResult> {
	return unwrap<MeetingJoinResult>(
		apiClient.instance.post(
			`/meeting-invites/${encodeURIComponent(token)}/join`,
			{ display_name: displayName },
		),
	);
}

export async function endMeeting(
	projectId: string,
	meetingId: string,
): Promise<void> {
	await apiClient.instance.post(`${meetingPath(projectId, meetingId)}/end`);
}

export async function startRecording(
	projectId: string,
	meetingId: string,
): Promise<Meeting> {
	return unwrap<Meeting>(
		apiClient.instance.post(
			`${meetingPath(projectId, meetingId)}/recording/start`,
		),
	);
}

export async function stopRecording(
	projectId: string,
	meetingId: string,
): Promise<Meeting> {
	return unwrap<Meeting>(
		apiClient.instance.post(
			`${meetingPath(projectId, meetingId)}/recording/stop`,
		),
	);
}

export async function retryTranscription(
	projectId: string,
	meetingId: string,
): Promise<void> {
	await apiClient.instance.post(
		`${meetingPath(projectId, meetingId)}/transcript/retry`,
	);
}

export async function getMeetingTranscript(
	projectId: string,
	meetingId: string,
): Promise<MeetingTranscript> {
	return unwrap<MeetingTranscript>(
		apiClient.instance.get(`${meetingPath(projectId, meetingId)}/transcript`),
	);
}

export async function getMeetingProtocol(
	projectId: string,
	meetingId: string,
): Promise<MeetingProtocolView> {
	return unwrap<MeetingProtocolView>(
		apiClient.instance.get(`${meetingPath(projectId, meetingId)}/protocol`),
	);
}

export async function updateMeetingProtocol(
	projectId: string,
	meetingId: string,
	markdown: string,
): Promise<Meeting> {
	return unwrap<Meeting>(
		apiClient.instance.put(`${meetingPath(projectId, meetingId)}/protocol`, {
			markdown,
		}),
	);
}

export async function attachProtocolToTask(
	projectId: string,
	meetingId: string,
	taskId: string,
	withAudio = false,
): Promise<MeetingProtocolAttachment> {
	return unwrap<MeetingProtocolAttachment>(
		apiClient.instance.post(
			`${meetingPath(projectId, meetingId)}/attach-to-task`,
			{
				task_id: taskId,
				with_audio: withAudio,
			},
		),
	);
}

export async function createMeetingInvite(
	projectId: string,
	meetingId: string,
	payload: {
		kind: MeetingInviteKind;
		member_id?: string;
		guest_name?: string;
		guest_email?: string;
		label?: string;
		max_uses?: number;
	},
): Promise<MeetingInvite> {
	return unwrap<MeetingInvite>(
		apiClient.instance.post(
			`${meetingPath(projectId, meetingId)}/invites`,
			payload,
		),
	);
}

export async function revokeMeetingInvite(
	projectId: string,
	meetingId: string,
	inviteId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`${meetingPath(projectId, meetingId)}/invites/${inviteId}`,
	);
}

export async function respondToMeetingInvite(
	projectId: string,
	meetingId: string,
	inviteId: string,
	accept: boolean,
): Promise<void> {
	await apiClient.instance.post(
		`${meetingPath(projectId, meetingId)}/invites/${inviteId}/respond`,
		{ accept },
	);
}

export async function getMeetingArtifactURL(
	projectId: string,
	meetingId: string,
	kind: "audio" | "protocol",
): Promise<string> {
	const result = await unwrap<{ url: string }>(
		apiClient.instance.get(
			`${meetingPath(projectId, meetingId)}/artifacts/${kind}/download-url`,
		),
	);
	return result.url;
}
