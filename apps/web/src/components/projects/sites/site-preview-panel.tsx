import { useMutation, useQuery } from "@tanstack/react-query";
import { ExternalLink, RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
	addPortForward,
	environmentConfigQueryOptions,
	listPortForwards,
	portForwardUrl,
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
const DEV_PORT = 4321;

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
	const [previewUrl, setPreviewUrl] = useState<string | null>(null);
	const [failed, setFailed] = useState(false);
	const iframeRef = useRef<HTMLIFrameElement | null>(null);
	const configQuery = useQuery(environmentConfigQueryOptions());

	const startMutation = useMutation({
		mutationFn: async (): Promise<string | null> => {
			await ensureSitePreview(projectId, siteId);
			// The dev server answers on 4321 inside the environment — reuse
			// the environment's port forwarding for it (create when absent).
			const forwards = await listPortForwards(projectId, environmentId, {
				pageSize: 100,
			});
			const found = forwards.items.find((pf) => pf.container_port === DEV_PORT);
			// host_port lands once agent-runner assigns it - poll the list
			// until it does (the same wait the port-forward UI tolerates).
			const created =
				found ??
				(await addPortForward(projectId, environmentId, {
					label: "Site preview",
					container_port: DEV_PORT,
				}));
			const forwardId = created.id;
			let latest = created;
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
			const host = configQuery.data?.port_forward_host;
			if (latest.host_port === null || !host) return null;
			return portForwardUrl(host, latest.host_port);
		},
		onSuccess: (url) => {
			if (url) {
				setPreviewUrl(url);
				setFailed(false);
			} else {
				setFailed(true);
			}
		},
		onError: (error) => {
			notifyError(error);
			setFailed(true);
		},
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
						<Button
							variant="ghost"
							size="icon"
							className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
							title={t("sites.detail.preview.openNew")}
							onClick={() =>
								window.open(previewUrl, "_blank", "noopener,noreferrer")
							}
						>
							<ExternalLink className="size-3.5" />
						</Button>
					</>
				) : (
					<p className="text-xs text-muted-foreground flex-1">
						{failed
							? t("sites.detail.preview.error")
							: t("sites.detail.preview.description")}
					</p>
				)}
				<Button
					size="sm"
					variant="outline"
					onClick={() => startMutation.mutate()}
					disabled={startMutation.isPending}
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
