import { FlaskConical } from "lucide-react";
import { createContext, useContext } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { cn } from "@/lib/utils";

// Code Interpreter ("Песочница") composer control.
//
// The Thread's `ComposerStart` slot takes no props (see ThreadComponents in
// components/chat/thread.tsx), so the toggle reads its state from this
// context — the same pattern agent-picker.tsx uses for the agent picker.
// A null value means "this composer has no sandbox control at all" (a runs
// tab or a read-only viewer): both the toggle and the banner then render
// nothing. A dialog composer always provides a control and keeps it visible
// even when the picked agent cannot escalate — disabled, with the reason in
// its tooltip — so the affordance never disappears from the UI unexplained.
export interface CodeInterpreterControl {
	enabled: boolean;
	onToggle: (enabled: boolean) => void;
	disabled?: boolean;
	pending?: boolean;
	/** Replaces the default tooltip when the control is disabled — a dialog
	 *  whose picker holds "Auto" or no agent yet, an ACP/LLM agent, or an
	 *  agent pinned to a static environment. See
	 *  {@link sandboxUnavailableHintKey} for the wording. */
	hint?: string;
}

/** Translation keys explaining why the sandbox toggle cannot be switched on
 *  for an agent. Shared by the dialog composer and the automation node panel:
 *  both keep the toggle visible but disabled instead of hiding it. */
export type SandboxUnavailableHintKey =
	| "agents.thread.codeInterpreterPickAgent"
	| "agents.thread.codeInterpreterAcpAgent"
	| "agents.thread.codeInterpreterStaticEnvironment"
	| "agents.thread.codeInterpreterLlmAgent";

/** The key for {@link SandboxUnavailableHintKey} that explains, for this agent,
 *  why the sandbox toggle cannot be switched on. */
export function sandboxUnavailableHintKey(
	agent:
		| { agent_type?: string; default_environment_id?: string | null }
		| undefined,
): SandboxUnavailableHintKey {
	if (!agent) return "agents.thread.codeInterpreterPickAgent";
	// An ACP agent runs on the user's own machine, so Interstorm PRO has no sandbox for
	// it at all.
	if (agent.agent_type === "acp")
		return "agents.thread.codeInterpreterAcpAgent";
	// A chat agent reaches this point only with a static default environment:
	// escalationConfig skips those, so there is no sandbox to switch into.
	if (agent.agent_type === "chat") {
		return "agents.thread.codeInterpreterStaticEnvironment";
	}
	if (agent.default_environment_id) {
		return "agents.thread.codeInterpreterStaticEnvironment";
	}
	// llm / provider_cli without a static environment: every turn already runs
	// in a disposable sandbox.
	return "agents.thread.codeInterpreterLlmAgent";
}

/** Whether this conversation could be escalated into a sandbox at all: a chat
 *  agent with no static default environment, in a dialog not itself attached
 *  to one. agent-runner's escalationConfig skips every other shape, and the
 *  server answers the PATCH with AGENT_CODE_INTERPRETER_REQUIRES_CHAT_AGENT.
 *  Shared by both composers so "can this be switched on" has one answer. */
export function sandboxEscalatable(
	agent:
		| { agent_type?: string; default_environment_id?: string | null }
		| undefined,
	conversation: { environment_id?: string | null } | undefined,
): boolean {
	return (
		agent?.agent_type === "chat" &&
		!conversation?.environment_id &&
		!agent.default_environment_id
	);
}

/** Whether a composer shows the pill at all. A dialog always does — disabled,
 *  with its hint, when it cannot escalate — so the affordance never vanishes
 *  unexplained; a "runs" conversation keeps the composer it had before this
 *  feature; and a reader who may not drive the conversation gets nothing. */
export function showsSandboxControl(args: {
	canControl: boolean;
	isDialog: boolean;
	escalatable: boolean;
}): boolean {
	return args.canControl && (args.escalatable || args.isDialog);
}

export const CodeInterpreterContext =
	createContext<CodeInterpreterControl | null>(null);

/** The checkbox itself, docked in the composer's action row next to the send
 *  button. `pending` is the PATCH in flight: the mode is only honest once the
 *  server has stored it, so the control keeps its old state visible with a
 *  spinner rather than flipping optimistically. */
export function CodeInterpreterToggleInline() {
	const control = useContext(CodeInterpreterContext);
	const { t } = useTranslation("projects");
	if (!control) return null;
	const { enabled, onToggle, disabled, pending, hint } = control;
	return (
		<Button
			type="button"
			size="sm"
			variant={enabled ? "secondary" : "ghost"}
			className={cn(
				"h-7 gap-1.5 rounded-full px-2.5 text-xs",
				enabled && "text-primary",
			)}
			aria-pressed={enabled}
			title={hint ?? t("agents.thread.codeInterpreterHint")}
			disabled={disabled || pending}
			onClick={() => onToggle(!enabled)}
		>
			{pending ? (
				<Spinner aria-hidden="true" className="size-3" />
			) : (
				<FlaskConical className="size-3.5" />
			)}
			{t("agents.thread.codeInterpreterToggle")}
		</Button>
	);
}

/** The strip above the composer input shown while the mode is on (ТЗ 3.4:
 *  «Песочница: ответы исполняются и проверяются кодом»). */
export function CodeInterpreterBanner() {
	const control = useContext(CodeInterpreterContext);
	const { t } = useTranslation("projects");
	if (!control?.enabled) return null;
	return (
		<div className="flex items-center gap-2 rounded-lg border border-primary/25 bg-primary/5 px-3 py-2 text-xs text-primary">
			<FlaskConical className="size-3.5 shrink-0" />
			<span>{t("agents.thread.codeInterpreterBanner")}</span>
		</div>
	);
}
