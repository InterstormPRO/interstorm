import { afterEach, describe, expect, it, vi } from "vitest";
import layoutSource from "./interaction-layout.tsx?raw";
import { syncTaskIdSearchParam } from "./view-utils";

// ---------------------------------------------------------------------------
// Board scroll preservation wiring (upstream PR #855)
// ---------------------------------------------------------------------------
//
// Opening a task used to rewrite the URL with `history.pushState({}, ...)`,
// which dropped TanStack Router's `__TSR_key` and made scrollRestoration
// restore the board to the top-left corner on close. The layout-side half of
// the fix is invisible to this suite: nothing mounts InteractionLayout (it
// needs a router, a query client and a project), so the wiring is pinned
// against the component's own source, the same treatment as the list header
// row and the mermaid layout fix. The behavioural half lives in
// interaction-scroll.test.tsx.

describe("interaction layout - taskId URL writes", () => {
	it("never writes the URL with a bare pushState", () => {
		expect(layoutSource).not.toContain("window.history.pushState(");
		expect(layoutSource).not.toMatch(/function (set|clear)TaskIdSearchParam\(/);
	});

	it("routes every taskId write through the router-aware helper", () => {
		const calls = [...layoutSource.matchAll(/syncTaskIdSearchParam\(/g)];
		expect(calls, "no taskId sync call left").toHaveLength(3);
		const withoutRouter = [
			...layoutSource.matchAll(/syncTaskIdSearchParam\([^\n]*\n/g),
		].filter((match) => !match[0].includes("router?.history"));
		expect(withoutRouter.map((match) => match[0].trim())).toEqual([]);
	});
});

describe("interaction layout - column skeleton scope", () => {
	function block(): string {
		const start = layoutSource.indexOf("const colScopeKey =");
		expect(
			start,
			"the loaded-column-scope tracking moved out of interaction-layout.tsx",
		).toBeGreaterThan(-1);
		const end = layoutSource.indexOf("const tasksLoading =", start);
		expect(
			end,
			"the skeleton flag no longer follows the scope tracking",
		).toBeGreaterThan(start);
		return layoutSource.slice(start, end);
	}

	it("marks the scope loaded only once a column finished fetching", () => {
		const scope = block();
		expect(scope).toContain(
			"areColumnQueriesLoading(columnQueries, loadedColScopeKey === colScopeKey)",
		);
		expect(scope).toContain("setLoadedColScopeKey(colScopeKey);");
	});

	it("drives the skeleton off the scoped flag instead of raw pending queries", () => {
		const start = layoutSource.indexOf("const tasksLoading =");
		expect(start).toBeGreaterThan(-1);
		const expr = layoutSource.slice(start, layoutSource.indexOf(";", start));
		expect(expr).toContain("colQueriesLoading");
		expect(expr).not.toContain("columnQueries.some(");
	});
});

describe("syncTaskIdSearchParam - router subscriber suppression", () => {
	let spy: { mockRestore: () => void } | undefined;

	afterEach(() => {
		spy?.mockRestore();
		spy = undefined;
		window.history.replaceState(null, "", "/");
	});

	/** Records what the router's history object holds during each URL write. */
	function watch(history: { _ignoreSubscribers?: boolean }) {
		const observed: (boolean | undefined)[] = [];
		const replaceState = window.history.replaceState.bind(window.history);
		spy = vi
			.spyOn(window.history, "replaceState")
			.mockImplementation((...args) => {
				observed.push(history._ignoreSubscribers);
				replaceState(...args);
			});
		return observed;
	}

	it("hides the write from router subscribers and puts the flag back", () => {
		const history: { _ignoreSubscribers?: boolean } = {
			_ignoreSubscribers: false,
		};
		const observed = watch(history);

		syncTaskIdSearchParam("task-1", history);

		expect(observed, "the write did not suppress router subscribers").toEqual([
			true,
		]);
		expect(history._ignoreSubscribers).toBe(false);
		expect(new URL(window.location.href).searchParams.get("taskId")).toBe(
			"task-1",
		);
	});

	it("leaves a history that already ignores subscribers alone", () => {
		const history: { _ignoreSubscribers?: boolean } = {
			_ignoreSubscribers: true,
		};
		const observed = watch(history);

		syncTaskIdSearchParam(null, history);

		expect(observed).toEqual([true]);
		expect(history._ignoreSubscribers).toBe(true);
	});

	it("still writes the URL when no history is given", () => {
		const observed = watch({ _ignoreSubscribers: undefined });

		syncTaskIdSearchParam("task-2");

		expect(observed).toEqual([undefined]);
		expect(new URL(window.location.href).searchParams.get("taskId")).toBe(
			"task-2",
		);
	});
});
