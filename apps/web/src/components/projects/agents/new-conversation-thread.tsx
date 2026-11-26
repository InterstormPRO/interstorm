import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useState } from "react";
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
	startChatSession,
	startGlobalChatSession,
} from "@/lib/agent-api";
import { useAgentDirectory } from "@/lib/agent-directory";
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

	const onNew = async (text: string) => {
		if (!agentId) throw new Error(t("aiChat.selectAgentFirst"));
		// Snapshot now (not read again after any await) so a badge staged
		// mid-send can't sneak into this message or get cleared under it.
		const contextItems = useContextInjectionStore.getState().items;

		// Guards against a fast double-Enter firing two chat sessions before
		// the first request resolves and this component navigates away.
		setIsSubmitting(true);
		setSendError(null);
		try {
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
				let conversation: AgentConversation;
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
				useContextInjectionStore.getState().clear();
				qc.setQueryData(
					conversationQueryOptions(projectId, conversation.id).queryKey,
					conversation,
				);
				// Covers both lists on this page — see dialogsQueryOptions's
				// deliberately shared key prefix.
				void qc.invalidateQueries({
					queryKey: ["projects", projectId, "conversations"],
				});
				navigate({
					to: "/projects/$projectId/conversations/$conversationId",
					params: { projectId, conversationId: conversation.id },
				});
			} else {
				let conversation: AgentConversation;
				if (isDialog) {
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
				useContextInjectionStore.getState().clear();
				qc.setQueryData(
					globalConversationQueryOptions(conversation.id).queryKey,
					conversation,
				);
				void qc.invalidateQueries({
					queryKey: ["global-chat", "conversations"],
				});
				navigate({
					to: "/conversations/$conversationId",
					params: { conversationId: conversation.id },
				});
			}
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
