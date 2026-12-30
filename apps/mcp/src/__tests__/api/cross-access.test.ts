import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { InterstormAPIClient } from "../../api/client.js";
import { CONVERSATION_ID_HEADER } from "../../api/headers.js";
import type { InterstormConfig } from "../../types/index.js";

// ---------------------------------------------------------------------------
// getCrossAccessTargets
// ---------------------------------------------------------------------------
//
// The read half of the cross-project allow-list, which the single-project pin
// (server.ts) depends on: it decides what an agent may name beyond its own
// project. It reads defensively — a body shaped by an older server must degrade
// to "no targets", never to a crash and never to a grant.

const PROJECT = "11111111-1111-4111-8111-111111111111";
const TARGET = "22222222-2222-4222-8222-222222222222";

function makeClient(overrides: Partial<InterstormConfig> = {}) {
	return new InterstormAPIClient({
		apiKey: "test-key",
		baseURL: "http://api.test",
		...overrides,
	});
}

/** A SuccessEnvelope body, the way core answers every read. */
function okBody(data: unknown) {
	return {
		ok: true,
		status: 200,
		json: async () => ({ success: true, data }),
		text: async () => JSON.stringify({ success: true, data }),
	} as unknown as Response;
}

let fetchMock: ReturnType<typeof vi.fn>;

beforeEach(() => {
	fetchMock = vi.fn();
	vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("getCrossAccessTargets", () => {
	it("GETs the targets route with the conversation header and unwraps the envelope", async () => {
		fetchMock.mockResolvedValueOnce(
			okBody({
				constrained: true,
				targets: [{ project_id: TARGET, name: "Marketing", op: "tasks" }],
			}),
		);

		const view = await makeClient({
			conversationId: "conv-1",
		}).getCrossAccessTargets(PROJECT);

		expect(view).toEqual({
			constrained: true,
			targets: [{ project_id: TARGET, name: "Marketing", op: "tasks" }],
		});
		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toBe(
			`http://api.test/api/v1/projects/${PROJECT}/cross-access/targets`,
		);
		expect(init.method).toBe("GET");
		expect(init.headers[CONVERSATION_ID_HEADER]).toBe("conv-1");
	});

	it("reports an unconstrained project as no targets", async () => {
		fetchMock.mockResolvedValueOnce(
			okBody({ constrained: false, targets: [] }),
		);

		await expect(makeClient().getCrossAccessTargets(PROJECT)).resolves.toEqual({
			constrained: false,
			targets: [],
		});
	});

	it("degrades a malformed body to an empty list rather than throwing", async () => {
		fetchMock.mockResolvedValueOnce(okBody(null));
		await expect(makeClient().getCrossAccessTargets(PROJECT)).resolves.toEqual({
			constrained: false,
			targets: [],
		});

		fetchMock.mockResolvedValueOnce(
			okBody({ constrained: true, targets: null }),
		);
		await expect(makeClient().getCrossAccessTargets(PROJECT)).resolves.toEqual({
			constrained: true,
			targets: [],
		});
	});

	it("treats a missing name or op as empty, not unknown", async () => {
		fetchMock.mockResolvedValueOnce(
			okBody({ constrained: true, targets: [{ project_id: TARGET }] }),
		);

		await expect(makeClient().getCrossAccessTargets(PROJECT)).resolves.toEqual({
			constrained: true,
			targets: [{ project_id: TARGET, name: "", op: "" }],
		});
	});

	it("surfaces a refusal as an error so the pin can fail closed", async () => {
		fetchMock.mockResolvedValueOnce({
			ok: false,
			status: 403,
			statusText: "Forbidden",
			text: async () => "permission denied",
		} as unknown as Response);

		await expect(makeClient().getCrossAccessTargets(PROJECT)).rejects.toThrow();
	});
});
