import { useQuery } from "@tanstack/react-query";
import { GitBranch, Plus, Zap } from "lucide-react";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuGroup,
	DropdownMenuItem,
	DropdownMenuLabel,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useEffectiveActions } from "@/hooks/use-effective-actions";
import { useJevEnabled } from "@/hooks/use-jev-enabled";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import {
	ACTION_TYPE_GROUPS,
	CONDITION_NODE_TYPE,
	JEV_CONDITION_NODE_TYPE,
	type PluginNodeType,
	pluginNodeTypesQueryOptions,
	TRIGGER_TYPE_GROUPS,
} from "@/lib/automation-api";
import {
	gitNodeShortLabel,
	isGitNodeType,
} from "@/lib/automation-plugin-config";
import { automationBlocksQueryOptions } from "@/lib/docauto-api";
import { mailboxesQueryOptions } from "@/lib/mail-api";

interface AutomationNodePaletteProps {
	projectId: string;
	canEdit: boolean;
	onAddTrigger: (type: string) => void;
	onAddCondition: (type: string) => void;
	onAddAction: (type: string) => void;
}

export function AutomationNodePalette({
	projectId,
	canEdit,
	onAddTrigger,
	onAddCondition,
	onAddAction,
}: AutomationNodePaletteProps) {
	const { t } = useTranslation("projects");
	const { data: pluginTypes } = useQuery(
		pluginNodeTypesQueryOptions(projectId),
	);
	const jevEnabled = useJevEnabled(projectId);
	// Two reads decide which of the built-in groups this person is offered.
	//
	// The block registry is the superadmin's: only they can read it, so only they
	// watch a disabled block leave the palette. Everybody else still sees it and is
	// refused when the node is saved — the server's validateNodeTypeAndConfig is the
	// authority, and a member has no way to know the switch was thrown.
	//
	// A mailbox list is a project read: a mail trigger in a project with no mailbox
	// can never fire, because the event carries a project only through the mailbox
	// that received the letter. "Not allowed to ask" is not "has none", so the group
	// is dropped only for someone who looked and found nothing.
	const { has: hasGlobalAction } = useEffectiveActions();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canReadMail = hasProjectPermission("mail:read");
	const blocks = useQuery({
		...automationBlocksQueryOptions,
		enabled: hasGlobalAction("settings.blocks:write"),
	});
	const mailboxes = useQuery({
		...mailboxesQueryOptions(projectId),
		enabled: canReadMail,
	});
	const disabledBlocks = useMemo(
		() =>
			new Set((blocks.data ?? []).filter((b) => !b.enabled).map((b) => b.type)),
		[blocks.data],
	);
	if (!canEdit) return null;
	const offered = (type: string) => !disabledBlocks.has(type);
	const hasMailboxes = !canReadMail || (mailboxes.data?.length ?? 0) > 0;
	const triggerGroups = TRIGGER_TYPE_GROUPS.map((group) => ({
		labelKey: group.labelKey,
		types: group.types.filter(
			(type) => offered(type) && (type !== "mail_new_message" || hasMailboxes),
		),
	})).filter((group) => group.types.length > 0);
	const actionGroups = ACTION_TYPE_GROUPS.map((group) => ({
		labelKey: group.labelKey,
		types: group.types.filter((type) => offered(type)),
	})).filter((group) => group.types.length > 0);

	// Core-owned Git node types arrive in the same lists as plugin ones —
	// they get their own section, not "Plugins".
	const gitTriggers = (pluginTypes?.triggers ?? []).filter(isGitNodeType);
	const gitConditions = (pluginTypes?.conditions ?? []).filter(isGitNodeType);
	const gitActions = (pluginTypes?.actions ?? []).filter(isGitNodeType);
	const pluginTriggers = (pluginTypes?.triggers ?? []).filter(
		(n) => !isGitNodeType(n),
	);
	const pluginConditions = (pluginTypes?.conditions ?? []).filter(
		(n) => !isGitNodeType(n),
	);
	const pluginActions = (pluginTypes?.actions ?? []).filter(
		(n) => !isGitNodeType(n),
	);

	return (
		<div className="flex flex-wrap items-center gap-2 py-2">
			<DropdownMenu>
				<DropdownMenuTrigger
					render={
						<Button variant="outline" size="sm" className="gap-1.5">
							<Zap className="size-3.5" />
							{t("automation.palette.addTrigger")}
						</Button>
					}
				/>
				<DropdownMenuContent align="start" className="w-56">
					{triggerGroups.map((group, i) => (
						<DropdownMenuGroup key={group.labelKey}>
							{i > 0 && <DropdownMenuSeparator />}
							<DropdownMenuLabel>
								{t(`automation.palette.triggerGroups.${group.labelKey}`)}
							</DropdownMenuLabel>
							{group.types.map((type) => (
								<DropdownMenuItem key={type} onClick={() => onAddTrigger(type)}>
									{t(`automation.triggerTypes.${type}`)}
								</DropdownMenuItem>
							))}
						</DropdownMenuGroup>
					))}
					{gitTriggers.length > 0 && (
						<PluginTypeGroup items={gitTriggers} onSelect={onAddTrigger} git />
					)}
					{pluginTriggers.length > 0 && (
						<PluginTypeGroup items={pluginTriggers} onSelect={onAddTrigger} />
					)}
				</DropdownMenuContent>
			</DropdownMenu>

			{/* The built-in N-branch switch is the only "built-in" condition node
			type — plugin-contributed conditions are their own separate
			condition node type, listed in a "Plugins" section below it,
			exactly like plugin triggers/actions. */}
			<DropdownMenu>
				<DropdownMenuTrigger
					render={
						<Button variant="outline" size="sm" className="gap-1.5">
							<GitBranch className="size-3.5" />
							{t("automation.palette.addCondition")}
						</Button>
					}
				/>
				<DropdownMenuContent align="start" className="w-56">
					<DropdownMenuGroup>
						{gitConditions.length + pluginConditions.length > 0 && (
							<DropdownMenuLabel>
								{t("automation.palette.builtIn")}
							</DropdownMenuLabel>
						)}
						<DropdownMenuItem
							onClick={() => onAddCondition(CONDITION_NODE_TYPE)}
						>
							{t("automation.nodeKind.condition")}
						</DropdownMenuItem>
						{jevEnabled && (
							<DropdownMenuItem
								onClick={() => onAddCondition(JEV_CONDITION_NODE_TYPE)}
							>
								{t("automation.conditionTypes.jev_condition")}
							</DropdownMenuItem>
						)}
					</DropdownMenuGroup>
					{gitConditions.length > 0 && (
						<PluginTypeGroup
							items={gitConditions}
							onSelect={onAddCondition}
							git
						/>
					)}
					{pluginConditions.length > 0 && (
						<PluginTypeGroup
							items={pluginConditions}
							onSelect={onAddCondition}
						/>
					)}
				</DropdownMenuContent>
			</DropdownMenu>

			<DropdownMenu>
				<DropdownMenuTrigger
					render={
						<Button variant="outline" size="sm" className="gap-1.5">
							<Plus className="size-3.5" />
							{t("automation.palette.addAction")}
						</Button>
					}
				/>
				<DropdownMenuContent align="start" className="w-56">
					<DropdownMenuGroup>
						{gitActions.length + pluginActions.length > 0 && (
							<DropdownMenuLabel>
								{t("automation.palette.builtIn")}
							</DropdownMenuLabel>
						)}
						{actionGroups.map((group, i) => (
							<div key={group.labelKey}>
								{i > 0 && <DropdownMenuSeparator />}
								<DropdownMenuLabel>
									{t(`automation.palette.actionGroups.${group.labelKey}`)}
								</DropdownMenuLabel>
								{group.types.map((type) => (
									<DropdownMenuItem
										key={type}
										onClick={() => onAddAction(type)}
									>
										{t(`automation.actionTypes.${type}`)}
									</DropdownMenuItem>
								))}
							</div>
						))}
					</DropdownMenuGroup>
					{gitActions.length > 0 && (
						<PluginTypeGroup items={gitActions} onSelect={onAddAction} git />
					)}
					{pluginActions.length > 0 && (
						<PluginTypeGroup items={pluginActions} onSelect={onAddAction} />
					)}
				</DropdownMenuContent>
			</DropdownMenu>
		</div>
	);
}

// Shared "Plugins" / "Git" section appended below the built-ins in each dropdown.
function PluginTypeGroup({
	items,
	onSelect,
	git = false,
}: {
	items: PluginNodeType[];
	onSelect: (type: string) => void;
	git?: boolean;
}) {
	const { t } = useTranslation("projects");
	return (
		<>
			<DropdownMenuSeparator />
			<DropdownMenuGroup>
				<DropdownMenuLabel>
					{git ? t("automation.palette.git") : t("automation.palette.plugins")}
				</DropdownMenuLabel>
				{items.map((item) => (
					<DropdownMenuItem key={item.type} onClick={() => onSelect(item.type)}>
						{git ? gitNodeShortLabel(item.label) : item.label}
					</DropdownMenuItem>
				))}
			</DropdownMenuGroup>
		</>
	);
}
