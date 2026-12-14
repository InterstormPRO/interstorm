import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import {
	ACTION_TYPES,
	CONDITION_NODE_TYPE,
	JEV_CONDITION_NODE_TYPE,
	TRIGGER_TYPES,
} from "@/lib/automation-api";
import {
	type AutomationBlock,
	automationBlocksQueryOptions,
	updateAutomationBlock,
} from "@/lib/docauto-api";

/** The three node kinds, in the order the builder lists them. */
const BLOCK_KINDS = ["trigger", "condition", "action"] as const;
type BlockKind = (typeof BLOCK_KINDS)[number];

/** The block's own name from the builder's namespace, so the list here reads
 * exactly like the palette the superadmin is editing. */
function blockLabel(
	type: string,
	kind: BlockKind,
	t: TFunction<"projects">,
): string {
	if (kind === "action") {
		return (ACTION_TYPES as readonly string[]).includes(type)
			? t(`automation.actionTypes.${type as (typeof ACTION_TYPES)[number]}`)
			: type;
	}
	if (kind === "trigger") {
		return (TRIGGER_TYPES as readonly string[]).includes(type)
			? t(`automation.triggerTypes.${type as (typeof TRIGGER_TYPES)[number]}`)
			: type;
	}
	if (type === JEV_CONDITION_NODE_TYPE) {
		return t(`automation.conditionTypes.${JEV_CONDITION_NODE_TYPE}`);
	}
	if (type === CONDITION_NODE_TYPE) {
		return t("automation.nodeKind.condition");
	}
	return type;
}

/** One row of the registry: the block's own name, its switch and the type key
 * an administrator can search the code by. */
function BlockRow({
	block,
	kind,
	onToggle,
	disabled,
}: {
	block: AutomationBlock;
	kind: BlockKind;
	onToggle: (enabled: boolean) => void;
	disabled: boolean;
}) {
	const { t } = useTranslation("projects");
	const label = blockLabel(block.type, kind, t);
	return (
		<li className="flex items-start justify-between gap-3 px-3 py-2.5">
			<div className="min-w-0">
				<Label htmlFor={`automation-block-${block.type}`} className="text-sm">
					{label}
				</Label>
				<p className="mt-0.5 font-mono text-[11px] text-muted-foreground">
					{block.type}
				</p>
			</div>
			<Switch
				id={`automation-block-${block.type}`}
				render={<button type="button" />}
				nativeButton
				checked={block.enabled}
				disabled={disabled}
				aria-label={label}
				onCheckedChange={onToggle}
			/>
		</li>
	);
}

/** Superadmin switch that takes a built-in block out of the automation
 * builder. Every kind is switchable — triggers, conditions and actions — and
 * the list is grouped by kind the way the builder's palette is. Disabling
 * keeps existing automations running: it only stops the builder from
 * offering new nodes of that type. */
export function AutomationBlocksSettings() {
	const { t } = useTranslation("admin");
	const { t: tProjects } = useTranslation("projects");
	const { data, isPending, isError } = useQuery(automationBlocksQueryOptions);
	const queryClient = useQueryClient();

	const toggle = useMutation({
		mutationFn: ({ type, enabled }: { type: string; enabled: boolean }) =>
			updateAutomationBlock(type, enabled),
		// The PUT returns the saved row, so the list updates without a refetch.
		onSuccess: (saved) => {
			queryClient.setQueryData<AutomationBlock[]>(
				automationBlocksQueryOptions.queryKey,
				(current) =>
					current?.map((block) => (block.type === saved.type ? saved : block)),
			);
		},
	});

	const groups = BLOCK_KINDS.map((kind) => ({
		kind,
		blocks: (data ?? []).filter((block) =>
			// A row whose type is no longer built in has no kind; grouping it
			// with the actions would be misleading, so it is left to the end.
			kind === "action"
				? block.kind !== "trigger" && block.kind !== "condition"
				: block.kind === kind,
		),
	})).filter((group) => group.blocks.length > 0);

	return (
		<div className="space-y-4">
			<div>
				<h3 className="text-sm font-semibold text-foreground">
					{t("settings.blocks.title")}
				</h3>
				<p className="mt-1 text-xs text-muted-foreground">
					{t("settings.blocks.description")}
				</p>
			</div>

			{toggle.isError ? (
				<InlineNotice tone="error">
					{t("settings.blocks.saveError")}
				</InlineNotice>
			) : null}

			{isPending ? (
				<div className="flex items-center gap-2 text-sm text-muted-foreground">
					<Spinner className="size-4" />
					{t("settings.blocks.loading")}
				</div>
			) : isError || !data ? (
				<InlineNotice tone="error">
					{t("settings.blocks.loadError")}
				</InlineNotice>
			) : (
				<>
					{groups.map((group) => (
						<div key={group.kind} className="space-y-2">
							<h4 className="text-xs font-semibold uppercase tracking-widest text-muted-foreground/70">
								{tProjects(`automation.nodeKind.${group.kind}`)}
							</h4>
							<ul className="divide-y divide-border/60 rounded-lg border border-border/60">
								{group.blocks.map((block) => (
									<BlockRow
										key={`${group.kind}:${block.type}`}
										block={block}
										kind={group.kind}
										disabled={toggle.isPending}
										onToggle={(enabled) =>
											toggle.mutate({ type: block.type, enabled })
										}
									/>
								))}
							</ul>
						</div>
					))}
					<p className="text-xs text-muted-foreground">
						{t("settings.blocks.hint")}
					</p>
				</>
			)}
		</div>
	);
}
