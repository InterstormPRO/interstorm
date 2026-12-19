import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, ExternalLink, RefreshCw, RotateCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button, buttonVariants } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import {
	addPortForward,
	environmentConfigQueryOptions,
	environmentQueryOptions,
	getEnvironment,
	listPortForwards,
	portForwardUrl,
	restartEnvironment,
} from "@/lib/environment-api";
import { notifyError } from "@/lib/notify";
import { ensureSitePreview } from "@/lib/site-api";

// The CMS preview (growth-plan slice J, the astroadmin cherry-pick): the
// site's astro dev server runs inside its environment; this panel starts it
// (POST .../preview brings the server up and wires the click-to-edit
// integration), exposes the dev port through the environment's existing
// port forwarding and embeds the result in an iframe — the same mechanism
// the environment detail's PortForwards tab uses. Click-to-edit: the
// injected runtime posts fieldFocus when a marked element ([data-paca-field])
// is clicked, and highlightField outlines the matching element when the
// editor focuses a control (astroadmin's adminPreviewScript, ported).
// Port bindings are two-stage: adding a forward on a RUNNING environment
// assigns a host port but Docker only publishes it when the container is
// recreated (Environment.ports_pending_restart). The environment detail
// surfaces that with its own restart prompt; this panel used to treat the
// situation as a plain failure, so the first preview after provisioning was
// a dead end. It now applies the pending restart on its own — before the dev
// server is brought up, since the recreation would kill it — and only falls
// back to the manual banner when that restart fails.
const DEV_PORT = 4321;

/** How the last start attempt ended. */
type StartOutcome =
	| { kind: "url"; url: string }
	/** The pending restart could not be applied on its own. */
	| { kind: "pending" }
	/** No host/port to point the iframe at (port forwarding off). */
	| { kind: "unavailable" };

export function SitePreviewPanel({
	projectId,
	siteId,
	environmentId,
	canWrite,
	focusedField,
	onFieldFocus,
}: {
	projectId: string;
	siteId: string;
	environmentId: string;
	canWrite: boolean;
	/** The field the editor focuses — outlined in the preview when set. */
	focusedField?: string;
	/** Reports the field a clicked preview element belongs to. */
	onFieldFocus?: (field: string) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [previewUrl, setPreviewUrl] = useState<string | null>(null);
	const [failed, setFailed] = useState(false);
	// The forward's host port is assigned but not live until the
	// environment restarts — the banner with the apply button.
	const [pendingApply, setPendingApply] = useState(false);
	const iframeRef = useRef<HTMLIFrameElement | null>(null);
	const configQuery = useQuery(environmentConfigQueryOptions());

	// Applies the pending port bindings via an environment restart. The
	// endpoint is synchronous, but container recreation can still lag behind
	// the response — give the environment a grace period to be running again
	// before anything execs into it.
	const restartAndSettle = async () => {
		let env = await restartEnvironment(projectId, environmentId);
		queryClient.setQueryData(
			environmentQueryOptions(projectId, environmentId).queryKey,
			env,
		);
		for (let attempt = 0; attempt < 20 && env.status !== "running"; attempt++) {
			await new Promise((resolve) => setTimeout(resolve, 1500));
			env = await getEnvironment(projectId, environmentId);
		}
		return env;
	};

	const startMutation = useMutation({
		mutationFn: async (): Promise<StartOutcome> => {
			// The deployment config is cached for the whole session (it can
			// only change by redeploying) — revalidate once on start so a
			// port-forward host added since page load is not blamed on the
			// preview.
			await queryClient.invalidateQueries({
				queryKey: ["environments", "config"],
			});
			const config = await queryClient.fetchQuery(
				environmentConfigQueryOptions(),
			);
			// The dev server answers on 4321 inside the environment — reuse
			// the environment's port forwarding for it (create when absent).
			const forwards = await listPortForwards(projectId, environmentId, {
				pageSize: 100,
			});
			let forward = forwards.items.find((pf) => pf.container_port === DEV_PORT);
			if (!forward) {
				forward = await addPortForward(projectId, environmentId, {
					label: "Site preview",
					container_port: DEV_PORT,
				});
			}
			let env = await getEnvironment(projectId, environmentId);
			if (env.status === "running" && env.ports_pending_restart) {
				// Bring the binding live BEFORE starting the dev server: the
				// restart recreates the container and would kill it. A failed
				// restart falls back to the manual banner instead of erroring
				// the whole start.
				try {
					env = await restartAndSettle();
				} catch {
					return { kind: "pending" };
				}
			}
			await ensureSitePreview(projectId, siteId);
			// host_port lands once agent-runner assigns it - poll the list
			// until it does (the same wait the port-forward UI tolerates).
			const forwardId = forward.id;
			let latest = forward;
			for (
				let attempt = 0;
				attempt < 20 && latest.host_port === null;
				attempt++
			) {
				await new Promise((resolve) => setTimeout(resolve, 1500));
				const fresh = await listPortForwards(projectId, environmentId, {
					pageSize: 100,
				});
				const match = fresh.items.find((pf) => pf.id === forwardId);
				if (match) latest = match;
			}
			const host = config.port_forward_host;
			if (latest.host_port === null || !host) return { kind: "unavailable" };
			return { kind: "url", url: portForwardUrl(host, latest.host_port) };
		},
		onSuccess: (outcome) => {
			if (outcome.kind === "url") {
				setPreviewUrl(outcome.url);
				setFailed(false);
				setPendingApply(false);
			} else {
				setPendingApply(outcome.kind === "pending");
				setFailed(outcome.kind === "unavailable");
			}
		},
		onError: (error) => {
			notifyError(error);
			setFailed(true);
			setPendingApply(false);
		},
	});

	// Fallback for when the automatic restart failed: the banner's button
	// retries it and re-runs the start once the environment is running again.
	const applyMutation = useMutation({
		meta: { silent: true },
		mutationFn: restartAndSettle,
		onSuccess: () => startMutation.mutate(),
		onError: (error) => notifyError(error),
	});

	// Click-to-edit (preview -> editor): the runtime posts fieldFocus for a
	// clicked [data-paca-field] element.
	useEffect(() => {
		const onMessage = (event: MessageEvent) => {
			const data = event.data as { type?: string; field?: string } | null;
			if (!data || data.type !== "fieldFocus") return;
			if (typeof data.field === "string" && data.field.length > 0) {
				onFieldFocus?.(data.field);
			}
		};
		window.addEventListener("message", onMessage);
		return () => window.removeEventListener("message", onMessage);
	}, [onFieldFocus]);

	// Click-to-edit (editor -> preview): focusing a control outlines the
	// matching element in the iframe (the runtime compares the attribute
	// value directly — no selector injection).
	useEffect(() => {
		if (!focusedField || !previewUrl) return;
		iframeRef.current?.contentWindow?.postMessage(
			{ type: "highlightField", field: focusedField },
			previewUrl,
		);
	}, [focusedField, previewUrl]);

	if (!canWrite) {
		return (
			<div className="rounded-xl border border-border/60 bg-card px-5 py-4">
				<p className="text-sm text-muted-foreground">
					{t("sites.detail.preview.readOnly")}
				</p>
			</div>
		);
	}

	return (
		<div className="rounded-xl border border-border/60 bg-card divide-y divide-border/50">
			{/* Header: the actions */}
			<div className="flex flex-wrap items-center gap-2 px-5 py-3">
				{previewUrl ? (
					<>
						<code className="text-xs font-mono truncate flex-1">
							{previewUrl}
						</code>
						<Button
							variant="ghost"
							size="icon"
							className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
							title={t("sites.detail.preview.reload")}
							onClick={() =>
								iframeRef.current?.contentWindow?.location.reload()
							}
						>
							<RefreshCw className="size-3.5" />
						</Button>
					</>
				) : (
					<p className="text-xs text-muted-foreground flex-1">
						{failed
							? t("sites.detail.preview.error")
							: t("sites.detail.preview.description")}
					</p>
				)}
				{/* The way out of the iframe is the point of a preview — a
					labeled, highlighted link, not a ghost icon beside the URL. */}
				{previewUrl && (
					<a
						href={previewUrl}
						target="_blank"
						rel="noopener noreferrer"
						className={`${buttonVariants({ variant: "outline", size: "sm" })} border-primary/50 text-primary hover:bg-primary/10 hover:text-primary`}
					>
						<ExternalLink className="size-3.5 mr-1.5" />
						{t("sites.detail.preview.openNew")}
					</a>
				)}
				<Button
					size="sm"
					variant="outline"
					onClick={() => startMutation.mutate()}
					disabled={startMutation.isPending || applyMutation.isPending}
				>
					{startMutation.isPending
						? t("sites.detail.preview.starting")
						: previewUrl
							? t("sites.detail.preview.restart")
							: t("sites.detail.preview.start")}
				</Button>
			</div>

			{/* The iframe */}
			{previewUrl ? (
				<div className="p-3">
					<iframe
						ref={iframeRef}
						src={previewUrl}
						title={t("sites.detail.preview.title")}
						className="w-full h-[540px] rounded-lg border border-border/50 bg-white"
					/>
					<p className="text-xs text-muted-foreground mt-2">
						{t("sites.detail.preview.clickHint")}
					</p>
				</div>
			) : startMutation.isPending ? (
				<div className="px-5 py-4">
					<p className="text-sm text-muted-foreground">
						{t("sites.detail.preview.startingLong")}
					</p>
				</div>
			) : pendingApply ? (
				<div className="px-5 py-4 space-y-3">
					<div className="flex items-start gap-2 rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-sm text-warning">
						<AlertTriangle className="size-4 mt-0.5 shrink-0" />
						<span className="flex-1">
							{t("sites.detail.preview.pendingRestart")}
						</span>
					</div>
					{applyMutation.isError && (
						<p className="text-sm text-destructive">
							{t("sites.detail.preview.applyRestartFailed")}
						</p>
					)}
					<div>
						<Button
							size="sm"
							variant="outline"
							onClick={() => applyMutation.mutate()}
							disabled={applyMutation.isPending}
						>
							{applyMutation.isPending ? (
								<Spinner aria-hidden="true" className="mr-2" />
							) : (
								<RotateCw className="size-3.5 mr-1.5" />
							)}
							{applyMutation.isPending
								? t("sites.detail.preview.applyingRestart")
								: t("sites.detail.preview.applyRestart")}
						</Button>
					</div>
				</div>
			) : failed ? (
				<div className="px-5 py-4 space-y-2">
					<p className="text-sm text-destructive">
						{t("sites.detail.preview.failedTitle")}
					</p>
					<p className="text-xs text-muted-foreground">
						{configQuery.data?.port_forward_host
							? t("sites.detail.preview.failedHint")
							: t("sites.detail.preview.noForwardHost")}
					</p>
				</div>
			) : null}
		</div>
	);
}
