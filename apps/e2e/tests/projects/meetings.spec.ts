import fs from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";
import { createTask } from "../helpers/iam";

interface Meeting {
	id: string;
	status: string;
	recording_status: string;
	transcription_status: string;
	protocol_attachment_status: string;
	protocol_generation_status: string;
	protocol_generation_notice?: string;
	last_error?: string | null;
}

interface Attachment {
	id: string;
	task_id: string;
}

test.use({
	permissions: ["camera", "microphone"],
	launchOptions: {
		args: [
			"--use-fake-device-for-media-stream",
			"--use-fake-ui-for-media-stream",
			"--autoplay-policy=no-user-gesture-required",
		],
	},
});

test.describe("project meetings", () => {
	test("records audio the room is told about and produces an idempotent task protocol", async ({
		page,
		request,
		browser,
	}, testInfo) => {
		test.setTimeout(300_000);
		await authRequest(request);
		const run = newRunId();
		const projectId = await createProject(request, `E2E_MEETING_${run}`);
		const sourceTaskId = await createTask(
			request,
			projectId,
			`Source task ${run}`,
		);
		const secondTaskId = await createTask(
			request,
			projectId,
			`Second task ${run}`,
		);
		const created = await request.post(
			`${API_URL}/projects/${projectId}/meetings`,
			{
				data: {
					title: `Runtime meeting ${run}`,
					description: "Egress, STT and protocol verification",
					source_task_id: sourceTaskId,
					duration_minutes: 30,
				},
			},
		);
		expect(created.ok(), await created.text()).toBeTruthy();
		const meeting = (await created.json()).data as Meeting;
		const invite = await request.post(
			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/invites`,
			{ data: { kind: "guest", guest_name: `Guest ${run}` } },
		);
		expect(invite.ok(), await invite.text()).toBeTruthy();
		const guestToken = (await invite.json()).data.token as string;
		expect(guestToken).toHaveLength(43);

		await signIn(page);
		await page.goto(
			`${BASE_URL}/projects/${projectId}/meetings/${meeting.id}/room`,
		);
		await page.getByLabel("Display name").fill(`Host ${run}`);
		await page.getByRole("button", { name: "Enable preview" }).click();
		await expect(page.getByLabel("Turn off preview camera")).toBeVisible();
		// No opt-in stands between a participant and the room: the recording
		// notice lives in the room itself.
		await page.getByRole("button", { name: "Join", exact: true }).click();
		await expect(
			page.getByRole("button", { name: "Leave meeting" }),
		).toBeVisible();
		await expect
			.poll(
				() =>
					page.locator("video").evaluateAll((videos) =>
						// Playwright types evaluated elements as SVGElement |
						// HTMLElement; the locator only ever matches a <video> here.
						(videos as HTMLVideoElement[]).some(
							(video) =>
								video.srcObject instanceof MediaStream &&
								video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA,
						),
					),
				{ timeout: 30_000 },
			)
			.toBe(true);
		await expect(page.getByRole("alert")).toHaveCount(0);

		const startRecording = page.getByRole("button", {
			name: "Start recording",
		});
		await expect(startRecording).toBeVisible({ timeout: 30_000 });
		await startRecording.click();
		await expect(page.getByText("Audio recording in progress")).toBeVisible({
			timeout: 30_000,
		});

		const guestContext = await browser.newContext({
			permissions: ["camera", "microphone"],
		});
		const guestPage = await guestContext.newPage();
		await guestPage.goto(`${BASE_URL}/meet/${guestToken}`);
		await expect(
			guestPage.getByText("Guest meeting", { exact: true }),
		).toBeVisible();
		await expect(
			guestPage.getByText(/does not grant access to the project/),
		).toBeVisible();
		await guestPage.screenshot({
			path: testInfo.outputPath("guest-invitation.png"),
			fullPage: true,
		});
		for (const route of [
			`/projects/${projectId}`,
			`/projects/${projectId}/tasks`,
			`/projects/${projectId}/meetings/${meeting.id}/transcript`,
			`/projects/${projectId}/meetings/${meeting.id}/protocol`,
		]) {
			const response = await guestContext.request.get(`${API_URL}${route}`);
			expect([401, 403]).toContain(response.status());
		}
		await guestPage.getByLabel("Display name").fill(`Guest ${run}`);
		await guestPage.getByRole("button", { name: "Join", exact: true }).click();
		await expect(
			guestPage.getByRole("button", { name: "Leave meeting" }),
		).toBeVisible();
		// The guest walks into a running recording without being asked first,
		// and the badge is what tells them.
		await expect(
			guestPage.getByText("Audio recording in progress").first(),
		).toBeVisible();
		await expect
			.poll(
				() =>
					guestPage.locator("video").evaluateAll((videos) =>
						// Playwright types evaluated elements as SVGElement |
						// HTMLElement; the locator only ever matches a <video> here.
						(videos as HTMLVideoElement[]).some(
							(video) =>
								video.srcObject instanceof MediaStream &&
								video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA,
						),
					),
				{ timeout: 30_000 },
			)
			.toBe(true);
		await guestPage.screenshot({
			path: testInfo.outputPath("guest-room.png"),
			fullPage: true,
		});
		await guestPage.getByRole("button", { name: "Leave meeting" }).click();
		await guestContext.close();

		await page.waitForTimeout(8_000);
		await page.screenshot({
			path: testInfo.outputPath("organizer-room-recording.png"),
			fullPage: true,
		});
		await page.getByRole("button", { name: "Stop recording" }).click();
		await expect(page.getByText("Audio recording in progress")).toHaveCount(0);
		await page.getByRole("button", { name: "End meeting" }).click();
		await expect(page).toHaveURL(
			new RegExp(`/projects/${projectId}/meetings/${meeting.id}$`),
		);

		let finalMeeting: Meeting | undefined;
		const waitForMeeting = async (
			predicate: (meeting: Meeting) => boolean,
			label: string,
		) => {
			const deadline = Date.now() + 120_000;
			let lastState = "meeting was never read";
			while (Date.now() < deadline) {
				const response = await request.get(
					`${API_URL}/projects/${projectId}/meetings/${meeting.id}`,
				);
				if (!response.ok()) {
					lastState = `meeting read returned HTTP ${response.status()}: ${await response.text()}`;
				} else {
					const current = (await response.json()).data as Meeting;
					finalMeeting = current;
					if (predicate(current)) return;
					lastState = JSON.stringify(current);
				}
				await page.waitForTimeout(1_000);
			}
			throw new Error(`${label} did not become ready: ${lastState}`);
		};
		await waitForMeeting(
			(current) => current.recording_status === "ready",
			"recording",
		);
		await waitForMeeting(
			(current) => current.transcription_status === "ready",
			"transcription",
		);
		// Transcription never writes a protocol by itself: it waits for the button.
		await waitForMeeting(
			(current) => current.protocol_generation_status === "none",
			"an unrequested protocol",
		);

		const transcript = await request.get(
			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/transcript`,
		);
		expect(transcript.ok()).toBeTruthy();
		expect((await transcript.json()).data.text).toContain(
			"Mock meeting transcript",
		);

		// Requesting a protocol is the only way one is ever written. No template
		// is passed, so the API resolves the project default and then the base one.
		const requested = await request.post(
			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/protocol/generate`,
			{ data: {} },
		);
		expect(requested.status(), await requested.text()).toBe(202);
		await waitForMeeting(
			(current) => current.protocol_generation_status === "ready",
			"protocol generation",
		);
		await waitForMeeting(
			(current) => current.protocol_attachment_status === "ready",
			"protocol attachment",
		);
		expect(finalMeeting?.last_error).toBeFalsy();

		const protocol = await request.get(
			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/protocol`,
		);
		expect(protocol.ok()).toBeTruthy();
		const protocolView = (await protocol.json()).data as {
			markdown: string;
			template_name: string;
			generation_status: string;
			notice: string;
		};
		expect(protocolView.generation_status).toBe("ready");
		expect(protocolView.markdown.length).toBeGreaterThan(0);
		expect(protocolView.template_name).toBe("Base meeting protocol");
		// The stub answers, so the deterministic fallback is not what is shown.
		expect(protocolView.notice).toBe("");

		const attachmentsResponse = await request.get(
			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/protocol-attachments`,
		);
		const attachments = (await attachmentsResponse.json()).data
			.items as Attachment[];
		expect(
			attachments.filter((item) => item.task_id === sourceTaskId),
		).toHaveLength(1);
		const firstAttach = await request.post(
			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/attach-to-task`,
			{ data: { task_id: secondTaskId, with_audio: true } },
		);
		expect(firstAttach.ok(), await firstAttach.text()).toBeTruthy();
		const secondAttach = await request.post(
			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/attach-to-task`,
			{ data: { task_id: secondTaskId, with_audio: true } },
		);
		expect(secondAttach.ok(), await secondAttach.text()).toBeTruthy();
		expect((await firstAttach.json()).data.id).toBe(
			(await secondAttach.json()).data.id,
		);
		const finalAttachments = (
			await (
				await request.get(
					`${API_URL}/projects/${projectId}/meetings/${meeting.id}/protocol-attachments`,
				)
			).json()
		).data.items as Attachment[];
		expect(finalAttachments).toHaveLength(2);
		expect(
			finalAttachments.filter((item) => item.task_id === secondTaskId),
		).toHaveLength(1);

		await page.reload();
		await expect(
			page.getByText("Transcript ready", { exact: true }).first(),
		).toBeVisible();
		await expect(
			page.getByText("Recording ready", { exact: true }).first(),
		).toBeVisible();
		await page.screenshot({
			path: testInfo.outputPath("meeting-protocol-ready.png"),
			fullPage: true,
		});

		const state = {
			projectId,
			sourceTaskId,
			secondTaskId,
			meetingId: meeting.id,
			guestToken,
			finalMeeting,
			attachments: finalAttachments,
		};
		fs.writeFileSync(
			path.join(testInfo.outputDir, "runtime-state.json"),
			JSON.stringify(state, null, 2),
		);
		console.log(`MEETING_RUNTIME_STATE=${JSON.stringify(state)}`);
	});
});
