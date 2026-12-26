import { createFileRoute, Link, redirect } from "@tanstack/react-router";
import {
	Blocks,
	BookOpen,
	Bot,
	BrainCircuit,
	Bug,
	Coins,
	Database,
	Files,
	Images,
	KeyRound,
	Lock,
	Mail,
	Palette,
	Video,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { AttachmentLimitsSettings } from "@/components/admin/settings/AttachmentLimitsSettings";
import { AutomationBlocksSettings } from "@/components/admin/settings/AutomationBlocksSettings";
import { BrandingSettings } from "@/components/admin/settings/BrandingSettings";
import { ConnectionsSettings } from "@/components/admin/settings/ConnectionsSettings";
import { CostDisplaySettings } from "@/components/admin/settings/CostDisplaySettings";
import { DocautoProvidersSettings } from "@/components/admin/settings/DocautoProvidersSettings";
import { EmbeddingSettings } from "@/components/admin/settings/EmbeddingSettings";
import { FeedbackSettings } from "@/components/admin/settings/FeedbackSettings";
import { ImageProviderSettings } from "@/components/admin/settings/ImageProviderSettings";
import { KnowledgeSettings } from "@/components/admin/settings/KnowledgeSettings";
import { LLMCatalogSettings } from "@/components/admin/settings/LLMCatalogSettings";
import { LoginSecuritySettings } from "@/components/admin/settings/LoginSecuritySettings";
import { MailOAuthSettings } from "@/components/admin/settings/MailOAuthSettings";
import { MeetingProvidersSettings } from "@/components/admin/settings/MeetingProvidersSettings";
import { SsoSettings } from "@/components/admin/settings/SsoSettings";
import { WebSearchSettings } from "@/components/admin/settings/WebSearchSettings";
import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { hasPermission } from "@/lib/permissions";
import { brandingQueryOptions } from "@/lib/settings-api";
import { cn } from "@/lib/utils";

type Section =
	| "branding"
	| "embedding"
	| "knowledge"
	| "connections"
	| "mail"
	| "meetings"
	| "image"
	| "llm"
	| "docauto"
	| "blocks"
	| "cost"
	| "feedback"
	| "sso"
	| "security";

const SECTIONS: Section[] = [
	"branding",
	"embedding",
	"knowledge",
	"connections",
	"mail",
	"meetings",
	"image",
	"llm",
	"docauto",
	"blocks",
	"cost",
	"feedback",
	"sso",
	"security",
];

export const Route = createFileRoute("/_authenticated/admin/settings/")({
	validateSearch: (search: Record<string, unknown>): { section?: Section } => ({
		section: SECTIONS.find((s) => s === search.section),
	}),
	beforeLoad: async ({ context: { queryClient } }) => {
		const permissions = await queryClient
			.fetchQuery(myPermissionsQueryOptions)
			.catch(() => [] as string[]);

		const can = {
			branding: hasPermission(permissions, "settings:write"),
			// The embedding provider row is gated by the same root-equivalent
			// permission as branding on the server (settings:write).
			embedding: hasPermission(permissions, "settings:write"),
			// Knowledge bases are workspace-wide, so managing them is the same
			// admin tier; every signed-in member can read the list (the agent
			// settings' knowledge tab draws its binding checkboxes from it).
			knowledge: hasPermission(permissions, "settings:write"),
			// Data connections are workspace-wide like the bases: the same admin
			// tier manages them, **and** every signed-in member reads the list —
			// the agent settings' databases block draws its checkboxes from it.
			connections: hasPermission(permissions, "settings:write"),
			// A mail consent application is the same kind of workspace-wide
			// configuration: it decides where a member's browser is sent and which
			// endpoint the server calls, so it sits on settings:write as well.
			mail: hasPermission(permissions, "settings:write"),
			// The transcription and protocol providers are administrator-supplied
			// URLs, so they sit on the same root-equivalent tier as the embedding
			// provider: the API gates them with settings:write too.
			meetings: hasPermission(permissions, "settings:write"),
			// The image provider is the same kind of administrator-supplied
			// URL, set up once for every agent's generate_image tool.
			image: hasPermission(permissions, "settings:write"),
			llm: hasPermission(permissions, "settings.llm:write"),
			// The document block's extraction provider is a model endpoint that
			// spends the company's money, so it borrows the LLM catalog's tier.
			docauto: hasPermission(permissions, "settings.llm:write"),
			// Which built-in blocks the automation builder offers. Retiring a
			// block is a workspace-wide decision, so it sits on its own
			// superadmin action rather than the general settings tier.
			blocks: hasPermission(permissions, "settings.blocks:write"),
			// The cost modifiers are the company's own numbers, so they sit on
			// their own superadmin action rather than the general settings tier —
			// ADMIN changes branding without ever reading the purchase rate.
			cost: hasPermission(permissions, "settings.cost:write"),
			// Error reports are mailed through the workspace's own SMTP server,
			// whose credentials are a superadmin secret like the cost numbers —
			// hence a dedicated action rather than the general settings tier.
			feedback: hasPermission(permissions, "settings.feedback:write"),
			sso: hasPermission(permissions, "settings.sso:write"),
			security: hasPermission(permissions, "settings.security:write"),
		};
		if (
			!can.branding &&
			!can.meetings &&
			!can.image &&
			!can.llm &&
			!can.docauto &&
			!can.blocks &&
			!can.cost &&
			!can.feedback &&
			!can.sso &&
			!can.security
		) {
			throw redirect({ to: "/home" });
		}
		return { can };
	},
	loader: async ({ context: { queryClient } }) => {
		await queryClient.ensureQueryData(brandingQueryOptions);
	},
	component: SettingsPage,
});

const ICONS = {
	branding: Palette,
	embedding: BrainCircuit,
	knowledge: BookOpen,
	connections: Database,
	mail: Mail,
	meetings: Video,
	image: Images,
	llm: Bot,
	docauto: Files,
	blocks: Blocks,
	cost: Coins,
	feedback: Bug,
	sso: KeyRound,
	security: Lock,
} as const;

function SettingsPage() {
	const { t } = useTranslation("admin");
	const { can } = Route.useRouteContext();
	const { section } = Route.useSearch();

	// Only the sections this admin may change, grouped by what they are for.
	const visible = SECTIONS.filter((s) => can[s]);
	const active: Section = section && can[section] ? section : visible[0];

	const groups: { label: string; items: Section[] }[] = [
		{
			label: t("settings.nav.workspace"),
			items: visible.filter(
				(s) =>
					s === "branding" ||
					s === "embedding" ||
					s === "knowledge" ||
					s === "connections" ||
					s === "mail" ||
					s === "meetings" ||
					s === "image" ||
					s === "llm" ||
					s === "docauto" ||
					s === "blocks" ||
					s === "cost" ||
					s === "feedback",
			),
		},
		{
			label: t("settings.nav.signIn"),
			items: visible.filter((s) => s === "sso" || s === "security"),
		},
	].filter((g) => g.items.length > 0);

	return (
		<div className="mx-auto flex w-full max-w-5xl flex-col gap-6 p-4 md:p-6">
			<header>
				<h1 className="text-xl font-bold text-foreground">
					{t("settings.title")}
				</h1>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.description")}
				</p>
			</header>

			<div className="flex flex-col gap-6 md:flex-row md:items-start">
				<nav
					aria-label={t("settings.title")}
					className="flex gap-4 overflow-x-auto md:sticky md:top-6 md:w-52 md:shrink-0 md:flex-col md:gap-5 md:overflow-visible"
				>
					{groups.map((group) => (
						<div key={group.label} className="flex shrink-0 flex-col gap-1">
							<p className="px-3 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
								{group.label}
							</p>
							<div className="flex gap-1 md:flex-col">
								{group.items.map((s) => {
									const Icon = ICONS[s];
									return (
										<Link
											key={s}
											to="/admin/settings"
											search={{ section: s }}
											aria-current={s === active ? "page" : undefined}
											className={cn(
												"flex shrink-0 items-center gap-2 rounded-md px-3 py-2 text-sm font-medium transition-colors hover:bg-muted hover:text-foreground",
												s === active
													? "bg-muted text-foreground"
													: "text-muted-foreground",
											)}
										>
											<Icon className="size-4" />
											{t(`settings.nav.${s}`)}
										</Link>
									);
								})}
							</div>
						</div>
					))}
				</nav>

				<main className="min-w-0 flex-1">
					{active === "branding" ? <BrandingSettings /> : null}
					{active === "embedding" ? <EmbeddingSettings /> : null}
					{active === "knowledge" ? <KnowledgeSettings /> : null}
					{active === "connections" ? <ConnectionsSettings /> : null}
					{active === "mail" ? <MailOAuthSettings /> : null}
					{active === "meetings" ? <MeetingProvidersSettings /> : null}
					{active === "image" ? <ImageProviderSettings /> : null}
					{/* Which engine every agent's web tools query is a model-provider
						decision that spends the company's money, so it rides the LLM
						catalog's settings.llm:write tier and this section instead of a
						nav item of its own. */}
					{active === "llm" ? (
						<div className="flex flex-col gap-6">
							<LLMCatalogSettings />
							<WebSearchSettings />
						</div>
					) : null}
					{active === "docauto" ? <DocautoProvidersSettings /> : null}
					{active === "blocks" ? <AutomationBlocksSettings /> : null}
					{active === "cost" ? <CostDisplaySettings /> : null}
					{active === "feedback" ? <FeedbackSettings /> : null}
					{active === "sso" ? <SsoSettings /> : null}
					{/* What may be uploaded into a dialog is a security question —
						a file lands in a sandbox that runs code on it — so the policy
						shares this section's settings.security:write gate rather than
						getting a nav item of its own. */}
					{active === "security" ? (
						<div className="flex flex-col gap-6">
							<LoginSecuritySettings />
							<AttachmentLimitsSettings />
						</div>
					) : null}
				</main>
			</div>
		</div>
	);
}
