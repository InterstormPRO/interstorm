import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { PreviewOutcome } from "./use-site-preview";
import { useSitePreview } from "./use-site-preview";

// The preview panel's contract with the server (port-forward/TLS plan): the
// bring-up itself — forward, restart, dev server, address — happens in
// EnsurePreview, so the hook's whole job is to read that answer and to wait out
// an install. Getting the branch order wrong would show a retry banner where the
// frame works, or frame an address the browser blocks as mixed content.
const mocks = vi.hoisted(() => ({
	ensureSitePreview: vi.fn(),
	restartEnvironment: vi.fn(),
	getEnvironment: vi.fn(),
	notifyError: vi.fn(),
}));

vi.mock("@/lib/site-api", () => ({
	ensureSitePreview: mocks.ensureSitePreview,
}));

vi.mock("@/lib/environment-api", () => ({
	environmentQueryOptions: (_projectId: string, environmentId: string) => ({
		queryKey: ["environments", environmentId],
	}),
	getEnvironment: mocks.getEnvironment,
	restartEnvironment: mocks.restartEnvironment,
}));

vi.mock("@/lib/notify", () => ({ notifyError: mocks.notifyError }));

function renderPreview() {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	const wrapper = ({ children }: { children: ReactNode }) => (
		<QueryClientProvider client={client}>{children}</QueryClientProvider>
	);
	return renderHook(
		() =>
			useSitePreview({
				projectId: "project-1",
				siteId: "site-1",
				environmentId: "env-1",
			}),
		{ wrapper },
	);
}

/** Runs one start attempt to completion and returns what it decided. */
async function startOnce(
	result: ReturnType<typeof renderPreview>["result"],
): Promise<PreviewOutcome> {
	return act(async () => result.current.startForResult());
}

beforeEach(() => {
	vi.resetAllMocks();
	mocks.restartEnvironment.mockResolvedValue({ status: "running" });
	mocks.getEnvironment.mockResolvedValue({ status: "running" });
});

describe("useSitePreview", () => {
	it("embeds the address the server publishes", async () => {
		mocks.ensureSitePreview.mockResolvedValue({
			ready: true,
			port: 4321,
			preview_url: "https://pv-0a1b2c3d4e5f.interstorm.site",
		});
		const { result } = renderPreview();

		const outcome = await startOnce(result);

		expect(outcome).toEqual({
			kind: "url",
			url: "https://pv-0a1b2c3d4e5f.interstorm.site",
		});
		expect(result.current.previewUrl).toBe(
			"https://pv-0a1b2c3d4e5f.interstorm.site",
		);
		expect(result.current.failed).toBe(false);
		expect(result.current.pendingApply).toBe(false);
	});

	// The server owns the restart now, so the hook must not add a second one of
	// its own: the panel keeps the same banner, but only for a restart the server
	// could not apply.
	it("asks for the retry banner when the restart is still owed", async () => {
		mocks.ensureSitePreview.mockResolvedValue({
			ready: false,
			port: 4321,
			pending_restart: true,
		});
		const { result } = renderPreview();

		const outcome = await startOnce(result);

		expect(outcome).toEqual({ kind: "pending" });
		expect(result.current.pendingApply).toBe(true);
		expect(result.current.failed).toBe(false);
		expect(result.current.previewUrl).toBeNull();
		expect(mocks.restartEnvironment).not.toHaveBeenCalled();
	});

	it("waits out an install instead of reporting a failure", async () => {
		vi.useFakeTimers();
		try {
			mocks.ensureSitePreview
				.mockResolvedValueOnce({ ready: false, port: 4321, installing: true })
				.mockResolvedValueOnce({ ready: false, port: 4321, installing: true })
				.mockResolvedValue({
					ready: true,
					port: 4321,
					preview_url: "https://pv-0a1b2c3d4e5f.interstorm.site",
				});
			const { result } = renderPreview();

			let outcome: PreviewOutcome | undefined;
			act(() => {
				void result.current.startForResult().then((o) => {
					outcome = o;
				});
			});
			await act(async () => {
				await vi.runAllTimersAsync();
			});
			await act(async () => {});

			expect(outcome?.kind).toBe("url");
			expect(mocks.ensureSitePreview).toHaveBeenCalledTimes(3);
		} finally {
			vi.useRealTimers();
		}
	});

	// Twelve polls is the budget; beyond it the panel's Retry is the honest
	// answer, and the still-running install must not read as an error toast.
	it("gives up on an install that never finishes", async () => {
		vi.useFakeTimers();
		try {
			mocks.ensureSitePreview.mockResolvedValue({
				ready: false,
				port: 4321,
				installing: true,
			});
			const { result } = renderPreview();

			let outcome: PreviewOutcome | undefined;
			act(() => {
				void result.current.startForResult().then((o) => {
					outcome = o;
				});
			});
			await act(async () => {
				await vi.runAllTimersAsync();
			});
			await act(async () => {});

			expect(outcome).toEqual({ kind: "unavailable" });
			// One call plus twelve retries.
			expect(mocks.ensureSitePreview).toHaveBeenCalledTimes(13);
			expect(mocks.notifyError).not.toHaveBeenCalled();
			expect(result.current.failed).toBe(true);
		} finally {
			vi.useRealTimers();
		}
	});

	// An HTTPS installation with no gateway proxy has no embeddable address at
	// all — framing http://host:port would only be blocked by the browser.
	it("reports unavailable when the server hands back no address", async () => {
		mocks.ensureSitePreview.mockResolvedValue({ ready: true, port: 4321 });
		const { result } = renderPreview();

		const outcome = await startOnce(result);

		expect(outcome).toEqual({ kind: "unavailable" });
		expect(result.current.failed).toBe(true);
		expect(result.current.pendingApply).toBe(false);
	});

	it("clears a stale address, then retries the pending restart", async () => {
		mocks.ensureSitePreview.mockResolvedValue({ ready: true, port: 4321 });
		const { result } = renderPreview();

		act(() => result.current.setPreviewUrl("https://stale.interstorm.site"));
		act(() => result.current.clearPreview());
		expect(result.current.previewUrl).toBeNull();

		await act(async () => {
			result.current.applyPendingRestart();
		});
		await act(async () => {});

		expect(mocks.restartEnvironment).toHaveBeenCalledWith("project-1", "env-1");
	});
});
