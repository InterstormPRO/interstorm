import { createFileRoute } from "@tanstack/react-router";

import { DriveOAuthCallback } from "@/components/drive/DriveOAuthCallback";

export const Route = createFileRoute("/_authenticated/drive/setup/callback")({
	component: DriveOAuthCallbackPage,
});

function DriveOAuthCallbackPage() {
	return <DriveOAuthCallback search={window.location.search} />;
}
