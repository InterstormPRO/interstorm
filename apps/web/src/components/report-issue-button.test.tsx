import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ReportIssueButton } from "./report-issue-button";

const notify = vi.hoisted(() => ({ send: vi.fn() }));
vi.mock("@/lib/notify", () => ({ sendFeedbackReport: notify.send }));

const READY_BRANDING = JSON.stringify({
	feedback_enabled: true,
	feedback_delivery_ready: true,
});

describe("ReportIssueButton", () => {
	beforeEach(() => {
		notify.send.mockReset();
		notify.send.mockResolvedValue(true);
		window.localStorage.setItem("interstorm:branding-cache", READY_BRANDING);
	});
	afterEach(() => window.localStorage.clear());

	it("sends the error report through the feedback API", async () => {
		const user = userEvent.setup();
		const error = new Error("kaput");
		render(<ReportIssueButton error={error} />);

		await user.click(
			screen.getByRole("button", { name: /report this issue/i }),
		);

		await waitFor(() => expect(notify.send).toHaveBeenCalledWith(error));
	});

	it("renders nothing for a permission error", () => {
		const error = Object.assign(new Error("nope"), {
			response: { status: 403, data: { error_code: "FORBIDDEN" } },
		});
		const { container } = render(<ReportIssueButton error={error} />);
		expect(container).toBeEmptyDOMElement();
	});

	it("renders nothing until the feedback SMTP settings are configured", () => {
		window.localStorage.setItem(
			"interstorm:branding-cache",
			JSON.stringify({
				feedback_enabled: true,
				feedback_delivery_ready: false,
			}),
		);
		const { container } = render(<ReportIssueButton error={new Error("x")} />);
		expect(container).toBeEmptyDOMElement();
	});

	it("renders nothing when an admin disabled feedback", () => {
		window.localStorage.setItem(
			"interstorm:branding-cache",
			JSON.stringify({
				feedback_enabled: false,
				feedback_delivery_ready: true,
			}),
		);
		const { container } = render(<ReportIssueButton error={new Error("x")} />);
		expect(container).toBeEmptyDOMElement();
	});

	it("renders nothing on a cold cache", () => {
		window.localStorage.clear();
		const { container } = render(<ReportIssueButton error={new Error("x")} />);
		expect(container).toBeEmptyDOMElement();
	});
});
