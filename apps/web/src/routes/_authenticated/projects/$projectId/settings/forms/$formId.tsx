import { createFileRoute } from "@tanstack/react-router";

import { StudioShell } from "@/components/projects/docauto/studio/StudioShell";
import { useProjectPermissions } from "@/hooks/use-project-permissions";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/settings/forms/$formId",
)({
	component: StudioPage,
});

/**
 * The markup Studio of one document form.
 *
 * A page of its own rather than a dialog: marking up is a three-panel job, and
 * the form editor next to it stays the place for the name, the format and the
 * draft itself.
 */
function StudioPage() {
	const { projectId, formId } = Route.useParams();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	return (
		<StudioShell
			projectId={projectId}
			formId={formId}
			canWrite={hasProjectPermission("workflows:write")}
		/>
	);
}
