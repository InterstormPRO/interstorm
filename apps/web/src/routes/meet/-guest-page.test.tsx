import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	invite: vi.fn(),
	join: vi.fn(),
	joinForm: vi.fn(),
}));

vi.mock("@/components/projects/meetings/meeting-room", () => ({
	MeetingRoom: () => <div>Guest room</div>,
}));
vi.mock("@/components/projects/meetings/meeting-join-form", () => ({
	MeetingJoinForm: (props: unknown) => {
		mocks.joinForm(props);
		return (
			<button
				type="button"
				onClick={() =>
					(
						props as {
							onJoin: (name: string) => void;
						}
					).onJoin("Guest")
				}
			>
				Join as guest
			</button>
		);
	},
}));
vi.mock("@/lib/notify", () => ({ notifyError: vi.fn() }));
vi.mock("@/lib/meeting-api", () => ({
	guestMeetingInviteQueryOptions: () => ({
		queryKey: ["guest"],
		queryFn: mocks.invite,
	}),
	joinGuestMeeting: mocks.join,
}));

import { GuestMeetingPage } from "@/components/projects/meetings/guest-meeting-page";

const invite = {
	title: "Private planning",
	scheduled_at: "2026-01-01T10:00:00Z",
	duration_minutes: 60,
	organizer: "Ada",
	guest_name: "Guest",
	status: "invited",
	live: true,
	recording_active: false,
};

function wrapper({ children }: { children: ReactNode }) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

beforeEach(() => {
	mocks.invite.mockReset();
	mocks.join.mockReset();
	mocks.joinForm.mockReset();
});

describe("guest meeting page", () => {
	it("renders outside the project shell and joins a running recording", async () => {
		mocks.invite.mockResolvedValue({ ...invite, recording_active: true });
		mocks.join.mockResolvedValue({
			token: "guest-token",
			recording_active: true,
		});
		render(<GuestMeetingPage token="protected-token" />, { wrapper });
		await userEvent.click(
			await screen.findByRole("button", { name: "Join as guest" }),
		);
		expect(mocks.join).toHaveBeenCalledWith("protected-token", "Guest");
		expect(await screen.findByText("Guest room")).toBeInTheDocument();
		expect(mocks.joinForm).toHaveBeenLastCalledWith(
			expect.objectContaining({ guest: true }),
		);
		// The form is handed no recording state, because there is nothing left
		// to opt into.
		expect(mocks.joinForm).not.toHaveBeenLastCalledWith(
			expect.objectContaining({ recordingActive: true }),
		);
	});

	it("does not offer join for an expired invitation", async () => {
		mocks.invite.mockResolvedValue({
			...invite,
			expires_at: "2020-01-01T00:00:00Z",
		});
		render(<GuestMeetingPage token="protected-token" />, { wrapper });
		expect(
			await screen.findByText("This invitation has expired."),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Join as guest" }),
		).not.toBeInTheDocument();
	});
});
