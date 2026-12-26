import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState } from "react";

import {
	environmentQueryOptions,
	getEnvironment,
	restartEnvironment,
} from "@/lib/environment-api";
import { notifyError } from "@/lib/notify";
import { ensureSitePreview } from "@/lib/site-api";

// The site preview's bring-up, extracted from site-preview-panel.tsx so the
// studio (and anything else that wants the dev server's URL) shares one
// implementation. The astro dev server answers on 4321 inside the site's
// environment, and reaching it takes a port forward whose host port is assigned
// by agent-runner and only published once the container is recreated
// (Environment.ports_pending_restart). All of that now runs server-side in
// EnsurePreview — including the restart, which has to happen BEFORE the dev
// server is brought up because it would kill it — and comes back as the address
// the browser is allowed to embed. The panel cannot assemble a URL of its own
// even if it wanted to: on an HTTPS installation a plain http://host:port frame
// is blocked as mixed content, so the gateway-proxied hostname is the only
// working answer.
//
// What is left here is the waiting: a workspace with no dependencies installs
// them on the first call and keeps installing between calls, so `installing` is
// retried rather than reported as a failure.

/** How the last start attempt ended. */
export type PreviewOutcome =
	| { kind: "url"; url: string }
	/** The pending restart could not be applied on its own. */
	| { kind: "pending" }
	/** No embeddable address to point an iframe at (proxying off, or the dev server is still installing). */
	| { kind: "unavailable" };

const settle = () => new Promise((resolve) => setTimeout(resolve, 1500));

/** How long the installing loop waits: 12 × 1.5 s. */
const INSTALL_ATTEMPTS = 12;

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
			let state = await ensureSitePreview(projectId, siteId);
			for (
				let attempt = 0;
				attempt < INSTALL_ATTEMPTS && state.installing;
				attempt++
			) {
				await settle();
				state = await ensureSitePreview(projectId, siteId);
			}
			// An install that outlasts the wait is the failure state the banner
			// offers a Retry for; the server is still working, so nothing here
			// counts as an error.
			if (state.installing) return { kind: "unavailable" };
			if (state.pending_restart) return { kind: "pending" };
			if (state.ready && state.preview_url) {
				return { kind: "url", url: state.preview_url };
			}
			return { kind: "unavailable" };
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
		// For a caller that needs the address to open something with (the pages
		// panel appends the route to it) instead of only rendering the frame.
		startForResult: startMutation.mutateAsync,
		starting: startMutation.isPending,
		applyPendingRestart: applyMutation.mutate,
		applyingRestart: applyMutation.isPending,
		restartPendingFailed: applyMutation.isError,
		clearPreview,
		setPreviewUrl,
	};
}
