import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { ACTION_TYPES } from "@/lib/automation-api";
import {
	type AutomationBlock,
	automationBlocksQueryOptions,
	updateAutomationBlock,
} from "@/lib/docauto-api";

/** One row of the registry: the block's own name from the builder's
 * namespace, its switch and who last changed it. */
function BlockRow({
	block,
	onToggle,
	disabled,
}: {
	block: AutomationBlock;
	onToggle: (enabled: boolean) => void;
	disabled: boolean;
}) {
	// The block's own name comes from the builder's namespace, so the list here
	// reads exactly like the palette the superadmin is editing.
	const { t: tProjects } = useTranslation("projects");
	const label = (ACTION_TYPES as readonly string[]).includes(block.type)
		? tProjects(
				`automation.actionTypes.${block.type as (typeof ACTION_TYPES)[number]}`,
			)
		: block.type;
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
 * builder. Disabling keeps existing automations running — it only stops the
 * builder from offering new nodes of that type. */
export function AutomationBlocksSettings() {
	const { t } = useTranslation("admin");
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
					<ul className="divide-y divide-border/60 rounded-lg border border-border/60">
						{data.map((block) => (
							<BlockRow
								key={block.type}
								block={block}
								disabled={toggle.isPending}
								onToggle={(enabled) =>
									toggle.mutate({ type: block.type, enabled })
								}
							/>
						))}
					</ul>
					<p className="text-xs text-muted-foreground">
						{t("settings.blocks.hint")}
					</p>
				</>
			)}
		</div>
	);
}
