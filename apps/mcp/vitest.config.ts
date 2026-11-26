import { defineConfig } from "vitest/config";

export default defineConfig({
	test: {
		globals: true,
		environment: "node",
		// The Markdown editor behind the converters loads in the background
		// (utils/converters.ts); this waits for it once per test file, the way
		// the tool dispatcher does in production.
		setupFiles: ["src/__tests__/setup.ts"],
		include: ["src/**/*.test.ts"],
		coverage: {
			provider: "v8",
			reporter: ["text", "json", "html"],
			include: ["src/**/*.ts"],
			exclude: ["src/**/*.test.ts"],
		},
	},
});
