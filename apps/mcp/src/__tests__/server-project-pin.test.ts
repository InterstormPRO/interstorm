import { describe, expect, it, vi } from "vitest";
import { createProjectPinGuard } from "../server.js";
import type { CrossAccessTargets } from "../types/index.js";

// ---------------------------------------------------------------------------
// createProjectPinGuard
// ---------------------------------------------------------------------------
//
// The single-project pin used to mean exactly one project id. A site project
// now carries a cross-project allow-list, and the pin has to let the agent
// route a lead into a granted project without letting it drift into any other.
// These tests pin both halves of that: what gets released, and that everything
// else — including a project that merely exists — is still refused.

const PIN = "11111111-1111-4111-8111-111111111111";
const GRANTED = "22222222-2222-4222-8222-222222222222";
const OTHER = "33333333-3333-4333-8333-333333333333";

const legacyRefusal = (got: unknown) =>
	`Error: projectId must be ${PIN} in single-project agent mode. Got ${got}`;

const targetRefusal = (got: unknown) =>
	`Error: targetProjectId must be a project on ${PIN}'s cross-project allow-list. Got ${got}`;

function site(
	targets: Array<{ id: string; name: string }>,
): CrossAccessTargets {
	return {
		constrained: true,
		targets: targets.map((t) => ({
			project_id: t.id,
			name: t.name,
			op: "tasks",
		})),
	};
}

const plainProject: CrossAccessTargets = { constrained: false, targets: [] };

describe("createProjectPinGuard", () => {
	it("lets the pinned project through without reading the allow-list", async () => {
		const fetchTargets = vi.fn().mockResolvedValue(site([]));
		const pin = createProjectPinGuard(PIN, fetchTargets);

		await expect(pin.check(PIN)).resolves.toEqual({ ok: true });
		expect(fetchTargets).not.toHaveBeenCalled();
	});

	it("releases a project the site's allow-list names", async () => {
		const pin = createProjectPinGuard(PIN, async () =>
			site([{ id: GRANTED, name: "Marketing" }]),
		);

		await expect(pin.check(GRANTED)).resolves.toEqual({ ok: true });
	});

	it("reads the allow-list once for repeated foreign calls", async () => {
		const fetchTargets = vi
			.fn()
			.mockResolvedValue(site([{ id: GRANTED, name: "Marketing" }]));
		const pin = createProjectPinGuard(PIN, fetchTargets);

		await expect(pin.check(GRANTED)).resolves.toEqual({ ok: true });
		await expect(pin.check(OTHER)).resolves.toMatchObject({ ok: false });
		expect(fetchTargets).toHaveBeenCalledTimes(1);
		expect(fetchTargets).toHaveBeenCalledWith(PIN);
	});

	it("keeps the old refusal wording for a pinned project that is not a site", async () => {
		const pin = createProjectPinGuard(PIN, async () => plainProject);

		await expect(pin.check(GRANTED)).resolves.toEqual({
			ok: false,
			message: legacyRefusal(GRANTED),
		});
	});

	it("refuses a project the allow-list does not name and lists the granted ones", async () => {
		const pin = createProjectPinGuard(PIN, async () =>
			site([
				{ id: GRANTED, name: "Marketing" },
				{ id: "44444444-4444-4444-8444-444444444444", name: "CRM" },
			]),
		);

		const verdict = await pin.check(OTHER);
		expect(verdict.ok).toBe(false);
		const message = (verdict as { message: string }).message;
		expect(message.startsWith(legacyRefusal(OTHER).split(". Got")[0])).toBe(
			true,
		);
		expect(message).toContain(`"Marketing" (${GRANTED})`);
		expect(message).toContain('"CRM"');
		// The refusal names what is reachable; the rejected id only ever appears
		// in its own "Got …" clause.
		expect(message.split("\n")[1]).not.toContain(OTHER);
	});

	it("says so when the site has an empty allow-list", async () => {
		const pin = createProjectPinGuard(PIN, async () => site([]));

		const verdict = await pin.check(GRANTED);
		expect(verdict.ok).toBe(false);
		expect((verdict as { message: string }).message).toContain("none");
	});

	it("fails closed on a failed lookup and retries it on the next call", async () => {
		const fetchTargets = vi
			.fn()
			.mockRejectedValueOnce(new Error("HTTP 500"))
			.mockResolvedValueOnce(site([{ id: GRANTED, name: "Marketing" }]));
		const pin = createProjectPinGuard(PIN, fetchTargets);

		// A pin that could not ask must not invent an answer.
		await expect(pin.check(GRANTED)).resolves.toEqual({
			ok: false,
			message: legacyRefusal(GRANTED),
		});
		// ... and must not remember the failure either: the grant may have landed
		// a second later, in which case the site's leads are routable again.
		await expect(pin.check(GRANTED)).resolves.toEqual({ ok: true });
		expect(fetchTargets).toHaveBeenCalledTimes(2);
	});

	it("does not cache a rejection for callers already waiting on it", async () => {
		let reject: (err: Error) => void = () => {};
		const pending = new Promise<CrossAccessTargets>((_res, rej) => {
			reject = rej;
		});
		const fetchTargets = vi.fn().mockReturnValue(pending);
		const pin = createProjectPinGuard(PIN, fetchTargets);

		const first = pin.check(GRANTED);
		const second = pin.check(OTHER);
		reject(new Error("boom"));

		await expect(first).resolves.toEqual({
			ok: false,
			message: legacyRefusal(GRANTED),
		});
		await expect(second).resolves.toEqual({
			ok: false,
			message: legacyRefusal(OTHER),
		});
		expect(fetchTargets).toHaveBeenCalledTimes(1);
	});

	it("refuses a non-string projectId without a lookup", async () => {
		const fetchTargets = vi.fn().mockResolvedValue(site([]));
		const pin = createProjectPinGuard(PIN, fetchTargets);

		await expect(pin.check(undefined)).resolves.toEqual({
			ok: false,
			message: legacyRefusal(undefined),
		});
		expect(fetchTargets).not.toHaveBeenCalled();
	});

	// checkTarget gates a targetProjectId (the foreign side of a grant, e.g.
	// get_cross_access_roster): only a granted target passes, and it shares the
	// allow-list lookup with check.
	it("checkTarget releases a granted target and shares the allow-list cache", async () => {
		const fetchTargets = vi
			.fn()
			.mockResolvedValue(site([{ id: GRANTED, name: "Marketing" }]));
		const pin = createProjectPinGuard(PIN, fetchTargets);

		await expect(pin.check(GRANTED)).resolves.toEqual({ ok: true });
		await expect(pin.checkTarget(GRANTED)).resolves.toEqual({ ok: true });
		expect(fetchTargets).toHaveBeenCalledTimes(1);
	});

	it("checkTarget refuses the pinned project itself and an ungranted target, naming the allow-list", async () => {
		const pin = createProjectPinGuard(PIN, async () =>
			site([{ id: GRANTED, name: "Marketing" }]),
		);

		const self = await pin.checkTarget(PIN);
		expect(self.ok).toBe(false);
		if (!self.ok) expect(self.message).toContain(targetRefusal(PIN));

		const other = await pin.checkTarget(OTHER);
		expect(other.ok).toBe(false);
		if (!other.ok) {
			expect(other.message).toContain(targetRefusal(OTHER));
			expect(other.message).toContain(`"Marketing" (${GRANTED})`);
		}
	});

	it("checkTarget says so when the pinned project is not a site", async () => {
		const pin = createProjectPinGuard(PIN, async () => plainProject);

		const verdict = await pin.checkTarget(GRANTED);
		expect(verdict.ok).toBe(false);
		if (!verdict.ok) {
			expect(verdict.message).toContain(targetRefusal(GRANTED));
			expect(verdict.message).toContain("not a site project");
		}
	});

	it("checkTarget refuses a non-string id without a lookup and fails closed on a failed lookup", async () => {
		const fetchTargets = vi.fn().mockResolvedValue(site([]));
		const pin = createProjectPinGuard(PIN, fetchTargets);

		await expect(pin.checkTarget(undefined)).resolves.toEqual({
			ok: false,
			message: targetRefusal(undefined),
		});
		expect(fetchTargets).not.toHaveBeenCalled();

		const failing = createProjectPinGuard(PIN, async () => {
			throw new Error("HTTP 500");
		});
		await expect(failing.checkTarget(GRANTED)).resolves.toEqual({
			ok: false,
			message: targetRefusal(GRANTED),
		});
	});
});
