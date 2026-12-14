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
	useLocalParticipant: () => ({
		isMicrophoneEnabled: true,
		isCameraEnabled: true,
		isScreenShareEnabled: false,
	}),
	useLocalParticipantPermissions: () => ({
		canPublish: true,
		canPublishSources: [],
	}),
	usePersistentUserChoices: () => ({
		saveAudioInputEnabled: vi.fn(),
		saveVideoInputEnabled: vi.fn(),
		saveAudioInputDeviceId: vi.fn(),
		saveVideoInputDeviceId: vi.fn(),
	}),
	VideoConference: () => <div>Video conference</div>,
	// The control bar is exercised through the labels it exposes; the real
	// toggles need a live room, which only a browser test can provide.
	TrackToggle: ({ title }: { title?: string }) => (
		<button type="button" aria-label={title} />
	),
	MediaDeviceMenu: () => null,
	StartMediaButton: () => null,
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
	// jsdom has no mediaDevices at all, and the control bar only offers screen
	// sharing where getDisplayMedia exists.
	Object.defineProperty(navigator, "mediaDevices", {
		value: { getDisplayMedia: () => Promise.resolve({}) },
		configurable: true,
	});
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

	it("offers microphone, camera and screen sharing controls", () => {
		render(
			<MeetingRoom
				joinResult={joinResult}
				recording={false}
				onLeave={vi.fn()}
			/>,
		);
		expect(
			screen.getByRole("button", { name: "Mute microphone" }),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Turn off camera" }),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Share screen" }),
		).toBeInTheDocument();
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
