import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { FolderOpen, Sparkles, Upload } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { AUTO_AGENT_ID } from "@/components/projects/agents/agent-picker";
import {
	chatSessionAccessDeniedKey,
	chatSessionApiErrorMessage,
} from "@/components/projects/agents/conversation-to-thread-messages";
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
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import {
	conversationQueryOptions,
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

// «Edit with AI» (growth-plan slice K): the site's agent entry. It starts a
// chat with the site's own static environment attached (environment_id), so
// the agent edits the real Astro project rather than a throwaway sandbox —
// then lands the turn through the commit_site MCP tool, which pushes to the
// site's repository and lets auto-deploy (slice G) publish it. Nothing here
// writes files: the composer only phrases the request and hands it over.
export function SiteAiPanel({
	projectId,
	site,
	canWrite,
	initialInstruction,
	onInstructionHandled,
}: {
	projectId: string;
	site: Site;
	canWrite: boolean;
	/**
	 * A request phrased elsewhere on the page — «Translate with AI» from the
	 * content editor (slice L) hands one over instead of making the user type
	 * it. Consumed once: the owner clears it through onInstructionHandled.
	 */
	initialInstruction?: string | null;
	onInstructionHandled?: () => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const navigate = useNavigate();
	const [agentId, setAgentId] = useState<string>(AUTO_AGENT_ID);
	const [instruction, setInstruction] = useState("");
	// The materials the agent should receive with the first message (the
	// site's AI-document library, migration 000146): checked ids travel as
	// conversation attachments through the draft-session flow below.
	const [selectedDocs, setSelectedDocs] = useState<Set<string>>(new Set());
	const docUploadRef = useRef<HTMLInputElement | null>(null);

	// A request handed over from elsewhere on the page (the editor's
	// «Translate with AI») fills the composer and is reported back so the
	// owner can drop it — the user still presses the start button.
	useEffect(() => {
		if (!initialInstruction) return;
		setInstruction(initialInstruction);
		onInstructionHandled?.();
	}, [initialInstruction, onInstructionHandled]);

	// The project's agents, newest page first — Auto stays the default because
	// the project's own agent list is rarely named for site work.
	const agentsQuery = useQuery({
		queryKey: ["agents", projectId, "site-ai"] as const,
		queryFn: () => listAgents(projectId, { pageSize: 50 }),
	});
	const agents = agentsQuery.data?.items ?? [];

	// A site only has a workspace once provisioning reached "ready".
	const workspaceReady = site.status === "ready" && !!site.environment_id;
	const canSubmit = canWrite && workspaceReady && instruction.trim().length > 0;

	// The site's material library — the same query the ai-files page uses, so
	// an upload there shows up here without a refetch.
	const docsQuery = useQuery(siteAIDocumentsQueryOptions(projectId, site.id));
	const docs = docsQuery.data?.items ?? [];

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
			// "Auto" isn't a real agent: ask Jev to pick one from the request,
			// exactly as the chat composer does.
			const resolvedAgentId =
				agentId === AUTO_AGENT_ID
					? (await resolveAutoAgent(projectId, message)).agent_id
					: agentId;
			// Attach the site's own folder rather than leaving the server to
			// guess: with zero folders (a site provisioned before the workspace
			// was registered) or several (the user added one) the auto-selection
			// refuses with "environment folder not found". A failure here is not
			// fatal — the environment may still resolve on its own, so the
			// session is started without the override.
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
			// Materials ride the first message: the session is created as a
			// draft (no turn dispatched), each material is copied into the
			// conversation as an attachment, and the message goes out with
			// their ids — the composer's own pattern for a first message with
			// files. The agent gets both the prompt-side text and the file.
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
		onSuccess: ({ conversation }) => {
			// Seed the cache before navigating, so the conversation opens on its
			// running row instead of an empty frame (same order the composer uses).
			qc.setQueryData(
				conversationQueryOptions(projectId, conversation.id).queryKey,
				conversation,
			);
			void qc.invalidateQueries({
				queryKey: ["projects", projectId, "conversations"],
			});
			setInstruction("");
			setSelectedDocs(new Set());
			void navigate({
				to: "/projects/$projectId/conversations/$conversationId",
				params: { projectId, conversationId: conversation.id },
			});
		},
	});

	const errorMessage = startMutation.error
		? (() => {
				const denied = chatSessionAccessDeniedKey(startMutation.error);
				if (denied) return t(denied);
				// The API's own wording first — a refused session (no agent Auto
				// could resolve to, no permission on this agent) explains itself
				// better than the generic fallback does.
				return (
					chatSessionApiErrorMessage(startMutation.error) ??
					t("sites.detail.ai.startFailed")
				);
			})()
		: null;

	return (
		<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-3">
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.ai.description")}
			</p>

			{!workspaceReady && (
				<p className="text-xs text-muted-foreground rounded-md bg-muted/40 px-3 py-2">
					{t("sites.detail.ai.waitingForWorkspace")}
				</p>
			)}

			<div className="space-y-1.5">
				<Label htmlFor="site-ai-agent">{t("sites.detail.ai.agentLabel")}</Label>
				<Select
					value={agentId}
					onValueChange={(v) => setAgentId(v ?? AUTO_AGENT_ID)}
				>
					<SelectTrigger id="site-ai-agent" className="w-full">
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
				<p className="text-xs text-muted-foreground">
					{t("sites.detail.ai.agentHint")}
				</p>
			</div>

			<div className="space-y-1.5">
				<Label htmlFor="site-ai-instruction">
					{t("sites.detail.ai.instructionLabel")}
				</Label>
				<Textarea
					id="site-ai-instruction"
					rows={4}
					value={instruction}
					onChange={(e) => setInstruction(e.target.value)}
					placeholder={t("sites.detail.ai.instructionPlaceholder")}
					disabled={!canWrite || !workspaceReady}
				/>
			</div>

			{/* Files for the agent — the site's material library, ticked rows
			    travel as attachments of the first message (migration 000146). */}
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
									className="h-7 px-2 text-xs text-muted-foreground hover:text-foreground"
									onClick={() => docUploadRef.current?.click()}
									disabled={docUploadMutation.isPending}
								>
									{docUploadMutation.isPending ? (
										<Spinner aria-hidden="true" className="mr-1.5" />
									) : (
										<Upload className="size-3.5 mr-1.5" />
									)}
									{t("sites.detail.ai.filesUpload")}
								</Button>
							</>
						)}
						<Link
							to="/projects/$projectId/sites/$siteId/ai-files"
							params={{ projectId, siteId: site.id }}
							className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
						>
							<FolderOpen className="size-3.5" />
							{t("sites.detail.ai.filesAll")}
						</Link>
					</div>
				</div>
				{docs.length === 0 ? (
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.ai.filesEmpty")}
					</p>
				) : (
					<div className="max-h-40 overflow-y-auto rounded-md border border-border/60 divide-y divide-border/40">
						{docs.map((doc) => (
							<label
								key={doc.id}
								className="flex items-center gap-2 px-3 py-1.5 text-xs cursor-pointer hover:bg-muted/40"
							>
								<Checkbox
									checked={selectedDocs.has(doc.id)}
									disabled={!canWrite}
									onCheckedChange={(checked) =>
										toggleDoc(doc.id, checked === true)
									}
								/>
								<span className="truncate">{doc.name}</span>
								<span className="ml-auto text-muted-foreground shrink-0">
									{doc.extract_status === "extracted"
										? t("sites.detail.aiFiles.statusExtracted")
										: doc.extract_status === "failed"
											? t("sites.detail.aiFiles.statusFailed")
											: t("sites.detail.aiFiles.statusSkipped")}
								</span>
							</label>
						))}
					</div>
				)}
				<p className="text-xs text-muted-foreground">
					{t("sites.detail.ai.filesHint")}
				</p>
			</div>

			{errorMessage && (
				<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
					{errorMessage}
				</p>
			)}

			<div className="flex items-center justify-between gap-3">
				<p className="text-xs text-muted-foreground">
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
