import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Copy, ExternalLink, RefreshCw, Server } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
import {
	publishTargetsQueryOptions,
	type Site,
	type SiteWebServerSetup,
	setupTargetWebServer,
	siteDomainStatusQueryOptions,
	sitesKey,
	updateSiteHosting,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The Public address section of a site (growth-plan slice F): the hosting
// mode selector, the public URL with an "open site" link, and both hosting
// paths' wizards — the connect-domain wizard for built-in hosting (the
// instance's own address plus DNS instructions and live status for a custom
// domain) and the SSH web-server master for 'external' sites (fingerprint the
// server on an ssh target, write the vhost, attempt the certificate). Existing
// publish targets stay untouched — the Deploy section owns them.
export function SiteHostingPanel({
	projectId,
	siteId,
	site,
	canWrite,
	canManageTargets,
}: {
	projectId: string;
	siteId: string;
	site: Site;
	canWrite: boolean;
	canManageTargets: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const isInterstorm = site.hosting_mode === "interstorm";

	// The wizard's status only answers for built-in hosting — an 'external'
	// site would be refused with SITE_DOMAIN_CONNECT_UNSUPPORTED.
	const statusQuery = useQuery(
		siteDomainStatusQueryOptions(projectId, siteId, isInterstorm),
	);
	const { data: targets } = useQuery(publishTargetsQueryOptions(projectId));
	const sshTargets = targets?.filter((tg) => tg.kind === "ssh") ?? [];

	const [domainDraft, setDomainDraft] = useState(site.domain ?? "");
	const [publicUrlDraft, setPublicUrlDraft] = useState(site.public_url ?? "");
	const [sshTargetId, setSshTargetId] = useState<string | null>(null);
	const [sshSetup, setSshSetup] = useState<SiteWebServerSetup | null>(null);
	const [copied, setCopied] = useState<string | null>(null);

	// The drafts follow the stored values when they change elsewhere.
	useEffect(() => {
		setDomainDraft(site.domain ?? "");
	}, [site.domain]);
	useEffect(() => {
		setPublicUrlDraft(site.public_url ?? "");
	}, [site.public_url]);

	const invalidateHosting = () => {
		void qc.invalidateQueries({ queryKey: [...sitesKey(projectId), siteId] });
	};

	const modeMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: (hosting_mode: Site["hosting_mode"]) =>
			updateSiteHosting(projectId, siteId, { hosting_mode }),
		onSuccess: () => {
			setSshSetup(null);
			invalidateHosting();
		},
		onError: (error) => notifyError(error),
	});

	const domainMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () => {
			const domain = domainDraft.trim();
			return updateSiteHosting(projectId, siteId, {
				domain: domain.length > 0 ? domain : null,
			});
		},
		onSuccess: () => invalidateHosting(),
		onError: (error) => notifyError(error),
	});

	const publicUrlMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () => {
			const url = publicUrlDraft.trim();
			return updateSiteHosting(projectId, siteId, {
				public_url: url.length > 0 ? url : null,
			});
		},
		onSuccess: () => invalidateHosting(),
		onError: (error) => notifyError(error),
	});

	const sshSetupMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () => {
			if (!sshTargetId) throw new Error("no ssh target selected");
			return setupTargetWebServer(projectId, sshTargetId, domainDraft.trim());
		},
		onSuccess: (setup) => {
			setSshSetup(setup);
			invalidateHosting();
		},
		onError: (error) => notifyError(error),
	});

	const copy = (what: string, value: string) => {
		void navigator.clipboard?.writeText(value);
		setCopied(what);
		window.setTimeout(() => setCopied(null), 1500);
	};

	const status = statusQuery.data;
	const publicUrl = site.public_url;

	return (
		<div className="rounded-xl border border-border/60 bg-card divide-y divide-border/50">
			{/* Hosting mode */}
			<div className="px-5 py-3.5 space-y-2">
				<div className="flex flex-wrap items-center gap-2">
					<span className="text-xs text-muted-foreground shrink-0">
						{t("sites.detail.hosting.mode")}
					</span>
					{canWrite ? (
						<Select
							value={site.hosting_mode}
							onValueChange={(value) =>
								modeMutation.mutate(value as Site["hosting_mode"])
							}
						>
							<SelectTrigger
								className={cn(
									"h-8 w-44 text-xs",
									modeMutation.isPending && "opacity-60",
								)}
							>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="interstorm">
									{t("sites.detail.hosting.modeInterstorm")}
								</SelectItem>
								<SelectItem value="external">
									{t("sites.detail.hosting.modeExternal")}
								</SelectItem>
							</SelectContent>
						</Select>
					) : (
						<span className="text-xs font-medium">
							{isInterstorm
								? t("sites.detail.hosting.modeInterstorm")
								: t("sites.detail.hosting.modeExternal")}
						</span>
					)}
				</div>
				<p className="text-xs text-muted-foreground">
					{isInterstorm
						? t("sites.detail.hosting.modeInterstormHint")
						: t("sites.detail.hosting.modeExternalHint")}
				</p>
			</div>

			{/* Public URL */}
			<div className="flex flex-wrap items-center gap-2 px-5 py-3.5">
				<span className="text-xs text-muted-foreground shrink-0">
					{t("sites.detail.hosting.url")}
				</span>
				{publicUrl ? (
					<>
						<code className="text-xs font-mono truncate flex-1">
							{publicUrl}
						</code>
						<Button
							variant="ghost"
							size="icon"
							className="size-6 shrink-0 text-muted-foreground hover:text-foreground"
							aria-label={t("sites.detail.hosting.copyUrl")}
							onClick={() => copy("url", publicUrl)}
						>
							{copied === "url" ? (
								<Check className="size-3.5 text-emerald-500" />
							) : (
								<Copy className="size-3.5" />
							)}
						</Button>
						<Button
							variant="outline"
							size="sm"
							className="h-7 text-xs"
							render={
								<a href={publicUrl} target="_blank" rel="noreferrer">
									<ExternalLink className="size-3.5 mr-1.5" />
									{t("sites.detail.hosting.open")}
								</a>
							}
						/>
					</>
				) : (
					<span className="text-xs text-muted-foreground">
						{t("sites.detail.hosting.urlNone")}
					</span>
				)}
			</div>

			{/* Interstorm hosting — the instance address and the domain wizard */}
			{isInterstorm && (
				<div className="px-5 py-3.5 space-y-3">
					{statusQuery.isLoading ? (
						<Skeleton className="h-24 rounded-lg" />
					) : statusQuery.isError || !status ? (
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.hosting.hostingUnavailable")}
						</p>
					) : (
						<>
							<div className="space-y-1">
								<div className="flex flex-wrap items-center gap-2">
									<span className="text-xs text-muted-foreground">
										{t("sites.detail.hosting.platformHost")}
									</span>
									<code className="text-xs font-mono">
										{status.platform_host}
									</code>
									<Button
										variant="ghost"
										size="icon"
										className="size-6 text-muted-foreground hover:text-foreground"
										aria-label={t("sites.detail.hosting.copyHost")}
										onClick={() => copy("host", status.platform_host)}
									>
										{copied === "host" ? (
											<Check className="size-3.5 text-emerald-500" />
										) : (
											<Copy className="size-3.5" />
										)}
									</Button>
									<Button
										variant="ghost"
										size="icon"
										className="size-6 text-muted-foreground hover:text-foreground"
										aria-label={t("sites.detail.hosting.open")}
										render={
											<a
												href={`https://${status.platform_host}`}
												target="_blank"
												rel="noreferrer"
											>
												<ExternalLink className="size-3.5" />
											</a>
										}
									/>
								</div>
								<p className="text-xs text-muted-foreground">
									{t("sites.detail.hosting.platformHostHint")}
								</p>
							</div>

							<div className="flex flex-wrap items-center gap-2">
								<span className="text-xs text-muted-foreground">
									{t("sites.detail.hosting.customDomain")}
								</span>
								{status.custom_domain ? (
									<>
										<code className="text-xs font-mono">
											{status.custom_domain}
										</code>
										{status.domain_connected ? (
											<Badge className="text-xs bg-emerald-500/10 text-emerald-500 border-emerald-500/30">
												{t("sites.detail.hosting.domainConnected")}
											</Badge>
										) : status.awaits_dns ? (
											<Badge
												variant="outline"
												className="text-xs border-amber-500/30 text-amber-500"
											>
												{t("sites.detail.hosting.awaitsDns")}
											</Badge>
										) : null}
										{status.certificate_issued ? (
											<Badge className="text-xs bg-emerald-500/10 text-emerald-500 border-emerald-500/30">
												{t("sites.detail.hosting.certificateIssued")}
											</Badge>
										) : status.awaits_dns ? null : (
											<Badge variant="outline" className="text-xs">
												{t("sites.detail.hosting.certificatePending")}
											</Badge>
										)}
									</>
								) : (
									<span className="text-xs text-muted-foreground">
										{t("sites.detail.hosting.customDomainNone")}
									</span>
								)}
								<Button
									variant="ghost"
									size="sm"
									className="h-6 gap-1.5 px-2 text-xs text-muted-foreground hover:text-foreground"
									disabled={statusQuery.isFetching}
									onClick={() => void statusQuery.refetch()}
								>
									<RefreshCw
										className={cn(
											"size-3.5",
											statusQuery.isFetching && "animate-spin",
										)}
									/>
									{t("sites.detail.hosting.check")}
								</Button>
							</div>

							{status.custom_domain && (
								<div className="space-y-2">
									{status.instance_ips.length > 0 ? (
										<div className="flex flex-wrap items-center gap-2">
											<span className="text-xs text-muted-foreground">
												{t("sites.detail.hosting.instanceIp")}
											</span>
											<code className="text-xs font-mono">
												{status.instance_ips.join(", ")}
											</code>
											<Button
												variant="ghost"
												size="icon"
												className="size-6 text-muted-foreground hover:text-foreground"
												aria-label={t("sites.detail.hosting.copyIp")}
												onClick={() =>
													copy("ip", status.instance_ips.join("\n"))
												}
											>
												{copied === "ip" ? (
													<Check className="size-3.5 text-emerald-500" />
												) : (
													<Copy className="size-3.5" />
												)}
											</Button>
										</div>
									) : (
										<p className="text-xs text-muted-foreground">
											{t("sites.detail.hosting.instanceIpNone")}
										</p>
									)}

									{status.records.length > 0 ? (
										<div className="space-y-1.5">
											<span className="text-xs text-muted-foreground">
												{t("sites.detail.hosting.dnsRecords")}
											</span>
											{status.records.map((record) => {
												const key = `${record.type}-${record.name}`;
												const value = `${record.type} ${record.name} → ${record.value} (TTL ${record.ttl})`;
												return (
													<div
														key={key}
														className="flex flex-wrap items-center gap-2"
													>
														<Badge
															variant="outline"
															className="text-xs font-mono"
														>
															{record.type}
														</Badge>
														<code className="text-xs font-mono truncate">
															{record.name} → {record.value}
														</code>
														<span className="text-xs text-muted-foreground">
															TTL {record.ttl}
														</span>
														<Button
															variant="ghost"
															size="icon"
															className="size-6 text-muted-foreground hover:text-foreground"
															aria-label={t("sites.detail.hosting.copyRecord")}
															onClick={() => copy(key, value)}
														>
															{copied === key ? (
																<Check className="size-3.5 text-emerald-500" />
															) : (
																<Copy className="size-3.5" />
															)}
														</Button>
													</div>
												);
											})}
											<p className="text-xs text-muted-foreground">
												{t("sites.detail.hosting.dnsHint")}
											</p>
										</div>
									) : (
										<p className="text-xs text-muted-foreground">
											{t("sites.detail.hosting.noRecordsNeeded")}
										</p>
									)}
								</div>
							)}
						</>
					)}

					{canWrite && (
						<div className="flex flex-wrap items-end gap-2">
							<div className="space-y-1 flex-1 min-w-48">
								<Label htmlFor="site-domain" className="text-xs">
									{t("sites.detail.hosting.customDomain")}
								</Label>
								<Input
									id="site-domain"
									className="h-8 text-xs font-mono"
									placeholder="example.com"
									value={domainDraft}
									onChange={(e) => setDomainDraft(e.target.value)}
								/>
							</div>
							<Button
								size="sm"
								variant="outline"
								className="h-8 text-xs"
								disabled={domainMutation.isPending}
								onClick={() => domainMutation.mutate()}
							>
								{domainMutation.isPending
									? t("sites.detail.hosting.domainSaving")
									: t("sites.detail.hosting.domainSave")}
							</Button>
						</div>
					)}
				</div>
			)}

			{/* External hosting — the domain/public URL inputs and the SSH master */}
			{!isInterstorm && (
				<div className="px-5 py-3.5 space-y-3">
					{canWrite ? (
						<div className="grid gap-3 sm:grid-cols-2">
							<div className="space-y-1">
								<Label htmlFor="site-ext-domain" className="text-xs">
									{t("sites.detail.hosting.domain")}
								</Label>
								<Input
									id="site-ext-domain"
									className="h-8 text-xs font-mono"
									placeholder="example.com"
									value={domainDraft}
									onChange={(e) => setDomainDraft(e.target.value)}
								/>
							</div>
							<div className="space-y-1">
								<Label htmlFor="site-ext-url" className="text-xs">
									{t("sites.detail.hosting.publicUrl")}
								</Label>
								<Input
									id="site-ext-url"
									className="h-8 text-xs font-mono"
									placeholder="https://example.com"
									value={publicUrlDraft}
									onChange={(e) => setPublicUrlDraft(e.target.value)}
								/>
							</div>
							<div className="flex gap-2 sm:col-span-2">
								<Button
									size="sm"
									variant="outline"
									className="h-8 text-xs"
									disabled={domainMutation.isPending}
									onClick={() => domainMutation.mutate()}
								>
									{domainMutation.isPending
										? t("sites.detail.hosting.domainSaving")
										: t("sites.detail.hosting.domainSave")}
								</Button>
								<Button
									size="sm"
									variant="outline"
									className="h-8 text-xs"
									disabled={publicUrlMutation.isPending}
									onClick={() => publicUrlMutation.mutate()}
								>
									{t("sites.detail.hosting.publicUrlSave")}
								</Button>
							</div>
						</div>
					) : (
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.hosting.readOnly")}
						</p>
					)}

					{canManageTargets && (
						<div className="space-y-2 rounded-lg border border-border/50 bg-muted/30 px-4 py-3">
							<div className="flex items-center gap-2">
								<Server className="size-3.5 text-muted-foreground" />
								<span className="text-xs font-medium">
									{t("sites.detail.hosting.sshWizardTitle")}
								</span>
							</div>
							<p className="text-xs text-muted-foreground">
								{t("sites.detail.hosting.sshWizardHint")}
							</p>
							{sshTargets.length === 0 ? (
								<p className="text-xs text-muted-foreground">
									{t("sites.detail.hosting.sshTargetNone")}
								</p>
							) : (
								<div className="flex flex-wrap items-end gap-2">
									<div className="space-y-1 min-w-44">
										<Label htmlFor="ssh-target" className="text-xs">
											{t("sites.detail.hosting.sshTarget")}
										</Label>
										<Select
											value={sshTargetId ?? ""}
											onValueChange={(value) => setSshTargetId(value)}
										>
											<SelectTrigger className="h-8 w-44 text-xs">
												<SelectValue placeholder="—" />
											</SelectTrigger>
											<SelectContent>
												{sshTargets.map((tg) => (
													<SelectItem key={tg.id} value={tg.id}>
														{tg.name}
													</SelectItem>
												))}
											</SelectContent>
										</Select>
									</div>
									<Button
										size="sm"
										className="h-8 text-xs"
										disabled={
											!sshTargetId ||
											sshSetupMutation.isPending ||
											domainDraft.trim().length === 0
										}
										onClick={() => sshSetupMutation.mutate()}
									>
										{sshSetupMutation.isPending
											? t("sites.detail.hosting.sshRunning")
											: t("sites.detail.hosting.sshRun")}
									</Button>
								</div>
							)}
							{sshSetup && (
								<div className="flex flex-wrap items-center gap-2">
									<Badge className="text-xs bg-emerald-500/10 text-emerald-500 border-emerald-500/30">
										{t("sites.detail.hosting.sshDone", {
											kind: sshSetup.kind,
											domain: sshSetup.domain,
										})}
									</Badge>
									<span className="text-xs text-muted-foreground">
										{sshSetup.reloaded
											? t("sites.detail.hosting.sshReloaded")
											: t("sites.detail.hosting.sshNotReloaded")}
										{sshSetup.certificate_issued
											? ` · ${t("sites.detail.hosting.sshCertIssued")}`
											: sshSetup.certificate_note
												? ` · ${t("sites.detail.hosting.sshCertNote", {
														note: sshSetup.certificate_note,
													})}`
												: ""}
									</span>
								</div>
							)}
						</div>
					)}
				</div>
			)}
		</div>
	);
}
