import { createFileRoute } from "@tanstack/react-router";
import { GuestMeetingPage } from "@/components/projects/meetings/guest-meeting-page";

export const Route = createFileRoute("/meet/$token")({
	component: GuestMeetingRoute,
});

function GuestMeetingRoute() {
	const { token } = Route.useParams();
	return <GuestMeetingPage token={token} />;
}
