const { request } = require("@playwright/test");
const fs = require("node:fs");

(async () => {
  const context = await request.newContext({ baseURL: "http://localhost" });
  const login = await context.post("/api/v1/auth/login", {
    data: { username: "admin", password: "e2e-admin-password", rememberMe: false },
  });
  console.log("login", login.status());
  const retry = await context.post(
    "/api/v1/projects/78227a63-7630-49b2-8db2-6173abaaa3c1/meetings/a3f05f7e-1dab-4f81-8edf-3d4c65d3b4b0/transcript/retry",
  );
  console.log("retry", retry.status(), await retry.text());
  for (let attempt = 0; attempt < 30; attempt++) {
    const response = await context.get(
      "/api/v1/projects/78227a63-7630-49b2-8db2-6173abaaa3c1/meetings/a3f05f7e-1dab-4f81-8edf-3d4c65d3b4b0",
    );
    const meeting = (await response.json()).data;
    console.log(
      "state",
      meeting.recording_status,
      meeting.transcription_status,
      meeting.protocol_attachment_status,
      meeting.processing_attempts,
      meeting.last_error,
    );
    if (meeting.transcription_status === "ready") break;
    await new Promise((resolve) => setTimeout(resolve, 2000));
  }
  await context.dispose();
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
