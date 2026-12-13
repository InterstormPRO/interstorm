import { beforeAll } from "vitest";
import { convertersReady } from "../utils/converters.js";

// utils/converters.ts loads jsdom and BlockNote on demand, in the background:
// that load is what used to make every `interstorm` launch take seconds, so it no
// longer blocks the module graph. Tests call the converters directly, so they
// wait for it once per file, exactly like handleToolCall does in production.
beforeAll(async () => {
	await convertersReady();
}, 120_000);
