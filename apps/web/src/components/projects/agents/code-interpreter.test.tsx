import { describe, expect, it } from "vitest";
import {
	sandboxEscalatable,
	sandboxUnavailableHintKey,
	showsSandboxControl,
} from "./code-interpreter";

// The sandbox toggle stays visible in both places that offer it (the dialog
// composer and the automation node panel), so this key is the only thing that
// explains a disabled switch. Every agent shape that cannot escalate must map
// to its own reason.
describe("sandboxUnavailableHintKey", () => {
	it("asks for a chat agent when none is resolved yet", () => {
		expect(sandboxUnavailableHintKey(undefined)).toBe(
			"agents.thread.codeInterpreterPickAgent",
		);
	});

	it("points an ACP agent at its own machine", () => {
		expect(sandboxUnavailableHintKey({ agent_type: "acp" })).toBe(
			"agents.thread.codeInterpreterAcpAgent",
		);
	});

	it("explains a chat agent pinned to a static environment", () => {
		expect(
			sandboxUnavailableHintKey({
				agent_type: "chat",
				default_environment_id: "env1",
			}),
		).toBe("agents.thread.codeInterpreterStaticEnvironment");
	});

	it("explains that an llm agent is already sandboxed every turn", () => {
		expect(sandboxUnavailableHintKey({ agent_type: "llm" })).toBe(
			"agents.thread.codeInterpreterLlmAgent",
		);
	});

	it("treats a provider_cli agent in a static environment like a chat one", () => {
		expect(
			sandboxUnavailableHintKey({
				agent_type: "provider_cli",
				default_environment_id: "env1",
			}),
		).toBe("agents.thread.codeInterpreterStaticEnvironment");
	});
});

// What "can this be switched on" means has one answer, shared by the new-dialog
// composer and an open dialog: only a chat agent with no static default
// environment, in a dialog not itself attached to one.
describe("sandboxEscalatable", () => {
	it("allows a plain chat agent's dialog", () => {
		expect(sandboxEscalatable({ agent_type: "chat" }, undefined)).toBe(true);
	});

	it("refuses a dialog attached to a static environment", () => {
		expect(
			sandboxEscalatable({ agent_type: "chat" }, { environment_id: "env1" }),
		).toBe(false);
	});

	it("refuses a chat agent that carries its own environment", () => {
		expect(
			sandboxEscalatable(
				{ agent_type: "chat", default_environment_id: "env1" },
				undefined,
			),
		).toBe(false);
	});

	it("refuses llm, provider_cli and acp agents", () => {
		for (const agent_type of ["llm", "provider_cli", "acp"]) {
			expect(sandboxEscalatable({ agent_type }, undefined)).toBe(false);
		}
	});
});

// The pill itself never vanishes from a dialog — an undiscoverable control was
// the original bug — so visibility is broader than what can be switched on.
describe("showsSandboxControl", () => {
	it("shows it on a dialog the sandbox cannot be turned on in", () => {
		expect(
			showsSandboxControl({
				canControl: true,
				isDialog: true,
				escalatable: false,
			}),
		).toBe(true);
	});

	it("leaves a runs conversation's composer untouched", () => {
		expect(
			showsSandboxControl({
				canControl: true,
				isDialog: false,
				escalatable: false,
			}),
		).toBe(false);
	});

	it("still offers it in a runs conversation that escalates", () => {
		expect(
			showsSandboxControl({
				canControl: true,
				isDialog: false,
				escalatable: true,
			}),
		).toBe(true);
	});

	it("gives a read-only reader no control", () => {
		expect(
			showsSandboxControl({
				canControl: false,
				isDialog: true,
				escalatable: true,
			}),
		).toBe(false);
	});
});
