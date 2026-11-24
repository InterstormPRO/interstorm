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
// A null value means "this composer has no sandbox control at all" (a
// non-chat agent, a conversation attached to a static environment, or a
// read-only viewer): both the toggle and the banner then render nothing, and
// the composer looks exactly as it did before this feature existed.
export interface CodeInterpreterControl {
	enabled: boolean;
	onToggle: (enabled: boolean) => void;
	disabled?: boolean;
	pending?: boolean;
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
	const { enabled, onToggle, disabled, pending } = control;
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
			title={t("agents.thread.codeInterpreterHint")}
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
