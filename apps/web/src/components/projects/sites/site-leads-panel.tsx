import { useMutation, useQuery } from "@tanstack/react-query";
import { Check, Copy, RefreshCw } from "lucide-react";
import { useState } from "react";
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
import { Skeleton } from "@/components/ui/skeleton";
import { leadsQueryOptions, regenerateLeadToken } from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The Leads section of a site (slice D of the Astro Sites plan): a lead is
// a task. The site's form posts to the site's webhook node — the public
// automation entry the provisioned intake owns — and every submission walks
// the graph into a task under the site's "Leads" inbox. The first read
// provisions the intake (server-side); this panel shows the endpoint, the
// token (shown once per regeneration) and the runs ledger, which refetches
// every 3s while a run is in flight (leadsQueryOptions).
export function SiteLeadsPanel({
	projectId,
	siteId,
}: {
	projectId: string;
	siteId: string;
}) {
	const { t } = useTranslation("projects");
	const { data: intake, isLoading } = useQuery(
		leadsQueryOptions(projectId, siteId),
	);
	const [copied, setCopied] = useState<"url" | "token" | null>(null);
	const [tokenDialog, setTokenDialog] = useState<string | null>(null);

	const regenerateMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () => regenerateLeadToken(projectId, siteId),
		onSuccess: (token) => setTokenDialog(token),
	});

	const copy = (what: "url" | "token", value: string) => {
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
				</div>
				<p className="text-xs text-muted-foreground">
					{t("sites.detail.leads.description")}
				</p>
			</div>

			{/* Token */}
			<div className="flex flex-wrap items-center gap-2 px-5 py-3">
				<span className="text-xs text-muted-foreground">
					{t("sites.detail.leads.token")}
				</span>
				{intake.has_token ? (
					<>
						{intake.token ? (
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
						)}
					</>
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
		</div>
	);
}

const RUN_STATUS_COLORS: Record<string, string> = {
	running: "text-amber-500",
	completed: "text-emerald-500",
	failed: "text-destructive",
};
