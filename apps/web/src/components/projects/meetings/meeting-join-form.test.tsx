import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { MeetingJoinForm } from "./meeting-join-form";

describe("MeetingJoinForm", () => {
	it("requires explicit consent before joining an active recording", async () => {
		const onJoin = vi.fn();
		render(
			<MeetingJoinForm guest recordingActive pending={false} onJoin={onJoin} />,
		);
		await userEvent.type(
			screen.getByLabelText("Display name"),
			"External guest",
		);
		const submit = screen.getByRole("button", { name: "Join" });
		expect(submit).toBeDisabled();
		expect(
			screen.getByText(
				"Your consent is required to join while recording is active.",
			),
		).toBeInTheDocument();

		await userEvent.click(screen.getByRole("switch"));
		expect(submit).toBeEnabled();
		await userEvent.click(submit);
		expect(onJoin).toHaveBeenCalledWith("External guest", true);
	});

	it("allows a named participant to join before recording starts", async () => {
		const onJoin = vi.fn();
		render(
			<MeetingJoinForm
				recordingActive={false}
				pending={false}
				onJoin={onJoin}
			/>,
		);
		await userEvent.type(screen.getByLabelText("Display name"), "Ada");
		await userEvent.click(screen.getByRole("button", { name: "Join" }));
		expect(onJoin).toHaveBeenCalledWith("Ada", false);
	});

	it("prefills the invited guest name and keeps it editable", async () => {
		const onJoin = vi.fn();
		render(
			<MeetingJoinForm
				guest
				defaultName="Ada Lovelace"
				recordingActive={false}
				pending={false}
				onJoin={onJoin}
			/>,
		);
		const name = screen.getByLabelText("Display name");
		expect(name).toHaveValue("Ada Lovelace");
		await userEvent.clear(name);
		await userEvent.type(name, "Grace");
		await userEvent.click(screen.getByRole("button", { name: "Join" }));
		expect(onJoin).toHaveBeenCalledWith("Grace", false);
	});

	it("shows device errors without preventing a retry", async () => {
		const getUserMedia = vi
			.fn()
			.mockRejectedValue(new Error("Camera permission denied"));
		Object.defineProperty(navigator, "mediaDevices", {
			configurable: true,
			value: { getUserMedia },
		});
		render(
			<MeetingJoinForm
				recordingActive={false}
				pending={false}
				onJoin={vi.fn()}
			/>,
		);
		await userEvent.click(
			screen.getByRole("button", { name: "Enable preview" }),
		);
		expect(
			await screen.findByText("Camera permission denied"),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Enable preview" }),
		).toBeEnabled();
	});
});
