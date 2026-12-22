import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
	Activity as ActivityIcon,
	BookOpen,
	Bot,
	Brain,
	CircleCheck,
	Code2,
	ExternalLink,
	FolderOpen,
	GitBranch,
	KeyRound,
	Plus,
	Save,
	Server,
	ShieldCheck,
	Trash2,
	Upload,
	Wand2,
	X,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
	DefaultEnvironmentSelect,
	DefaultFolderSelect,
} from "@/components/projects/environments/environment-folder-select";
import { AvatarUpload } from "@/components/shared/avatar-upload";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectSeparator,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { usePermissions } from "@/hooks/use-permissions";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import {
	type ACPProvider,
	AGENT_MEMORY_FILE_MAX_SIZE,
	AGENT_MEMORY_MAX_FILES,
	AGENT_MEMORY_MAX_LENGTH,
	type Agent,
	type AgentMCPServer,
	type AgentSkill,
	type AgentType,
	addEnvVar,
	addGlobalEnvVar,
	addGlobalMCPServer,
	addGlobalMemory,
	addGlobalMemoryWithFiles,
	addGlobalSkill,
	addMCPServer,
	addMemory,
	addMemoryWithFiles,
	addSkill,
	agentEnvVarsQueryOptions,
	agentMCPServersQueryOptions,
	agentMemoriesQueryOptions,
	agentQueryOptions,
	agentSkillsQueryOptions,
	type CLIProvider,
	deleteEnvVar,
	deleteGlobalEnvVar,
	deleteGlobalMCPServer,
	deleteGlobalMemory,
	deleteGlobalMemoryFile,
	deleteGlobalSkill,
	deleteMCPServer,
	deleteMemory,
	deleteMemoryFile,
	deleteSkill,
	globalAgentEnvVarsQueryOptions,
	globalAgentMCPServersQueryOptions,
	globalAgentMemoriesQueryOptions,
	globalAgentQueryOptions,
	globalAgentSkillsQueryOptions,
	globalMemoryFileContentUrl,
	importSkillFromGit,
	llmModelsQueryOptions,
	memoryFileContentUrl,
	type SkillPackage,
	skillPackagesQueryOptions,
	systemSkillsQueryOptions,
	updateAgent,
	updateGlobalAgent,
	updateGlobalMCPServer,
	updateGlobalSkill,
	updateMCPServer,
	updateSkill,
	uploadSkillFolder,
	uploadSkillZip,
	verifyCLILogin,
} from "@/lib/agent-api";
import { invalidateAgentDirectory } from "@/lib/agent-directory";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	environmentConfigQueryOptions,
	environmentQueryOptions,
} from "@/lib/environment-api";
import { formatDate } from "@/lib/format-date";
import { notifyError } from "@/lib/notify";
import { agentAvatar } from "@/lib/provider-logos";
import { splitShellCommand } from "@/lib/shell-command";
import { skillPackageErrorKey } from "@/lib/skill-package-error";
import { AgentGitTab } from "./AgentGitTab";
import { AcpBridgeSetup } from "./acp-bridge-setup";
import { AcpModelEffortFields } from "./acp-model-effort-fields";
import { AgentActivityTab } from "./agent-activity-tab";
import { AgentGlobalRoleTab } from "./agent-global-role-tab";
import { KnowledgeTab } from "./agent-knowledge-tab";
import { SkillCatalog } from "./skill-catalog";

// Shared between the project agent detail page
// (routes/.../projects/$projectId/agents/$agentId/index.tsx) and the global
// one (routes/.../admin/agents/$agentId.tsx) — same tabs, same forms, same
// layout either way. Every project-scoped API call here has an
// agentId-only global sibling (see agent-api.ts's global MCP/skill/env-var
// functions) since those services were never project-scoped on the backend
// to begin with — only the HTTP route prefix differs. The one tab that
// can't carry over is Activity: an agent's activity feed is inherently
// project-shaped (task/doc activity within one project), and a global agent
// may be invited into many projects or none — see AgentDetailView's
// visibleTabs filtering below. Global role is the reverse: it exists only at
// global scope (a project agent's role is its project role).

type Tab =
	| "overview"
	| "mcp-servers"
	| "skills"
	| "memory"
	| "knowledge"
	| "env-vars"
	| "global-role"
	| "git"
	| "activity";

const CUSTOM = "__custom__";

// ── Overview Tab ──────────────────────────────────────────────────────────────

function OverviewTab({
	agent,
	projectId,
	canWrite,
}: {
	agent: Agent;
	/** Absent for a global agent (no project of its own). */
	projectId?: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const { data: llmModels = {} } = useQuery(llmModelsQueryOptions);
	// Only fetched at project scope — a global agent has no project to
	// default an environment from, and the Select below is hidden entirely
	// in that case (see the !isAcp block below).

	const providers = Object.keys(llmModels);

	// Provider select: if agent's provider is known, use it directly; otherwise custom mode
	const knownProvider =
		providers.length > 0 && providers.includes(agent.llm_provider);
	const [providerSelect, setProviderSelect] = useState(
		knownProvider
			? agent.llm_provider
			: agent.llm_provider
				? CUSTOM
				: "anthropic",
	);
	const [customProvider, setCustomProvider] = useState(
		knownProvider ? "" : agent.llm_provider,
	);

	// Model select: check against the provider's model list once loaded
	const initialModels = llmModels[agent.llm_provider]?.models ?? [];
	const knownModel = initialModels.includes(agent.llm_model);
	const [modelSelect, setModelSelect] = useState(
		knownModel ? agent.llm_model : agent.llm_model ? CUSTOM : "",
	);
	const [customModel, setCustomModel] = useState(
		knownModel ? "" : agent.llm_model,
	);

	const [name, setName] = useState(agent.name);
	const [description, setDescription] = useState(agent.description);
	const [llmApiKey, setLlmApiKey] = useState("");
	const [llmBaseUrl, setLlmBaseUrl] = useState(agent.llm_base_url ?? "");
	const [systemPrompt, setSystemPrompt] = useState(agent.system_prompt);
	const [committerName, setCommitterName] = useState(agent.git_committer_name);
	const [committerEmail, setCommitterEmail] = useState(
		agent.git_committer_email,
	);
	const [dockerEnabled, setDockerEnabled] = useState(agent.docker_enabled);
	// Chat agents only — the bundled self-verify skill's per-agent switch (see
	// agentdom.Agent.SelfVerifyEnabled). A response from an older API may omit
	// the field; the server-side column defaults to true, so treat it that way.
	const [selfVerifyEnabled, setSelfVerifyEnabled] = useState(
		agent.self_verify_enabled ?? true,
	);
	// Chat agents only — whether every turn searches the agent's bound knowledge
	// bases first (agents.rag_mode, see chat-agent.md's "Knowledge bases"). A
	// response from an older API may omit the field; the column defaults to
	// "off", so treat a missing value as off.
	const [knowledgeAnswer, setKnowledgeAnswer] = useState(
		agent.rag_mode === "auto",
	);
	// Chat agents only — whether the model behind this agent is declared able to
	// see, which is what lets an attached picture travel as an image part instead
	// of only as the text extracted from it (see agentdom.Agent.VisionEnabled).
	// The column defaults to false, so a missing field means off.
	const [visionEnabled, setVisionEnabled] = useState(
		agent.vision_enabled === true,
	);
	// Every agent type — the web tools answer through the API process, so the
	// switch means the same thing for a chat, sandbox and CLI agent alike (see
	// agentdom.Agent.WebEnabled). The column defaults to true, so a response from
	// an older API that omits it reads as on.
	const [webEnabled, setWebEnabled] = useState(agent.web_enabled !== false);
	// Older APIs predate docker_in_sandbox and always allowed it, so only an
	// explicit false hides the toggle.
	const { data: deploymentConfig } = useQuery(environmentConfigQueryOptions());
	const dockerInSandbox = deploymentConfig?.docker_in_sandbox !== false;
	const [parallelismLimit, setParallelismLimit] = useState(
		agent.parallelism_limit,
	);
	const [defaultEnvironmentId, setDefaultEnvironmentIdState] = useState(
		agent.default_environment_id ?? "",
	);
	const [defaultFolderId, setDefaultFolderId] = useState(
		agent.default_folder_id ?? "",
	);
	// Changing the default environment clears any previously-picked default
	// folder — a folder only ever belongs to one environment, so a folder
	// picked under the old one is never valid under the new one (mirrors
	// agent-picker.tsx's useEnvironmentPicker.onEnvironmentChange, which
	// clears folderId the same way for the composer's own pickers).
	//
	// Also resets parallelismLimit back to 1 when a real environment is
	// picked: the server rejects parallelism_limit > 1 for any agent
	// attached to a static default_environment_id (its filesystem is shared
	// across every conversation attached to it, unlike the default
	// ephemeral per-conversation sandbox — see
	// agentdom.ErrParallelismLimitRequiresIsolatedSandbox on the server),
	// and the field itself becomes disabled once requiresSerialDispatch
	// below is true, so this keeps the save payload consistent with what
	// the disabled input already shows instead of silently carrying over a
	// stale value the user can no longer see or edit.
	const setDefaultEnvironmentId = (id: string) => {
		if (id !== defaultEnvironmentId) {
			setDefaultFolderId("");
		}
		if (id && parallelismLimit > 1) {
			setParallelismLimit(1);
		}
		setDefaultEnvironmentIdState(id);
	};
	const { data: selectedEnvironment } = useQuery({
		...environmentQueryOptions(projectId ?? "", defaultEnvironmentId),
		enabled: !!projectId && !!defaultEnvironmentId,
	});
	const [acpProviderSelect, setAcpProviderSelect] = useState<ACPProvider>(
		agent.acp_provider ?? "claude-code",
	);
	const [acpCommand, setAcpCommand] = useState(
		(agent.acp_command ?? []).join(" "),
	);
	const [acpModel, setAcpModel] = useState(agent.acp_model ?? "");
	const [acpEffort, setAcpEffort] = useState(agent.acp_effort ?? "");
	const [cliProviderSelect, setCliProviderSelect] = useState<CLIProvider>(
		agent.cli_provider ?? "claude-code",
	);
	const [cliModel, setCliModel] = useState(agent.cli_model ?? "");

	// Derived final values sent to the API
	const llmProvider =
		providerSelect === CUSTOM ? customProvider.trim() : providerSelect;
	const llmModel = modelSelect === CUSTOM ? customModel.trim() : modelSelect;
	const acpCommandParts = splitShellCommand(acpCommand);
	const isAcp = agent.agent_type === "acp";
	const isProviderCli = agent.agent_type === "provider_cli";
	const isChatAgent = agent.agent_type === "chat";
	// Mirrors agentsvc.requiresSerialDispatch on the server exactly: an
	// ACP-type agent (apps/acp-bridge's own session model rejects a second
	// concurrent turn rather than queueing it) or any agent attached to a
	// static environment (provider_cli always is) can never safely run more
	// than one conversation at once, regardless of what parallelism_limit
	// is configured to — see agentdom.ErrParallelismLimitRequiresIsolatedSandbox.
	const requiresSerialDispatch = isAcp || !!defaultEnvironmentId;

	const handleProviderChange = (v: string | null) => {
		if (!v) return;
		setProviderSelect(v);
		if (v !== CUSTOM) {
			const info = llmModels[v];
			setLlmBaseUrl(info?.base_url ?? "");
			const firstModel = info?.models?.[0] ?? "";
			setModelSelect(firstModel || CUSTOM);
			if (!firstModel) setCustomModel("");
		} else {
			setModelSelect(CUSTOM);
			setCustomModel("");
		}
	};

	const availableModels: string[] =
		providerSelect !== CUSTOM ? (llmModels[providerSelect]?.models ?? []) : [];

	// Defense in depth alongside setDefaultEnvironmentId's reset and the
	// disabled input below: the value actually compared/saved is always
	// forced to 1 when requiresSerialDispatch, regardless of whatever
	// parallelismLimit itself currently holds.
	const effectiveParallelismLimit = requiresSerialDispatch
		? 1
		: parallelismLimit;

	const isDirty =
		name !== agent.name ||
		description !== agent.description ||
		effectiveParallelismLimit !== agent.parallelism_limit ||
		// Not inside the type branches below: the web switch belongs to every
		// agent type, so it marks the form dirty wherever it is changed.
		webEnabled !== (agent.web_enabled !== false) ||
		(isAcp
			? acpProviderSelect !== (agent.acp_provider ?? "claude-code") ||
				acpCommandParts.join(" ") !== (agent.acp_command ?? []).join(" ") ||
				acpModel.trim() !== (agent.acp_model ?? "") ||
				acpEffort !== (agent.acp_effort ?? "")
			: isProviderCli
				? cliProviderSelect !== (agent.cli_provider ?? "claude-code") ||
					cliModel !== (agent.cli_model ?? "") ||
					defaultEnvironmentId !== (agent.default_environment_id ?? "") ||
					defaultFolderId !== (agent.default_folder_id ?? "")
				: llmProvider !== agent.llm_provider ||
					llmModel !== agent.llm_model ||
					llmApiKey !== "" ||
					llmBaseUrl !== (agent.llm_base_url ?? "") ||
					systemPrompt !== agent.system_prompt ||
					(isChatAgent &&
						selfVerifyEnabled !== (agent.self_verify_enabled ?? true)) ||
					(isChatAgent && knowledgeAnswer !== (agent.rag_mode === "auto")) ||
					(isChatAgent && visionEnabled !== (agent.vision_enabled === true)) ||
					(!isChatAgent &&
						(committerName !== agent.git_committer_name ||
							committerEmail !== agent.git_committer_email ||
							dockerEnabled !== agent.docker_enabled ||
							defaultEnvironmentId !== (agent.default_environment_id ?? "") ||
							defaultFolderId !== (agent.default_folder_id ?? ""))));

	const saveMutation = useMutation({
		meta: { success: "updated", subject: "agentSettings" },
		onError: (err) => notifyError(err, saveErrorMessage(err)),
		mutationFn: () => {
			const payload = {
				name: name.trim(),
				description: description.trim(),
				parallelism_limit: effectiveParallelismLimit,
				// Sent for every agent type: the tools authorize against the calling
				// agent's own row, so the flag means the same thing everywhere (the
				// server accepts it on all three branches below).
				web_enabled: webEnabled,
				...(isAcp
					? {
							acp_provider: acpProviderSelect,
							acp_model: acpModel.trim(),
							acp_effort: acpEffort,
							...(acpProviderSelect === "custom"
								? { acp_command: acpCommandParts }
								: {}),
						}
					: isProviderCli
						? {
								cli_provider: cliProviderSelect,
								cli_model: cliModel,
								...(projectId
									? {
											default_environment_id: defaultEnvironmentId || undefined,
											default_folder_id: defaultFolderId || undefined,
										}
									: {}),
							}
						: {
								llm_provider: llmProvider,
								llm_model: llmModel,
								...(llmApiKey ? { llm_api_key: llmApiKey } : {}),
								llm_base_url: llmBaseUrl,
								system_prompt: systemPrompt,
								// A chat agent has no sandbox and no git identity of its own, so
								// the server rejects those fields for it
								// (agentdom.ChatAgentForbiddenFields) — send only its own
								// switches.
								...(isChatAgent
									? {
											self_verify_enabled: selfVerifyEnabled,
											vision_enabled: visionEnabled,
											rag_mode: knowledgeAnswer
												? ("auto" as const)
												: ("off" as const),
										}
									: {
											git_committer_name: committerName.trim(),
											git_committer_email: committerEmail.trim(),
											docker_enabled: dockerEnabled,
											...(projectId
												? {
														default_environment_id:
															defaultEnvironmentId || null,
														default_folder_id: defaultFolderId || null,
													}
												: {}),
										}),
							}),
			};
			return projectId
				? updateAgent(projectId, agent.id, payload)
				: updateGlobalAgent(agent.id, payload);
		},
		onSuccess: (updated) => {
			invalidateAgentDirectory(projectId ?? null);
			qc.setQueryData(
				(projectId
					? agentQueryOptions(projectId, agent.id)
					: globalAgentQueryOptions(agent.id)
				).queryKey,
				updated,
			);
			setLlmApiKey("");
		},
	});

	const canSave =
		isDirty &&
		(isAcp
			? !!acpProviderSelect &&
				(acpProviderSelect !== "custom" || acpCommandParts.length > 0)
			: isProviderCli
				? !!cliProviderSelect && !!defaultEnvironmentId
				: !!llmProvider && !!llmModel && !!llmBaseUrl.trim()) &&
		!saveMutation.isPending;

	// The environment/folder pickers are populated from a live query, so a
	// fresh pick is always valid — this mainly guards one deleted between
	// load and submit.
	const saveErrorMessage = (err: unknown) => {
		switch (getApiErrorCode(err)) {
			case ApiErrorCode.AgentDefaultEnvironmentInvalid:
				return t("agents.detail.overview.defaultEnvironmentInvalid");
			case ApiErrorCode.AgentDefaultFolderInvalid:
				return t("agents.detail.overview.defaultFolderInvalid");
			default:
				return t("agents.detail.overview.saveFailed");
		}
	};

	return (
		<div className="space-y-6 max-w-2xl">
			<div className="space-y-1.5">
				<Label>{t("agents.detail.overview.nameLabel")}</Label>
				<Input
					value={name}
					onChange={(e) => setName(e.target.value)}
					disabled={!canWrite}
				/>
			</div>

			<div className="space-y-1.5">
				<Label>{t("agents.detail.overview.descriptionLabel")}</Label>
				<Textarea
					value={description}
					onChange={(e) => setDescription(e.target.value)}
					rows={2}
					disabled={!canWrite}
					placeholder={t("agents.detail.overview.descriptionPlaceholder")}
				/>
				<p className="text-xs text-muted-foreground">
					{t("agents.detail.overview.descriptionHint")}
				</p>
			</div>

			<div className="space-y-1.5">
				<Label>{t("agents.detail.overview.parallelismLimitLabel")}</Label>
				<Input
					type="number"
					min={1}
					className="w-24"
					value={effectiveParallelismLimit}
					onChange={(e) =>
						setParallelismLimit(Math.max(1, Number(e.target.value) || 1))
					}
					disabled={!canWrite || requiresSerialDispatch}
				/>
				<p className="text-xs text-muted-foreground">
					{requiresSerialDispatch
						? t("agents.detail.overview.parallelismLimitFixedHint")
						: t("agents.detail.overview.parallelismLimitHint")}
				</p>
			</div>

			<Separator />

			{!isAcp && !isProviderCli && (
				<div>
					<p className="text-sm font-medium mb-3">
						{t("agents.detail.overview.llmConfiguration")}
					</p>
					<div className="grid grid-cols-2 gap-3">
						<div className="space-y-1.5">
							<Label>{t("agents.detail.overview.providerLabel")}</Label>
							<Select
								value={providerSelect}
								onValueChange={handleProviderChange}
								disabled={!canWrite}
							>
								<SelectTrigger>
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									{providers.map((p) => (
										<SelectItem key={p} value={p}>
											{p}
										</SelectItem>
									))}
									<SelectSeparator />
									<SelectItem value={CUSTOM}>
										{t("agents.detail.overview.customOption")}
									</SelectItem>
								</SelectContent>
							</Select>
							{providerSelect === CUSTOM && (
								<Input
									placeholder="my-provider"
									value={customProvider}
									onChange={(e) => setCustomProvider(e.target.value)}
									disabled={!canWrite}
								/>
							)}
						</div>
						<div className="space-y-1.5">
							<Label>{t("agents.detail.overview.modelLabel")}</Label>
							{providerSelect === CUSTOM ? (
								<Input
									placeholder="my-model-name"
									value={customModel}
									onChange={(e) => setCustomModel(e.target.value)}
									disabled={!canWrite}
								/>
							) : (
								<>
									<Select
										value={modelSelect}
										onValueChange={(v) => v && setModelSelect(v)}
										disabled={!canWrite}
									>
										<SelectTrigger>
											<SelectValue />
										</SelectTrigger>
										<SelectContent>
											{availableModels.map((m) => (
												<SelectItem key={m} value={m}>
													{m}
												</SelectItem>
											))}
											<SelectSeparator />
											<SelectItem value={CUSTOM}>
												{t("agents.detail.overview.customOption")}
											</SelectItem>
										</SelectContent>
									</Select>
									{modelSelect === CUSTOM && (
										<Input
											placeholder="my-model-name"
											value={customModel}
											onChange={(e) => setCustomModel(e.target.value)}
											disabled={!canWrite}
										/>
									)}
								</>
							)}
						</div>
					</div>
					<div className="space-y-1.5 mt-3">
						<Label>
							{t("agents.detail.overview.apiKeyUpdateLabel")}{" "}
							<span className="text-muted-foreground font-normal text-xs">
								{t("agents.detail.overview.apiKeyUpdateHint")}
							</span>
						</Label>
						<Input
							type="password"
							placeholder="sk-ant-…"
							value={llmApiKey}
							onChange={(e) => setLlmApiKey(e.target.value)}
							disabled={!canWrite}
						/>
					</div>
					<div className="space-y-1.5 mt-3">
						<Label>
							{t("agents.detail.overview.baseUrlLabel")}{" "}
							<span className="text-destructive">*</span>
						</Label>
						<Input
							placeholder="https://api.openai.com/v1"
							value={llmBaseUrl}
							onChange={(e) => setLlmBaseUrl(e.target.value)}
							disabled={!canWrite}
						/>
					</div>
					{/* The self-verify switch belongs to the sandbox a chat agent's
					    Code Interpreter conversations run in (see agent-runner's
					    hints.buildGooseHints) — every other agent type already verifies
					    by running tools as its normal mode of work. */}
					{isChatAgent && (
						<div className="flex items-center justify-between gap-3 mt-4">
							<div>
								<p className="text-sm font-medium">
									{t("agents.detail.overview.selfVerifyLabel")}
								</p>
								<p className="text-xs text-muted-foreground">
									{t("agents.detail.overview.selfVerifyHint")}
								</p>
							</div>
							<Switch
								aria-label={t("agents.detail.overview.selfVerifyLabel")}
								checked={selfVerifyEnabled}
								onCheckedChange={setSelfVerifyEnabled}
								disabled={!canWrite}
							/>
						</div>
					)}
					{/* The search happens before the model is called and only over the
					    bases bound on the Knowledge tab, so an unbound agent can leave
					    this on without paying for a search (see rag_mode's migration). */}
					{isChatAgent && (
						<div className="flex items-center justify-between gap-3 mt-4">
							<div>
								<p className="text-sm font-medium">
									{t("agents.detail.overview.knowledgeAnswerLabel")}
								</p>
								<p className="text-xs text-muted-foreground">
									{t("agents.detail.overview.knowledgeAnswerHint")}
								</p>
							</div>
							<Switch
								aria-label={t("agents.detail.overview.knowledgeAnswerLabel")}
								checked={knowledgeAnswer}
								onCheckedChange={setKnowledgeAnswer}
								disabled={!canWrite}
							/>
						</div>
					)}
					{/* Nothing here guesses at the model's abilities: an endpoint that
					    cannot see answers such a request with an error that costs the
					    whole turn, so the switch stays explicit (see chatloop's image
					    parts and handler.resolveChatAttachments). */}
					{isChatAgent && (
						<div className="flex items-center justify-between gap-3 mt-4">
							<div>
								<p className="text-sm font-medium">
									{t("agents.detail.overview.visionLabel")}
								</p>
								<p className="text-xs text-muted-foreground">
									{t("agents.detail.overview.visionHint")}
								</p>
							</div>
							<Switch
								aria-label={t("agents.detail.overview.visionLabel")}
								checked={visionEnabled}
								onCheckedChange={setVisionEnabled}
								disabled={!canWrite}
							/>
						</div>
					)}
				</div>
			)}

			{isAcp && (
				<div>
					<p className="text-sm font-medium mb-3">
						{t("agents.detail.overview.acpConfiguration")}
					</p>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.overview.acpProviderLabel")}</Label>
						<Select
							value={acpProviderSelect}
							onValueChange={(v) => v && setAcpProviderSelect(v as ACPProvider)}
							disabled={!canWrite}
						>
							<SelectTrigger>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="claude-code">
									{t("agents.detail.overview.acpProviderClaudeCode")}
								</SelectItem>
								<SelectItem value="codex">
									{t("agents.detail.overview.acpProviderCodex")}
								</SelectItem>
								<SelectItem value="gemini-cli">
									{t("agents.detail.overview.acpProviderGeminiCli")}
								</SelectItem>
								<SelectItem value="goose">
									{t("agents.detail.overview.acpProviderGoose")}
								</SelectItem>
								<SelectItem value="opencode">
									{t("agents.detail.overview.acpProviderOpenCode")}
								</SelectItem>
								<SelectSeparator />
								<SelectItem value="custom">
									{t("agents.detail.overview.acpProviderCustom")}
								</SelectItem>
							</SelectContent>
						</Select>
					</div>
					{acpProviderSelect === "custom" && (
						<div className="space-y-1.5 mt-3">
							<Label>{t("agents.detail.overview.acpCommandLabel")}</Label>
							<Input
								placeholder="npx -y my-acp-server"
								value={acpCommand}
								onChange={(e) => setAcpCommand(e.target.value)}
								disabled={!canWrite}
							/>
							<p className="text-xs text-muted-foreground">
								{t("agents.detail.overview.acpCommandHint")}
							</p>
						</div>
					)}
					<div className="space-y-3 mt-3">
						<AcpModelEffortFields
							idPrefix="agent-detail"
							model={acpModel}
							effort={acpEffort}
							onModelChange={setAcpModel}
							onEffortChange={setAcpEffort}
							disabled={!canWrite}
						/>
					</div>
					<p className="text-xs text-muted-foreground rounded-md bg-muted/40 px-3 py-2 mt-3">
						{t("agents.detail.overview.acpGuidanceBanner")}
					</p>
				</div>
			)}

			{isProviderCli && (
				<div>
					<p className="text-sm font-medium mb-3">
						{t("agents.detail.overview.cliConfiguration")}
					</p>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.overview.cliProviderLabel")}</Label>
						<Select
							value={cliProviderSelect}
							onValueChange={(v) => {
								if (!v) return;
								setCliProviderSelect(v as CLIProvider);
							}}
							disabled={!canWrite}
							items={[
								{
									value: "claude-code",
									label: t("agents.detail.overview.cliProviderClaudeCode"),
								},
								{
									value: "codex",
									label: t("agents.detail.overview.cliProviderCodex"),
								},
								{
									value: "gemini-cli",
									label: t("agents.detail.overview.cliProviderGeminiCli"),
								},
								{
									value: "cursor-agent",
									label: t("agents.detail.overview.cliProviderCursorAgent"),
								},
							]}
						>
							<SelectTrigger>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="claude-code">
									{t("agents.detail.overview.cliProviderClaudeCode")}
								</SelectItem>
								<SelectItem value="codex">
									{t("agents.detail.overview.cliProviderCodex")}
								</SelectItem>
								<SelectItem value="gemini-cli">
									{t("agents.detail.overview.cliProviderGeminiCli")}
								</SelectItem>
								<SelectItem value="cursor-agent">
									{t("agents.detail.overview.cliProviderCursorAgent")}
								</SelectItem>
							</SelectContent>
						</Select>
					</div>
					<div className="space-y-1.5 mt-3">
						<Label>
							{t("agents.detail.overview.cliModelLabel")}{" "}
							<span className="text-muted-foreground font-normal text-xs">
								{t("agents.createDialog.optional")}
							</span>
						</Label>
						<Input
							placeholder={t("agents.detail.overview.cliModelPlaceholder")}
							value={cliModel}
							onChange={(e) => setCliModel(e.target.value)}
							disabled={!canWrite}
						/>
					</div>
					<p className="text-xs text-muted-foreground rounded-md bg-muted/40 px-3 py-2 mt-3">
						{t("agents.detail.overview.cliGuidanceBanner")}
					</p>
				</div>
			)}

			<Separator />

			{/* Not gated on the agent type: web_search, web_fetch and
			    save_page_to_knowledge are answered by services/api, so a chat agent,
			    a sandbox agent and a CLI agent all reach them the same way. Off is a
			    kill switch — the tools stay listed and answer that access is
			    switched off (see websearchsvc.Service.AgentMayUseWeb). */}
			<div>
				<p className="text-sm font-medium mb-3">
					{t("agents.detail.overview.webAccessSection")}
				</p>
				<div className="flex items-center justify-between gap-3">
					<div>
						<p className="text-sm font-medium">
							{t("agents.detail.overview.webAccessLabel")}
						</p>
						<p className="text-xs text-muted-foreground">
							{t("agents.detail.overview.webAccessHint")}
						</p>
					</div>
					<Switch
						aria-label={t("agents.detail.overview.webAccessLabel")}
						checked={webEnabled}
						onCheckedChange={setWebEnabled}
						disabled={!canWrite}
					/>
				</div>
			</div>

			{isAcp && (
				<>
					<LocalBridgePanel
						projectId={projectId}
						agentId={agent.id}
						acpProvider={agent.acp_provider ?? "claude-code"}
						hasToken={agent.has_acp_bridge_token}
						hasKey={agent.has_mcp_api_key}
						canWrite={canWrite}
						onTokenGenerated={() =>
							qc.setQueryData(
								(projectId
									? agentQueryOptions(projectId, agent.id)
									: globalAgentQueryOptions(agent.id)
								).queryKey,
								(old: Agent | undefined) =>
									old ? { ...old, has_acp_bridge_token: true } : old,
							)
						}
					/>
					<Separator />
				</>
			)}

			{isProviderCli && (
				<>
					<VerifyCLILoginPanel
						projectId={projectId}
						agentId={agent.id}
						environmentId={agent.default_environment_id ?? null}
						lastVerifiedAt={agent.cli_login_verified_at ?? null}
						canWrite={canWrite}
						onVerified={() =>
							qc.invalidateQueries({
								queryKey: (projectId
									? agentQueryOptions(projectId, agent.id)
									: globalAgentQueryOptions(agent.id)
								).queryKey,
							})
						}
					/>
					<Separator />
				</>
			)}

			{/* System prompt is LLM-only in its original sense (an ACP or
			    provider_cli agent's underlying CLI owns its own prompt), but a chat
			    agent does take one; the git identity below does not apply to it. */}
			{!isAcp && !isProviderCli && (
				<>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.overview.systemPromptLabel")}</Label>
						<Textarea
							value={systemPrompt}
							onChange={(e) => setSystemPrompt(e.target.value)}
							rows={5}
							disabled={!canWrite}
							className="font-mono text-xs"
						/>
					</div>

					{!isChatAgent && (
						<>
							<Separator />

							<div>
								<p className="text-sm font-medium mb-1">
									{t("agents.detail.overview.gitCommitterIdentity")}
								</p>
								<p className="text-xs text-muted-foreground mb-3">
									{t("agents.detail.overview.gitCommitterHint")}
								</p>
								<div className="grid grid-cols-2 gap-3">
									<div className="space-y-1.5">
										<Label>
											{t("agents.detail.overview.committerNameLabel")}
										</Label>
										<Input
											value={committerName}
											onChange={(e) => setCommitterName(e.target.value)}
											disabled={!canWrite}
											placeholder="interstorm-agent"
										/>
									</div>
									<div className="space-y-1.5">
										<Label>
											{t("agents.detail.overview.committerEmailLabel")}
										</Label>
										<Input
											type="email"
											value={committerEmail}
											onChange={(e) => setCommitterEmail(e.target.value)}
											disabled={!canWrite}
											placeholder="interstorm-agent@users.noreply.github.com"
										/>
									</div>
								</div>
							</div>
						</>
					)}
				</>
			)}

			{/* Environment section applies to llm (optional default) and
			    provider_cli (mandatory — see canSave's isProviderCli branch) agents.
			    An ACP agent's sandboxing is owned entirely by the user's own local
			    ACP client, and a chat agent has no sandbox at all (the server rejects
			    these fields for it), so both are excluded here. */}
			{!isAcp && !isChatAgent && (
				<>
					<Separator />

					<div>
						<p className="text-sm font-medium mb-3">
							{t("agents.detail.overview.environmentSection")}
						</p>
						<div className="space-y-4">
							{projectId && (
								<div className="flex items-center justify-between gap-3">
									<div>
										<p className="text-sm font-medium">
											{t("agents.detail.overview.defaultEnvironmentLabel")}
										</p>
										<p className="text-xs text-muted-foreground">
											{t("agents.detail.overview.defaultEnvironmentHint")}
										</p>
									</div>
									<DefaultEnvironmentSelect
										projectId={projectId}
										value={defaultEnvironmentId}
										onChange={setDefaultEnvironmentId}
										disabled={!canWrite}
										className="w-56"
									/>
								</div>
							)}

							{projectId && selectedEnvironment && (
								<div className="flex items-center justify-between gap-3">
									<div>
										<p className="text-sm font-medium">
											{t("agents.detail.overview.defaultFolderLabel")}
										</p>
										<p className="text-xs text-muted-foreground">
											{t("agents.detail.overview.defaultFolderHint")}
										</p>
									</div>
									<DefaultFolderSelect
										projectId={projectId}
										environment={selectedEnvironment}
										value={defaultFolderId}
										onChange={setDefaultFolderId}
										disabled={!canWrite}
										className="w-56"
									/>
								</div>
							)}

							{/* Docker access only applies to the disposable per-conversation
							    sandbox — once a static default environment is picked, that
							    environment's own Docker setting (set at creation) governs
							    instead, so this toggle no longer means anything. */}
							{/* Shown when the deployment allows docker, or when this
							    agent already has it on — an existing docker-enabled agent
							    must keep a way to switch it off. */}
							{!defaultEnvironmentId && (dockerInSandbox || dockerEnabled) && (
								<div className="flex items-center justify-between gap-3">
									<div>
										<p className="text-sm font-medium">
											{t("agents.detail.overview.dockerEnabledLabel")}
										</p>
										<p className="text-xs text-muted-foreground">
											{t("agents.detail.overview.dockerEnabledHint")}
										</p>
									</div>
									<Switch
										checked={dockerEnabled}
										onCheckedChange={setDockerEnabled}
										disabled={!canWrite}
									/>
								</div>
							)}
						</div>
					</div>
				</>
			)}

			{canWrite && (
				<div className="flex items-center gap-3 pt-2">
					<Button onClick={() => saveMutation.mutate()} disabled={!canSave}>
						{saveMutation.isPending ? (
							<Spinner aria-hidden="true" className="mr-2" />
						) : (
							<Save className="size-4 mr-2" />
						)}
						{t("agents.detail.overview.saveChanges")}
					</Button>
				</div>
			)}
		</div>
	);
}

// ── Local Bridge Panel (ACP agents, embedded in Overview) ───────────────────────

function LocalBridgePanel({
	projectId,
	agentId,
	acpProvider,
	hasToken,
	hasKey,
	canWrite,
	onTokenGenerated,
}: {
	projectId?: string;
	agentId: string;
	acpProvider: ACPProvider;
	hasToken: boolean;
	hasKey: boolean;
	canWrite: boolean;
	onTokenGenerated: () => void;
}) {
	const { t } = useTranslation("projects");
	return (
		<div>
			<p className="text-sm font-medium mb-1">
				{t("agents.acpSetup.panelTitle")}
			</p>
			<p className="text-xs text-muted-foreground mb-3">
				{t("agents.acpSetup.panelDescription")}
			</p>
			<AcpBridgeSetup
				projectId={projectId}
				agentId={agentId}
				acpProvider={acpProvider}
				hasToken={hasToken}
				hasKey={hasKey}
				canWrite={canWrite}
				onTokenGenerated={onTokenGenerated}
			/>
		</div>
	);
}

// ── Verify CLI Login Panel (provider_cli agents, embedded in Overview) ──────────
//
// provider_cli agents can't be global-scope (decision enforced server-side —
// see agentdom.ErrCLIProviderNotSupportedForGlobalAgents), so projectId is
// always defined in practice whenever this renders; still typed optional
// (matching OverviewTab's own prop) and guarded rather than asserted.

function VerifyCLILoginPanel({
	projectId,
	agentId,
	environmentId,
	lastVerifiedAt,
	canWrite,
	onVerified,
}: {
	projectId?: string;
	agentId: string;
	environmentId: string | null;
	lastVerifiedAt: string | null;
	canWrite: boolean;
	onVerified: () => void;
}) {
	const { t } = useTranslation("projects");
	const verifyMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => {
			if (!projectId) throw new Error("no project");
			return verifyCLILogin(projectId, agentId);
		},
		onSuccess: onVerified,
	});

	return (
		<div>
			<p className="text-sm font-medium mb-1">
				{t("agents.detail.overview.cliLoginPanelTitle")}
			</p>
			<p className="text-xs text-muted-foreground mb-3">
				{t("agents.detail.overview.cliLoginPanelDescription")}
			</p>
			<div className="flex flex-wrap items-center gap-2">
				{projectId && environmentId && (
					<Link
						to="/projects/$projectId/environments/$environmentId/terminal"
						params={{ projectId, environmentId }}
						target="_blank"
						rel="noopener noreferrer"
						className={buttonVariants({ variant: "outline", size: "sm" })}
					>
						<ExternalLink className="size-3.5 mr-1.5" />
						{t("agents.detail.overview.cliLoginOpenTerminal")}
					</Link>
				)}
				{canWrite && projectId && (
					<Button
						size="sm"
						variant="outline"
						onClick={() => verifyMutation.mutate()}
						disabled={verifyMutation.isPending || !environmentId}
					>
						{verifyMutation.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5 mr-1.5" />
						) : (
							<CircleCheck className="size-3.5 mr-1.5" />
						)}
						{t("agents.detail.overview.cliLoginVerify")}
					</Button>
				)}
			</div>
			{verifyMutation.isSuccess && (
				<p
					className={`mt-2 text-xs ${verifyMutation.data.authenticated ? "text-success" : "text-muted-foreground"}`}
				>
					{verifyMutation.data.authenticated
						? t("agents.detail.overview.cliLoginVerifiedNow")
						: t("agents.detail.overview.cliLoginNotAuthenticated")}
				</p>
			)}
			{verifyMutation.isError && (
				<p className="mt-2 text-xs text-destructive">
					{t("agents.detail.overview.cliLoginVerifyFailed")}
				</p>
			)}
			{!verifyMutation.isSuccess && lastVerifiedAt && (
				<p className="mt-2 text-xs text-muted-foreground">
					{t("agents.detail.overview.cliLoginLastVerified", {
						date: new Date(lastVerifiedAt).toLocaleString(),
					})}
				</p>
			)}
			{!environmentId && (
				<p className="mt-2 text-xs text-destructive">
					{t("agents.detail.overview.cliLoginNoEnvironment")}
				</p>
			)}
		</div>
	);
}

// ── System (read-only) rows ───────────────────────────────────────────────────
// Interstorm-provided MCP servers/skills every agent gets regardless of its own
// configuration. Shown for visibility only: always on, never editable.

function SystemResourceRow({
	icon,
	name,
	detail,
}: {
	icon: React.ReactNode;
	name: string;
	detail?: string;
}) {
	const { t } = useTranslation("projects");
	return (
		<div className="flex items-center justify-between gap-3 rounded-lg border border-border/60 bg-muted/30 px-4 py-3">
			<div className="flex items-center gap-3 min-w-0">
				{icon}
				<div className="min-w-0">
					<div className="flex items-center gap-2">
						<p className="text-sm font-medium truncate">{name}</p>
						<Badge variant="secondary" className="text-[10px] px-1.5 py-0">
							{t("agents.detail.system.badge")}
						</Badge>
					</div>
					{detail && (
						<p className="text-xs text-muted-foreground truncate">{detail}</p>
					)}
				</div>
			</div>
			<Switch checked disabled aria-label={name} />
		</div>
	);
}

// skillDescription pulls the one-line description out of a bundled skill's
// YAML frontmatter (folded/quoted forms included); "" when there isn't one.
function skillDescription(content: string): string {
	const fm = content.match(/^---\s*\n([\s\S]*?)\n---/);
	if (!fm) return "";
	const m = fm[1].match(
		/^description:\s*(?:[>|][-+]?\s*\n((?:[ \t]+.*\n?)+)|(.*))$/m,
	);
	if (!m) return "";
	const raw = (m[1] ?? m[2] ?? "").replace(/\s*\n\s*/g, " ").trim();
	return raw.replace(/^(["'])(.*)\1$/, "$2");
}

// ── MCP Servers Tab ───────────────────────────────────────────────────────────

function AddMCPServerDialog({
	projectId,
	agentId,
	open,
	onOpenChange,
}: {
	projectId?: string;
	agentId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [serverName, setServerName] = useState("");
	const [transport, setTransport] = useState<"stdio" | "sse" | "http">("stdio");
	const [command, setCommand] = useState("");
	const [args, setArgs] = useState("");
	const [url, setUrl] = useState("");

	const addMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => {
			const payload = {
				server_name: serverName.trim(),
				transport,
				command: transport === "stdio" ? command.trim() || null : null,
				args:
					transport === "stdio"
						? args
								.split(/\s+/)
								.map((a) => a.trim())
								.filter(Boolean)
						: [],
				url: transport !== "stdio" ? url.trim() || null : null,
			};
			return projectId
				? addMCPServer(projectId, agentId, payload)
				: addGlobalMCPServer(agentId, payload);
		},
		onSuccess: () => {
			qc.invalidateQueries({
				queryKey: (projectId
					? agentMCPServersQueryOptions(projectId, agentId)
					: globalAgentMCPServersQueryOptions(agentId)
				).queryKey,
			});
			onOpenChange(false);
			setServerName("");
			setCommand("");
			setArgs("");
			setUrl("");
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="max-w-md">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<Server className="size-4 text-primary" />
						{t("agents.detail.mcp.addDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.mcp.addDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4 py-2">
					<div className="space-y-1.5">
						<Label>{t("agents.detail.mcp.addDialog.serverNameLabel")}</Label>
						<Input
							placeholder="filesystem"
							value={serverName}
							onChange={(e) => setServerName(e.target.value)}
						/>
					</div>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.mcp.addDialog.transportLabel")}</Label>
						<Select
							value={transport}
							onValueChange={(v) => setTransport(v as typeof transport)}
						>
							<SelectTrigger>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="stdio">stdio</SelectItem>
								<SelectItem value="sse">SSE</SelectItem>
								<SelectItem value="http">HTTP</SelectItem>
							</SelectContent>
						</Select>
					</div>
					{transport === "stdio" ? (
						<>
							<div className="space-y-1.5">
								<Label>{t("agents.detail.mcp.addDialog.commandLabel")}</Label>
								<Input
									placeholder="npx"
									value={command}
									onChange={(e) => setCommand(e.target.value)}
								/>
							</div>
							<div className="space-y-1.5">
								<Label>
									{t("agents.detail.mcp.addDialog.argsLabel")}{" "}
									<span className="text-muted-foreground font-normal text-xs">
										{t("agents.detail.mcp.addDialog.argsHint")}
									</span>
								</Label>
								<Input
									placeholder="-y @modelcontextprotocol/server-filesystem /tmp"
									value={args}
									onChange={(e) => setArgs(e.target.value)}
								/>
							</div>
						</>
					) : (
						<div className="space-y-1.5">
							<Label>{t("agents.detail.mcp.addDialog.urlLabel")}</Label>
							<Input
								placeholder="https://mcp.example.com/sse"
								value={url}
								onChange={(e) => setUrl(e.target.value)}
							/>
						</div>
					)}
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("agents.detail.mcp.addDialog.cancel")}
					</Button>
					<Button
						onClick={() => addMutation.mutate()}
						disabled={!serverName.trim() || addMutation.isPending}
					>
						{addMutation.isPending ? (
							<Spinner aria-hidden="true" />
						) : (
							t("agents.detail.mcp.addDialog.addServer")
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

function MCPServersTab({
	projectId,
	agentId,
	canWrite,
}: {
	projectId?: string;
	agentId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const { data: servers = [] } = useQuery(
		projectId
			? agentMCPServersQueryOptions(projectId, agentId)
			: globalAgentMCPServersQueryOptions(agentId),
	);
	const [addOpen, setAddOpen] = useState(false);

	const mcpServersKey = (
		projectId
			? agentMCPServersQueryOptions(projectId, agentId)
			: globalAgentMCPServersQueryOptions(agentId)
	).queryKey;

	const toggleMutation = useMutation({
		meta: { success: "updated", subject: "mcpServer" },
		mutationFn: (s: AgentMCPServer) => {
			const payload = { is_enabled: !s.is_enabled };
			return projectId
				? updateMCPServer(projectId, agentId, s.id, payload)
				: updateGlobalMCPServer(agentId, s.id, payload);
		},
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: mcpServersKey });
		},
	});

	const deleteMutation = useMutation({
		meta: { success: "removed", subject: "mcpServer" },
		mutationFn: (id: string) =>
			projectId
				? deleteMCPServer(projectId, agentId, id)
				: deleteGlobalMCPServer(agentId, id),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: mcpServersKey });
		},
	});

	return (
		<div className="space-y-4">
			<div className="flex items-center justify-between">
				<p className="text-sm text-muted-foreground">
					{t("agents.detail.mcp.serverCount", { count: servers.length })}
				</p>
				{canWrite && (
					<Button size="sm" onClick={() => setAddOpen(true)}>
						<Plus className="size-4 mr-1.5" />
						{t("agents.detail.mcp.addServer")}
					</Button>
				)}
			</div>

			{servers.length === 0 ? (
				<div className="flex flex-col items-center justify-center gap-3 py-14 rounded-xl border border-dashed border-border">
					<Server className="size-8 text-muted-foreground/40" />
					<p className="text-sm text-muted-foreground">
						{t("agents.detail.mcp.empty.title")}
					</p>
					{canWrite && (
						<Button
							size="sm"
							variant="outline"
							onClick={() => setAddOpen(true)}
						>
							<Plus className="size-3.5 mr-1" />
							{t("agents.detail.mcp.empty.addFirstServer")}
						</Button>
					)}
				</div>
			) : (
				<div className="space-y-2">
					{servers.map((s) => (
						<div
							key={s.id}
							className="flex items-center justify-between gap-3 rounded-lg border border-border/60 bg-card px-4 py-3"
						>
							<div className="flex items-center gap-3 min-w-0">
								<Server className="size-4 text-muted-foreground shrink-0" />
								<div className="min-w-0">
									<p className="text-sm font-medium truncate">
										{s.server_name}
									</p>
									<p className="text-xs text-muted-foreground font-mono truncate">
										{s.transport}
										{s.command ? ` · ${s.command}` : ""}
										{s.url ? ` · ${s.url}` : ""}
									</p>
								</div>
							</div>
							<div className="flex items-center gap-2 shrink-0">
								<Switch
									aria-label={s.server_name}
									checked={s.is_enabled}
									onCheckedChange={() => canWrite && toggleMutation.mutate(s)}
									disabled={!canWrite || toggleMutation.isPending}
								/>
								{canWrite && (
									<Button
										variant="ghost"
										size="icon"
										className="size-7 text-muted-foreground hover:text-destructive"
										onClick={() => deleteMutation.mutate(s.id)}
										disabled={deleteMutation.isPending}
									>
										<Trash2 className="size-3.5" />
									</Button>
								)}
							</div>
						</div>
					))}
				</div>
			)}

			<div className="space-y-2">
				<div>
					<p className="text-sm font-medium">
						{t("agents.detail.mcp.system.title")}
					</p>
					<p className="text-xs text-muted-foreground">
						{t("agents.detail.mcp.system.description")}
					</p>
				</div>
				<SystemResourceRow
					icon={<Server className="size-4 text-muted-foreground shrink-0" />}
					name="interstorm"
					detail={t("agents.detail.mcp.system.interstormDetail")}
				/>
			</div>

			<AddMCPServerDialog
				projectId={projectId}
				agentId={agentId}
				open={addOpen}
				onOpenChange={setAddOpen}
			/>
		</div>
	);
}

// ── Skills Tab ────────────────────────────────────────────────────────────────

export function AddSkillDialog({
	projectId,
	agentId,
	open,
	onOpenChange,
}: {
	projectId?: string;
	agentId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [skillName, setSkillName] = useState("");
	const [source, setSource] = useState<"inline" | "marketplace" | "github_url">(
		"inline",
	);
	const [skillContent, setSkillContent] = useState("");
	const [sourceUrl, setSourceUrl] = useState("");

	const addMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => {
			const payload = {
				skill_name: skillName.trim(),
				skill_source: source,
				skill_content: source === "inline" ? skillContent : undefined,
				source_url: source !== "inline" ? sourceUrl.trim() : null,
			};
			return projectId
				? addSkill(projectId, agentId, payload)
				: addGlobalSkill(agentId, payload);
		},
		onSuccess: () => {
			qc.invalidateQueries({
				queryKey: (projectId
					? agentSkillsQueryOptions(projectId, agentId)
					: globalAgentSkillsQueryOptions(agentId)
				).queryKey,
			});
			onOpenChange(false);
			setSkillName("");
			setSkillContent("");
			setSourceUrl("");
		},
	});

	const addErrorMessage = addMutation.isError
		? (() => {
				switch (getApiErrorCode(addMutation.error)) {
					case ApiErrorCode.AgentSkillNameReserved:
						return t("agents.detail.skills.addDialog.nameReserved");
					case ApiErrorCode.AgentSkillNameInvalid:
						return t("agents.detail.skills.addDialog.nameInvalid");
					default:
						return t("agents.detail.skills.addDialog.addFailed");
				}
			})()
		: null;

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="flex flex-col sm:max-w-[min(42rem,calc(100%_-_2rem))] max-h-[calc(100dvh_-_2rem)] overflow-hidden">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<Wand2 className="size-4 text-primary" />
						{t("agents.detail.skills.addDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.skills.addDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div
					data-slot="skill-dialog-body"
					className="min-h-0 flex-1 space-y-4 overflow-y-auto py-2"
				>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.skills.addDialog.skillNameLabel")}</Label>
						<Input
							placeholder="code-reviewer"
							value={skillName}
							onChange={(e) => setSkillName(e.target.value)}
						/>
					</div>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.skills.addDialog.sourceLabel")}</Label>
						<Select
							value={source}
							onValueChange={(v) => setSource(v as typeof source)}
						>
							<SelectTrigger>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="inline">
									{t("agents.detail.skills.addDialog.sourceInline")}
								</SelectItem>
								<SelectItem value="marketplace">
									{t("agents.detail.skills.addDialog.sourceMarketplace")}
								</SelectItem>
								<SelectItem value="github_url">
									{t("agents.detail.skills.addDialog.sourceGithubUrl")}
								</SelectItem>
							</SelectContent>
						</Select>
					</div>
					{source === "inline" ? (
						<div className="space-y-1.5">
							<Label>
								{t("agents.detail.skills.addDialog.skillContentLabel")}
							</Label>
							<Textarea
								placeholder="# Code Reviewer&#10;&#10;You review pull requests for security, performance…"
								value={skillContent}
								onChange={(e) => setSkillContent(e.target.value)}
								rows={10}
								className="field-sizing-fixed h-64 max-h-[min(24rem,45dvh)] min-h-32 resize-y overflow-y-auto font-mono text-xs"
							/>
						</div>
					) : (
						<div className="space-y-1.5">
							<Label>{t("agents.detail.skills.addDialog.urlLabel")}</Label>
							<Input
								placeholder={
									source === "marketplace"
										? "interstorm/code-reviewer@1.0.0"
										: "https://github.com/org/skills/blob/main/SKILL.md"
								}
								value={sourceUrl}
								onChange={(e) => setSourceUrl(e.target.value)}
							/>
						</div>
					)}
					{addErrorMessage && (
						<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
							{addErrorMessage}
						</p>
					)}
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("agents.detail.skills.addDialog.cancel")}
					</Button>
					<Button
						onClick={() => addMutation.mutate()}
						disabled={!skillName.trim() || addMutation.isPending}
					>
						{addMutation.isPending ? (
							<Spinner aria-hidden="true" />
						) : (
							t("agents.detail.skills.addDialog.addSkill")
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

// SkillCatalogUploadDialog imports a multi-file skill into the workspace
// catalog from either a .zip or a picked directory. Both go to the same
// endpoint: the zip as "file", the directory as one "files" part per file
// whose name is the file's path inside the folder.
function SkillCatalogUploadDialog({
	open,
	onOpenChange,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const zipRef = useRef<HTMLInputElement>(null);
	const folderRef = useRef<HTMLInputElement>(null);
	const [picked, setPicked] = useState<
		{ kind: "zip"; file: File } | { kind: "folder"; files: File[] } | null
	>(null);

	const uploadMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => {
			if (!picked) throw new Error("nothing picked");
			return picked.kind === "zip"
				? uploadSkillZip(picked.file)
				: uploadSkillFolder(picked.files);
		},
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: skillPackagesQueryOptions().queryKey });
			onOpenChange(false);
			setPicked(null);
		},
	});

	// webkitdirectory/directory make Chrome and Firefox present a directory
	// picker and fill each File's webkitRelativePath. React has no prop type
	// for either, so they are spread from a plain object — spreads skip
	// excess-property checking.
	const directoryPicker = { webkitdirectory: "", directory: "" };

	return (
		<Dialog
			open={open}
			onOpenChange={(next) => {
				onOpenChange(next);
				if (!next) setPicked(null);
			}}
		>
			<DialogContent className="max-w-md">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<Upload className="size-4 text-primary" />
						{t("agents.detail.skills.uploadDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.skills.uploadDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-3 py-2">
					<p className="text-xs text-muted-foreground">
						{t("agents.detail.skills.uploadDialog.hint")}
					</p>
					<div className="flex flex-wrap gap-2">
						<Button
							variant="outline"
							size="sm"
							onClick={() => zipRef.current?.click()}
						>
							<Upload className="size-3.5 mr-1.5" />
							{t("agents.detail.skills.uploadDialog.pickZip")}
						</Button>
						<Button
							variant="outline"
							size="sm"
							onClick={() => folderRef.current?.click()}
						>
							<FolderOpen className="size-3.5 mr-1.5" />
							{t("agents.detail.skills.uploadDialog.pickFolder")}
						</Button>
					</div>
					<input
						ref={zipRef}
						type="file"
						accept=".zip,application/zip"
						className="hidden"
						onChange={(e) => {
							const file = e.target.files?.[0];
							if (file) setPicked({ kind: "zip", file });
							e.target.value = "";
						}}
					/>
					<input
						ref={folderRef}
						type="file"
						multiple
						className="hidden"
						{...directoryPicker}
						onChange={(e) => {
							const files = Array.from(e.target.files ?? []);
							if (files.length > 0) setPicked({ kind: "folder", files });
							e.target.value = "";
						}}
					/>
					{picked && (
						<p className="text-sm break-all rounded-md border border-border/60 bg-muted/40 px-3 py-2">
							{picked.kind === "zip"
								? picked.file.name
								: t("agents.detail.skills.uploadDialog.folderPicked", {
										count: picked.files.length,
									})}
						</p>
					)}
					{uploadMutation.isError && (
						<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
							{t(
								`agents.detail.skills.importErrors.${skillPackageErrorKey(uploadMutation.error)}`,
							)}
						</p>
					)}
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("agents.detail.skills.addDialog.cancel")}
					</Button>
					<Button
						onClick={() => uploadMutation.mutate()}
						disabled={!picked || uploadMutation.isPending}
					>
						{uploadMutation.isPending ? (
							<Spinner aria-hidden="true" />
						) : (
							t("agents.detail.skills.uploadDialog.submit")
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

// SkillCatalogGitDialog imports a skill from a public repository: the API
// downloads the repository's archive at the chosen ref, keeps the files under
// the given path, and validates SKILL.md at the result's root.
function SkillCatalogGitDialog({
	open,
	onOpenChange,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [repositoryUrl, setRepositoryUrl] = useState("");
	const [path, setPath] = useState("");
	const [ref, setRef] = useState("");

	const importMutation = useMutation({
		meta: { silent: true },
		mutationFn: () =>
			importSkillFromGit({
				repository_url: repositoryUrl.trim(),
				path: path.trim() || undefined,
				ref: ref.trim() || undefined,
			}),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: skillPackagesQueryOptions().queryKey });
			onOpenChange(false);
			setRepositoryUrl("");
			setPath("");
			setRef("");
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="max-w-md">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<GitBranch className="size-4 text-primary" />
						{t("agents.detail.skills.gitDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.skills.gitDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4 py-2">
					<div className="space-y-1.5">
						<Label>{t("agents.detail.skills.gitDialog.repositoryLabel")}</Label>
						<Input
							placeholder="https://github.com/org/skills"
							value={repositoryUrl}
							onChange={(e) => setRepositoryUrl(e.target.value)}
						/>
					</div>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.skills.gitDialog.pathLabel")}</Label>
						<Input
							placeholder="skills/pdf-report"
							value={path}
							onChange={(e) => setPath(e.target.value)}
						/>
					</div>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.skills.gitDialog.refLabel")}</Label>
						<Input
							placeholder="main"
							value={ref}
							onChange={(e) => setRef(e.target.value)}
						/>
					</div>
					<p className="text-xs text-muted-foreground">
						{t("agents.detail.skills.gitDialog.hint")}
					</p>
					{importMutation.isError && (
						<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
							{t(
								`agents.detail.skills.importErrors.${skillPackageErrorKey(importMutation.error)}`,
							)}
						</p>
					)}
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("agents.detail.skills.addDialog.cancel")}
					</Button>
					<Button
						onClick={() => importMutation.mutate()}
						disabled={!repositoryUrl.trim() || importMutation.isPending}
					>
						{importMutation.isPending ? (
							<Spinner aria-hidden="true" />
						) : (
							t("agents.detail.skills.gitDialog.submit")
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

function SkillsTab({
	projectId,
	agentId,
	agentType,
	canWrite,
}: {
	projectId?: string;
	agentId: string;
	agentType: AgentType;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const { data: skills = [] } = useQuery(
		projectId
			? agentSkillsQueryOptions(projectId, agentId)
			: globalAgentSkillsQueryOptions(agentId),
	);
	const { data: systemSkills = [] } = useQuery(
		systemSkillsQueryOptions(agentType),
	);
	// The workspace catalog is shared by every agent, so its query is keyed
	// without one — see skillPackagesQueryOptions.
	const { data: packages = [] } = useQuery(skillPackagesQueryOptions());
	const [addOpen, setAddOpen] = useState(false);
	const [uploadOpen, setUploadOpen] = useState(false);
	const [gitOpen, setGitOpen] = useState(false);

	const skillsKey = (
		projectId
			? agentSkillsQueryOptions(projectId, agentId)
			: globalAgentSkillsQueryOptions(agentId)
	).queryKey;

	const toggleMutation = useMutation({
		meta: { success: "updated", subject: "skill" },
		mutationFn: (s: AgentSkill) => {
			const payload = { is_enabled: !s.is_enabled };
			return projectId
				? updateSkill(projectId, agentId, s.id, payload)
				: updateGlobalSkill(agentId, s.id, payload);
		},
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: skillsKey });
		},
	});

	const deleteMutation = useMutation({
		meta: { success: "removed", subject: "skill" },
		mutationFn: (id: string) =>
			projectId
				? deleteSkill(projectId, agentId, id)
				: deleteGlobalSkill(agentId, id),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: skillsKey });
		},
	});

	// attachedByPackage answers the catalog checkbox: which agent_skills row,
	// if any, attaches this package to this agent. A row is the same record an
	// inline skill uses — attaching from the catalog just also stamps its
	// package_id, which is what makes the package's files reach the sandbox.
	const attachedByPackage = new Map<string, AgentSkill>();
	for (const s of skills) {
		if (s.package_id) attachedByPackage.set(s.package_id, s);
	}

	// catalogMutation attaches (POST with package_id) or detaches (DELETE of
	// the row that attached it), whichever the current state calls for, so the
	// checkbox is the only control the catalog needs.
	const catalogMutation = useMutation({
		meta: { success: "updated", subject: "skill" },
		mutationFn: async (pkg: SkillPackage) => {
			const attached = attachedByPackage.get(pkg.id);
			if (attached) {
				await (projectId
					? deleteSkill(projectId, agentId, attached.id)
					: deleteGlobalSkill(agentId, attached.id));
				return;
			}
			await (projectId
				? addSkill(projectId, agentId, { package_id: pkg.id })
				: addGlobalSkill(agentId, { package_id: pkg.id }));
		},
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: skillsKey });
			qc.invalidateQueries({ queryKey: skillPackagesQueryOptions().queryKey });
		},
	});

	return (
		<div className="space-y-4">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<p className="text-sm text-muted-foreground">
					{t("agents.detail.skills.skillCount", { count: skills.length })}
				</p>
				{canWrite && (
					<div className="flex flex-wrap items-center gap-2">
						<Button
							size="sm"
							variant="outline"
							onClick={() => setUploadOpen(true)}
						>
							<Upload className="size-4 mr-1.5" />
							{t("agents.detail.skills.upload")}
						</Button>
						<Button
							size="sm"
							variant="outline"
							onClick={() => setGitOpen(true)}
						>
							<GitBranch className="size-4 mr-1.5" />
							{t("agents.detail.skills.importGit")}
						</Button>
						<Button size="sm" onClick={() => setAddOpen(true)}>
							<Plus className="size-4 mr-1.5" />
							{t("agents.detail.skills.addSkill")}
						</Button>
					</div>
				)}
			</div>

			{skills.length === 0 ? (
				<div className="flex flex-col items-center justify-center gap-3 py-14 rounded-xl border border-dashed border-border">
					<Wand2 className="size-8 text-muted-foreground/40" />
					<p className="text-sm text-muted-foreground">
						{t("agents.detail.skills.empty.title")}
					</p>
					{canWrite && (
						<Button
							size="sm"
							variant="outline"
							onClick={() => setAddOpen(true)}
						>
							<Plus className="size-3.5 mr-1" />
							{t("agents.detail.skills.empty.addFirstSkill")}
						</Button>
					)}
				</div>
			) : (
				<div className="space-y-2">
					{skills.map((s) => (
						<div
							key={s.id}
							className="flex items-center justify-between gap-3 rounded-lg border border-border/60 bg-card px-4 py-3"
						>
							<div className="flex items-center gap-3 min-w-0">
								<Code2 className="size-4 text-muted-foreground shrink-0" />
								<div className="min-w-0">
									<p className="text-sm font-medium truncate">{s.skill_name}</p>
									<p className="text-xs text-muted-foreground">
										{s.skill_source}
										{s.source_url ? ` · ${s.source_url}` : ""}
									</p>
								</div>
							</div>
							<div className="flex items-center gap-2 shrink-0">
								<Switch
									aria-label={s.skill_name}
									checked={s.is_enabled}
									onCheckedChange={() => canWrite && toggleMutation.mutate(s)}
									disabled={!canWrite || toggleMutation.isPending}
								/>
								{canWrite && (
									<Button
										variant="ghost"
										size="icon"
										className="size-7 text-muted-foreground hover:text-destructive"
										onClick={() => deleteMutation.mutate(s.id)}
										disabled={deleteMutation.isPending}
									>
										<Trash2 className="size-3.5" />
									</Button>
								)}
							</div>
						</div>
					))}
				</div>
			)}

			{/* Workspace skill catalog — multi-file skills (scripts, templates,
			    assets) attach and detach by checkbox, preview their files, refresh
			    from Git and delete with a confirmation. */}
			<SkillCatalog
				packages={packages}
				attachedByPackage={attachedByPackage}
				agentType={agentType}
				canWrite={canWrite}
				onToggle={catalogMutation.mutate}
				togglePending={catalogMutation.isPending}
				onChanged={() => qc.invalidateQueries({ queryKey: skillsKey })}
			/>

			{systemSkills.length > 0 && (
				<div className="space-y-2">
					<div>
						<p className="text-sm font-medium">
							{t("agents.detail.skills.system.title")}
						</p>
						<p className="text-xs text-muted-foreground">
							{t("agents.detail.skills.system.description")}
						</p>
					</div>
					{systemSkills.map((s) => (
						<SystemResourceRow
							key={s.path}
							icon={<Code2 className="size-4 text-muted-foreground shrink-0" />}
							name={s.name}
							detail={skillDescription(s.content)}
						/>
					))}
				</div>
			)}

			<AddSkillDialog
				projectId={projectId}
				agentId={agentId}
				open={addOpen}
				onOpenChange={setAddOpen}
			/>
			<SkillCatalogUploadDialog
				open={uploadOpen}
				onOpenChange={setUploadOpen}
			/>
			<SkillCatalogGitDialog open={gitOpen} onOpenChange={setGitOpen} />
		</div>
	);
}

// ── Memory Tab ───────────────────────────────────────────────────────────────

function formatFileSize(bytes: number): string {
	if (bytes < 1024) return `${bytes} B`;
	if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
	return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function AddMemoryDialog({
	projectId,
	agentId,
	open,
	onOpenChange,
}: {
	projectId?: string;
	agentId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [content, setContent] = useState("");
	const [files, setFiles] = useState<File[]>([]);
	const fileInputRef = useRef<HTMLInputElement>(null);

	const memoriesKey = (
		projectId
			? agentMemoriesQueryOptions(projectId, agentId)
			: globalAgentMemoriesQueryOptions(agentId)
	).queryKey;

	const trimmed = content.trim();
	const tooLong = trimmed.length > AGENT_MEMORY_MAX_LENGTH;
	const tooManyFiles = files.length > AGENT_MEMORY_MAX_FILES;
	const oversizedFile = files.find((f) => f.size > AGENT_MEMORY_FILE_MAX_SIZE);

	const addMutation = useMutation({
		meta: { success: "added", subject: "memory" },
		mutationFn: () => {
			if (files.length > 0) {
				return projectId
					? addMemoryWithFiles(projectId, agentId, {
							content: trimmed || undefined,
							files,
						})
					: addGlobalMemoryWithFiles(agentId, {
							content: trimmed || undefined,
							files,
						});
			}
			return projectId
				? addMemory(projectId, agentId, { content: trimmed })
				: addGlobalMemory(agentId, { content: trimmed });
		},
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: memoriesKey });
			onOpenChange(false);
			setContent("");
			setFiles([]);
		},
	});

	const canSubmit =
		(!!trimmed || files.length > 0) &&
		!tooLong &&
		!tooManyFiles &&
		!oversizedFile &&
		!addMutation.isPending;

	const addErrorMessage = addMutation.isError
		? (() => {
				switch (getApiErrorCode(addMutation.error)) {
					case ApiErrorCode.AgentMemoryContentInvalid:
						return t("agents.detail.memory.addDialog.contentInvalid", {
							max: AGENT_MEMORY_MAX_LENGTH,
						});
					case ApiErrorCode.AgentMemoryFileCountExceeded:
						return t("agents.detail.memory.addDialog.fileCountExceeded", {
							max: AGENT_MEMORY_MAX_FILES,
						});
					case ApiErrorCode.AttachmentTooLarge:
						return t("agents.detail.memory.addDialog.fileTooLarge", {
							size: formatFileSize(AGENT_MEMORY_FILE_MAX_SIZE),
						});
					case ApiErrorCode.AttachmentTypeBlocked:
						return t("agents.detail.memory.addDialog.fileTypeBlocked");
					default:
						return t("agents.detail.memory.addDialog.saveFailed");
				}
			})()
		: null;

	const handleFileChange = (e: React.ChangeEvent<HTMLInputElement>) => {
		const selected = Array.from(e.target.files ?? []);
		setFiles(selected.slice(0, AGENT_MEMORY_MAX_FILES));
		if (fileInputRef.current) fileInputRef.current.value = "";
	};

	const removeFile = (index: number) => {
		setFiles((prev) => prev.filter((_, i) => i !== index));
	};

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="max-w-lg">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<Brain className="size-4 text-primary" />
						{t("agents.detail.memory.addDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.memory.addDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4 py-2">
					<div className="space-y-1.5">
						<Label>{t("agents.detail.memory.addDialog.contentLabel")}</Label>
						<Textarea
							rows={6}
							maxLength={AGENT_MEMORY_MAX_LENGTH}
							placeholder={t(
								"agents.detail.memory.addDialog.contentPlaceholder",
							)}
							value={content}
							onChange={(e) => setContent(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{files.length > 0
								? t("agents.detail.memory.addDialog.contentOptional")
								: t("agents.detail.memory.addDialog.contentHint", {
										max: AGENT_MEMORY_MAX_LENGTH,
									})}
						</p>
					</div>
					<div className="space-y-1.5">
						<div className="flex items-center justify-between">
							<Label>{t("agents.detail.memory.addDialog.filesLabel")}</Label>
							<span className="text-xs text-muted-foreground">
								{t("agents.detail.memory.addDialog.fileCounter", {
									count: files.length,
									max: AGENT_MEMORY_MAX_FILES,
								})}
							</span>
						</div>
						<input
							ref={fileInputRef}
							type="file"
							multiple
							className="hidden"
							onChange={handleFileChange}
						/>
						<Button
							variant="outline"
							size="sm"
							type="button"
							onClick={() => fileInputRef.current?.click()}
							disabled={files.length >= AGENT_MEMORY_MAX_FILES}
						>
							<Upload className="size-3.5 mr-1.5" />
							{t("agents.detail.memory.addDialog.addFiles")}
						</Button>
						{files.length > 0 && (
							<div className="space-y-1 mt-2">
								{files.map((file, i) => (
									<div
										key={`${file.name}-${file.size}-${file.lastModified}`}
										className="flex items-center justify-between gap-2 rounded-md border border-border/60 bg-muted/30 px-2.5 py-1.5"
									>
										<div className="flex items-center gap-2 min-w-0">
											<span className="text-sm truncate">{file.name}</span>
											<span className="text-xs text-muted-foreground shrink-0">
												{formatFileSize(file.size)}
											</span>
										</div>
										<Button
											variant="ghost"
											size="icon"
											className="size-6 shrink-0 text-muted-foreground hover:text-destructive"
											onClick={() => removeFile(i)}
										>
											<X className="size-3" />
										</Button>
									</div>
								))}
							</div>
						)}
						{tooManyFiles && (
							<p className="text-xs text-destructive">
								{t("agents.detail.memory.addDialog.fileCountExceeded", {
									max: AGENT_MEMORY_MAX_FILES,
								})}
							</p>
						)}
						{oversizedFile && (
							<p className="text-xs text-destructive">
								{t("agents.detail.memory.addDialog.fileTooLarge", {
									size: formatFileSize(AGENT_MEMORY_FILE_MAX_SIZE),
								})}
							</p>
						)}
					</div>
					{addErrorMessage && (
						<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
							{addErrorMessage}
						</p>
					)}
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("agents.detail.memory.addDialog.cancel")}
					</Button>
					<Button onClick={() => addMutation.mutate()} disabled={!canSubmit}>
						{addMutation.isPending ? (
							<Spinner aria-hidden="true" />
						) : (
							t("agents.detail.memory.addDialog.save")
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

function MemoryTab({
	projectId,
	agentId,
	canWrite,
}: {
	projectId?: string;
	agentId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const memoriesQuery = projectId
		? agentMemoriesQueryOptions(projectId, agentId)
		: globalAgentMemoriesQueryOptions(agentId);
	const { data: memories = [] } = useQuery(memoriesQuery);
	const [addOpen, setAddOpen] = useState(false);

	const deleteMutation = useMutation({
		meta: { success: "removed", subject: "memory" },
		mutationFn: (id: string) =>
			projectId
				? deleteMemory(projectId, agentId, id)
				: deleteGlobalMemory(agentId, id),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: memoriesQuery.queryKey });
		},
	});

	const deleteFileMutation = useMutation({
		meta: { success: "removed", subject: "memory file" },
		mutationFn: (vars: { memoryId: string; fileId: string }) =>
			projectId
				? deleteMemoryFile(projectId, agentId, vars.memoryId, vars.fileId)
				: deleteGlobalMemoryFile(agentId, vars.memoryId, vars.fileId),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: memoriesQuery.queryKey });
		},
	});

	return (
		<div className="space-y-4">
			<div className="flex items-start justify-between gap-4">
				<div className="space-y-1">
					<p className="text-sm font-medium">
						{t("agents.detail.memory.count", { count: memories.length })}
					</p>
					<p className="text-sm text-muted-foreground">
						{t("agents.detail.memory.description")}
					</p>
					<p className="text-xs text-muted-foreground">
						{projectId
							? t("agents.detail.memory.projectScopeHint")
							: t("agents.detail.memory.globalScopeHint")}
					</p>
				</div>
				{canWrite && (
					<Button size="sm" onClick={() => setAddOpen(true)}>
						<Plus className="size-4 mr-1.5" />
						{t("agents.detail.memory.addMemory")}
					</Button>
				)}
			</div>

			{memories.length === 0 ? (
				<div className="flex flex-col items-center justify-center gap-3 py-14 rounded-xl border border-dashed border-border">
					<Brain className="size-8 text-muted-foreground/40" />
					<p className="text-sm font-medium">
						{t("agents.detail.memory.empty.title")}
					</p>
					<p className="max-w-sm text-center text-sm text-muted-foreground">
						{t("agents.detail.memory.empty.description")}
					</p>
				</div>
			) : (
				<div className="space-y-2">
					{memories.map((m) => (
						<div
							key={m.id}
							className="flex items-start justify-between gap-3 rounded-lg border border-border/60 bg-card px-4 py-3"
						>
							<div className="flex items-start gap-3 min-w-0">
								<Brain className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
								<div className="min-w-0 space-y-1">
									{m.content ? (
										<p className="text-sm whitespace-pre-wrap break-words">
											{m.content}
										</p>
									) : (
										<p className="text-sm text-muted-foreground italic">
											{t("agents.detail.memory.fileOnly")}
										</p>
									)}
									{m.files && m.files.length > 0 && (
										<div className="flex flex-wrap gap-1.5 mt-1">
											{m.files.map((f) => {
												const url = projectId
													? memoryFileContentUrl(projectId, agentId, f.id)
													: globalMemoryFileContentUrl(agentId, f.id);
												return (
													<span
														key={f.id}
														className="inline-flex items-center gap-1 rounded-md border border-border/60 bg-muted/40 px-2 py-0.5 text-xs"
													>
														<a
															href={url}
															download={f.file_name}
															className="truncate max-w-[180px] hover:underline"
															title={f.file_name}
														>
															{f.file_name}
														</a>
														<span className="text-muted-foreground shrink-0">
															{formatFileSize(f.size)}
														</span>
														{canWrite && (
															<button
																type="button"
																className="shrink-0 text-muted-foreground hover:text-destructive"
																title={t("agents.detail.memory.files.delete")}
																onClick={() =>
																	deleteFileMutation.mutate({
																		memoryId: m.id,
																		fileId: f.id,
																	})
																}
																disabled={deleteFileMutation.isPending}
															>
																<X className="size-3" />
															</button>
														)}
													</span>
												);
											})}
										</div>
									)}
									<p className="text-xs text-muted-foreground">
										{t("agents.detail.memory.added", {
											date: formatDate(m.created_at),
										})}
										{m.last_used_at
											? ` · ${t("agents.detail.memory.lastUsed", {
													date: formatDate(m.last_used_at),
												})}`
											: ""}
									</p>
								</div>
							</div>
							{canWrite && (
								<Button
									variant="ghost"
									size="icon"
									title={t("agents.detail.memory.forget")}
									className="size-7 shrink-0 text-muted-foreground hover:text-destructive"
									onClick={() => deleteMutation.mutate(m.id)}
									disabled={deleteMutation.isPending}
								>
									<Trash2 className="size-3.5" />
								</Button>
							)}
						</div>
					))}
				</div>
			)}

			<AddMemoryDialog
				projectId={projectId}
				agentId={agentId}
				open={addOpen}
				onOpenChange={setAddOpen}
			/>
		</div>
	);
}

// ── Environment Variables Tab ────────────────────────────────────────────────

const ENV_VAR_KEY_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/;

function AddEnvVarDialog({
	projectId,
	agentId,
	open,
	onOpenChange,
}: {
	projectId?: string;
	agentId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [key, setKey] = useState("");
	const [value, setValue] = useState("");

	const isKeyValid = ENV_VAR_KEY_PATTERN.test(key.trim());

	const addMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => {
			const payload = { key: key.trim(), value };
			return projectId
				? addEnvVar(projectId, agentId, payload)
				: addGlobalEnvVar(agentId, payload);
		},
		onSuccess: () => {
			qc.invalidateQueries({
				queryKey: (projectId
					? agentEnvVarsQueryOptions(projectId, agentId)
					: globalAgentEnvVarsQueryOptions(agentId)
				).queryKey,
			});
			onOpenChange(false);
			setKey("");
			setValue("");
		},
	});

	const addErrorMessage = addMutation.isError
		? (() => {
				switch (getApiErrorCode(addMutation.error)) {
					case ApiErrorCode.AgentEnvVarKeyTaken:
						return t("agents.detail.envVars.addDialog.keyTaken");
					case ApiErrorCode.AgentEnvVarKeyReserved:
						return t("agents.detail.envVars.addDialog.keyReserved");
					default:
						return t("agents.detail.envVars.addDialog.addFailed");
				}
			})()
		: null;

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="max-w-md">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<KeyRound className="size-4 text-primary" />
						{t("agents.detail.envVars.addDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.envVars.addDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4 py-2">
					<div className="space-y-1.5">
						<Label>{t("agents.detail.envVars.addDialog.keyLabel")}</Label>
						<Input
							placeholder={t("agents.detail.envVars.addDialog.keyPlaceholder")}
							className="font-mono"
							value={key}
							onChange={(e) => setKey(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("agents.detail.envVars.addDialog.keyHint")}
						</p>
					</div>
					<div className="space-y-1.5">
						<Label>{t("agents.detail.envVars.addDialog.valueLabel")}</Label>
						<Input
							type="password"
							autoComplete="off"
							className="font-mono"
							value={value}
							onChange={(e) => setValue(e.target.value)}
						/>
					</div>
					{addErrorMessage && (
						<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
							{addErrorMessage}
						</p>
					)}
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("agents.detail.envVars.addDialog.cancel")}
					</Button>
					<Button
						onClick={() => addMutation.mutate()}
						disabled={!isKeyValid || !value || addMutation.isPending}
					>
						{addMutation.isPending ? (
							<Spinner aria-hidden="true" />
						) : (
							t("agents.detail.envVars.addDialog.addVariable")
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

function EnvVarsTab({
	projectId,
	agentId,
	canWrite,
}: {
	projectId?: string;
	agentId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const { data: envVars = [] } = useQuery(
		projectId
			? agentEnvVarsQueryOptions(projectId, agentId)
			: globalAgentEnvVarsQueryOptions(agentId),
	);
	const [addOpen, setAddOpen] = useState(false);

	const envVarsKey = (
		projectId
			? agentEnvVarsQueryOptions(projectId, agentId)
			: globalAgentEnvVarsQueryOptions(agentId)
	).queryKey;

	const deleteMutation = useMutation({
		meta: { success: "removed", subject: "envVar" },
		mutationFn: (id: string) =>
			projectId
				? deleteEnvVar(projectId, agentId, id)
				: deleteGlobalEnvVar(agentId, id),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: envVarsKey });
		},
	});

	return (
		<div className="space-y-4">
			<div className="flex items-center justify-between">
				<p className="text-sm text-muted-foreground">
					{t("agents.detail.envVars.count", { count: envVars.length })}
				</p>
				{canWrite && (
					<Button size="sm" onClick={() => setAddOpen(true)}>
						<Plus className="size-4 mr-1.5" />
						{t("agents.detail.envVars.addVariable")}
					</Button>
				)}
			</div>

			{envVars.length === 0 ? (
				<div className="flex flex-col items-center justify-center gap-3 py-14 rounded-xl border border-dashed border-border">
					<KeyRound className="size-8 text-muted-foreground/40" />
					<p className="text-sm text-muted-foreground">
						{t("agents.detail.envVars.empty.title")}
					</p>
					{canWrite && (
						<Button
							size="sm"
							variant="outline"
							onClick={() => setAddOpen(true)}
						>
							<Plus className="size-3.5 mr-1" />
							{t("agents.detail.envVars.empty.addFirst")}
						</Button>
					)}
				</div>
			) : (
				<div className="space-y-2">
					{envVars.map((v) => (
						<div
							key={v.id}
							className="flex items-center justify-between gap-3 rounded-lg border border-border/60 bg-card px-4 py-3"
						>
							<div className="flex items-center gap-3 min-w-0">
								<KeyRound className="size-4 text-muted-foreground shrink-0" />
								<div className="min-w-0">
									<p className="text-sm font-medium font-mono truncate">
										{v.key}
									</p>
									<p className="text-xs text-muted-foreground font-mono truncate">
										{v.value}
									</p>
								</div>
							</div>
							{canWrite && (
								<Button
									variant="ghost"
									size="icon"
									className="size-7 text-muted-foreground hover:text-destructive shrink-0"
									onClick={() => deleteMutation.mutate(v.id)}
									disabled={deleteMutation.isPending}
								>
									<Trash2 className="size-3.5" />
								</Button>
							)}
						</div>
					))}
				</div>
			)}

			<AddEnvVarDialog
				projectId={projectId}
				agentId={agentId}
				open={addOpen}
				onOpenChange={setAddOpen}
			/>
		</div>
	);
}

// ── Page ──────────────────────────────────────────────────────────────────────

const TABS = [
	{ id: "overview", labelKey: "agents.detail.tabs.overview", icon: Bot },
	{
		id: "mcp-servers",
		labelKey: "agents.detail.tabs.mcpServers",
		icon: Server,
	},
	{ id: "skills", labelKey: "agents.detail.tabs.skills", icon: Wand2 },
	{ id: "memory", labelKey: "agents.detail.tabs.memory", icon: Brain },
	{
		id: "knowledge",
		labelKey: "agents.detail.tabs.knowledge",
		icon: BookOpen,
	},
	{
		id: "env-vars",
		labelKey: "agents.detail.tabs.envVars",
		icon: KeyRound,
	},
	{
		id: "global-role",
		labelKey: "agents.detail.tabs.globalRole",
		icon: ShieldCheck,
	},
	{ id: "git", labelKey: "agents.detail.tabs.git", icon: GitBranch },
	{
		id: "activity",
		labelKey: "agents.detail.tabs.activity",
		icon: ActivityIcon,
	},
] as const satisfies {
	id: Tab;
	labelKey: string;
	icon: React.ComponentType<{ className?: string }>;
}[];

export function AgentDetailView({
	projectId,
	agentId,
}: {
	/** Absent for a global agent (no project of its own). */
	projectId?: string;
	agentId: string;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();

	// Both permission hooks are always called (never conditionally, per the
	// rules of hooks) — useProjectPermissions no-ops its own query when
	// projectId is falsy, so only the one matching the current scope
	// actually fetches.
	const { hasProjectPermission } = useProjectPermissions(projectId ?? "");
	const { hasPermission: hasGlobalPermission } = usePermissions();
	const canWrite = projectId
		? hasProjectPermission("agents:write")
		: hasGlobalPermission("agents:write");

	const { data: projectAgent } = useQuery({
		...agentQueryOptions(projectId ?? "", agentId),
		enabled: !!projectId,
	});
	const { data: globalAgentData } = useQuery({
		...globalAgentQueryOptions(agentId),
		enabled: !projectId,
	});
	const agent = projectId ? projectAgent : globalAgentData;

	const [activeTab, setActiveTab] = useState<Tab>(() => {
		const hash = window.location.hash.slice(1);
		if (hash && TABS.map((t) => t.id).includes(hash as Tab)) {
			return hash as Tab;
		}
		return "overview";
	});

	// Sync tab when hash changes (e.g., back button)
	useEffect(() => {
		const handleHashChange = () => {
			const hash = window.location.hash.slice(1);
			if (hash && TABS.map((t) => t.id).includes(hash as Tab)) {
				setActiveTab(hash as Tab);
			}
		};
		window.addEventListener("hashchange", handleHashChange);
		return () => window.removeEventListener("hashchange", handleHashChange);
	}, []);

	const handleTabChange = (tab: Tab) => {
		setActiveTab(tab);
		const url = new URL(window.location.href);
		url.hash = tab;
		window.history.pushState(null, "", url);
	};

	// ACP agents run entirely in the user's own local environment (see the
	// Local Bridge panel on the Overview tab) — Interstorm PRO never forwards tools,
	// MCP servers, skills, or environment variables into that local process,
	// and its knowledge bases are only searched by Interstorm PRO's own chat loop, so
	// none of those tabs apply. A global agent's activity is inherently
	// project-shaped (task/doc activity within one project) and it may be
	// invited into many projects or none, so Activity has no single feed to
	// show and is hidden entirely at global scope. Computed here (before the
	// !agent early return below) so both the correction effect and the render
	// below share one definition — agent?.agent_type is undefined pre-load,
	// which simply leaves the ACP-only filter a no-op until agent arrives.
	const acpHiddenTabs: Tab[] = [
		"mcp-servers",
		"skills",
		"memory",
		"knowledge",
		"env-vars",
	];
	// A provider_cli agent's skills are synced into its underlying CLI's own
	// config (see internal/executor/providercli on the agent-runner side) —
	// shipped for Claude Code only, since Codex/Cursor/Gemini CLI's native
	// skill-file formats aren't confirmed with enough confidence to sync
	// blindly. MCP servers and env vars still apply to every provider_cli
	// agent regardless, so only the Skills tab is conditionally hidden here.
	const cliSkillsUnsupported =
		agent?.agent_type === "provider_cli" &&
		agent.cli_provider !== "claude-code";
	const visibleTabs = TABS.filter((tab) => {
		if (tab.id === "activity" && !projectId) {
			return false;
		}
		if (tab.id === "global-role" && projectId) return false;
		// An agent's Git identity is managed through its project's endpoints.
		if (tab.id === "git" && !projectId) return false;
		if (agent?.agent_type === "acp" && acpHiddenTabs.includes(tab.id)) {
			return false;
		}
		if (tab.id === "skills" && cliSkillsUnsupported) return false;
		return true;
	});

	// A tab restored from location.hash on mount (or left over from a
	// previous agent/scope navigated to via the same route) may not apply
	// here — e.g. "#activity" on a global agent page, or "#mcp-servers" for
	// an agent that turns out to be ACP-type once it loads. Without this,
	// the tab strip silently shows no active button and the content pane
	// below renders nothing (none of its activeTab===X branches match),
	// rather than falling back to a tab that's actually visible.
	useEffect(() => {
		if (!visibleTabs.some((tab) => tab.id === activeTab)) {
			setActiveTab("overview");
		}
	}, [visibleTabs, activeTab]);

	if (!agent) {
		return (
			<div className="flex flex-col gap-4 p-6">
				<Skeleton className="h-16 w-full rounded-xl" />
				<Skeleton className="h-64 w-full rounded-xl" />
			</div>
		);
	}

	return (
		<div className="flex flex-col flex-1 min-h-0">
			{/* Agent header */}
			<div className="border-b border-border/50 px-6 py-5 shrink-0">
				<div className="flex items-center gap-4">
					<AvatarUpload
						basePath={
							projectId
								? `/projects/${projectId}/agents/${agent.id}`
								: `/admin/agents/${agent.id}`
						}
						avatar={{ ...agentAvatar(agent, "full"), size: "lg" }}
						disabled={!canWrite}
						className="size-12 rounded-xl"
						labels={{
							change: t("agents.detail.avatar.change"),
							remove: t("agents.detail.avatar.remove"),
							uploading: t("agents.detail.avatar.uploading"),
							invalidType: t("agents.detail.avatar.errors.invalidType"),
							tooLarge: t("agents.detail.avatar.errors.tooLarge"),
							uploadFailed: t("agents.detail.avatar.errors.uploadFailed"),
							removeFailed: t("agents.detail.avatar.errors.removeFailed"),
						}}
						onChange={(result) => {
							qc.setQueryData(
								(projectId
									? agentQueryOptions(projectId, agent.id)
									: globalAgentQueryOptions(agent.id)
								).queryKey,
								(old) => (old ? { ...old, ...result } : old),
							);
							// The single-agent cache above only fixes this page. Every
							// other place that shows this agent's avatar — the agent
							// list/cards, the chat agent picker, the conversations list,
							// and (via project members) the team page and task
							// assignee/reporter chips — reads from separate query caches
							// that won't pick up the change until invalidated. A global
							// agent can also belong to several projects at once, so the
							// members invalidation matches every project's members query,
							// not just this one.
							qc.invalidateQueries({
								queryKey: projectId
									? ["projects", projectId, "agents"]
									: ["global-agents"],
							});
							qc.invalidateQueries({
								predicate: (query) =>
									query.queryKey[0] === "projects" &&
									query.queryKey[2] === "members",
							});
						}}
					/>
					<div>
						<h1 className="text-lg font-semibold">{agent.name}</h1>
						<div className="flex items-center gap-2 mt-0.5">
							<span className="text-sm text-muted-foreground">
								@{agent.handle}
							</span>
							<span className="text-muted-foreground/40">·</span>
							<Badge variant="secondary" className="text-xs">
								{agent.agent_type === "acp"
									? (agent.acp_provider ?? "acp")
									: agent.agent_type === "provider_cli"
										? (agent.cli_provider ?? "provider_cli")
										: agent.llm_provider}
							</Badge>
						</div>
					</div>
				</div>
			</div>

			<Tabs
				value={activeTab}
				onValueChange={(v) => handleTabChange(v as Tab)}
				className="min-h-0 flex-1 gap-0"
			>
				<div className="border-b border-border/50 px-6 shrink-0 overflow-x-auto">
					<TabsList
						variant="line"
						className="h-10 w-max min-w-full justify-start"
					>
						{visibleTabs.map((tab) => {
							const Icon = tab.icon;
							return (
								<TabsTrigger
									key={tab.id}
									value={tab.id}
									className="flex-none px-3"
								>
									<Icon />
									{t(tab.labelKey)}
								</TabsTrigger>
							);
						})}
					</TabsList>
				</div>

				<TabsContent value="overview" className="flex-1 overflow-auto p-6">
					<OverviewTab
						agent={agent}
						projectId={projectId}
						canWrite={canWrite}
					/>
				</TabsContent>
				<TabsContent value="mcp-servers" className="flex-1 overflow-auto p-6">
					{agent.agent_type !== "acp" && (
						<MCPServersTab
							projectId={projectId}
							agentId={agentId}
							canWrite={canWrite}
						/>
					)}
				</TabsContent>
				<TabsContent value="skills" className="flex-1 overflow-auto p-6">
					{agent.agent_type !== "acp" && !cliSkillsUnsupported && (
						<SkillsTab
							projectId={projectId}
							agentId={agentId}
							agentType={agent.agent_type}
							canWrite={canWrite}
						/>
					)}
				</TabsContent>
				<TabsContent value="memory" className="flex-1 overflow-auto p-6">
					{agent.agent_type !== "acp" && (
						<MemoryTab
							projectId={projectId}
							agentId={agentId}
							canWrite={canWrite}
						/>
					)}
				</TabsContent>
				<TabsContent value="knowledge" className="flex-1 overflow-auto p-6">
					{agent.agent_type !== "acp" && (
						<KnowledgeTab
							projectId={projectId}
							agentId={agentId}
							canWrite={canWrite}
						/>
					)}
				</TabsContent>
				<TabsContent value="env-vars" className="flex-1 overflow-auto p-6">
					{agent.agent_type !== "acp" && (
						<EnvVarsTab
							projectId={projectId}
							agentId={agentId}
							canWrite={canWrite}
						/>
					)}
				</TabsContent>
				<TabsContent value="global-role" className="flex-1 overflow-auto p-6">
					{!projectId && (
						<AgentGlobalRoleTab agent={agent} canWrite={canWrite} />
					)}
				</TabsContent>
				<TabsContent value="git" className="flex-1 overflow-auto p-6">
					{projectId && (
						<AgentGitTab
							projectId={projectId}
							agentId={agentId}
							canWrite={canWrite}
						/>
					)}
				</TabsContent>
				<TabsContent
					value="activity"
					className="flex min-h-0 flex-1 flex-col p-6"
				>
					{projectId && (
						<AgentActivityTab projectId={projectId} agentId={agentId} />
					)}
				</TabsContent>
			</Tabs>
		</div>
	);
}
