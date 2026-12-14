import { createFileRoute } from "@tanstack/react-router";

import { DriveAccountsSection } from "@/components/profile/DriveAccountsSection";

export const Route = createFileRoute("/_authenticated/account/drive")({
	component: DriveAccountsPage,
});

function DriveAccountsPage() {
	return <DriveAccountsSection />;
}
