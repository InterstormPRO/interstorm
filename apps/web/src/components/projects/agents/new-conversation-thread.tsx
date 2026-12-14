import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Thread } from "@/components/chat/thread";
import type { ChatMessage } from "@/components/chat/types";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import {
	type AgentConversation,
	conversationQueryOptions,
	createChatDialog,
	createGlobalChatDialog,
	globalConversationQueryOptions,
	resolveAutoAgent,
	resolveGlobalAutoAgent,
	sendChatMessage,
	sendConversationMessage,
	sendGlobalChatMessage,
	sendGlobalConversationMessage,
	startChatSession,
	startGlobalChatSession,
	updateConversationChatMode,
	updateGlobalConversationChatMode,
} from "@/lib/agent-api";
import { useAgentDirectory } from "@/lib/agent-directory";
import type { StagedSend } from "@/lib/chat-attachments-store";
import { useContextInjectionStore } from "@/lib/context-injection-store";
import { useAgentBusyPrompt } from "./agent-busy-dialog";
import {
	AgentPickerContext,
	AgentPickerInline,
	AUTO_AGENT_ID,
	EnvironmentPickerContext,
	EnvironmentPickerInline,
	FolderPickerInline,
	useAgentPicker,
	useEnvironmentPicker,
	useGlobalAgentPicker,
} from "./agent-picker";
import {
	CodeInterpreterBanner,
	CodeInterpreterContext,
	CodeInterpreterToggleInline,
	sandboxEscalatable,
	sandboxUnavailableHintKey,
} from "./code-interpreter";
import { ConversationErrorBox } from "./conversation-error-box";
import {
	chatSessionAccessDeniedKey,
	chatSessionApiErrorMessage,
} from "./conversation-to-thread-messages";
import { useConversationsTab } from "./conversations-tab";

// Shared between the project-scoped Conversations page's blank-composer
// index route and the global one — see conversations-layout.tsx for the
// list+outlet shell this renders inside.
//
// No conversation is selected — landing on the bare "/conversations" route
// directly (via the sidebar nav item or the "New conversation" button)
// always shows this blank composer, never an existing conversation. Renders
// a live assistant-ui Thread with the agent picker docked in the composer
// itself (`ComposerStart`) — same box as the message input, no separate step
// before you can type. Same component used by the floating chat widget.
//
// What sending here actually creates depends on the list the page is showing
// (see conversations-tab.ts): on the "Диалоги" tab a dialog shared with the
// project (or private to the caller outside one), on "runs" the pre-existing
// per-member chat session. The two are told apart by the conversation's
// source_channel, and answered/renamed/deleted through the same routes either
// way, so only this creation call branches.
// The dialog a staged file forced into existence before the first message was
// ever typed (see ThreadProps.attachments' `createDraft`): the bytes need a
// conversation id to be uploaded against, so the composer opens a draft turn
// (dto.CreateChatDialogRequest.Draft / StartChatSessionRequest.Draft — a real
// conversation row, no trigger dispatched) and the opening message then resumes
// it. Held in a ref, not state: both the upload and the send read it, and a send
// can land in the same tick the draft was created.
type DraftConversation = {
	conversation: AgentConversation;
	/** Only a runs-tab chat session replies through
	 *  /agents/:agentId/chat-sessions/:sessionId/messages; a dialog has no session
	 *  of its own and is answered by conversation id. */
	sessionId: string | null;
	agentId: string;
};

export function NewConversationThread({
	projectId,
}: {
	/** Absent for the global Conversations page (home/admin pages, no project). */
	projectId?: string;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const navigate = useNavigate();
	const isDialog = useConversationsTab() === "dialogs";

	// Both hooks are always called (never conditionally, per the rules of
	// hooks) — each internally no-ops its query when disabled, so only the
	// one matching the current scope actually fetches.
	const projectPicker = useAgentPicker(projectId ?? "", {
		enabled: !!projectId,
	});
	const globalPicker = useGlobalAgentPicker({ enabled: !projectId });
	const { agentId, pickerState } = projectId ? projectPicker : globalPicker;

	// Environments are project-scoped only — this hook internally no-ops
	// (via `enabled`) when there's no project, and EnvironmentPickerInline
	// stays invisible whenever its context is unset or empty, so this is
	// fully additive for the global Conversations page.
	const {
		environmentId,
		folderId,
		pickerState: environmentPickerState,
	} = useEnvironmentPicker(projectId ?? "", agentId, {
		enabled: !!projectId,
	});

	const [isSubmitting, setIsSubmitting] = useState(false);
	// Code Interpreter state for a dialog's opening turn. The picker itself
	// only exposes ids and names, so the full agent is resolved through the
	// shared directory query: the toggle switches on only for a chat agent that
	// has no static default environment (an environment-attached turn never
	// escalates — see agent-runner's escalationConfig).
	//
	// "Auto" and an unpicked roster resolve to no agent at all, so the pill's
	// state follows the picker's own list: it stays visible — disabled, with a
	// hint naming what is missing — instead of vanishing until an agent is
	// picked.
	const getAgent = useAgentDirectory(projectId ?? null);
	const selectedAgent = getAgent(agentId);
	// Only a chat agent without a static default environment escalates: an LLM
	// agent already runs in a sandbox on every turn, a provider_cli agent is
	// pinned to its static environment, and an ACP agent runs on the user's own
	// machine. Those keep the pill visible but disabled, with the reason in its
	// tooltip (see sandboxUnavailableHintKey), so a dialog composer never drops
	// the control without saying why.
	const selectionEscalates = sandboxEscalatable(selectedAgent, undefined);
	const [codeInterpreter, setCodeInterpreter] = useState(false);
	useEffect(() => {
		if (!selectionEscalates) setCodeInterpreter(false);
	}, [selectionEscalates]);
	// assistant-ui's onNew rejection isn't caught anywhere in its own
	// send/append chain (ComposerRuntimeCore.send -> handleSend ->
	// ThreadRuntimeCore.append all call the next step unawaited, so a thrown
	// Error here becomes an unhandled promise rejection, not a rendered
	// MessageError — that primitive reads a message's own persisted
	// status.reason==="error", which only a server-confirmed failed turn
	// ever has). Driven by local state and rendered via viewportOverlay
	// instead — the same ConversationErrorBox mechanism already used for
	// conversation.error_message — so a dispatch failure is actually visible
	// rather than silently dropped.
	const [sendError, setSendError] = useState<string | null>(null);

	// Global chat (no projectId) is deliberately open to any authenticated
	// user (see router.go's global chat-session routes); only gate starting a
	// project-scoped conversation, which the backend now requires
	// conversations.write for — a PROJECT_VIEWER (conversations.read only)
	// can land on this route directly (e.g. via the sidebar nav item) even
	// with the "New conversation" button itself hidden elsewhere, so the
	// composer needs its own guard too.
	const { hasProjectPermission } = useProjectPermissions(projectId ?? "");
	const canStartConversation =
		!projectId || hasProjectPermission("conversations:write");
	const { dialog: agentBusyDialog, send: sendWithBusyPrompt } =
		useAgentBusyPrompt();

	const draftRef = useRef<DraftConversation | null>(null);

	// A file can only be uploaded into a conversation that already exists, so
	// staging one on a blank composer creates that conversation first — without
	// dispatching a turn. Returns its id for the store to upload against; the
	// first real message then names the file inside it.
	const createDraft = async (hint: string): Promise<string> => {
		const held = draftRef.current;
		if (held) return held.conversation.id;
		if (!agentId) throw new Error(t("aiChat.selectAgentFirst"));
		// "Auto" picks an agent from the opening message, and there isn't one yet:
		// resolve against what was typed so far, or against the fact that the
		// person is attaching a file, which is the whole of their intent here.
		const question = hint || t("agents.thread.attach.autoHint");
		const resolvedAgentId =
			agentId === AUTO_AGENT_ID
				? projectId
					? (await resolveAutoAgent(projectId, question)).agent_id
					: (await resolveGlobalAutoAgent(question)).agent_id
				: agentId;
		let conversation: AgentConversation;
		if (projectId) {
			if (isDialog) {
				conversation = await createChatDialog(projectId, resolvedAgentId, {
					message: "",
					draft: true,
				});
			} else {
				conversation = (
					await startChatSession(projectId, resolvedAgentId, {
						draft: true,
						...(environmentId ? { environment_id: environmentId } : {}),
						...(folderId ? { folder_id: folderId } : {}),
					})
				).conversation;
			}
		} else if (isDialog) {
			conversation = await createGlobalChatDialog(resolvedAgentId, {
				message: "",
				draft: true,
			});
		} else {
			conversation = (
				await startGlobalChatSession(resolvedAgentId, { draft: true })
			).conversation;
		}
		draftRef.current = {
			conversation,
			// Read back off the row rather than the session payload: every draft
			// path above links the two server-side, and this is the one field name
			// both of them are guaranteed to fill.
			sessionId: conversation.chat_session_id ?? null,
			agentId: resolvedAgentId,
		};
		qc.setQueryData(
			(projectId
				? conversationQueryOptions(projectId, conversation.id)
				: globalConversationQueryOptions(conversation.id)
			).queryKey,
			conversation,
		);
		return conversation.id;
	};

	const onNew = async (text: string, staged?: StagedSend) => {
		const held = draftRef.current;
		if (!agentId && !held) throw new Error(t("aiChat.selectAgentFirst"));
		// Snapshot now (not read again after any await) so a badge staged
		// mid-send can't sneak into this message or get cleared under it.
		const contextItems = useContextInjectionStore.getState().items;
		// Files the composer already uploaded — into the draft above, or into the
		// dialog this page had open. Only ids travel; agent-runner reads bytes.
		const attachmentIds = staged?.attachmentIds ?? [];

		// Guards against a fast double-Enter firing two chat sessions before
		// the first request resolves and this component navigates away.
		setIsSubmitting(true);
		setSendError(null);
		let usedDraft = false;
		try {
			let conversation: AgentConversation;
			if (held) {
				usedDraft = true;
				// A draft was only ever opened to hold a file, so this message is its
				// first turn: resume it instead of starting a second conversation
				// whose attachments would be sitting in the first one.
				if (codeInterpreter && isDialog) {
					// createChatDialog deliberately ignores code_interpreter for a draft
					// (there is no turn to start a sandbox for), so the toggle is
					// applied here — before the message, so the turn runs escalated.
					await (projectId
						? updateConversationChatMode(projectId, held.conversation.id, true)
						: updateGlobalConversationChatMode(held.conversation.id, true));
				}
				conversation = await sendWithBusyPrompt(async (onBusy) => {
					if (held.sessionId) {
						return projectId
							? await sendChatMessage(projectId, held.agentId, held.sessionId, {
									message: text,
									contextItems,
									on_busy: onBusy,
									attachment_ids: attachmentIds,
								})
							: await sendGlobalChatMessage(held.sessionId, {
									message: text,
									contextItems,
									on_busy: onBusy,
									attachment_ids: attachmentIds,
								});
					}
					if (projectId) {
						await sendConversationMessage(
							projectId,
							held.conversation.id,
							text,
							contextItems,
							onBusy,
							attachmentIds,
						);
					} else {
						await sendGlobalConversationMessage(
							held.conversation.id,
							text,
							contextItems,
							onBusy,
							attachmentIds,
						);
					}
					return held.conversation;
				});
				draftRef.current = null;
			} else {
				// "Auto" isn't a real agent — resolve it to one via Jev, based on
				// this opening message, before starting the session. Any failure
				// here (e.g. no agents to choose from) surfaces through the same
				// catch block below as an ordinary send failure.
				const resolvedAgentId =
					agentId === AUTO_AGENT_ID
						? projectId
							? (await resolveAutoAgent(projectId, text)).agent_id
							: (await resolveGlobalAutoAgent(text)).agent_id
						: agentId;
				if (projectId) {
					if (isDialog) {
						// A dialog's environment is resolved server-side from the agent's
						// own defaults (see agent.CreateChatDialog), so the
						// environment/folder pickers are only offered for chat sessions.
						conversation = await sendWithBusyPrompt((onBusy) =>
							createChatDialog(projectId, resolvedAgentId, {
								message: text,
								contextItems,
								...(codeInterpreter ? { code_interpreter: true } : {}),
								on_busy: onBusy,
							}),
						);
					} else {
						const result = await sendWithBusyPrompt((onBusy) =>
							startChatSession(projectId, resolvedAgentId, {
								message: text,
								...(environmentId ? { environment_id: environmentId } : {}),
								...(folderId ? { folder_id: folderId } : {}),
								contextItems,
								on_busy: onBusy,
							}),
						);
						conversation = result.conversation;
					}
				} else if (isDialog) {
					conversation = await sendWithBusyPrompt((onBusy) =>
						createGlobalChatDialog(resolvedAgentId, {
							message: text,
							contextItems,
							...(codeInterpreter ? { code_interpreter: true } : {}),
							on_busy: onBusy,
						}),
					);
				} else {
					const result = await sendWithBusyPrompt((onBusy) =>
						startGlobalChatSession(resolvedAgentId, {
							message: text,
							contextItems,
							on_busy: onBusy,
						}),
					);
					conversation = result.conversation;
				}
			}
			useContextInjectionStore.getState().clear();
			if (!usedDraft) {
				// Seed the cache before navigating. A draft is skipped: it was seeded
				// when it was created, and by now the row is running, so re-seeding the
				// pre-send copy would put a stale status back on screen.
				qc.setQueryData(
					(projectId
						? conversationQueryOptions(projectId, conversation.id)
						: globalConversationQueryOptions(conversation.id)
					).queryKey,
					conversation,
				);
			}
			// Covers both lists on this page — see dialogsQueryOptions's
			// deliberately shared key prefix.
			void qc.invalidateQueries({
				queryKey: projectId
					? ["projects", projectId, "conversations"]
					: ["global-chat", "conversations"],
			});
			navigate(
				projectId
					? {
							to: "/projects/$projectId/conversations/$conversationId",
							params: { projectId, conversationId: conversation.id },
						}
					: {
							to: "/conversations/$conversationId",
							params: { conversationId: conversation.id },
						},
			);
		} catch (err) {
			const key = chatSessionAccessDeniedKey(err);
			if (key) {
				setSendError(t(key));
				return;
			}
			// Any other client error the API explained: show its message instead
			// of dropping it as an unhandled rejection the person never sees.
			const apiMessage = chatSessionApiErrorMessage(err);
			if (apiMessage) {
				setSendError(apiMessage);
				return;
			}
			throw err;
		} finally {
			setIsSubmitting(false);
		}
	};

	const messages: ChatMessage[] = [];

	return (
		<AgentPickerContext.Provider value={pickerState}>
			<EnvironmentPickerContext.Provider value={environmentPickerState}>
				<CodeInterpreterContext.Provider
					value={
						isDialog
							? {
									enabled: codeInterpreter,
									onToggle: setCodeInterpreter,
									disabled: isSubmitting || !selectionEscalates,
									hint: selectionEscalates
										? undefined
										: t(sandboxUnavailableHintKey(selectedAgent)),
								}
							: null
					}
				>
					<Thread
						messages={messages}
						isRunning={false}
						disabled={!canStartConversation}
						onSend={onNew}
						sendDisabled={!canStartConversation || !agentId || isSubmitting}
						components={{
							ComposerStart: isDialog
								? DialogComposerStartRow
								: ComposerStartRow,
						}}
						composerBanner={<CodeInterpreterBanner />}
						viewportOverlay={
							sendError ? (
								<ConversationErrorBox message={sendError} />
							) : undefined
						}
						attachments={{
							// Attaching a file is part of taking part in the dialog, so the
							// same gate that lets this composer start one lets it upload.
							projectId: projectId ?? null,
							conversationId: null,
							canUpload: canStartConversation,
							shared: !!projectId,
							createDraft,
							// This composer never holds a conversation id of its own, so the
							// tray is what tells the person which agent the draft it creates
							// will be pinned to.
							agentAutoPicked: pickerState.autoSelected,
						}}
					/>
				</CodeInterpreterContext.Provider>
			</EnvironmentPickerContext.Provider>
			{agentBusyDialog}
		</AgentPickerContext.Provider>
	);
}

// ComposerStart takes no props (see AgentPickerInline's doc comment), so the
// agent, environment, and folder pickers are docked side by side in one
// small wrapper rather than passing separate component slots through
// assistant-ui.
function ComposerStartRow() {
	return (
		<div className="flex items-center gap-1.5">
			<AgentPickerInline />
			<EnvironmentPickerInline />
			<FolderPickerInline />
		</div>
	);
}

// A dialog's static environment (and folder) is picked server-side from the
// agent's defaults, so the project environment/folder pickers would be a lie
// there — a dialog composer offers the agent picker plus the sandbox toggle.
function DialogComposerStartRow() {
	return (
		<div className="flex items-center gap-1.5">
			<AgentPickerInline />
			<CodeInterpreterToggleInline />
		</div>
	);
}
