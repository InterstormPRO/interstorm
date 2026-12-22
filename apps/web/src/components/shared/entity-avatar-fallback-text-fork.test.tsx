import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { EntityAvatar, type EntityAvatarSize } from "./entity-avatar";

/**
 * AvatarFallback carries its own text size ("text-sm", plus "text-xs" under
 * group-data-[size=sm]/avatar), which tailwind-merge resolves against the
 * classes EntityAvatar passes. Before #826 nothing was passed, so the fallback
 * won and an "xs" avatar drew its initials at text-sm - a box of size-5 with
 * 14px glyphs spilling out of it. Each size must therefore repeat its font size
 * on the fallback, in step with the root's own SIZES entry.
 */
const EXPECTED: Record<EntityAvatarSize, string> = {
	xs: "text-[9px]",
	sm: "text-[10px]",
	md: "text-xs",
	default: "text-xs",
	lg: "text-sm",
	xl: "text-lg",
};

/** Matched as whole classes: AvatarFallback ships variant classes
 *  ("group-data-[size=sm]/avatar:text-xs") that hold a plain size as a
 *  substring, so a contains() check would pass without the fix. */
function fallbackClasses(size: EntityAvatarSize): Set<string> {
	const { container } = render(
		<EntityAvatar name="Ada Lovelace" size={size} />,
	);
	const fallback = container.querySelector('[data-slot="avatar-fallback"]');
	expect(fallback, `no fallback rendered for size ${size}`).not.toBeNull();
	return new Set((fallback?.getAttribute("class") ?? "").split(/\s+/));
}

describe("EntityAvatar fallback text size", () => {
	it.each(
		Object.keys(EXPECTED) as EntityAvatarSize[],
	)("a %s avatar sets its initials to the size the box has", (size) => {
		expect(fallbackClasses(size).has(EXPECTED[size])).toBe(true);
	});

	it("keeps the fallback line box from growing the avatar", () => {
		expect(fallbackClasses("xs").has("leading-none")).toBe(true);
	});

	it("agrees with the root's own text size", () => {
		const { container } = render(
			<EntityAvatar name="Ada Lovelace" size="xs" />,
		);
		const root = new Set(
			(container.firstElementChild?.getAttribute("class") ?? "").split(/\s+/),
		);
		expect(root.has(EXPECTED.xs)).toBe(true);
		expect(fallbackClasses("xs").has(EXPECTED.xs)).toBe(true);
	});
});
