# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: projects/meetings.spec.ts >> project meetings >> records consented audio and produces an idempotent task protocol
- Location: tests/projects/meetings.spec.ts:40:6

# Error details

```
Error: expect(received).toBe(expected) // Object.is equality

Expected: true
Received: false

Call Log:
- Timeout 120000ms exceeded while waiting on the predicate
```

# Page snapshot

```yaml
- generic [active] [ref=f1e1]:
  - generic [ref=f1e3]:
    - generic [ref=f1e6]:
      - generic [ref=f1e7]:
        - generic [ref=f1e8]:
          - link [ref=f1e9] [cursor=pointer]:
            - /url: /home
            - img "Interstorm PRO Logo" [ref=f1e10]
          - generic [ref=f1e11]: Интершторм ПРО
        - button "E E2E_MEETING_3VGAW" [ref=f1e13] [cursor=pointer]:
          - generic [ref=f1e14]: E
          - generic [ref=f1e16]: E2E_MEETING_3VGAW
      - separator [ref=f1e19]
      - generic [ref=f1e20]:
        - list [ref=f1e23]:
          - listitem [ref=f1e24]:
            - link "All Projects" [ref=f1e25] [cursor=pointer]:
              - /url: /home
        - separator [ref=f1e29]
        - generic [ref=f1e30]:
          - button "Interactions" [expanded] [ref=f1e31] [cursor=pointer]
          - list [ref=f1e36]:
            - listitem [ref=f1e37]:
              - link "Timeline" [ref=f1e38] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/interactions/timeline
            - listitem [ref=f1e41]:
              - link "Product Backlog" [ref=f1e42] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/interactions/backlog
            - listitem
        - separator [ref=f1e46]
        - generic [ref=f1e47]:
          - button "Documentation" [expanded] [ref=f1e48] [cursor=pointer]
          - generic [ref=f1e53]:
            - generic [ref=f1e54]: No documents yet
            - button "Add" [ref=f1e56]
        - separator [ref=f1e59]
        - generic [ref=f1e60]:
          - button "Project" [expanded] [ref=f1e61] [cursor=pointer]
          - list [ref=f1e66]:
            - listitem [ref=f1e67]:
              - link "Agents" [ref=f1e68] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/agents
            - listitem [ref=f1e73]:
              - link "Environments" [ref=f1e74] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/environments
            - listitem [ref=f1e79]:
              - link "Conversations" [ref=f1e80] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/conversations
            - listitem [ref=f1e84]:
              - link "Automation" [ref=f1e85] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/automation
            - listitem [ref=f1e91]:
              - link "Meetings" [ref=f1e92] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/meetings
            - listitem [ref=f1e97]:
              - link "Team" [ref=f1e98] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/team
            - listitem [ref=f1e105]:
              - link "Activity" [ref=f1e106] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/activity
            - listitem [ref=f1e110]:
              - link "Settings" [ref=f1e111] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/settings
      - separator [ref=f1e116]
      - generic [ref=f1e117]:
        - generic [ref=f1e118]:
          - generic [ref=f1e119]: Theme
          - generic [ref=f1e120]:
            - button "Light" [ref=f1e121]
            - button "Dark" [ref=f1e128]
            - button "Auto" [ref=f1e131]
        - list [ref=f1e134]:
          - listitem [ref=f1e135]:
            - button "A Admin SUPER_ADMIN" [ref=f1e136]:
              - generic [ref=f1e137]: A
              - generic [ref=f1e139]:
                - generic [ref=f1e140]: Admin
                - generic [ref=f1e141]: SUPER_ADMIN
      - separator "Resize sidebar" [ref=f1e145]
    - main [ref=f1e146]:
      - generic [ref=f1e147]:
        - button "Toggle Sidebar" [ref=f1e149]
        - button "Notifications" [ref=f1e153]
      - generic [ref=f1e157]:
        - generic [ref=f1e158]:
          - generic [ref=f1e159]:
            - link "Meetings" [ref=f1e160] [cursor=pointer]:
              - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/meetings?filter=upcoming
            - generic [ref=f1e164]:
              - generic [ref=f1e165]:
                - generic [ref=f1e166]: Ended
                - generic [ref=f1e167]: Recording ready
                - generic [ref=f1e168]: Transcription pending
              - heading "Runtime meeting 3VGAW" [level=1] [ref=f1e169]
              - generic [ref=f1e170]:
                - generic [ref=f1e175]: Nov 25, 2026, 12:34 PM
                - generic [ref=f1e176]: ·
                - generic [ref=f1e177]: 30 min
          - generic [ref=f1e178]:
            - generic [ref=f1e180]:
              - heading "About this meeting" [level=2] [ref=f1e181]
              - paragraph [ref=f1e182]: Consent, Egress, STT and protocol verification
              - link "Source task" [ref=f1e183] [cursor=pointer]:
                - /url: /projects/78227a63-7630-49b2-8db2-6173abaaa3c1/tasks/fc1e77e6-5703-4204-ba19-28d204af0c60
            - complementary [ref=f1e187]:
              - generic [ref=f1e188]:
                - heading "Audio recording" [level=2] [ref=f1e189]
                - generic [ref=f1e193]: Recording ready
                - paragraph [ref=f1e195]: Recording starts only after every current participant explicitly agrees.
                - button "Download audio" [ref=f1e197]
              - generic [ref=f1e198]:
                - generic [ref=f1e199]:
                  - heading "Participants" [level=2] [ref=f1e200]
                  - button "Invitations" [ref=f1e206]
                - list [ref=f1e207]:
                  - listitem [ref=f1e208]:
                    - generic [ref=f1e210]: Host 3VGAW
                  - listitem [ref=f1e211]:
                    - generic [ref=f1e213]: Guest 3VGAW
                    - generic [ref=f1e214]: Guest
              - generic [ref=f1e215]:
                - heading "Invitations" [level=2] [ref=f1e216]
                - list [ref=f1e217]:
                  - listitem [ref=f1e218]:
                    - generic [ref=f1e219]:
                      - paragraph [ref=f1e220]: Guest 3VGAW
                      - generic [ref=f1e221]: Accepted
                    - button "Revoke" [ref=f1e223]
        - button "Chat with AI Agent" [ref=f1e224]
  - generic:
    - region "Notifications"
```

# Test source

```ts
  85  | 		await page.getByRole("button", { name: "Enable preview" }).click();
  86  | 		await expect(page.getByLabel("Turn off preview camera")).toBeVisible();
  87  | 		await page.getByRole("switch", { name: "I agree to audio recording" }).check();
  88  | 		await page.getByRole("button", { name: "Join", exact: true }).click();
  89  | 		await expect(page.getByRole("button", { name: "Leave meeting" })).toBeVisible();
  90  | 		await expect
  91  | 			.poll(
  92  | 				() =>
  93  | 					page.locator("video").evaluateAll((videos) =>
  94  | 						videos.some(
  95  | 							(video) =>
  96  | 								video.srcObject instanceof MediaStream &&
  97  | 								video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA,
  98  | 						),
  99  | 					),
  100 | 				{ timeout: 30_000 },
  101 | 			)
  102 | 			.toBe(true);
  103 | 		await expect(page.getByRole("alert")).toHaveCount(0);
  104 | 
  105 | 		const startRecording = page.getByRole("button", { name: "Start recording" });
  106 | 		await expect(startRecording).toBeVisible({ timeout: 30_000 });
  107 | 		await startRecording.click();
  108 | 		await expect(page.getByText("Audio recording in progress")).toBeVisible({
  109 | 			timeout: 30_000,
  110 | 		});
  111 | 
  112 | 		const guestContext = await browser.newContext({
  113 | 			permissions: ["camera", "microphone"],
  114 | 		});
  115 | 		const guestPage = await guestContext.newPage();
  116 | 		await guestPage.goto(`${BASE_URL}/meet/${guestToken}`);
  117 | 		await expect(guestPage.getByText("Guest meeting", { exact: true })).toBeVisible();
  118 | 		await expect(guestPage.getByText(/does not grant access to the project/)).toBeVisible();
  119 | 		await guestPage.screenshot({
  120 | 			path: testInfo.outputPath("guest-invitation.png"),
  121 | 			fullPage: true,
  122 | 		});
  123 | 		for (const route of [
  124 | 			`/projects/${projectId}`,
  125 | 			`/projects/${projectId}/tasks`,
  126 | 			`/projects/${projectId}/meetings/${meeting.id}/transcript`,
  127 | 			`/projects/${projectId}/meetings/${meeting.id}/protocol`,
  128 | 		]) {
  129 | 			const response = await guestContext.request.get(`${API_URL}${route}`);
  130 | 			expect([401, 403]).toContain(response.status());
  131 | 		}
  132 | 		await guestPage.getByLabel("Display name").fill(`Guest ${run}`);
  133 | 		await guestPage.getByRole("switch", { name: "I agree to audio recording" }).check();
  134 | 		await guestPage.getByRole("button", { name: "Join", exact: true }).click();
  135 | 		await expect(guestPage.getByRole("button", { name: "Leave meeting" })).toBeVisible();
  136 | 		await expect
  137 | 			.poll(
  138 | 				() =>
  139 | 					guestPage.locator("video").evaluateAll((videos) =>
  140 | 						videos.some(
  141 | 							(video) =>
  142 | 								video.srcObject instanceof MediaStream &&
  143 | 								video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA,
  144 | 						),
  145 | 					),
  146 | 				{ timeout: 30_000 },
  147 | 			)
  148 | 			.toBe(true);
  149 | 		await guestPage.screenshot({
  150 | 			path: testInfo.outputPath("guest-room.png"),
  151 | 			fullPage: true,
  152 | 		});
  153 | 		await guestPage.getByRole("button", { name: "Leave meeting" }).click();
  154 | 		await guestContext.close();
  155 | 
  156 | 		await page.waitForTimeout(8_000);
  157 | 		await page.screenshot({
  158 | 			path: testInfo.outputPath("organizer-room-recording.png"),
  159 | 			fullPage: true,
  160 | 		});
  161 | 		await page.getByRole("button", { name: "Stop recording" }).click();
  162 | 		await expect(page.getByText("Audio recording in progress")).toHaveCount(0);
  163 | 		await page.getByRole("button", { name: "End meeting" }).click();
  164 | 		await expect(page).toHaveURL(
  165 | 			new RegExp(`/projects/${projectId}/meetings/${meeting.id}$`),
  166 | 		);
  167 | 
  168 | 		let finalMeeting: Meeting | undefined;
  169 | 		await expect
  170 | 			.poll(
  171 | 				async () => {
  172 | 					const response = await request.get(
  173 | 						`${API_URL}/projects/${projectId}/meetings/${meeting.id}`,
  174 | 					);
  175 | 					expect(response.ok()).toBeTruthy();
  176 | 					finalMeeting = (await response.json()).data as Meeting;
  177 | 					return (
  178 | 						finalMeeting.recording_status === "ready" &&
  179 | 						finalMeeting.transcription_status === "ready" &&
  180 | 						finalMeeting.protocol_attachment_status === "ready"
  181 | 					);
  182 | 				},
  183 | 				{ timeout: 120_000, intervals: [1_000, 2_000] },
  184 | 			)
> 185 | 			.toBe(true);
      |     ^ Error: expect(received).toBe(expected) // Object.is equality
  186 | 		expect(finalMeeting?.last_error).toBeFalsy();
  187 | 
  188 | 		const transcript = await request.get(
  189 | 			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/transcript`,
  190 | 		);
  191 | 		expect(transcript.ok()).toBeTruthy();
  192 | 		expect((await transcript.json()).data.text).toContain("Mock meeting transcript");
  193 | 		const protocol = await request.get(
  194 | 			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/protocol`,
  195 | 		);
  196 | 		expect(protocol.ok()).toBeTruthy();
  197 | 		expect((await protocol.json()).data.markdown).toContain("Mock meeting transcript");
  198 | 
  199 | 		const attachmentsResponse = await request.get(
  200 | 			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/protocol-attachments`,
  201 | 		);
  202 | 		const attachments = (await attachmentsResponse.json()).data.items as Attachment[];
  203 | 		expect(attachments.filter((item) => item.task_id === sourceTaskId)).toHaveLength(1);
  204 | 		const firstAttach = await request.post(
  205 | 			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/attach-to-task`,
  206 | 			{ data: { task_id: secondTaskId, with_audio: true } },
  207 | 		);
  208 | 		expect(firstAttach.ok(), await firstAttach.text()).toBeTruthy();
  209 | 		const secondAttach = await request.post(
  210 | 			`${API_URL}/projects/${projectId}/meetings/${meeting.id}/attach-to-task`,
  211 | 			{ data: { task_id: secondTaskId, with_audio: true } },
  212 | 		);
  213 | 		expect(secondAttach.ok(), await secondAttach.text()).toBeTruthy();
  214 | 		expect((await firstAttach.json()).data.id).toBe(
  215 | 			(await secondAttach.json()).data.id,
  216 | 		);
  217 | 		const finalAttachments = (await (
  218 | 			await request.get(
  219 | 				`${API_URL}/projects/${projectId}/meetings/${meeting.id}/protocol-attachments`,
  220 | 			)
  221 | 		).json()).data.items as Attachment[];
  222 | 		expect(finalAttachments).toHaveLength(2);
  223 | 		expect(finalAttachments.filter((item) => item.task_id === secondTaskId)).toHaveLength(1);
  224 | 
  225 | 		await page.reload();
  226 | 		await expect(page.getByText("Transcript ready", { exact: true })).toBeVisible();
  227 | 		await expect(page.getByText("Recording ready", { exact: true })).toBeVisible();
  228 | 		await page.screenshot({
  229 | 			path: testInfo.outputPath("meeting-protocol-ready.png"),
  230 | 			fullPage: true,
  231 | 		});
  232 | 
  233 | 		const state = {
  234 | 			projectId,
  235 | 			sourceTaskId,
  236 | 			secondTaskId,
  237 | 			meetingId: meeting.id,
  238 | 			guestToken,
  239 | 			finalMeeting,
  240 | 			attachments: finalAttachments,
  241 | 		};
  242 | 		fs.writeFileSync(
  243 | 			path.join(testInfo.outputPath, "runtime-state.json"),
  244 | 			JSON.stringify(state, null, 2),
  245 | 		);
  246 | 		console.log(`MEETING_RUNTIME_STATE=${JSON.stringify(state)}`);
  247 | 	});
  248 | });
  249 | 
```