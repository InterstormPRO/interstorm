import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { MeetingJoinResult } from "@/lib/meeting-api";

const mocks = vi.hoisted(() => ({
	disconnect: vi.fn(),
	onError: vi.fn(),
	room: { on: vi.fn(), off: vi.fn(), disconnect: vi.fn() },
}));

vi.mock("@livekit/components-react", () => ({
	LiveKitRoom: ({
		children,
		onError,
	}: {
		children: ReactNode;
		onError: (error: Error) => void;
	}) => (
		<div>
			<button
				type="button"
				onClick={() => onError(new Error("Connection failed"))}
			>
				Simulate connection error
			</button>
			{children}
		</div>
	),
	useConnectionState: () => "connected",
	useRoomContext: () => mocks.room,
	VideoConference: () => <div>Video conference</div>,
}));

import { MeetingRoom } from "./meeting-room";

const joinResult: MeetingJoinResult = {
	token: "room-token",
	server_url: "wss://livekit.example.test",
	room_name: "random-room-name",
	recording_active: false,
};

beforeEach(() => {
	mocks.disconnect.mockReset();
	mocks.room.disconnect.mockReset();
	mocks.room.on.mockReset();
	mocks.room.off.mockReset();
});

describe("MeetingRoom", () => {
	it("keeps the recording indicator visible and disconnects on leave", () => {
		const onLeave = vi.fn();
		render(<MeetingRoom joinResult={joinResult} recording onLeave={onLeave} />);
		expect(screen.getByText("Audio recording in progress")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Leave meeting" }));
		expect(mocks.room.disconnect).toHaveBeenCalledOnce();
		expect(onLeave).toHaveBeenCalledOnce();
	});

	it("shows and dismisses room errors", () => {
		render(
			<MeetingRoom
				joinResult={joinResult}
				recording={false}
				onLeave={vi.fn()}
			/>,
		);
		fireEvent.click(
			screen.getByRole("button", { name: "Simulate connection error" }),
		);
		expect(screen.getByRole("alert")).toHaveTextContent("Connection failed");
		fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
		expect(screen.queryByRole("alert")).not.toBeInTheDocument();
	});
});
