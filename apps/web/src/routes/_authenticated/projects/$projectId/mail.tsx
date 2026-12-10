import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Outlet } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { projectQueryOptions } from "@/lib/project-api";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/mail",
)({
	// Nothing is prefetched in the loader: the mailbox list and the thread pages are
	// fetched by the screens that need them, each gated on the permission it
	// actually reads with. A loader that fetched unconditionally would either crash
	// the whole section for a role without mail:read or re-fire a request that is
	// known to 403 on every visit — the screens show NoPermissionState instead.
	component: MailLayout,
});

function MailLayout() {
	const { t } = useTranslation("projects");
	const { projectId } = Route.useParams();
	const { data: project } = useQuery(projectQueryOptions(projectId));

	return (
		<div className="flex flex-col">
			<div className="relative overflow-hidden border-b border-border/50">
				<div
					className="pointer-events-none absolute inset-0 opacity-50"
					style={{
						backgroundImage:
							"radial-gradient(circle, color-mix(in oklch, var(--color-primary) 12%, transparent) 1px, transparent 1px)",
						backgroundSize: "20px 20px",
						maskImage:
							"radial-gradient(ellipse 70% 100% at 0% 0%, black 20%, transparent 70%)",
					}}
				/>
				<div className="relative px-6 py-8">
					<h1 className="font-[Syne] text-2xl font-bold tracking-tight">
						{t("mail.page.title")}
					</h1>
					<p className="mt-1 text-sm text-muted-foreground">
						{project?.name} · {t("mail.page.subtitle")}
					</p>
				</div>
			</div>
			<div className="p-6">
				<Outlet />
			</div>
		</div>
	);
}
