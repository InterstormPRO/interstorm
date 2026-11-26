import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	createInvite: vi.fn(),
}));

vi.mock("@/hooks/use-member-search", () => ({
	useMemberSearch: () => ({
		members: [],
		query: "",
		onQueryChange: vi.fn(),
		hasMore: false,
		isLoadingMore: false,
		onLoadMore: vi.fn(),
	}),
}));
vi.mock("@/lib/notify", () => ({ notifyError: vi.fn() }));
vi.mock("@/lib/meeting-api", async (importOriginal) => {
	const actual = await importOriginal<typeof import("@/lib/meeting-api")>();
	return { ...actual, createMeetingInvite: mocks.createInvite };
});

import { MeetingInviteDialog } from "./meeting-invite-dialog";

function wrapper({ children }: { children: ReactNode }) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

async function chooseSharedLink() {
	await userEvent.click(screen.getAllByRole("combobox")[0]);
	await userEvent.click(
		within(await screen.findByRole("listbox")).getByRole("option", {
			name: "Shared link",
		}),
	);
}

beforeEach(() => {
	mocks.createInvite.mockReset();
});

describe("meeting invite dialog", () => {
	it("creates a shared link with its label and connection limit", async () => {
		mocks.createInvite.mockResolvedValue({
			id: "invite-1",
			kind: "guest_link",
			label: "For the contractor",
			max_uses: 30,
			used_count: 0,
			status: "invited",
			created_at: "2026-01-01T09:00:00Z",
			token: "shared-token",
		});
		render(
			<MeetingInviteDialog
				projectId="project-1"
				meetingId="meeting-1"
				open
				onOpenChange={vi.fn()}
			/>,
			{ wrapper },
		);

		await chooseSharedLink();
		await userEvent.type(
			screen.getByLabelText("Link name (optional)"),
			"For the contractor",
		);
		const limit = screen.getByLabelText("Simultaneous connections limit");
		expect(
			screen.getByText(
				"How many guests can be in the room at the same time. A seat frees up when a guest leaves.",
			),
		).toBeInTheDocument();
		await userEvent.clear(limit);
		await userEvent.type(limit, "30");
		await userEvent.click(
			screen.getByRole("button", { name: "Create invitation" }),
		);

		await waitFor(() => expect(mocks.createInvite).toHaveBeenCalledOnce());
		expect(mocks.createInvite).toHaveBeenCalledWith("project-1", "meeting-1", {
			kind: "guest_link",
			label: "For the contractor",
			max_uses: 30,
		});
		expect(
			await screen.findByText(
				"Share this link: up to 30 guests can join at the same time.",
			),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Create invitation" }),
		).toBeNull();
	});

	it("refuses a connection limit outside the supported range", async () => {
		render(
			<MeetingInviteDialog
				projectId="project-1"
				meetingId="meeting-1"
				open
				onOpenChange={vi.fn()}
			/>,
			{ wrapper },
		);

		await chooseSharedLink();
		const limit = screen.getByLabelText("Simultaneous connections limit");
		await userEvent.clear(limit);
		await userEvent.type(limit, "0");
		expect(
			screen.getByRole("button", { name: "Create invitation" }),
		).toBeDisabled();

		await userEvent.clear(limit);
		await userEvent.type(limit, "501");
		expect(
			screen.getByRole("button", { name: "Create invitation" }),
		).toBeDisabled();

		await userEvent.clear(limit);
		await userEvent.type(limit, "3");
		expect(
			screen.getByRole("button", { name: "Create invitation" }),
		).toBeEnabled();
	});
});
