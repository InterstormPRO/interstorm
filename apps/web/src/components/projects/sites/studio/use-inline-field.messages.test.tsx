import { act, renderHook } from "@testing-library/react";
import { createRef } from "react";
import { describe, expect, it, vi } from "vitest";
import { useInlineField } from "./use-inline-field";

// The other half of the inline contract: what the hook does with the messages the
// preview runtime posts. Everything the studio shows on top of the frame hangs on
// this state machine — one field slot, one form slot, and the rule that a single
// click can only ever fill one of them.

const ORIGIN = "http://127.0.0.1:4321";
const PREVIEW_URL = `${ORIGIN}/about`;

type Frame = { current: HTMLIFrameElement | null };

function makeFrame(): { ref: Frame; post: ReturnType<typeof vi.fn> } {
	const post = vi.fn();
	const ref = createRef<HTMLIFrameElement>();
	// The hook only ever reads contentWindow, so a stand-in for it is enough and
	// keeps the test off jsdom's iframe plumbing.
	ref.current = {
		contentWindow: { postMessage: post },
	} as unknown as HTMLIFrameElement;
	return { ref, post };
}

/** Posts a message as if the preview frame had sent it. `origin` and `source` are
 * exactly what the hook filters on, so both have to be carried for the test to
 * mean anything, and jsdom cannot be handed a real second window. */
function send(
	ref: Frame,
	data: Record<string, unknown>,
	overrides: { origin?: string; fromOtherFrame?: boolean } = {},
) {
	const event = new MessageEvent("message", {
		origin: overrides.origin ?? ORIGIN,
		data: { source: "paca-preview", ...data },
	});
	Object.defineProperty(event, "source", {
		value: overrides.fromOtherFrame
			? { postMessage: vi.fn() }
			: ref.current?.contentWindow,
	});
	act(() => {
		window.dispatchEvent(event);
	});
}

function renderHookWith(
	options: { enabled?: boolean; previewUrl?: string | null } = {},
) {
	const { ref, post } = makeFrame();
	const onNavigation = vi.fn();
	const { result } = renderHook(() =>
		useInlineField({
			previewUrl:
				options.previewUrl === undefined ? PREVIEW_URL : options.previewUrl,
			iframeRef: ref,
			enabled: options.enabled ?? true,
			onNavigation,
		}),
	);
	return { result, ref, post, onNavigation };
}

describe("useInlineField messages", () => {
	it("opens a form on formFocus with its address, box and page", () => {
		const { result, ref } = renderHookWith();

		send(ref, {
			type: "formFocus",
			form: "quote",
			page: "/about",
			rect: { x: 10, y: 20, width: 300, height: 240 },
		});

		expect(result.current.activeForm).toEqual({
			form: "quote",
			page: "/about",
			rect: { x: 10, y: 20, width: 300, height: 240 },
		});
	});

	it("treats a form and a field as one slot: each focus closes the other", () => {
		const { result, ref } = renderHookWith();

		send(ref, {
			type: "fieldFocus",
			field: "pages/home/hero.title",
			page: "/",
		});
		expect(result.current.active).not.toBeNull();
		expect(result.current.activeForm).toBeNull();

		send(ref, { type: "formFocus", form: "quote", page: "/" });
		expect(result.current.active).toBeNull();
		expect(result.current.activeForm?.form).toBe("quote");

		send(ref, { type: "fieldFocus", field: "site/name", page: "/" });
		expect(result.current.activeForm).toBeNull();
		expect(result.current.active?.field).toBe("site/name");
	});

	it("re-positions the box of what is open and nothing else", () => {
		const { result, ref } = renderHookWith();

		send(ref, {
			type: "fieldFocus",
			field: "pages/home/hero.title",
			page: "/",
		});
		send(ref, { type: "formFocus", form: "quote", page: "/" });

		// A resize report for the field the owner has already left must neither
		// reopen the editor nor move the panel.
		send(ref, {
			type: "fieldRect",
			field: "pages/home/hero.title",
			rect: { x: 1, y: 1, width: 1, height: 1 },
		});
		expect(result.current.active).toBeNull();
		expect(result.current.activeForm?.rect).toBeNull();

		send(ref, {
			type: "formRect",
			form: "quote",
			rect: { x: 0, y: 4, width: 10, height: 12 },
		});
		expect(result.current.activeForm?.rect).toEqual({
			x: 0,
			y: 4,
			width: 10,
			height: 12,
		});

		send(ref, {
			type: "formRect",
			form: "other",
			rect: { x: 9, y: 9, width: 1, height: 1 },
		});
		expect(result.current.activeForm?.form).toBe("quote");
		expect(result.current.activeForm?.rect?.y).toBe(4);
	});

	it("drops both slots when the frame navigates, and follows the route", () => {
		const { result, ref, onNavigation } = renderHookWith();

		send(ref, { type: "fieldFocus", field: "site/name", page: "/" });
		send(ref, { type: "formFocus", form: "quote", page: "/" });

		send(ref, { type: "pageNavigation", pathname: "/pricing" });

		expect(result.current.active).toBeNull();
		expect(result.current.activeForm).toBeNull();
		expect(onNavigation).toHaveBeenCalledWith("/pricing");
	});

	it("ignores a message that is not from this frame", () => {
		const { result, ref } = renderHookWith();

		send(
			ref,
			{ type: "formFocus", form: "quote" },
			{ origin: "http://evil.example" },
		);
		send(ref, { type: "formFocus", form: "quote" }, { fromOtherFrame: true });
		send(ref, { type: "formFocus", form: "quote" }, { origin: "null" });

		expect(result.current.activeForm).toBeNull();
	});

	it("refuses a focus that names nothing to edit", () => {
		const { result, ref } = renderHookWith();

		send(ref, { type: "formFocus", form: "" });
		send(ref, { type: "fieldFocus", field: "" });

		expect(result.current.activeForm).toBeNull();
		expect(result.current.active).toBeNull();
	});

	it("keeps the frame readable for a visitor who may not edit", () => {
		const { result, ref, onNavigation } = renderHookWith({ enabled: false });

		send(ref, { type: "fieldFocus", field: "site/name", page: "/" });
		send(ref, { type: "formFocus", form: "quote", page: "/" });

		expect(result.current.active).toBeNull();
		expect(result.current.activeForm).toBeNull();
		// Browsing the site stays possible, so navigation is still reported.
		send(ref, { type: "pageNavigation", pathname: "/blog" });
		expect(onNavigation).toHaveBeenCalledWith("/blog");
	});

	it("clears both slots and the frame's outline together", () => {
		const { result, ref, post } = renderHookWith();

		send(ref, { type: "fieldFocus", field: "site/name", page: "/" });
		send(ref, { type: "formFocus", form: "quote", page: "/" });
		post.mockClear();

		act(() => {
			result.current.clear();
		});

		expect(result.current.active).toBeNull();
		expect(result.current.activeForm).toBeNull();
		// The wildcard target is deliberate: the frame's own origin is the site's
		// dev server on a forwarded port, and the message carries nothing but an
		// instruction to drop an outline the owner can already see.
		expect(post).toHaveBeenCalledWith({ type: "clearField" }, "*");
	});

	it("listens to nobody without a preview url", () => {
		const { result, ref } = renderHookWith({ previewUrl: null });

		send(ref, { type: "fieldFocus", field: "site/name", page: "/" });
		send(ref, { type: "formFocus", form: "quote", page: "/" });

		expect(result.current.active).toBeNull();
		expect(result.current.activeForm).toBeNull();
	});
});
