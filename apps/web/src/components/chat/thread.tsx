"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
	ArrowUpIcon,
	CheckIcon,
	CopyIcon,
	DownloadIcon,
	ListChecksIcon,
	MoreHorizontalIcon,
	PaperclipIcon,
	RotateCcwIcon,
	SquareIcon,
	TriangleAlertIcon,
} from "lucide-react";
import {
	type ComponentType,
	type FC,
	type KeyboardEvent,
	type ReactNode,
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { useTranslation } from "react-i18next";
import {
	type ArtifactsTaskLink,
	AttachmentCards,
} from "@/components/chat/attachment-cards";
import { StagedAttachmentRow } from "@/components/chat/attachment-row";
import { ChatProvider } from "@/components/chat/chat-context";
import {
	ContextInjectionRow,
	ContextItemReadOnlyRow,
} from "@/components/chat/context-injection";
import { MarkdownText } from "@/components/chat/markdown-text";
import { ReasoningGroup } from "@/components/chat/reasoning";
import { SourcesBlock, SourcesProvider } from "@/components/chat/sources";
import { AskGroupCard, ToolFallback } from "@/components/chat/tool-fallback";
import { ToolGroup } from "@/components/chat/tool-group";
import { TooltipIconButton } from "@/components/chat/tooltip-icon-button";
import {
	type ChatMessage,
	type ChatPart,
	type ChatToolCallPart,
	toolCallStatus,
} from "@/components/chat/types";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { Button } from "@/components/ui/button";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
	InputGroup,
	InputGroupAddon,
	InputGroupTextarea,
} from "@/components/ui/input-group";
import { Message, MessageContent } from "@/components/ui/message";
import {
	MessageScroller,
	MessageScrollerButton,
	MessageScrollerContent,
	MessageScrollerItem,
	MessageScrollerProvider,
	MessageScrollerViewport,
} from "@/components/ui/message-scroller";
import { Spinner } from "@/components/ui/spinner";
import { useRegenerateTurn } from "@/hooks/use-regenerate-turn";
import { getAnnotation } from "@/lib/annotation-api";
import { matchAnnotationLinkOnly } from "@/lib/annotation-link";
import {
	type AskAnswer,
	isAskQuestionTool,
	parseAskAnswers,
	parseAskQuestionsFromCall,
	splitAskAnswers,
} from "@/lib/ask-question";
import {
	type ArtifactProblem,
	type ChatAttachment,
	formatAttachmentSize,
	namePastedFile,
	parseArtifactProblem,
	parseAttachmentIds,
	parseChatAttachments,
	pastedFilesForTray,
} from "@/lib/chat-attachments";
import type { StagedSend, StageFilesInput } from "@/lib/chat-attachments-store";
import { useChatAttachmentsStore } from "@/lib/chat-attachments-store";
import { linkCitations, parseChatSources } from "@/lib/chat-sources";
import { copyToClipboard } from "@/lib/clipboard";
import {
	composerDraftKey,
	loadComposerDraft,
	saveComposerDraft,
} from "@/lib/composer-draft";
import { useContextInjectionStore } from "@/lib/context-injection-store";
import { parseContextItems } from "@/lib/context-items";
import {
	ATTACHMENT_FALLBACK_LIMITS,
	attachmentLimitsQueryOptions,
	type ConversationUploadScope,
	conversationAttachmentsQueryKey,
	conversationAttachmentsQueryOptions,
	conversationAttachmentToChatAttachment,
} from "@/lib/conversation-upload-api";
import { excerptOf } from "@/lib/mention-api";
import { cn } from "@/lib/utils";

/** Optional slot overrides for the thread. */
export type ThreadComponents = {
	Welcome?: ComponentType | undefined;
	/** Rendered at the start of the composer's action row (left of the send
	 * control) — e.g. an agent picker shown inline while starting a new chat. */
	ComposerStart?: ComponentType | undefined;
};

/**
 * What the composer needs to offer a file from the person's own disk. The
 * dialog's other attachments (the agent's artifacts) need nothing here: they are
 * already resolved through `conversationId`.
 */
export type ThreadAttachments = {
	/** Whose conversation routes the upload uses — null is the workspace's. */
	projectId: string | null;
	/** The dialog the files go into, null while it does not exist yet. */
	conversationId: string | null;
	/** The reader may put files into this dialog (`conversations:write`, or
	 *  ownership of their own chat). False hides the control entirely. */
	canUpload: boolean;
	/** Project dialogs are readable by the whole team, so the tray says so
	 *  before the bytes leave the machine rather than after. */
	shared?: boolean | undefined;
	/** True when the agent about to be named by `createDraft` is the picker's
	 *  own default rather than one the reader clicked. Uploading fixes the agent
	 *  for the dialog's whole lifetime, so that has to be said out loud instead of
	 *  discovered after the fact. */
	agentAutoPicked?: boolean | undefined;
	/** Makes the dialog to upload into when `conversationId` is null, without
	 *  dispatching a turn (the draft-dialog contract, see
	 *  dto.CreateChatDialogRequest.Draft): the first message of a brand-new
	 *  dialog still has to name files that already live somewhere. Receives the
	 *  text typed so far, which is what an "Auto" agent pick has to resolve
	 *  itself against before there is a message to send. */
	createDraft?: ((hint: string) => Promise<string>) | undefined;
};

/** How to replay this dialog's last turn, once the thread knows which dialog it
 *  is and that the reader may post to it. Absent otherwise — a brand-new draft
 *  has no turn to replay, a viewer has no write right. */
type ThreadTurnReplay = {
	run: () => void;
	pending: boolean;
};

export type ThreadProps = {
	messages: readonly ChatMessage[];
	/** The agent is mid-turn: shows the working indicator and a stop button. */
	isRunning: boolean;
	/** No composer at all (the viewer cannot reply). */
	disabled?: boolean | undefined;
	/** The composer is shown but sending is blocked. */
	sendDisabled?: boolean | undefined;
	/** Sends the typed text as the user's next message. `staged` names the files
	 *  the composer uploaded for this turn, plus the draft dialog it had to
	 *  create to hold them — absent when nothing went along. */
	onSend: (text: string, staged?: StagedSend) => Promise<void> | void;
	onCancel?: (() => Promise<void> | void) | undefined;
	components?: ThreadComponents | undefined;
	/** Offered only where the composer may take a file from disk. */
	attachments?: ThreadAttachments | undefined;
	/** Rendered inside the viewport, above the messages. */
	viewportHeader?: ReactNode | undefined;
	/** Rendered inside the viewport, below the messages. */
	viewportOverlay?: ReactNode | undefined;
	/** Rendered above the composer's input, inside the composer column — e.g.
	 * the Code Interpreter "answers are executed and verified" strip. */
	composerBanner?: ReactNode | undefined;
	/**
	 * "bottom" gives classic chat behaviour: opens on the newest message and
	 * stays pinned there while the reader is at the bottom. "top" anchors each
	 * new user message at the top of the viewport.
	 */
	turnAnchor?: "top" | "bottom" | undefined;
	/**
	 * Whether the sandbox/session backing this thread is confirmed ready to
	 * run a turn. Governs the empty-message indicator's wording: "setting up
	 * your environment" beforehand, "thinking" after. Defaults to `false`
	 * (the more conservative reading).
	 */
	environmentReady?: boolean | undefined;
	/**
	 * Overrides the empty-message working indicator's wording outright (e.g.
	 * "raising the sandbox…" for a Code Interpreter turn). Ignored once the
	 * message has any content.
	 */
	pendingLabel?: string | undefined;
	/**
	 * Where the artifact cards under a reply can be attached: the conversation
	 * they were produced in and the task it was started from. Absent for a
	 * global chat (no project) or a reader without tasks:write.
	 */
	artifactTaskLink?: ArtifactsTaskLink | undefined;
};

export const Thread: FC<ThreadProps> = ({
	messages,
	isRunning,
	disabled = false,
	sendDisabled = false,
	onSend,
	onCancel,
	components,
	viewportHeader,
	viewportOverlay,
	composerBanner,
	turnAnchor = "top",
	environmentReady = false,
	pendingLabel,
	artifactTaskLink,
	attachments,
}) => {
	const { Welcome = ThreadWelcome, ComposerStart } = components ?? {};
	const isEmpty = messages.length === 0;

	// A run that has started but produced nothing assistant-authored yet
	// (queued conversation, sandbox still spinning up) still needs a message to
	// hang the "working" indicator on.
	const needsPlaceholder =
		isRunning && messages[messages.length - 1]?.role !== "assistant";

	const lastMessageId = messages[messages.length - 1]?.id;
	const chat = useMemo(
		() => ({ isRunning, lastMessageId, send: onSend }),
		[isRunning, lastMessageId, onSend],
	);
	// Which ask cards the person already answered, and which one is still open.
	const { answersAfter, lastAskIndex } = useAskAnswerState(messages);

	// A user turn carries only the ids of the files attached to it, so its cards
	// are resolved here against the dialog's own file list — which also survives
	// a reload, because the ids are persisted on the event.
	const projectId = attachments?.projectId ?? null;
	const fileConversationId = attachments?.conversationId ?? null;
	const scope = useMemo<ConversationUploadScope>(
		() => ({ projectId }),
		[projectId],
	);
	// A chat nobody attached a file to never asks for the list. The optimistic
	// message names the same ids, so a send turns this on before its echo lands.
	const mentionsFiles = useMemo(
		() =>
			messages.some(
				(message) =>
					message.role === "user" &&
					parseAttachmentIds(message.metadata?.custom?.attachmentIds).length >
						0,
			),
		[messages],
	);
	const fileList = useQuery(
		conversationAttachmentsQueryOptions(
			scope,
			fileConversationId,
			attachments !== undefined && mentionsFiles,
		),
	);
	const attachmentIndex = useMemo(() => {
		const map = new Map<string, ChatAttachment>();
		for (const dto of fileList.data ?? []) {
			map.set(dto.id, conversationAttachmentToChatAttachment(dto, scope));
		}
		return map;
	}, [fileList.data, scope]);

	// Replay of the last turn needs the same two facts the upload tray already
	// carries — which dialog this is, and whether the reader may post to it (a
	// reply and a regenerate are gated by one and the same `conversations:write`,
	// or by ownership in a workspace chat). Keyed off the primitive fields so a
	// surface passing a fresh `attachments` literal every render doesn't recreate
	// the target, and with it the callback, every render.
	const canRegenerate =
		!!fileConversationId && attachments?.canUpload === true && !disabled;
	const regenerateTarget = useMemo(
		() =>
			canRegenerate && fileConversationId
				? { projectId, conversationId: fileConversationId }
				: null,
		[canRegenerate, projectId, fileConversationId],
	);
	const { regenerate, isPending: regenerating } =
		useRegenerateTurn(regenerateTarget);
	const replay = useMemo<ThreadTurnReplay | undefined>(
		() =>
			canRegenerate ? { run: regenerate, pending: regenerating } : undefined,
		[canRegenerate, regenerate, regenerating],
	);

	return (
		<ChatProvider value={chat}>
			<MessageScrollerProvider
				defaultScrollPosition={turnAnchor === "top" ? "last-anchor" : "end"}
				// "bottom" is classic chat behaviour: stay pinned to the tail while
				// the reader is there. Without autoScroll the scroller never follows
				// content that arrives after a one-shot scrollToEnd (a sent message
				// and its reply land later), leaving the viewport behind.
				autoScroll={turnAnchor === "bottom"}
			>
				<div
					className="bg-background @container flex h-full flex-col text-sm"
					style={{ ["--thread-max-width" as string]: "44rem" }}
				>
					<MessageScroller className="flex-1">
						<MessageScrollerViewport preserveScrollOnPrepend>
							<MessageScrollerContent
								className={cn(
									"mx-auto w-full max-w-(--thread-max-width) px-4",
									isEmpty ? "justify-center" : "pt-4",
								)}
							>
								{isEmpty && <Welcome />}
								{viewportHeader}
								{messages.map((message, index) => (
									<MessageScrollerItem
										key={message.id}
										messageId={message.id}
										scrollAnchor={message.role === "user"}
									>
										{message.role === "user" ? (
											<UserMessage
												message={message}
												attachmentIndex={attachmentIndex}
												taskLink={artifactTaskLink}
											/>
										) : (
											<AssistantMessage
												message={message}
												isLast={index === messages.length - 1}
												environmentReady={environmentReady}
												pendingLabel={pendingLabel}
												artifactTaskLink={artifactTaskLink}
												replay={replay}
												askAnswers={answersAfter[index]}
												askActive={index === lastAskIndex}
											/>
										)}
									</MessageScrollerItem>
								))}
								{needsPlaceholder && (
									<MessageScrollerItem messageId="__pending__">
										<AssistantMessage
											message={PENDING_MESSAGE}
											isLast
											environmentReady={environmentReady}
											pendingLabel={pendingLabel}
										/>
									</MessageScrollerItem>
								)}
								{viewportOverlay}
							</MessageScrollerContent>
						</MessageScrollerViewport>
						<ThreadScrollToBottom />
					</MessageScroller>

					{!disabled && (
						<div
							className={cn(
								"mx-auto w-full max-w-(--thread-max-width) px-4 pt-2 pb-4",
							)}
						>
							<Composer
								isRunning={isRunning}
								sendDisabled={sendDisabled}
								onSend={onSend}
								onCancel={onCancel}
								ComposerStart={ComposerStart}
								banner={composerBanner}
								attachments={attachments}
								scope={scope}
							/>
						</div>
					)}
				</div>
			</MessageScrollerProvider>
		</ChatProvider>
	);
};

const PENDING_MESSAGE: ChatMessage = {
	id: "__pending__",
	role: "assistant",
	status: "running",
	content: [],
};

const ThreadScrollToBottom: FC = () => {
	const { t } = useTranslation("projects");
	return (
		<MessageScrollerButton
			direction="end"
			size="sm"
			className="rounded-full text-xs shadow-md"
		>
			<span>{t("agents.thread.scrollToBottom")}</span>
		</MessageScrollerButton>
	);
};

const ThreadWelcome: FC = () => {
	const { t } = useTranslation("projects");
	return (
		<div className="mb-6 flex flex-col items-center px-4 text-center">
			<h1 className="fade-in slide-in-from-bottom-1 animate-in fill-mode-both text-2xl font-semibold duration-200">
				{t("agents.thread.welcomeHeading")}
			</h1>
		</div>
	);
};

// ── Composer ────────────────────────────────────────────────────────────────

/** Recognizes a comment-detail-page link (copied via the extension's pin
 * popover or the comment detail page's own Copy button — see
 * lib/annotation-link.ts) pasted into the message box and attaches it as
 * context instead of letting the raw URL be typed in.
 *
 * Uses the projectId parsed out of the pasted link itself, not the
 * currently open project — a pasted link may point to a different project,
 * and the global chat surface has no project route param at all. If the
 * background fetch fails (annotation deleted, network error), the paste is
 * simply a no-op rather than falling back to inserting the raw text.
 *
 * Uses matchAnnotationLinkOnly, not a substring search: preventDefault()
 * discards the entire pasted text in favor of attaching context, so this
 * must only fire when the paste is nothing but the link — otherwise text
 * around the link would be silently dropped. */
function handleComposerPaste(
	event: React.ClipboardEvent<HTMLTextAreaElement>,
): void {
	const text = event.clipboardData.getData("text/plain");
	const match = matchAnnotationLinkOnly(text);
	if (!match) return;
	event.preventDefault();
	getAnnotation(
		match.projectId,
		match.environmentId,
		match.portForwardId,
		match.annotationId,
	)
		.then((annotation) => {
			useContextInjectionStore.getState().add({
				type: "annotation",
				id: annotation.id,
				title: excerptOf(annotation.body),
				projectId: match.projectId,
			});
		})
		.catch(() => {
			// Nothing to recover here -- see doc comment above.
		});
}

/**
 * Keeps whatever is typed in the composer until it is sent, so a reload the
 * app cannot avoid — an expired session bouncing through the login/SSO flow
 * and back to the same URL — restores the message instead of throwing away
 * work that was never submitted (see lib/composer-draft.ts for the storage).
 * Attached context chips are not restored: that store is memory-only.
 */
function useComposerDraft(text: string, setText: (text: string) => void) {
	// Fixed at mount: a composer that outlives an SPA navigation (the project
	// float, a reused conversation view) keeps writing to the page it was
	// mounted on, rather than copying its live text onto every page it passes.
	const key = useRef(composerDraftKey(window.location.pathname)).current;
	// Restoring must happen before the first persist, or an empty first render
	// deletes the very draft it is meant to bring back.
	const restored = useRef(false);

	useEffect(() => {
		if (!restored.current) {
			restored.current = true;
			const saved = loadComposerDraft(key);
			if (saved && !text) {
				setText(saved);
				return;
			}
		}
		saveComposerDraft(key, text);
	}, [key, text, setText]);
}

const Composer: FC<{
	isRunning: boolean;
	sendDisabled: boolean;
	onSend: (text: string, staged?: StagedSend) => Promise<void> | void;
	onCancel: (() => Promise<void> | void) | undefined;
	ComposerStart: ComponentType | undefined;
	banner: ReactNode;
	attachments: ThreadAttachments | undefined;
	scope: ConversationUploadScope;
}> = ({
	isRunning,
	sendDisabled,
	onSend,
	onCancel,
	ComposerStart,
	banner,
	attachments,
	scope,
}) => {
	const { t } = useTranslation("projects");
	const [text, setText] = useState("");
	const [dragging, setDragging] = useState(false);
	const textareaRef = useRef<HTMLTextAreaElement>(null);
	const fileInputRef = useRef<HTMLInputElement>(null);
	// Depth instead of enter/leave: crossing a child of the input group fires a
	// leave, which would blank the drop overlay mid-drag.
	const dragDepth = useRef(0);
	// The text as of right now, for the draft creation an upload may trigger.
	// A ref, so staging a file does not depend on the composer's keystrokes.
	const textRef = useRef("");
	textRef.current = text;
	const queryClient = useQueryClient();
	useComposerDraft(text, setText);

	const canUpload = attachments?.canUpload === true;
	// The policy is only wanted in order to refuse a file before its bytes leave
	// the machine; the server enforces the same numbers either way, so a failed
	// read of it must not cost the person the button.
	const limits = useQuery({
		...attachmentLimitsQueryOptions,
		enabled: canUpload,
	});
	const policy = limits.data ?? ATTACHMENT_FALLBACK_LIMITS;

	// The tray belongs to exactly one dialog. One that does not exist yet is
	// keyed by the surface that would create it, so switching chats (or
	// remounting the composer) cannot carry a previous dialog's files along.
	const targetKey = attachments
		? (attachments.conversationId ?? `new:${scope.projectId ?? "global"}`)
		: null;
	useEffect(() => {
		if (targetKey === null) return;
		useChatAttachmentsStore.getState().bind(targetKey, scope.projectId);
	}, [targetKey, scope.projectId]);
	// A tray left behind would point at a dialog the next composer may not be
	// able to write into at all.
	useEffect(() => () => useChatAttachmentsStore.getState().reset(), []);

	const staged = useChatAttachmentsStore((state) => state.items);
	const uploading = staged.some((item) => item.status === "uploading");
	const canSend = text.trim().length > 0 && !sendDisabled && !uploading;

	// What the staging needs: the policy, the dialog, and how to make one when the
	// surface has none yet. Built by a function rather than a memo because a retry
	// of one chip reads them at the moment it is clicked, not when the composer
	// rendered — the policy may have been refreshed in between.
	const stageInput = useCallback(
		(): StageFilesInput | null =>
			attachments
				? {
						limits: policy,
						conversationId: attachments.conversationId,
						createConversation: async () => {
							if (!attachments.createDraft) {
								throw new Error("no dialog to upload the file into");
							}
							return attachments.createDraft(textRef.current.trim());
						},
					}
				: null,
		[attachments, policy],
	);

	/** A finished or abandoned upload changes what the dialog holds, so the thread
	 *  gets refetched: the transcript turns the ids it names back into cards. */
	const refreshDialogFiles = useCallback(() => {
		queryClient.invalidateQueries({
			queryKey: conversationAttachmentsQueryKey(
				scope,
				useChatAttachmentsStore.getState().conversationId,
			),
		});
	}, [queryClient, scope]);

	const stageFiles = useCallback(
		(files: File[]) => {
			const input = stageInput();
			if (!input || files.length === 0) return;
			void (async () => {
				await useChatAttachmentsStore.getState().addFiles(files, input);
				refreshDialogFiles();
			})();
		},
		[stageInput, refreshDialogFiles],
	);

	// Sends one refused chip again. The store resumes a direct upload from the
	// parts the object store already acknowledged, so retrying a 50 MiB file that
	// broke near the end costs the tail of it, not the whole transfer.
	const retryStaged = useCallback(
		(key: string) => {
			const input = stageInput();
			if (!input) return;
			void (async () => {
				await useChatAttachmentsStore.getState().retry(key, input);
				refreshDialogFiles();
			})();
		},
		[stageInput, refreshDialogFiles],
	);

	// "Request a plan" is a directive, not an API call (phase 4.8): it appends
	// the artifact-builder instruction to whatever the reader already typed, so
	// the request reaches the model as their own message. See the bundled
	// `artifact-builder` skill in services/api's bundledskills.
	const insertPlanDirective = useCallback(() => {
		const directive = t("agents.thread.requestPlanDirective");
		setText((current) => {
			const trimmed = current.trimEnd();
			return trimmed ? `${trimmed}\n\n${directive}` : directive;
		});
		textareaRef.current?.focus();
	}, [t]);

	const submit = useCallback(() => {
		const value = text.trim();
		// Sending while a file is still going up would silently drop it from the
		// turn, which is the one outcome the tray exists to prevent.
		if (!value || sendDisabled || uploading) return;
		const store = useChatAttachmentsStore.getState();
		const attachmentIds = store.readyIds();
		// A draft dialog must be named even when every upload of the batch
		// failed: otherwise the message starts a second dialog and leaves the
		// empty first one orphaned in the list.
		const carried =
			attachmentIds.length > 0 || store.isDraft
				? { attachmentIds, conversationId: store.conversationId }
				: undefined;
		setText("");
		// A rejected send is the caller's to report (each surface renders its own
		// error box); swallowing here keeps it from becoming an unhandled
		// rejection. The tray is emptied only once the message actually went out,
		// so a failed send can be retried with its files still attached.
		void Promise.resolve(onSend(value, carried))
			.then(() => {
				if (!carried) return;
				const leftover = useChatAttachmentsStore
					.getState()
					.items.filter((item) => item.status !== "ready")
					.map((item) => item.key);
				store.discard([...carried.attachmentIds, ...leftover]);
			})
			.catch(() => {});
	}, [text, sendDisabled, uploading, onSend]);

	const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
		// Never send mid-IME-composition (Enter confirms the candidate).
		if (e.nativeEvent.isComposing || e.key !== "Enter" || e.shiftKey) return;
		e.preventDefault();
		if (!isRunning) submit();
	};

	/** Files on the clipboard mean a screenshot or a copied file, and those go to
	 *  the tray. A text paste keeps its existing meaning (an annotation link). */
	const onPaste = (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
		const files = pastedFilesForTray(event.clipboardData, canUpload);
		if (files.length > 0) {
			event.preventDefault();
			stageFiles(files.map(namePastedFile));
			return;
		}
		handleComposerPaste(event);
	};

	const hasFiles = (dataTransfer: DataTransfer) =>
		Array.from(dataTransfer.types).includes("Files");

	const onDragEnter = (event: React.DragEvent<HTMLDivElement>) => {
		if (!canUpload || !hasFiles(event.dataTransfer)) return;
		event.preventDefault();
		dragDepth.current += 1;
		setDragging(true);
	};

	const onDragLeave = () => {
		dragDepth.current = Math.max(0, dragDepth.current - 1);
		if (dragDepth.current === 0) setDragging(false);
	};

	const onDrop = (event: React.DragEvent<HTMLDivElement>) => {
		dragDepth.current = 0;
		setDragging(false);
		if (!canUpload || !hasFiles(event.dataTransfer)) return;
		event.preventDefault();
		stageFiles(Array.from(event.dataTransfer.files).map(namePastedFile));
	};

	return (
		<div className="flex w-full flex-col gap-2">
			<ContextInjectionRow />
			{banner}
			{attachments ? (
				<StagedAttachmentRow
					scope={scope}
					shared={attachments.shared === true}
					// Only while the dialog still has to be created: once it exists, the
					// agent is already chosen and saying so is just noise.
					agentAutoPicked={
						attachments.agentAutoPicked === true && !attachments.conversationId
					}
					onRetry={retryStaged}
				/>
			) : null}
			<InputGroup
				className="rounded-xl bg-muted/30 shadow-sm dark:bg-muted/30"
				onDragEnter={onDragEnter}
				onDragOver={canUpload ? (event) => event.preventDefault() : undefined}
				onDragLeave={canUpload ? onDragLeave : undefined}
				onDrop={onDrop}
			>
				<InputGroupTextarea
					ref={textareaRef}
					value={text}
					onChange={(e) => setText(e.target.value)}
					onKeyDown={onKeyDown}
					onPaste={onPaste}
					placeholder={t("agents.thread.composerPlaceholder")}
					aria-label={t("agents.thread.messageInputAriaLabel")}
					className="max-h-32 min-h-10 px-3 py-2.5 text-sm"
					rows={1}
					autoFocus
					enterKeyHint="send"
				/>
				{dragging ? (
					<div className="bg-background/85 pointer-events-none absolute inset-0 z-10 flex items-center justify-center rounded-xl border-2 border-dashed border-ring text-xs font-medium text-muted-foreground">
						{t("agents.thread.attach.dropHere")}
					</div>
				) : null}
				<InputGroupAddon align="block-end" className="justify-between">
					<div className="flex min-w-0 items-center gap-1">
						{canUpload ? (
							<Button
								type="button"
								variant="ghost"
								size="sm"
								className="text-muted-foreground"
								onClick={() => fileInputRef.current?.click()}
								aria-label={t("agents.thread.attach.button")}
							>
								<PaperclipIcon />
								<span className="hidden sm:inline">
									{t("agents.thread.attach.button")}
								</span>
							</Button>
						) : null}
						{ComposerStart ? <ComposerStart /> : null}
						<Button
							type="button"
							variant="ghost"
							size="sm"
							className="text-muted-foreground"
							onClick={insertPlanDirective}
							aria-label={t("agents.thread.requestPlan")}
						>
							<ListChecksIcon />
							<span className="hidden sm:inline">
								{t("agents.thread.requestPlan")}
							</span>
						</Button>
					</div>
					{isRunning ? (
						<Button
							type="button"
							size="icon-sm"
							className="rounded-full"
							aria-label={t("agents.thread.stopGeneratingAriaLabel")}
							onClick={() => void onCancel?.()}
							disabled={!onCancel}
						>
							<SquareIcon className="fill-current" />
						</Button>
					) : (
						<TooltipIconButton
							tooltip={
								uploading
									? t("agents.thread.attach.waitingForUpload")
									: t("agents.thread.sendMessage")
							}
							side="bottom"
							type="button"
							size="icon-sm"
							className="rounded-full"
							aria-label={t("agents.thread.sendMessage")}
							onClick={submit}
							disabled={!canSend}
						>
							<ArrowUpIcon />
						</TooltipIconButton>
					)}
				</InputGroupAddon>
			</InputGroup>
			{canUpload ? (
				// Outside the input group on purpose: the group's own click handler
				// focuses the first `input` it finds, which would be this one.
				<input
					ref={fileInputRef}
					type="file"
					multiple
					hidden
					onChange={(event) => {
						const picked = Array.from(event.target.files ?? []);
						// Cleared first: choosing the same file twice must stage it again,
						// and a stale value reports nothing changed.
						event.target.value = "";
						stageFiles(picked);
					}}
				/>
			) : null}
		</div>
	);
};

// ── Messages ────────────────────────────────────────────────────────────────

const UserMessage: FC<{
	message: ChatMessage;
	/** The dialog's files by id: the turn names only ids, so the cards are put
	 *  back together here (and disappear once the list says a file is gone). */
	attachmentIndex?: Map<string, ChatAttachment> | undefined;
	/** Same target the artifact cards get: attach-to-task is offered for a
	 *  person's own file too, since it is a row of the same table. */
	taskLink?: ArtifactsTaskLink | undefined;
}> = ({ message, attachmentIndex, taskLink }) => {
	const { t } = useTranslation("shared");
	const contextItems = useMemo(
		() => parseContextItems(message.metadata?.custom?.contextItems),
		[message.metadata],
	);
	const files = useMemo(() => {
		if (!attachmentIndex) return [];
		return parseAttachmentIds(message.metadata?.custom?.attachmentIds)
			.map((id) => attachmentIndex.get(id))
			.filter((file): file is ChatAttachment => file !== undefined);
	}, [message.metadata, attachmentIndex]);
	const text = message.content
		.filter((p): p is Extract<ChatPart, { type: "text" }> => p.type === "text")
		.map((p) => p.text)
		.join("\n");
	// An answer to an agent's questions travels as a fenced JSON block the agent
	// parses; the person gets a readable list instead of raw JSON.
	const { answers: sentAnswers, rest } = useMemo(
		() => splitAskAnswers(text),
		[text],
	);

	return (
		<Message
			align="end"
			data-role="user"
			className="fade-in slide-in-from-bottom-1 animate-in duration-150"
		>
			<MessageContent>
				<ContextItemReadOnlyRow items={contextItems} />
				{sentAnswers && (
					<ul
						data-slot="ask-answer-list"
						className="flex flex-col gap-1 rounded-md border border-border/50 bg-muted/30 p-2.5 text-xs"
					>
						{sentAnswers.map((answer) => (
							<li key={answer.question} className="flex items-start gap-2">
								<CheckIcon className="mt-0.5 size-3.5 shrink-0 text-primary" />
								<span className="min-w-0 break-words">
									{t("askQuestion.answerLine", {
										question: answer.question,
										answer: answer.answer ?? t("askQuestion.skipped"),
									})}
								</span>
							</li>
						))}
					</ul>
				)}
				{rest && (
					<Bubble align="end" variant="muted">
						<BubbleContent className="whitespace-pre-wrap">
							{rest}
						</BubbleContent>
					</Bubble>
				)}
				<AttachmentCards
					attachments={files}
					taskLink={taskLink}
					titleKey="agents.artifacts.user.attachmentsTitle"
				/>
			</MessageContent>
		</Message>
	);
};

type PartBlock =
	| { kind: "text"; text: string; key: string }
	| { kind: "reasoning"; texts: string[]; key: string; streaming: boolean }
	| {
			kind: "tools";
			parts: ChatToolCallPart[];
			key: string;
			running: boolean;
	  }
	/** Every ask call of one run: the agent may still ask once per question, and
	 *  those calls have to be answered together, so they fold into one card. */
	| { kind: "ask"; parts: ChatToolCallPart[]; key: string };

/** An ask_user_question call is a prompt for the user, not background work: it
 * stays outside the collapsible tool group so its answer buttons are visible
 * without expanding anything. */
function isAskPart(part: ChatToolCallPart): boolean {
	return (
		isAskQuestionTool(part.toolName) &&
		parseAskQuestionsFromCall(part.argsText, part.result) !== null
	);
}

/** Folds consecutive reasoning parts and consecutive tool calls into groups. */
function groupParts(
	parts: readonly ChatPart[],
	messageRunning: boolean,
): PartBlock[] {
	const blocks: PartBlock[] = [];
	parts.forEach((part, i) => {
		const isTail = i === parts.length - 1;
		const last = blocks[blocks.length - 1];
		if (part.type === "text") {
			blocks.push({ kind: "text", text: part.text, key: `t${i}` });
		} else if (part.type === "reasoning") {
			if (last?.kind === "reasoning") {
				last.texts.push(part.text);
				last.streaming = messageRunning && isTail;
			} else {
				blocks.push({
					kind: "reasoning",
					texts: [part.text],
					key: `r${i}`,
					streaming: messageRunning && isTail,
				});
			}
		} else if (isAskPart(part)) {
			if (last?.kind === "ask") {
				last.parts.push(part);
			} else {
				blocks.push({ kind: "ask", parts: [part], key: `a${part.toolCallId}` });
			}
		} else if (last?.kind === "tools") {
			last.parts.push(part);
			last.running ||= toolCallStatus(part, messageRunning).type === "running";
		} else {
			blocks.push({
				kind: "tools",
				parts: [part],
				key: `g${part.toolCallId}`,
				running: toolCallStatus(part, messageRunning).type === "running",
			});
		}
	});
	return blocks;
}

function messageText(message: ChatMessage): string {
	return message.content
		.filter((p): p is Extract<ChatPart, { type: "text" }> => p.type === "text")
		.map((p) => p.text)
		.join("\n\n");
}

function hasAskPart(message: ChatMessage): boolean {
	return (
		message.role === "assistant" &&
		message.content.some(
			(p) => p.type === "tool-call" && isAskPart(p as ChatToolCallPart),
		)
	);
}

/**
 * Which ask cards are already answered and which one may still be answered.
 *
 * Derived from the conversation rather than from the card's local state, so a
 * reload shows the same thing and an answered card cannot be clicked twice:
 * `answersAfter[i]` holds every answer sent below message i, and only the newest
 * ask message is active — an older one was superseded by the agent's next turn.
 */
function useAskAnswerState(messages: readonly ChatMessage[]) {
	return useMemo(() => {
		const answersAfter: AskAnswer[][] = new Array(messages.length);
		const merged = new Map<string, AskAnswer>();
		let lastAskIndex = -1;
		for (let i = messages.length - 1; i >= 0; i--) {
			answersAfter[i] = [...merged.values()];
			const message = messages[i];
			if (message.role === "user") {
				for (const answer of parseAskAnswers(messageText(message)) ?? []) {
					merged.set(answer.question, answer);
				}
			} else if (lastAskIndex === -1 && hasAskPart(message)) {
				lastAskIndex = i;
			}
		}
		return { answersAfter, lastAskIndex };
	}, [messages]);
}

const AssistantMessage: FC<{
	message: ChatMessage;
	isLast: boolean;
	environmentReady: boolean;
	pendingLabel: string | undefined;
	artifactTaskLink?: ArtifactsTaskLink | undefined;
	replay?: ThreadTurnReplay | undefined;
	/** Answers the user sent below this message: they lock and fill its ask card. */
	askAnswers?: AskAnswer[] | undefined;
	/** Whether this message carries the newest ask card, the only answerable one. */
	askActive?: boolean | undefined;
}> = ({
	message,
	isLast,
	environmentReady,
	pendingLabel,
	artifactTaskLink,
	replay,
	askAnswers = [],
	askActive = false,
}) => {
	const { t } = useTranslation("projects");
	const running = message.status === "running";
	const blocks = useMemo(
		() => groupParts(message.content, running),
		[message.content, running],
	);
	const hasNoParts = message.content.length === 0;
	const text = messageText(message);
	// Passages an auto-mode knowledge search gave this turn (see the
	// agent-runner's rag_sources event), numbered exactly as the reply's [n]
	// markers are — see linkCitations below.
	const sources = useMemo(
		() => parseChatSources(message.metadata?.custom?.sources),
		[message.metadata],
	);
	const citationIndices = useMemo(
		() => new Set(sources.map((s) => s.index)),
		[sources],
	);
	// Files this turn produced (phase 4.8), carried by its "attachment" events.
	const attachments = useMemo(
		() => parseChatAttachments(message.metadata?.custom?.attachments),
		[message.metadata],
	);
	// A file the turn promised and never delivered, carried by its
	// "artifacts_missing" event. Rendered below, next to the cards it failed to
	// fill.
	const artifactProblem = useMemo(
		() => parseArtifactProblem(message.metadata?.custom?.artifactProblem),
		[message.metadata],
	);

	return (
		<Message
			data-role="assistant"
			className="fade-in slide-in-from-bottom-1 animate-in duration-150"
		>
			<MessageContent className="px-2 leading-relaxed">
				<SourcesProvider sources={sources}>
					{blocks.map((block) => {
						switch (block.kind) {
							case "text":
								return (
									<MarkdownText
										key={block.key}
										text={linkCitations(block.text, citationIndices)}
									/>
								);
							case "reasoning":
								return (
									<ReasoningGroup
										key={block.key}
										texts={block.texts}
										streaming={block.streaming}
									/>
								);
							case "ask":
								return (
									<AskGroupCard
										key={block.key}
										parts={block.parts}
										answered={askAnswers}
										active={askActive}
									/>
								);
							case "tools":
								return (
									<ToolGroup
										key={block.key}
										count={block.parts.length}
										active={block.running}
									>
										{block.parts.map((part) => (
											<ToolFallback
												key={part.toolCallId}
												part={part}
												status={toolCallStatus(part, running)}
											/>
										))}
									</ToolGroup>
								);
							default:
								return null;
						}
					})}
					{running &&
						(hasNoParts ? (
							<span
								role="status"
								className="inline-flex animate-pulse items-center gap-2 text-muted-foreground"
							>
								<Spinner aria-hidden="true" className="size-3.5" />
								{pendingLabel ??
									(environmentReady
										? t("agents.thread.thinking")
										: t("agents.thread.environmentInitializing"))}
							</span>
						) : (
							<span
								role="status"
								className="animate-pulse font-sans"
								aria-label={t("agents.thread.assistantWorkingAriaLabel")}
							>
								{"●"}
							</span>
						))}
					{!running && text && (
						<AssistantActions text={text} isLast={isLast} replay={replay} />
					)}
					<SourcesBlock sources={sources} />
					<AttachmentCards
						attachments={attachments}
						taskLink={artifactTaskLink}
					/>
					{/* Only the newest turn gets a notice: older ones already moved the
					    conversation on, and a page of red banners over a file the person
					    has long since stopped waiting for is noise. */}
					{isLast && !running && artifactProblem && (
						<ArtifactProblemNotice problem={artifactProblem} replay={replay} />
					)}
				</SourcesProvider>
			</MessageContent>
		</Message>
	);
};

/**
 * The honest failure notice for a turn that left a file behind: what went wrong,
 * which files it concerns, and a way to try the turn again. Deliberately phrased
 * as "the file did not arrive" rather than as blame — `claimed_no_file` in
 * particular is a reading of the reply's wording, not a fact about the agent's
 * intent, and nothing here retries on its own.
 */
const ArtifactProblemNotice: FC<{
	problem: ArtifactProblem;
	replay?: ThreadTurnReplay | undefined;
}> = ({ problem, replay }) => {
	const { t } = useTranslation("projects");

	return (
		<div
			role="alert"
			className="mt-2 flex flex-col gap-2 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2.5 text-sm"
		>
			<div className="flex items-start gap-2">
				<TriangleAlertIcon className="mt-0.5 size-4 shrink-0 text-destructive" />
				<span className="text-destructive">
					{t(`agents.thread.artifacts.problem.${problem.reason}` as never)}
				</span>
			</div>
			{problem.files.length > 0 && (
				<ul className="ms-6 flex flex-col gap-0.5 text-xs text-muted-foreground">
					{problem.files.map((file) => (
						<li key={`${file.name}:${file.size}`} className="truncate">
							<span className="font-medium text-foreground">{file.name}</span>
							{file.size > 0 ? ` — ${formatAttachmentSize(file.size)}` : ""}
						</li>
					))}
				</ul>
			)}
			{replay && (
				<div className="ms-6">
					<Button
						type="button"
						variant="outline"
						size="sm"
						onClick={replay.run}
						disabled={replay.pending}
					>
						{replay.pending ? (
							<Spinner aria-hidden="true" />
						) : (
							<RotateCcwIcon />
						)}
						{t("agents.thread.artifacts.retryTurn")}
					</Button>
				</div>
			)}
		</div>
	);
};

const AssistantActions: FC<{
	text: string;
	isLast: boolean;
	replay?: ThreadTurnReplay | undefined;
}> = ({ text, isLast, replay }) => {
	const { t } = useTranslation("projects");
	const [copied, setCopied] = useState(false);

	// The clipboard API is undefined on non-secure (plain http) origins;
	// copyToClipboard falls back to execCommand.
	const handleCopy = () => {
		void copyToClipboard(text).then((ok) => {
			if (!ok) return;
			setCopied(true);
			setTimeout(() => setCopied(false), 3000);
		});
	};

	const handleExport = () => {
		const url = URL.createObjectURL(
			new Blob([text], { type: "text/markdown;charset=utf-8" }),
		);
		const a = document.createElement("a");
		a.href = url;
		a.download = "message.md";
		a.click();
		URL.revokeObjectURL(url);
	};

	return (
		<div
			className={cn(
				"-ms-1 flex items-center gap-1 text-muted-foreground transition-opacity",
				// Older messages reveal their actions on hover/focus only.
				!isLast &&
					"opacity-0 focus-within:opacity-100 group-hover/message:opacity-100",
			)}
		>
			<TooltipIconButton tooltip={t("agents.thread.copy")} onClick={handleCopy}>
				{copied ? (
					<CheckIcon className="animate-in zoom-in-50 fade-in duration-200 ease-out" />
				) : (
					<CopyIcon />
				)}
			</TooltipIconButton>
			{/* Replay of the turn, newest answer only: an older message's reply is
			    already superseded by what came after it, and re-running it would
			    rewrite the middle of the transcript. */}
			{isLast && replay && (
				<TooltipIconButton
					tooltip={t("agents.thread.regenerate")}
					onClick={replay.run}
					disabled={replay.pending}
				>
					{replay.pending ? <Spinner className="size-4" /> : <RotateCcwIcon />}
				</TooltipIconButton>
			)}
			<DropdownMenu>
				<DropdownMenuTrigger
					render={
						<TooltipIconButton
							tooltip={t("agents.thread.more")}
							className="data-[popup-open]:bg-accent"
						/>
					}
				>
					<MoreHorizontalIcon />
				</DropdownMenuTrigger>
				<DropdownMenuContent side="bottom" align="start" sideOffset={6}>
					<DropdownMenuItem onClick={handleExport}>
						<DownloadIcon />
						{t("agents.thread.exportAsMarkdown")}
					</DropdownMenuItem>
				</DropdownMenuContent>
			</DropdownMenu>
		</div>
	);
};
