import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithQueries } from "@/test/render-with-queries";
import { FeedbackSettings } from "./FeedbackSettings";

const http = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

const SAVED = {
	smtp_host: "smtp.example.com",
	smtp_port: 587,
	smtp_username: "bot",
	password_set: true,
	from_address: "noreply@example.com",
	from_name: "Interstorm",
	to_addresses: ["admin@example.com"],
	updated_at: "2026-01-01T00:00:00.000Z",
};

/** A workspace that never touched the section reads as this. */
const EMPTY = {
	smtp_host: "",
	smtp_port: 587,
	smtp_username: "",
	password_set: false,
	from_address: "",
	from_name: "",
	to_addresses: [],
	updated_at: "0001-01-01T00:00:00Z",
};

beforeEach(() => {
	vi.clearAllMocks();
	http.get.mockResolvedValue({ data: { data: SAVED } });
	http.put.mockImplementation(
		async (_url: string, body: Record<string, unknown>) => ({
			data: {
				data: {
					...SAVED,
					...body,
					password_set: body.password !== "",
				},
			},
		}),
	);
	http.post.mockResolvedValue({
		data: { data: { ok: true, detail: "delivered", latency_ms: 120 } },
	});
});

describe("FeedbackSettings", () => {
	it("shows the stored SMTP form and disables Save while nothing changed", async () => {
		renderWithQueries(<FeedbackSettings />);

		expect(await screen.findByLabelText(/smtp server/i)).toHaveValue(
			"smtp.example.com",
		);
		expect(screen.getByLabelText(/^port$/i)).toHaveValue(587);
		expect(screen.getByLabelText(/send to/i)).toHaveValue("admin@example.com");
		expect(
			screen.getByRole("button", { name: /save changes/i }),
		).toBeDisabled();
	});

	it("sends the whole form on save and keeps the stored password", async () => {
		const user = userEvent.setup();
		renderWithQueries(<FeedbackSettings />);

		const to = await screen.findByLabelText(/send to/i);
		await user.clear(to);
		await user.type(to, "admin@example.com, second@example.com");
		await user.click(screen.getByRole("button", { name: /save changes/i }));

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith("/admin/settings/feedback", {
				smtp_host: "smtp.example.com",
				smtp_port: 587,
				smtp_username: "bot",
				password: null,
				from_address: "noreply@example.com",
				from_name: "Interstorm",
				to_addresses: ["admin@example.com", "second@example.com"],
			}),
		);
		expect(
			await screen.findByText(/error report settings saved/i),
		).toBeInTheDocument();
	});

	it("clears the saved password when the checkbox is ticked", async () => {
		const user = userEvent.setup();
		renderWithQueries(<FeedbackSettings />);

		const clear = await screen.findByRole("checkbox", {
			name: /clear the saved password/i,
		});
		await user.click(clear);
		await user.click(screen.getByRole("button", { name: /save changes/i }));

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith(
				"/admin/settings/feedback",
				expect.objectContaining({ password: "" }),
			),
		);
	});

	it("sends a test letter and reports its outcome", async () => {
		const user = userEvent.setup();
		renderWithQueries(<FeedbackSettings />);

		await screen.findByLabelText(/smtp server/i);
		await user.click(screen.getByRole("button", { name: /send test letter/i }));

		await waitFor(() =>
			expect(http.post).toHaveBeenCalledWith(
				"/admin/settings/feedback/test",
				expect.objectContaining({ smtp_host: "smtp.example.com" }),
			),
		);
		expect(
			await screen.findByText(/test letter delivered in 120 ms/i),
		).toBeInTheDocument();
	});

	it("shows the mail server diagnostic when the test letter is refused", async () => {
		const user = userEvent.setup();
		http.post.mockResolvedValueOnce({
			data: {
				data: {
					ok: false,
					detail: "535 authentication failed",
					latency_ms: 40,
				},
			},
		});
		renderWithQueries(<FeedbackSettings />);

		await screen.findByLabelText(/smtp server/i);
		await user.click(screen.getByRole("button", { name: /send test letter/i }));

		expect(
			await screen.findByText(/535 authentication failed/i),
		).toBeInTheDocument();
	});

	it("blocks an invalid port before sending", async () => {
		const user = userEvent.setup();
		renderWithQueries(<FeedbackSettings />);

		const port = await screen.findByLabelText(/^port$/i);
		await user.clear(port);
		await user.type(port, "70000");

		expect(
			await screen.findByText(
				/port must be a whole number between 1 and 65535/i,
			),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: /save changes/i }),
		).toBeDisabled();
		expect(
			screen.getByRole("button", { name: /send test letter/i }),
		).toBeDisabled();
	});

	it("explains that the report button stays hidden on a fresh install", async () => {
		http.get.mockResolvedValue({ data: { data: EMPTY } });
		renderWithQueries(<FeedbackSettings />);

		expect(
			await screen.findByText(/the .report this issue. button stays hidden/i),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: /save changes/i }),
		).toBeDisabled();
		expect(
			screen.getByRole("button", { name: /send test letter/i }),
		).toBeDisabled();
	});
});
