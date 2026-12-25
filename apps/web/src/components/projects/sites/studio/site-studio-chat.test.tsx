// Tests for site-studio-chat.tsx
// Key regression: «New chat» has to beat "there is history". The column shows
// `conversationId ?? items[0]?.id`, so clearing the URL alone leaves the newest
// thread on screen and the composer never returns once the site has a single
// conversation — which is every studio after its first run. The suites' fresh
// project has no history at all, so only this state catches it.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";

import {
	type AgentConversation,
	conversationQueryOptions,
	conversationsQueryOptions,
} from "@/lib/agent-api";
import { type Site, siteAIDocumentsQueryOptions } from "@/lib/site-api";

import { SiteStudioChat } from "./site-studio-chat";

// The materials header renders a router <Link>, which wants a RouterProvider.
vi.mock("@tanstack/react-router", async () => {
	const actual = await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	);
	return {
		...actual,
		// A span, not an anchor: the header's link is a route link and this test
		// only needs it to render.
		Link: ({ children }: { children?: ReactNode }) => <span>{children}</span>,
	};
});

// An open thread is a component of its own (event stream, socket, its own
// composer). What is under test here is which pane the column decides to show.
vi.mock("@/components/projects/agents/conversation-view", () => ({
	ConversationView: ({ conversationId }: { conversationId: string }) => (
		<div data-testid="conversation-view">{conversationId}</div>
	),
}));

const PROJECT = "p1";
const ENVIRONMENT = "e1";
const SITE_ID = "s1";

const SITE: Site = {
	id: SITE_ID,
	project_id: PROJECT,
	name: "Studio site",
	slug: "studio-site",
	starter: "minimal",
	repository_id: null,
	environment_id: ENVIRONMENT,
	status: "ready",
	hosting_mode: "interstorm",
	domain: null,
	public_url: null,
	locales: [],
	default_locale: "en",
	branding: {
		background: "#ffffff",
		surface: "#f4f4f5",
		text: "#18181b",
		brand: "#6366f1",
		brand_secondary: "#a5b4fc",
	},
	themes_enabled: false,
	favicon_url: null,
	auto_deploy: true,
	ingest_node_id: null,
	error_message: null,
	created_by: null,
	created_at: "2026-01-01T00:00:00.000Z",
	updated_at: "2026-01-01T00:00:00.000Z",
};

function conversation(id: string, title: string): AgentConversation {
	return {
		id,
		agent_id: "a1",
		trigger_type: "chat_message",
		status: "finished",
		iteration_count: 1,
		input_tokens: 0,
		output_tokens: 0,
		total_tokens: 0,
		title,
		environment_id: ENVIRONMENT,
		created_at: "2026-01-01T00:00:00.000Z",
		updated_at: "2026-01-01T00:00:00.000Z",
	};
}

// Every read the column makes is seeded rather than mocked — these query
// options call their own fetchers, which a module mock cannot intercept — and
// `staleTime: Infinity` means nothing reaches the network, so what the test
// watches is the component's own decision about which pane to show.
function renderChat({
	items,
	conversationId = null,
	seedInstruction,
}: {
	items: AgentConversation[];
	conversationId?: string | null;
	seedInstruction?: string;
}) {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
			mutations: { retry: false },
		},
	});
	client.setQueryData(
		conversationsQueryOptions(PROJECT, { environmentId: ENVIRONMENT }).queryKey,
		{
			pages: [{ items, page_size: 20, next_cursor: null }],
			pageParams: [undefined],
		},
	);
	for (const item of items) {
		client.setQueryData(
			conversationQueryOptions(PROJECT, item.id).queryKey,
			item,
		);
	}
	client.setQueryData(siteAIDocumentsQueryOptions(PROJECT, SITE_ID).queryKey, {
		items: [],
		page_size: 20,
		page: 1,
	});
	client.setQueryData(["agents", PROJECT, "site-studio"], { items: [] });

	const onConversationChange = vi.fn();
	const onSeedConsumed = vi.fn();
	render(
		<QueryClientProvider client={client}>
			<SiteStudioChat
				projectId={PROJECT}
				site={SITE}
				canWrite
				conversationId={conversationId}
				seedInstruction={seedInstruction}
				onConversationChange={onConversationChange}
				onSeedConsumed={onSeedConsumed}
			/>
		</QueryClientProvider>,
	);
	return { onConversationChange, onSeedConsumed };
}

describe("SiteStudioChat", () => {
	it("shows the newest conversation when the URL carries no id", () => {
		renderChat({
			items: [conversation("c-new", "Newer"), conversation("c-old", "Older")],
		});

		expect(screen.getByTestId("conversation-view")).toHaveTextContent("c-new");
		expect(screen.queryByLabelText("What to change")).not.toBeInTheDocument();
	});

	// The URL wins over the fallback — that is what makes ?chat= worth having.
	it("shows the conversation the URL names", () => {
		renderChat({
			items: [conversation("c-new", "Newer"), conversation("c-old", "Older")],
			conversationId: "c-old",
		});

		expect(screen.getByTestId("conversation-view")).toHaveTextContent("c-old");
	});

	it("starts on the composer while the site has no history", () => {
		renderChat({ items: [] });

		expect(screen.getByLabelText("What to change")).toBeInTheDocument();
		expect(screen.queryByTestId("conversation-view")).not.toBeInTheDocument();
	});

	// The defect: with history behind it, «New chat» used to only clear `?chat=`,
	// and the fallback put the newest thread straight back.
	it("opens the composer from «New chat» even when history exists", async () => {
		const user = userEvent.setup();
		const { onConversationChange } = renderChat({
			items: [conversation("c-new", "Newer")],
		});
		expect(screen.getByTestId("conversation-view")).toBeInTheDocument();

		await user.click(screen.getByRole("button", { name: /new chat/i }));

		expect(screen.getByLabelText("What to change")).toBeInTheDocument();
		expect(screen.queryByTestId("conversation-view")).not.toBeInTheDocument();
		expect(onConversationChange).toHaveBeenCalledWith(null);
		// The thread stays reachable: the history picker is what returns to it.
		expect(screen.getByRole("combobox")).toBeEnabled();
	});

	// A request handed over from another view (translate, edit page) opens the
	// composer as well and keeps its text until the owner presses the button.
	it("opens the composer carrying a seeded instruction", () => {
		const { onSeedConsumed } = renderChat({
			items: [conversation("c-new", "Newer")],
			seedInstruction: "Make the hero darker",
		});

		expect(
			screen.getByLabelText<HTMLTextAreaElement>("What to change"),
		).toHaveValue("Make the hero darker");
		expect(screen.queryByTestId("conversation-view")).not.toBeInTheDocument();
		expect(onSeedConsumed).toHaveBeenCalled();
	});
});
