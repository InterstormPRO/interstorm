import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { getApiErrorMessage } from "@/lib/api-error";
import {
	type AutomationNode,
	MAX_RUN_WAIT_MS,
	type RunOutcome,
	runAutomation,
	type TriggerConfig,
	type TriggerInputField,
} from "@/lib/automation-api";

/** How long the dialog watches the walk. Under the server's cap
 * (MAX_RUN_WAIT_MS) on purpose: a graph that pauses on a wait or an agent
 * conversation is answered with its run id instead of a held connection. */
const RUN_DIALOG_WAIT_MS = 3000;

/** Radix refuses an empty SelectItem value, so "send nothing for this field"
 * needs a name of its own. */
const UNSET = "__unset__";

/**
 * The builder's run dialog: an authenticated external activation, i.e. the same
 * entry the public webhook takes but without the token, driven by the trigger
 * node's declared input_fields. One row per declared field; whatever the walk
 * did inside the wait window is shown here, and anything longer leaves the run
 * id for the Run History tab.
 */
export function AutomationRunDialog({
	projectId,
	automationId,
	// The graph's api_trigger nodes — the only ones an activation can enter.
	triggers,
	nodeLabel,
	open,
	onOpenChange,
	onStarted,
}: {
	projectId: string;
	automationId: string;
	triggers: AutomationNode[];
	nodeLabel: (nodeId: string) => string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	/** Lets the page refetch its run list once a walk has been started. */
	onStarted?: () => void;
}) {
	const { t } = useTranslation("projects");
	const [nodeId, setNodeId] = useState(triggers[0]?.id ?? "");
	const [values, setValues] = useState<Record<string, string>>({});
	const [idempotencyKey, setIdempotencyKey] = useState("");
	const [waitForOutcome, setWaitForOutcome] = useState(true);
	const [pending, setPending] = useState(false);
	const [outcome, setOutcome] = useState<RunOutcome | null>(null);
	const [error, setError] = useState<string | null>(null);

	const active = triggers.find((n) => n.id === nodeId) ?? triggers[0];
	const activeId = active?.id ?? "";
	const fields: TriggerInputField[] =
		((active?.config ?? {}) as TriggerConfig).input_fields?.filter((f) =>
			f.key.trim(),
		) ?? [];

	function fieldValue(field: TriggerInputField) {
		return values[`${activeId}:${field.key}`] ?? "";
	}
	function setFieldValue(field: TriggerInputField, value: string) {
		setValues((prev) => ({ ...prev, [`${activeId}:${field.key}`]: value }));
	}

	// A field left at "" is not sent at all: the trigger's contract decides
	// whether that's an optional omission or a 400, and the server's own wording
	// is the one worth showing.
	const missing = fields.filter((f) => f.required && !fieldValue(f));

	async function handleRun() {
		const fieldsPayload: Record<string, unknown> = {};
		for (const field of fields) {
			const raw = fieldValue(field).trim();
			if (!raw || raw === UNSET) continue;
			const type = field.type ?? "string";
			if (type === "number") {
				const parsed = Number(raw);
				fieldsPayload[field.key] = Number.isFinite(parsed) ? parsed : raw;
			} else if (type === "bool") {
				fieldsPayload[field.key] = raw === "true";
			} else {
				fieldsPayload[field.key] = raw;
			}
		}
		setPending(true);
		setError(null);
		setOutcome(null);
		try {
			const result = await runAutomation(projectId, automationId, {
				// Harmless when there's only one trigger, needed when there's more.
				node_id: activeId,
				fields: fieldsPayload,
				idempotency_key: idempotencyKey.trim() || undefined,
				wait_ms: waitForOutcome ? RUN_DIALOG_WAIT_MS : 0,
			});
			setOutcome(result);
			onStarted?.();
		} catch (err) {
			setError(getApiErrorMessage(err) ?? t("automation.builder.genericError"));
		} finally {
			setPending(false);
		}
	}

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
				<DialogHeader>
					<DialogTitle>{t("automation.runDialog.title")}</DialogTitle>
					<DialogDescription>
						{t("automation.runDialog.description")}
					</DialogDescription>
				</DialogHeader>

				<div className="space-y-3">
					{triggers.length > 1 && (
						<div className="space-y-1.5">
							<Label>{t("automation.runDialog.triggerLabel")}</Label>
							<Select
								value={activeId}
								onValueChange={(v) => {
									if (!v) return;
									setNodeId(v);
									setOutcome(null);
									setError(null);
								}}
							>
								<SelectTrigger className="w-full">
									<SelectValue>{nodeLabel(activeId)}</SelectValue>
								</SelectTrigger>
								<SelectContent>
									{triggers.map((n) => (
										<SelectItem key={n.id} value={n.id}>
											{nodeLabel(n.id)}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>
					)}

					{fields.length === 0 ? (
						<p className="text-xs text-muted-foreground">
							{t("automation.runDialog.noFields")}
						</p>
					) : (
						fields.map((field) => {
							const type = field.type ?? "string";
							const options = (field.enum ?? []).filter((o) => o.trim());
							return (
								<div key={field.key} className="space-y-1.5">
									<Label className="flex items-center gap-1">
										<span className="font-mono text-xs">{field.key}</span>
										{field.required && (
											<span className="text-destructive">*</span>
										)}
									</Label>
									{(field.label || field.description) && (
										<p className="text-xs text-muted-foreground">
											{field.label || field.description}
										</p>
									)}
									{type === "bool" ? (
										<Select
											value={fieldValue(field) || UNSET}
											onValueChange={(v) =>
												setFieldValue(field, !v || v === UNSET ? "" : v)
											}
										>
											<SelectTrigger className="w-full">
												<SelectValue
													placeholder={t("automation.runDialog.notSet")}
												/>
											</SelectTrigger>
											<SelectContent>
												<SelectItem value={UNSET}>
													{t("automation.runDialog.notSet")}
												</SelectItem>
												<SelectItem value="true">
													{t("automation.runDialog.boolTrue")}
												</SelectItem>
												<SelectItem value="false">
													{t("automation.runDialog.boolFalse")}
												</SelectItem>
											</SelectContent>
										</Select>
									) : options.length > 0 ? (
										<Select
											value={fieldValue(field) || UNSET}
											onValueChange={(v) =>
												setFieldValue(field, !v || v === UNSET ? "" : v)
											}
										>
											<SelectTrigger className="w-full">
												<SelectValue
													placeholder={t("automation.runDialog.notSet")}
												/>
											</SelectTrigger>
											<SelectContent>
												<SelectItem value={UNSET}>
													{t("automation.runDialog.notSet")}
												</SelectItem>
												{options.map((option) => (
													<SelectItem key={option} value={option}>
														{option}
													</SelectItem>
												))}
											</SelectContent>
										</Select>
									) : (
										<Input
											value={fieldValue(field)}
											onChange={(e) => setFieldValue(field, e.target.value)}
											type={type === "number" ? "number" : "text"}
											placeholder={field.description ?? field.key}
											className="h-8 text-sm"
										/>
									)}
								</div>
							);
						})
					)}

					<div className="space-y-1.5">
						<Label htmlFor="automation-run-idempotency-key">
							{t("automation.runDialog.idempotencyLabel")}
						</Label>
						<Input
							id="automation-run-idempotency-key"
							value={idempotencyKey}
							onChange={(e) => setIdempotencyKey(e.target.value)}
							placeholder={
								((active?.config ?? {}) as TriggerConfig).idempotency_field ??
								t("automation.runDialog.idempotencyPlaceholder")
							}
							className="h-8 text-sm"
						/>
						<p className="text-xs text-muted-foreground">
							{t("automation.runDialog.idempotencyHint")}
						</p>
					</div>

					<div className="flex items-center justify-between gap-2">
						<div>
							<Label htmlFor="automation-run-wait">
								{t("automation.runDialog.waitForOutcome")}
							</Label>
							<p className="text-xs text-muted-foreground">
								{t("automation.runDialog.waitForOutcomeHint", {
									ms: MAX_RUN_WAIT_MS,
								})}
							</p>
						</div>
						<Switch
							id="automation-run-wait"
							checked={waitForOutcome}
							onCheckedChange={setWaitForOutcome}
						/>
					</div>

					{missing.length > 0 && (
						<p className="text-xs text-destructive">
							{t("automation.runDialog.missingFields", {
								keys: missing.map((f) => f.key).join(", "),
							})}
						</p>
					)}
					{error && <p className="text-xs text-destructive">{error}</p>}

					{outcome && (
						<div className="space-y-1 rounded-md border border-border/60 p-2">
							<p className="text-xs">
								{t("automation.runDialog.outcome", {
									status: t(`automation.runHistory.status.${outcome.status}`),
								})}
							</p>
							{outcome.duplicate && (
								<p className="text-xs text-muted-foreground">
									{t("automation.runDialog.duplicateNote")}
								</p>
							)}
							{outcome.status === "running" ? (
								<p className="text-xs break-all text-muted-foreground">
									{t("automation.runDialog.stillRunning", {
										runId: outcome.run_id,
									})}
								</p>
							) : outcome.steps && outcome.steps.length > 0 ? (
								<ul className="space-y-0.5">
									{outcome.steps.map((step) => (
										<li
											key={step.id}
											className="flex items-center gap-2 text-xs"
										>
											<span className="flex-1 truncate">
												{nodeLabel(step.node_id)}
											</span>
											<span className="text-[10px] font-mono text-muted-foreground">
												{t(`automation.runHistory.stepStatus.${step.status}`)}
											</span>
										</li>
									))}
								</ul>
							) : null}
						</div>
					)}
				</div>

				<DialogFooter>
					<Button
						type="button"
						variant="outline"
						size="sm"
						onClick={() => onOpenChange(false)}
					>
						{t("automation.runDialog.close")}
					</Button>
					<Button
						type="button"
						size="sm"
						disabled={pending || missing.length > 0 || !activeId}
						onClick={handleRun}
					>
						{t("automation.runDialog.run")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
