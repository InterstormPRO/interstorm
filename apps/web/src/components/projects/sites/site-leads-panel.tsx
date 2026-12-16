import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Code, Copy, RefreshCw } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { notifyError } from "@/lib/notify";
import { listProjectMembers, projectsQueryOptions } from "@/lib/project-api";
import {
	leadsQueryOptions,
	regenerateLeadToken,
	sitesKey,
	updateLeadRouting,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The Leads section of a site (slice D of the Astro Sites plan, extended by
// slice H of the growth plan): a lead is a task. The site's form posts to
// the site's webhook node — the public automation entry the provisioned
// intake owns — and every submission walks the graph (behind the honeypot
// and fill-time anti-spam checks) into a task under the "Leads" inbox. The
// first read provisions the intake (server-side); this panel shows the
// endpoint, the token (shown once per regeneration), the routing config and
// the runs ledger, which refetches every 3s while a run is in flight
// (leadsQueryOptions).
export function SiteLeadsPanel({
	projectId,
	siteId,
}: {
	projectId: string;
	siteId: string;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const { data: intake, isLoading } = useQuery(
		leadsQueryOptions(projectId, siteId),
	);
	const [copied, setCopied] = useState<"url" | "token" | "snippet" | null>(
		null,
	);
	const [tokenDialog, setTokenDialog] = useState<string | null>(null);
	const [snippetDialog, setSnippetDialog] = useState(false);

	// Routing form state (slice H) — synced from the intake whenever it
	// (re)loads, since saving routing re-provisions the intake.
	const [routingProject, setRoutingProject] = useState<string>("");
	const [routingTags, setRoutingTags] = useState<string>("");
	const [routingAssignee, setRoutingAssignee] = useState<string>("");

	useEffect(() => {
		if (!intake) return;
		setRoutingProject(
			intake.target_project_id === projectId ? "" : intake.target_project_id,
		);
		setRoutingTags((intake.tags ?? []).join(", "));
		setRoutingAssignee(intake.assignee_id ?? "");
	}, [intake, projectId]);

	const projectsQuery = useQuery(projectsQueryOptions());
	const targetProjectId = intake?.target_project_id ?? projectId;
	const membersQuery = useQuery({
		queryKey: ["projects", targetProjectId, "members", "lead-assignees"],
		queryFn: () => listProjectMembers(targetProjectId, { pageSize: 100 }),
		enabled: Boolean(targetProjectId),
	});

	const regenerateMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () => regenerateLeadToken(projectId, siteId),
		onSuccess: (token) => setTokenDialog(token),
	});

	const routingMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () =>
			updateLeadRouting(projectId, siteId, {
				project_id: routingProject.length > 0 ? routingProject : null,
				tags: routingTags
					.split(",")
					.map((tag) => tag.trim())
					.filter((tag) => tag.length > 0),
				assignee_id: routingAssignee.length > 0 ? routingAssignee : null,
			}),
		onSuccess: (fresh) => {
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "leads"],
			});
			// Any routing change re-provisions the intake and issues a fresh
			// webhook token — surface it the same way regeneration does.
			if (fresh.token) setTokenDialog(fresh.token);
		},
		onError: (error) => notifyError(error),
	});

	const copy = (what: "url" | "token" | "snippet", value: string) => {
		void navigator.clipboard?.writeText(value);
		setCopied(what);
		window.setTimeout(() => setCopied(null), 1500);
	};

	if (isLoading || !intake) {
		return (
			<div className="space-y-3">
				<Skeleton className="h-10 w-64 rounded-lg" />
				<Skeleton className="h-40 rounded-xl" />
			</div>
		);
	}

	// The absolute URL follows the automation builder's convention: the API
	// returns the path under /api/v1, the origin comes from the browser.
	const webhookUrl = `${window.location.origin}${intake.webhook_path}`;
	const snippet = buildLeadSnippet(webhookUrl, intake.token);

	return (
		<div className="rounded-xl border border-border/60 bg-card divide-y divide-border/50">
			{/* Endpoint */}
			<div className="px-5 py-3.5 space-y-2">
				<div className="flex items-center gap-2">
					<span className="text-xs text-muted-foreground shrink-0">
						{t("sites.detail.leads.webhookUrl")}
					</span>
					<code className="text-xs font-mono truncate flex-1">
						{webhookUrl}
					</code>
					<Button
						variant="ghost"
						size="icon"
						className="size-6 shrink-0 text-muted-foreground hover:text-foreground"
						aria-label={t("sites.detail.leads.copyUrl")}
						onClick={() => copy("url", webhookUrl)}
					>
						{copied === "url" ? (
							<Check className="size-3.5 text-emerald-500" />
						) : (
							<Copy className="size-3.5" />
						)}
					</Button>
					<Button
						variant="ghost"
						size="icon"
						className="size-6 shrink-0 text-muted-foreground hover:text-foreground"
						aria-label={t("sites.detail.leads.copyFormCode")}
						onClick={() => setSnippetDialog(true)}
					>
						<Code className="size-3.5" />
					</Button>
				</div>
				<p className="text-xs text-muted-foreground">
					{t("sites.detail.leads.description")}
				</p>
			</div>

			{/* Routing (slice H) */}
			<div className="px-5 py-3.5 space-y-3">
				<div className="flex items-center justify-between gap-2">
					<span className="text-xs font-medium">
						{t("sites.detail.leads.routing")}
					</span>
					<Button
						size="sm"
						variant="outline"
						onClick={() => routingMutation.mutate()}
						disabled={routingMutation.isPending}
					>
						{routingMutation.isPending
							? t("sites.detail.leads.routingSaving")
							: t("sites.detail.leads.routingSave")}
					</Button>
				</div>
				<p className="text-xs text-muted-foreground">
					{t("sites.detail.leads.routingDescription")}
				</p>
				<div className="grid gap-3 sm:grid-cols-3">
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.routingProject")}
						</Label>
						<Select
							value={routingProject || "__own__"}
							onValueChange={(value) =>
								setRoutingProject(!value || value === "__own__" ? "" : value)
							}
						>
							<SelectTrigger className="h-8 text-xs">
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="__own__">
									{t("sites.detail.leads.routingOwnProject")}
								</SelectItem>
								{(projectsQuery.data?.items ?? [])
									.filter((project) => project.id !== projectId)
									.map((project) => (
										<SelectItem key={project.id} value={project.id}>
											{project.name}
										</SelectItem>
									))}
							</SelectContent>
						</Select>
					</div>
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.routingTags")}
						</Label>
						<Input
							className="h-8 text-xs"
							value={routingTags}
							placeholder={t("sites.detail.leads.routingTagsHint")}
							onChange={(event) => setRoutingTags(event.target.value)}
						/>
					</div>
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.routingAssignee")}
						</Label>
						<Select
							value={routingAssignee || "__none__"}
							onValueChange={(value) =>
								setRoutingAssignee(!value || value === "__none__" ? "" : value)
							}
						>
							<SelectTrigger className="h-8 text-xs">
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="__none__">
									{t("sites.detail.leads.routingNoAssignee")}
								</SelectItem>
								{(membersQuery.data?.items ?? []).map((member) => (
									<SelectItem
										key={member.id}
										value={
											member.user_id ||
											member.agent_id ||
											member.service_account_id ||
											""
										}
									>
										{member.full_name ||
											member.username ||
											member.agent_name ||
											member.id}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
				</div>
			</div>

			{/* Token */}
			<div className="flex flex-wrap items-center gap-2 px-5 py-3">
				<span className="text-xs text-muted-foreground">
					{t("sites.detail.leads.token")}
				</span>
				{intake.has_token ? (
					intake.token ? (
						<>
							<code className="text-xs font-mono truncate max-w-56">
								{intake.token}
							</code>
							<Button
								variant="ghost"
								size="icon"
								className="size-6 text-muted-foreground hover:text-foreground"
								aria-label={t("sites.detail.leads.copyToken")}
								onClick={() => copy("token", intake.token as string)}
							>
								{copied === "token" ? (
									<Check className="size-3.5 text-emerald-500" />
								) : (
									<Copy className="size-3.5" />
								)}
							</Button>
						</>
					) : (
						<span className="text-xs text-muted-foreground">
							{t("sites.detail.leads.tokenStored")}
						</span>
					)
				) : (
					<span className="text-xs text-muted-foreground">
						{t("sites.detail.leads.tokenNone")}
					</span>
				)}
				<Button
					size="sm"
					variant="outline"
					className="ml-auto"
					onClick={() => regenerateMutation.mutate()}
					disabled={regenerateMutation.isPending}
				>
					<RefreshCw className="size-4 mr-1.5" />
					{regenerateMutation.isPending
						? t("sites.detail.leads.regenerating")
						: t("sites.detail.leads.regenerate")}
				</Button>
			</div>

			{/* Runs ledger */}
			{intake.runs.length === 0 ? (
				<div className="px-5 py-4">
					<p className="text-sm text-muted-foreground">
						{t("sites.detail.leads.noRuns")}
					</p>
				</div>
			) : (
				<ul className="divide-y divide-border/40">
					{intake.runs.map((run) => (
						<li
							key={run.id}
							className="flex items-center gap-2 px-5 py-2.5 flex-wrap"
						>
							<Badge
								variant="outline"
								className={cn(
									"text-xs font-medium",
									RUN_STATUS_COLORS[run.status],
								)}
							>
								{t(`sites.detail.leads.status.${run.status}`)}
							</Badge>
							<span className="text-xs text-muted-foreground font-mono">
								{run.id.slice(0, 8)}
							</span>
							<span className="text-xs text-muted-foreground ml-auto">
								{new Date(run.started_at).toLocaleString()}
							</span>
						</li>
					))}
				</ul>
			)}

			<Dialog
				open={tokenDialog !== null}
				onOpenChange={(open) => !open && setTokenDialog(null)}
			>
				<DialogContent className="sm:max-w-md">
					<DialogHeader>
						<DialogTitle>{t("sites.detail.leads.newTokenTitle")}</DialogTitle>
						<DialogDescription>
							{t("sites.detail.leads.newTokenDescription")}
						</DialogDescription>
					</DialogHeader>
					{tokenDialog && (
						<code className="text-xs font-mono break-all rounded-lg border border-border/60 bg-muted/40 px-3 py-2">
							{tokenDialog}
						</code>
					)}
					<DialogFooter>
						<Button variant="outline" onClick={() => setTokenDialog(null)}>
							{t("sites.detail.leads.close")}
						</Button>
						{tokenDialog && (
							<Button onClick={() => copy("token", tokenDialog)}>
								<Copy className="size-4 mr-1.5" />
								{t("sites.detail.leads.copyToken")}
							</Button>
						)}
					</DialogFooter>
				</DialogContent>
			</Dialog>

			{/* Form snippet (slice H, decision 3) */}
			<Dialog
				open={snippetDialog}
				onOpenChange={(open) => {
					setSnippetDialog(open);
					if (!open) setCopied(null);
				}}
			>
				<DialogContent className="sm:max-w-2xl">
					<DialogHeader>
						<DialogTitle>{t("sites.detail.leads.snippetTitle")}</DialogTitle>
						<DialogDescription>
							{t("sites.detail.leads.snippetDescription")}
						</DialogDescription>
					</DialogHeader>
					<pre className="text-xs font-mono rounded-lg border border-border/60 bg-muted/40 p-3 overflow-auto max-h-80">
						<code>{snippet}</code>
					</pre>
					{!intake.token && (
						<p className="text-xs text-amber-500">
							{t("sites.detail.leads.snippetTokenHint")}
						</p>
					)}
					<DialogFooter>
						<Button variant="outline" onClick={() => setSnippetDialog(false)}>
							{t("sites.detail.leads.close")}
						</Button>
						<Button onClick={() => copy("snippet", snippet)}>
							{copied === "snippet" ? (
								<Check className="size-4 mr-1.5 text-emerald-500" />
							) : (
								<Copy className="size-4 mr-1.5" />
							)}
							{t("sites.detail.leads.copyFormCode")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}

const RUN_STATUS_COLORS: Record<string, string> = {
	running: "text-amber-500",
	completed: "text-emerald-500",
	failed: "text-destructive",
};

// buildLeadSnippet renders the ready form (decision 3): the webhook URL in
// the fetch call, the token in X-Webhook-Token (the YOUR_WEBHOOK_TOKEN
// placeholder until the caller holds one), and the two anti-spam fields the
// provisioned graph's condition nodes read — the hidden honeypot and the
// fill-time lead_seconds. Paste it into any page of the site's Astro
// workspace; the form works with any starter.
function buildLeadSnippet(
	webhookUrl: string,
	token: string | undefined,
): string {
	const tokenValue = token && token.length > 0 ? token : "YOUR_WEBHOOK_TOKEN";
	return [
		"<!-- Paca lead form: posts to the site's intake webhook.",
		"     The honeypot and lead_seconds fields are anti-spam checks — keep them hidden. -->",
		"<form data-paca-lead-form>",
		'  <label>Name <input type="text" name="name" required /></label>',
		'  <label>Email <input type="email" name="email" /></label>',
		'  <label>Message <textarea name="message" rows="4"></textarea></label>',
		'  <input type="text" name="honeypot" tabindex="-1" autocomplete="off" aria-hidden="true"',
		'         style="position:absolute;left:-9999px;top:-9999px" />',
		'  <input type="hidden" name="lead_seconds" value="" />',
		'  <button type="submit">Send</button>',
		"</form>",
		"<script>",
		"(function () {",
		'  var form = document.querySelector("[data-paca-lead-form]");',
		"  if (!form) return;",
		"  var startedAt = Date.now();",
		'  form.addEventListener("submit", function (event) {',
		"    event.preventDefault();",
		`    form.querySelector('[name="lead_seconds"]').value = String(Math.round((Date.now() - startedAt) / 1000));`,
		"    var data = {};",
		"    new FormData(form).forEach(function (value, key) { data[key] = value; });",
		`    fetch("${webhookUrl}", {`,
		'      method: "POST",',
		'      headers: { "Content-Type": "application/json", "X-Webhook-Token": "' +
			tokenValue +
			'" },',
		"      body: JSON.stringify(data)",
		"    }).finally(function () {",
		"      form.reset();",
		"      startedAt = Date.now();",
		"    });",
		"  });",
		"})()",
		"</script>",
	].join("\n");
}
