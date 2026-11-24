import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import {
	HtmlArtifact,
	SandboxedHtmlFrame,
	SandboxedUrlFrame,
} from "@/components/chat/artifacts";

// Phase 4.8: the iframe is the only place untrusted markup (a model-written
// page, an uploaded .html file) is allowed to run, so its sandbox attribute is
// the security boundary. The assertions are exact on purpose: sandbox is a
// single string, and one extra flag is all it takes to break the isolation.

const FORBIDDEN_FLAGS = [
	// allow-scripts + allow-same-origin together let the document read our
	// cookies, storage and parent - i.e. escape the sandbox entirely.
	"allow-same-origin",
	// The page must not navigate the app away or open windows over it.
	"allow-top-navigation",
	"allow-top-navigation-by-user-activation",
	"allow-popups",
	"allow-modals",
];

function expectLockedDown(frame: HTMLElement) {
	expect(frame.tagName).toBe("IFRAME");
	expect(frame).toHaveAttribute("sandbox", "allow-scripts");
	expect(frame).toHaveAttribute("referrerpolicy", "no-referrer");

	const sandbox = frame.getAttribute("sandbox") ?? "";
	for (const flag of FORBIDDEN_FLAGS) {
		expect(sandbox).not.toContain(flag);
	}
}

describe("SandboxedHtmlFrame", () => {
	it("runs a fence under an opaque origin and never leaks the app URL", () => {
		render(<SandboxedHtmlFrame html="<p>hello</p>" title="Fence" />);

		const frame = screen.getByTitle("Fence");
		expectLockedDown(frame);
		expect(frame).toHaveAttribute("srcdoc", "<p>hello</p>");
		// Nothing but the document itself: no src pointing back at the origin.
		expect(frame).not.toHaveAttribute("src");
	});
});

describe("SandboxedUrlFrame", () => {
	it("keeps an uploaded HTML file in the same sandbox", () => {
		render(
			<SandboxedUrlFrame
				url="/api/v1/projects/p/conversations/c/attachments/a/content"
				title="Page"
			/>,
		);

		const frame = screen.getByTitle("Page");
		expectLockedDown(frame);
		expect(frame).toHaveAttribute(
			"src",
			"/api/v1/projects/p/conversations/c/attachments/a/content",
		);
	});
});

describe("HtmlArtifact", () => {
	it("renders the fence inline and previews it in an equally locked frame", async () => {
		const user = userEvent.setup();
		render(<HtmlArtifact code="<h1>Business card</h1>" />);

		const inline = screen.getByTitle("HTML preview");
		expectLockedDown(inline);
		expect(inline).toHaveAttribute("srcdoc", "<h1>Business card</h1>");

		await user.click(screen.getByRole("button", { name: "Preview" }));

		const dialog = await screen.findByRole("dialog");
		await waitFor(() => expect(within(dialog).getByTitle("HTML preview")));
		expectLockedDown(within(dialog).getByTitle("HTML preview"));
		expect(within(dialog).getByTitle("HTML preview")).toHaveAttribute(
			"srcdoc",
			"<h1>Business card</h1>",
		);
	});
});
