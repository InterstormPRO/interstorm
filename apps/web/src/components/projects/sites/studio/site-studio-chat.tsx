import {
	useInfiniteQuery,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { FolderOpen, MessageSquarePlus, Sparkles, Upload } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { AUTO_AGENT_ID } from "@/components/projects/agents/agent-picker";
import {
	chatSessionAccessDeniedKey,
	chatSessionApiErrorMessage,
} from "@/components/projects/agents/conversation-to-thread-messages";
import { ConversationView } from "@/components/projects/agents/conversation-view";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import {
	conversationQueryOptions,
	conversationsQueryOptions,
	listAgents,
	resolveAutoAgent,
	sendChatMessage,
	startChatSession,
} from "@/lib/agent-api";
import {
	attachSiteDocument,
	ensureSiteWorkspaceFolder,
	type Site,
	siteAIDocumentsQueryOptions,
	sitesKey,
	siteWorkspaceDir,
	uploadSiteAIDocument,
} from "@/lib/site-api";

// The studio's chat column (sites studio plan, stage 1). It is the same agent
// entry the old «Edit with AI» panel was — Auto-agent resolution, the site's
// workspace folder, materials as first-message attachments — but it no longer
// navigates away: the conversation renders inline through ConversationView, so
// the preview stays on screen while the agent works on it.
//
// The site's own static environment is the history key: every conversation
// started here carries environment_id, and the list endpoint filters by it
// (stage 1's backend half), so the studio shows exactly the chats that edited
// this site. The picked conversation lives in the URL (?chat=), which is what
// makes F5 and pasted links keep the context.
const TERMINAL = new Set(["finished", "failed", "stopped"]);

export function SiteStudioChat({
	projectId,
	site,
	canWrite,
	conversationId,
	seedInstruction,
	onConversationChange,
	onSeedConsumed,
	onTurnStart,
	onTurnSettled,
}: {
	projectId: string;
	site: Site;
	canWrite: boolean;
	/** The `?chat=` value — absent means "the newest one, or a fresh start". */
	conversationId: string | null;
	/** A request handed over from another view (translate, edit page). */
	seedInstruction?: string | null;
	onConversationChange: (id: string | null) => void;
	onSeedConsumed?: () => void;
	/** Fires when a turn leaves a terminal status, so the studio can note what the
	 * workspace looked like before the agent touched it. */
	onTurnStart?: () => void;
	/** Fires when a turn reaches a terminal status, so the preview can reload. */
	onTurnSettled?: (status: string) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const environmentId = site.environment_id;
	// "New chat" has to win over "there is history": the picker would otherwise
	// fall back to the newest conversation and never show the composer again.
	const [composing, setComposing] = useState(false);

	const historyQuery = useInfiniteQuery({
		...conversationsQueryOptions(projectId, {
			environmentId: environmentId ?? "",
		}),
		enabled: !!environmentId,
	});
	const items = historyQuery.data?.pages.flatMap((page) => page.items) ?? [];

	// A conversation handed over from another view opens in the composer: it
	// belongs to a chat that has not started yet, so the request must survive
	// until the user presses the button.
	const [instruction, setInstruction] = useState("");
	useEffect(() => {
		if (!seedInstruction) return;
		setComposing(true);
		onConversationChange(null);
		setInstruction(seedInstruction);
		onSeedConsumed?.();
	}, [seedInstruction, onConversationChange, onSeedConsumed]);

	const workspaceReady = site.status === "ready" && !!environmentId;
	const shownId = composing ? null : (conversationId ?? items[0]?.id ?? null);

	// Watches the open conversation's status on the shared cache key
	// (ConversationView already reads it) — a turn that ends while the user
	// looks at the preview is what tells the preview to reload.
	const watchQuery = useQuery({
		...conversationQueryOptions(projectId, shownId ?? ""),
		enabled: !!shownId,
		refetchInterval: (query) =>
			query.state.data && !TERMINAL.has(query.state.data.status) ? 4000 : false,
	});
	const prevStatusRef = useRef<string | null>(null);
	// biome-ignore lint/correctness/useExhaustiveDependencies: the conversation id is the reset signal, not an input of the body — opening another thread must forget the status the watcher last saw.
	useEffect(() => {
		prevStatusRef.current = null;
	}, [shownId]);
	useEffect(() => {
		const status = watchQuery.data?.status;
		if (!status) return;
		const prev = prevStatusRef.current;
		prevStatusRef.current = status;
		if (!TERMINAL.has(status)) {
			// A thread that had settled is running again: the studio snapshots the
			// workspace now, before the agent's first commit lands. The very first
			// read of an already running turn is not a start — nothing was seen
			// before it, so there is no baseline worth claiming.
			if (prev && TERMINAL.has(prev)) onTurnStart?.();
			return;
		}
		if (prev && !TERMINAL.has(prev)) {
			onTurnSettled?.(status);
		}
	}, [watchQuery.data?.status, onTurnStart, onTurnSettled]);

	const openConversation = (id: string | null) => {
		setComposing(false);
		onConversationChange(id);
	};

	// «New chat» is the one action that must beat "there is history". Clearing the
	// URL alone would not do it: with no id picked, `shownId` falls back to the
	// newest conversation, so the composer the owner asked for never appears.
	const startConversation = () => {
		setComposing(true);
		onConversationChange(null);
	};

	return (
		<div className="flex flex-col min-h-0 h-full rounded-xl border border-border/60 bg-card overflow-hidden">
			<div className="shrink-0 flex items-center gap-1.5 px-2.5 py-2 border-b border-border/50 bg-muted/20">
				<span className="text-xs font-medium text-muted-foreground shrink-0">
					{t("sites.studio.chat.title")}
				</span>
				{items.length > 0 && !composing && (
					<Select
						value={shownId ?? ""}
						onValueChange={(value) => openConversation(value ?? null)}
					>
						<SelectTrigger className="h-7 min-w-0 text-xs">
							<SelectValue placeholder={t("sites.studio.chat.pick")} />
						</SelectTrigger>
						<SelectContent>
							{items.map((item) => (
								<SelectItem key={item.id} value={item.id}>
									{item.title || t("sites.studio.chat.untitled")}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				)}
				<div className="flex-1" />
				{canWrite && (
					<Button
						variant="ghost"
						size="sm"
						className="h-7 text-xs gap-1.5 shrink-0"
						onClick={startConversation}
						disabled={!workspaceReady}
					>
						<MessageSquarePlus className="size-3.5" />
						{t("sites.studio.chat.new")}
					</Button>
				)}
			</div>

			<div className="flex-1 min-h-0">
				{!environmentId || historyQuery.isLoading ? (
					<div className="p-3 space-y-2">
						<Skeleton className="h-8 rounded-lg" />
						<Skeleton className="h-32 rounded-lg" />
					</div>
				) : shownId ? (
					<ConversationView projectId={projectId} conversationId={shownId} />
				) : (
					<SiteChatComposer
						projectId={projectId}
						site={site}
						canWrite={canWrite}
						instruction={instruction}
						onInstructionChange={setInstruction}
						onStarted={(id, conversation) => {
							qc.setQueryData(
								conversationQueryOptions(projectId, id).queryKey,
								conversation,
							);
							void qc.invalidateQueries({
								queryKey: ["projects", projectId, "conversations"],
							});
							void qc.invalidateQueries({
								queryKey: [...sitesKey(projectId), site.id, "pages"] as const,
							});
							setInstruction("");
							setComposing(false);
							onConversationChange(id);
						}}
					/>
				)}
			</div>
		</div>
	);
}

// The start of a site chat: what to change, which agent does it, which
// materials come along. Identical to the old panel's request, except that the
// finished session is reported upward instead of navigating — the studio opens
// it in place.
function SiteChatComposer({
	projectId,
	site,
	canWrite,
	instruction,
	onInstructionChange,
	onStarted,
}: {
	projectId: string;
	site: Site;
	canWrite: boolean;
	instruction: string;
	onInstructionChange: (value: string) => void;
	onStarted: (
		id: string,
		conversation: Awaited<ReturnType<typeof startChatSession>>["conversation"],
	) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [agentId, setAgentId] = useState<string>(AUTO_AGENT_ID);
	const [selectedDocs, setSelectedDocs] = useState<Set<string>>(new Set());
	const docUploadRef = useRef<HTMLInputElement | null>(null);

	const agentsQuery = useQuery({
		queryKey: ["agents", projectId, "site-studio"] as const,
		queryFn: () => listAgents(projectId, { pageSize: 50 }),
	});
	const agents = agentsQuery.data?.items ?? [];
	const docsQuery = useQuery(siteAIDocumentsQueryOptions(projectId, site.id));
	const docs = docsQuery.data?.items ?? [];
	const workspaceReady = site.status === "ready" && !!site.environment_id;
	const canSubmit = canWrite && workspaceReady && instruction.trim().length > 0;

	const docUploadMutation = useMutation({
		meta: { silent: true },
		mutationFn: (file: File) => uploadSiteAIDocument(projectId, site.id, file),
		onSuccess: () => {
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), site.id, "ai-documents"],
			});
			if (docUploadRef.current) docUploadRef.current.value = "";
		},
	});

	const toggleDoc = (docId: string, checked: boolean) => {
		setSelectedDocs((prev) => {
			const next = new Set(prev);
			if (checked) next.add(docId);
			else next.delete(docId);
			return next;
		});
	};

	const startMutation = useMutation({
		meta: { success: "created", subject: "chatSession", silent: true },
		mutationFn: async () => {
			const dir = siteWorkspaceDir(site);
			const message = t("sites.detail.ai.promptTemplate", {
				name: site.name,
				dir,
				slug: site.slug,
				instruction: instruction.trim(),
			});
			const resolvedAgentId =
				agentId === AUTO_AGENT_ID
					? (await resolveAutoAgent(projectId, message)).agent_id
					: agentId;
			// Attach the site's own folder rather than leaving the server to
			// guess; not fatal — the environment may resolve on its own.
			const folderId = await ensureSiteWorkspaceFolder(projectId, site).catch(
				() => null,
			);
			const title = t("sites.detail.ai.sessionTitle", { name: site.name });
			const environmentId = site.environment_id ?? undefined;
			const selectedIds = [...selectedDocs];
			if (selectedIds.length === 0) {
				return startChatSession(projectId, resolvedAgentId, {
					message,
					title,
					environment_id: environmentId,
					folder_id: folderId ?? undefined,
				});
			}
			// Materials ride the first message: draft session, attachments, then
			// the send — the composer's own pattern.
			const draft = await startChatSession(projectId, resolvedAgentId, {
				draft: true,
				title,
				environment_id: environmentId,
				folder_id: folderId ?? undefined,
			});
			const attachmentIds: string[] = [];
			for (const docId of selectedIds) {
				attachmentIds.push(
					await attachSiteDocument(
						projectId,
						site.id,
						docId,
						draft.conversation.id,
					),
				);
			}
			const conversation = await sendChatMessage(
				projectId,
				resolvedAgentId,
				draft.session.id,
				{ message, attachment_ids: attachmentIds },
			);
			return { session: draft.session, conversation };
		},
		onSuccess: ({ conversation }) => onStarted(conversation.id, conversation),
	});

	const errorMessage = startMutation.error
		? (() => {
				const denied = chatSessionAccessDeniedKey(startMutation.error);
				if (denied) return t(denied);
				return (
					chatSessionApiErrorMessage(startMutation.error) ??
					t("sites.detail.ai.startFailed")
				);
			})()
		: null;

	return (
		<div className="h-full overflow-y-auto p-3 space-y-3">
			<p className="text-xs text-muted-foreground">
				{workspaceReady
					? t("sites.detail.ai.description")
					: t("sites.detail.ai.waitingForWorkspace")}
			</p>

			<div className="space-y-1.5">
				<Label htmlFor="studio-ai-instruction">
					{t("sites.detail.ai.instructionLabel")}
				</Label>
				<Textarea
					id="studio-ai-instruction"
					rows={4}
					value={instruction}
					onChange={(e) => onInstructionChange(e.target.value)}
					placeholder={t("sites.detail.ai.instructionPlaceholder")}
					disabled={!canWrite || !workspaceReady}
				/>
			</div>

			<div className="space-y-1.5">
				<Label htmlFor="studio-ai-agent">
					{t("sites.detail.ai.agentLabel")}
				</Label>
				<Select
					value={agentId}
					onValueChange={(v) => setAgentId(v ?? AUTO_AGENT_ID)}
				>
					<SelectTrigger id="studio-ai-agent" className="w-full h-8 text-xs">
						<SelectValue placeholder={t("sites.detail.ai.agentAuto")} />
					</SelectTrigger>
					<SelectContent>
						<SelectItem value={AUTO_AGENT_ID}>
							{t("sites.detail.ai.agentAuto")}
						</SelectItem>
						{agents.map((agent) => (
							<SelectItem key={agent.id} value={agent.id}>
								{agent.name}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
			</div>

			{/* Materials for the first message (migration 000146). */}
			<div className="space-y-1.5">
				<div className="flex items-center justify-between gap-2">
					<Label className="text-xs">{t("sites.detail.ai.filesLabel")}</Label>
					<div className="flex items-center gap-2">
						{canWrite && (
							<>
								<input
									ref={docUploadRef}
									type="file"
									className="hidden"
									onChange={(e) => {
										const file = e.target.files?.[0];
										if (file) docUploadMutation.mutate(file);
									}}
								/>
								<Button
									size="sm"
									variant="ghost"
									className="h-6 px-2 text-xs text-muted-foreground hover:text-foreground"
									onClick={() => docUploadRef.current?.click()}
									disabled={docUploadMutation.isPending}
								>
									{docUploadMutation.isPending ? (
										<Spinner aria-hidden="true" className="mr-1 size-3" />
									) : (
										<Upload className="size-3 mr-1" />
									)}
									{t("sites.detail.ai.filesUpload")}
								</Button>
							</>
						)}
						<Link
							to="/projects/$projectId/sites/$siteId/ai-files"
							params={{ projectId, siteId: site.id }}
							className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
							title={t("sites.detail.ai.filesAll")}
						>
							<FolderOpen className="size-3.5" />
						</Link>
					</div>
				</div>
				{docs.length === 0 ? (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.ai.filesEmpty")}
					</p>
				) : (
					<div className="max-h-28 overflow-y-auto rounded-md border border-border/60 divide-y divide-border/40">
						{docs.map((doc) => (
							<label
								key={doc.id}
								className="flex items-center gap-2 px-2.5 py-1 text-xs cursor-pointer hover:bg-muted/40"
							>
								<Checkbox
									checked={selectedDocs.has(doc.id)}
									disabled={!canWrite}
									onCheckedChange={(checked) =>
										toggleDoc(doc.id, checked === true)
									}
								/>
								<span className="truncate">{doc.name}</span>
							</label>
						))}
					</div>
				)}
			</div>

			{errorMessage && (
				<p className="text-xs text-destructive rounded-md bg-destructive/10 px-2.5 py-2">
					{errorMessage}
				</p>
			)}

			<div className="flex items-center justify-between gap-2">
				<p className="text-[11px] text-muted-foreground flex-1">
					{t("sites.detail.ai.commitHint")}
				</p>
				<Button
					size="sm"
					onClick={() => startMutation.mutate()}
					disabled={!canSubmit || startMutation.isPending}
				>
					{startMutation.isPending ? (
						<>
							<Spinner aria-hidden="true" className="mr-1.5" />
							{t("sites.detail.ai.starting")}
						</>
					) : (
						<>
							<Sparkles className="size-4 mr-1.5" />
							{t("sites.detail.ai.start")}
						</>
					)}
				</Button>
			</div>
		</div>
	);
}
