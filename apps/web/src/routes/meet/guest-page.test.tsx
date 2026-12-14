import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { GuestMeetingPage } from "@/components/projects/meetings/guest-meeting-page";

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
					(props as { onJoin: (name: string) => void }).onJoin("Guest")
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

	it("prefills the invited guest name for a personal link", async () => {
		mocks.invite.mockResolvedValue({ ...invite, meeting_status: "live" });
		render(<GuestMeetingPage token="protected-token" />, { wrapper });
		await screen.findByRole("button", { name: "Join as guest" });
		expect(mocks.joinForm).toHaveBeenLastCalledWith(
			expect.objectContaining({ defaultName: "Guest" }),
		);
	});

	it("lets a guest wait when the meeting has not started yet", async () => {
		mocks.invite.mockResolvedValue({
			...invite,
			live: false,
			meeting_status: "scheduled",
		});
		render(<GuestMeetingPage token="protected-token" />, { wrapper });
		expect(
			await screen.findByText("This meeting has not started yet"),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Join as guest" }),
		).toBeInTheDocument();
	});

	it("explains that the meeting already ended", async () => {
		mocks.invite.mockResolvedValue({
			...invite,
			live: false,
			meeting_status: "ended",
		});
		render(<GuestMeetingPage token="protected-token" />, { wrapper });
		expect(
			await screen.findByText("This meeting has already ended."),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Join as guest" }),
		).not.toBeInTheDocument();
	});

	it("shows the simultaneous seat count of a shared link", async () => {
		mocks.invite.mockResolvedValue({
			...invite,
			guest_name: "",
			is_shared: true,
			uses_left: 3,
			meeting_status: "live",
		});
		render(<GuestMeetingPage token="protected-token" />, { wrapper });
		expect(
			await screen.findByText("Shared invitation link"),
		).toBeInTheDocument();
		expect(
			screen.getByText(
				"Up to 3 guests can join at the same time; a seat frees up when someone leaves. Your name will be visible to the participants.",
			),
		).toBeInTheDocument();
		expect(mocks.joinForm).toHaveBeenLastCalledWith(
			expect.objectContaining({ guest: true, defaultName: "" }),
		);
	});

	it("blocks a shared link whose seats are all taken", async () => {
		mocks.invite.mockResolvedValue({
			...invite,
			guest_name: "",
			is_shared: true,
			uses_left: 0,
			meeting_status: "live",
		});
		render(<GuestMeetingPage token="protected-token" />, { wrapper });
		expect(
			await screen.findByText(
				"All the seats are taken right now. Try again later or ask the organizer to raise the limit.",
			),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Join as guest" }),
		).not.toBeInTheDocument();
	});

	it("explains that the organizer revoked the link", async () => {
		mocks.invite.mockResolvedValue({
			...invite,
			live: false,
			status: "revoked",
		});
		render(<GuestMeetingPage token="protected-token" />, { wrapper });
		expect(
			await screen.findByText("The organizer revoked this link."),
		).toBeInTheDocument();
	});
});
