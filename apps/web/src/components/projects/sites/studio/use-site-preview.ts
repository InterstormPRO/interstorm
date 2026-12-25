import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState } from "react";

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

// The site preview's bring-up, extracted from site-preview-panel.tsx so the
// studio (and anything else that wants the dev server's URL) shares one
// implementation. The astro dev server answers on 4321 inside the site's
// environment; it is reached through the environment's port forwarding, which
// means two waiting games: the forward's host_port is assigned by agent-runner
// after the forward row exists, and a forward added to a RUNNING environment is
// only published by Docker once the container is recreated
// (Environment.ports_pending_restart). Both are polled here — the recreation
// happens BEFORE the dev server is brought up, because it would kill it.
const DEV_PORT = 4321;

/** How the last start attempt ended. */
export type PreviewOutcome =
	| { kind: "url"; url: string }
	/** The pending restart could not be applied on its own. */
	| { kind: "pending" }
	/** No host/port to point an iframe at (port forwarding off). */
	| { kind: "unavailable" };

const settle = () => new Promise((resolve) => setTimeout(resolve, 1500));

export function useSitePreview({
	projectId,
	siteId,
	environmentId,
}: {
	projectId: string;
	siteId: string;
	/** Empty until the site owns an environment — the hook then stays idle. */
	environmentId: string | null;
}) {
	const queryClient = useQueryClient();
	const [previewUrl, setPreviewUrl] = useState<string | null>(null);
	const [failed, setFailed] = useState(false);
	// The forward's host port is assigned but not live until the environment
	// restarts — the state the retry banner answers to.
	const [pendingApply, setPendingApply] = useState(false);

	// The endpoint is synchronous, but container recreation can still lag
	// behind the response — give the environment a grace period to be running
	// again before anything execs into it.
	const restartAndSettle = useCallback(async () => {
		let env = await restartEnvironment(projectId, environmentId ?? "");
		queryClient.setQueryData(
			environmentQueryOptions(projectId, environmentId ?? "").queryKey,
			env,
		);
		for (let attempt = 0; attempt < 20 && env.status !== "running"; attempt++) {
			await settle();
			env = await getEnvironment(projectId, environmentId ?? "");
		}
		return env;
	}, [projectId, environmentId, queryClient]);

	const startMutation = useMutation({
		mutationFn: async (): Promise<PreviewOutcome> => {
			// The deployment config is cached for the whole session (it can only
			// change by redeploying) — revalidate once on start, so a
			// port-forward host added since page load is not blamed on the
			// preview.
			await queryClient.invalidateQueries({
				queryKey: ["environments", "config"],
			});
			const config = await queryClient.fetchQuery(
				environmentConfigQueryOptions(),
			);
			const envId = environmentId ?? "";
			const forwards = await listPortForwards(projectId, envId, {
				pageSize: 100,
			});
			let forward = forwards.items.find((pf) => pf.container_port === DEV_PORT);
			if (!forward) {
				forward = await addPortForward(projectId, envId, {
					label: "Site preview",
					container_port: DEV_PORT,
				});
			}
			let env = await getEnvironment(projectId, envId);
			if (env.status === "running" && env.ports_pending_restart) {
				// A failed restart falls back to the banner instead of erroring
				// the whole start.
				try {
					env = await restartAndSettle();
				} catch {
					return { kind: "pending" };
				}
			}
			// A starter can reach "ready" without node_modules — create-astro
			// reports a failed install as a warning and exits 0 — and no dev
			// server can run against an empty tree. The endpoint starts the
			// install and says so; the same npm keeps running between calls, so
			// waiting here is waiting for it rather than retrying a failure. An
			// install that outlasts the wait is the failure state the banner
			// offers a Retry for.
			let state = await ensureSitePreview(projectId, siteId);
			for (let attempt = 0; attempt < 12 && state.installing; attempt++) {
				await settle();
				state = await ensureSitePreview(projectId, siteId);
			}
			if (state.installing) return { kind: "unavailable" };
			// host_port lands once agent-runner assigns it — poll the list until
			// it does (the same wait the port-forward UI tolerates).
			const forwardId = forward.id;
			let latest = forward;
			for (
				let attempt = 0;
				attempt < 20 && latest.host_port === null;
				attempt++
			) {
				await settle();
				const fresh = await listPortForwards(projectId, envId, {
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

	// Fallback for when the automatic restart failed: retry it, then start
	// again once the environment is running.
	const applyMutation = useMutation({
		meta: { silent: true },
		mutationFn: restartAndSettle,
		onSuccess: () => startMutation.mutate(),
		onError: (error) => notifyError(error),
	});

	/** Drops a URL that stopped answering (a failed restart, a stopped env). */
	const clearPreview = useCallback(() => {
		setPreviewUrl(null);
		setFailed(false);
		setPendingApply(false);
	}, []);

	return {
		previewUrl,
		failed,
		pendingApply,
		start: startMutation.mutate,
		starting: startMutation.isPending,
		applyPendingRestart: applyMutation.mutate,
		applyingRestart: applyMutation.isPending,
		restartPendingFailed: applyMutation.isError,
		clearPreview,
		setPreviewUrl,
	};
}
