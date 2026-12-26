import { beforeEach, describe, expect, it, vi } from "vitest";
import { toast } from "@/components/ui/toast";

const state = vi.hoisted(() => ({
	ready: true,
	submit: vi.fn(),
}));
vi.mock("@/lib/settings-api", () => ({
	isFeedbackDeliveryReadyCached: () => state.ready,
}));
vi.mock("@/lib/feedback", () => ({
	submitErrorReport: state.submit,
}));

import { notifyError, sendFeedbackReport, showErrorToast } from "./notify";

function lastToast() {
	const spy = vi.mocked(toast.add);
	return spy.mock.calls[spy.mock.calls.length - 1]?.[0] as {
		type: string;
		title: string;
		description?: string;
		actionProps?: { children: string; onClick: () => void };
	};
}

describe("error toasts", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.spyOn(toast, "add").mockReturnValue("id");
		state.ready = true;
		state.submit.mockReset();
		state.submit.mockResolvedValue("report-1");
	});

	it("offers a report action that submits the error", async () => {
		const err = new Error("boom");
		notifyError(err, "Could not save");
		const t = lastToast();
		expect(t.type).toBe("error");
		expect(t.title).toBe("Could not save");
		expect(t.actionProps?.children).toBe("Report this issue");
		t.actionProps?.onClick();
		await vi.waitFor(() => expect(state.submit).toHaveBeenCalledWith(err));
	});

	it("has no report button until feedback delivery is configured", () => {
		state.ready = false;
		notifyError(new Error("boom"));
		expect(lastToast().actionProps).toBeUndefined();
	});

	it("has no report button for a permission (403) error", () => {
		notifyError({ response: { status: 403 } });
		expect(lastToast().actionProps).toBeUndefined();
	});

	it("has no report button when there is no underlying error", () => {
		showErrorToast({ title: "Couldn't copy to the clipboard" });
		expect(lastToast().actionProps).toBeUndefined();
	});

	it("uses the server message as the description, or none when suppressed", () => {
		const err = { response: { status: 400, data: { error: "Name is taken" } } };
		notifyError(err);
		expect(lastToast().description).toBe("Name is taken");
		showErrorToast({ title: "Name is taken", description: "", error: err });
		expect(lastToast().description).toBeUndefined();
	});
});

describe("sendFeedbackReport", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.spyOn(toast, "add").mockReturnValue("id");
		state.submit.mockReset();
	});

	it("confirms a queued report with a success toast", async () => {
		state.submit.mockResolvedValueOnce("report-1");
		await expect(sendFeedbackReport(new Error("boom"))).resolves.toBe(true);
		expect(lastToast()).toMatchObject({
			type: "success",
			title: "Report sent",
		});
	});

	it("shows the server refusal when the report is rejected", async () => {
		state.submit.mockRejectedValueOnce({
			response: {
				status: 429,
				data: { error: "at most 10 reports per hour" },
			},
		});
		await expect(sendFeedbackReport(new Error("boom"))).resolves.toBe(false);
		expect(lastToast()).toMatchObject({
			type: "error",
			title: "Could not send the report",
			description: "at most 10 reports per hour",
		});
	});

	it("falls back to a generic failure description for a network error", async () => {
		state.submit.mockRejectedValueOnce(new Error("offline"));
		await expect(sendFeedbackReport(new Error("boom"))).resolves.toBe(false);
		expect(lastToast()).toMatchObject({
			type: "error",
			title: "Could not send the report",
			description:
				"The report could not be queued. Check your connection and try again.",
		});
	});
});
