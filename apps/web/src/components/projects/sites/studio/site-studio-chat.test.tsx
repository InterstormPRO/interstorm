// Tests for site-studio-chat.tsx
// Two regressions the archive covers. «New chat» has to beat "there is history":
// the column shows `conversationId ?? items[0]?.id`, so clearing the URL alone
// leaves the newest thread on screen and the composer never returns once the site
// has a single conversation. And the archive itself has to be reachable from the
// composer — a list of past chats that hides while you write a new request is
// exactly the moment its owner wants to compare against an earlier thread.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import {
	type AgentConversation,
	conversationQueryOptions,
	conversationsQueryOptions,
} from "@/lib/agent-api";
import { type Site, siteAIDocumentsQueryOptions } from "@/lib/site-api";

import { SiteStudioChat } from "./site-studio-chat";

// The HTTP layer is mocked rather than the api module: the query options call
// their own fetchers, which a module mock cannot intercept, and that is exactly
// the code the archive's pagination depends on.
const h = vi.hoisted(() => ({
	get: vi.fn(),
	post: vi.fn(),
	patch: vi.fn(),
	del: vi.fn(),
}));

vi.mock("@/lib/api-client", () => ({
	apiClient: {
		instance: { get: h.get, post: h.post, patch: h.patch, delete: h.del },
	},
}));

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
	nextCursor = null,
	conversationId = null,
	seedInstruction,
	canWrite = true,
}: {
	items: AgentConversation[];
	/** Non-null makes the infinite query report another page to fetch. */
	nextCursor?: string | null;
	conversationId?: string | null;
	seedInstruction?: string;
	canWrite?: boolean;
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
			pages: [{ items, page_size: 20, next_cursor: nextCursor }],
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
				canWrite={canWrite}
				conversationId={conversationId}
				seedInstruction={seedInstruction}
				onConversationChange={onConversationChange}
				onSeedConsumed={onSeedConsumed}
			/>
		</QueryClientProvider>,
	);
	return { client, onConversationChange, onSeedConsumed };
}

/** Opens the archive pane; the header button is the only entry point. */
async function openHistory(user: ReturnType<typeof userEvent.setup>) {
	await user.click(screen.getByRole("button", { name: /history/i }));
}

// The envelope every agent-api call unwraps: `{ data: { data: … } }`. Defaults
// answer the reads a mount makes (the Auto-agent's folder probe) with an empty
// list; the suites that care about a call assert on it and override here.
beforeEach(() => {
	h.get.mockReset();
	h.post.mockReset();
	h.patch.mockReset();
	h.del.mockReset();
	h.get.mockImplementation(async () => ({
		data: { data: { items: [], page_size: 100, next_cursor: null } },
	}));
	h.post.mockImplementation(async (url: string) => {
		if (url.endsWith("/resolve-auto")) {
			return { data: { data: { agent_id: "a1", confidence: 1 } } };
		}
		return {
			data: {
				data: {
					session: { id: "session-1" },
					conversation: conversation("c-started", "Make the hero darker"),
				},
			},
		};
	});
	h.patch.mockImplementation(async (_url: string, body: { title: string }) => ({
		data: { data: conversation("c-new", body.title) },
	}));
	h.del.mockResolvedValue({ data: { data: {} } });
});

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
		// The thread stays reachable: the archive is what returns to it, and it is
		// offered while the composer is open rather than only over a thread.
		expect(screen.getByRole("button", { name: /history/i })).toBeEnabled();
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

	// The archive replaces the pane rather than covering a corner of it, so the
	// row carries everything needed to recognise a chat without opening it.
	it("lists every chat with its status and last line", async () => {
		const user = userEvent.setup();
		const older = conversation("c-old", "Older");
		older.status = "running";
		older.last_message_snippet = "Заменить шапку на прозрачную";
		renderChat({ items: [conversation("c-new", "Newer"), older] });
		await openHistory(user);

		expect(screen.getByText("Newer")).toBeInTheDocument();
		expect(screen.getByText("Older")).toBeInTheDocument();
		expect(
			screen.getByText("Заменить шапку на прозрачную"),
		).toBeInTheDocument();
		expect(screen.getByText("Running")).toBeInTheDocument();
		// The pane on screen is marked, so «History» never reads as a list of
		// threads that all look equally reachable.
		expect(screen.getByText("Newer").closest("button")).toHaveAttribute(
			"data-current",
			"true",
		);
		// The thread is gone from view while the list is up.
		expect(screen.queryByTestId("conversation-view")).not.toBeInTheDocument();
	});

	it("opens a chat from the list and closes the archive", async () => {
		const user = userEvent.setup();
		const { onConversationChange } = renderChat({
			items: [conversation("c-new", "Newer"), conversation("c-old", "Older")],
		});
		await openHistory(user);

		await user.click(screen.getByRole("button", { name: /older/i }));

		// The id goes upward (the route owns `?chat=`); the pane hands its place back
		// to the thread. What the column then renders is the URL this harness keeps
		// pinned, so it is the callback and the closed list that are observable.
		expect(onConversationChange).toHaveBeenCalledWith("c-old");
		expect(screen.queryByText("Chat history")).not.toBeInTheDocument();
	});

	// The server's derived title is a guess about the first message; the row is
	// where its owner corrects it, and the correction must reach the list.
	it("renames a chat inline and refreshes the archive", async () => {
		const user = userEvent.setup();
		renderChat({
			items: [conversation("c-new", "Old name")],
		});
		await openHistory(user);

		await user.click(screen.getByRole("button", { name: "Rename" }));
		await user.clear(screen.getByLabelText("Chat name"));
		await user.type(screen.getByLabelText("Chat name"), "Replace the hero");
		await user.click(screen.getByRole("button", { name: "Save" }));

		await waitFor(() =>
			expect(h.patch).toHaveBeenCalledWith(
				`/projects/${PROJECT}/conversations/c-new`,
				{ title: "Replace the hero" },
			),
		);
		// The list is refetched rather than patched by hand: a row also carries a
		// date and a snippet the rename response cannot be trusted to repeat.
		await waitFor(() =>
			expect(h.get).toHaveBeenCalledWith(
				`/projects/${PROJECT}/conversations`,
				expect.objectContaining({
					params: expect.objectContaining({ environment_id: ENVIRONMENT }),
				}),
			),
		);
	});

	// A chat cannot be deleted from the archive while it is on screen and stay
	// there: the column has to move to the next thread (or the composer).
	it("deletes the open chat and clears the picked id", async () => {
		const user = userEvent.setup();
		const { onConversationChange } = renderChat({
			items: [conversation("c-new", "Newer"), conversation("c-old", "Older")],
			conversationId: "c-new",
		});
		await openHistory(user);

		// The row's own trash: the list has two chats, and only the first one is on
		// screen.
		const currentRow = screen.getByText("Newer").closest("li");
		if (!currentRow) throw new Error("the chat row did not render");
		await user.click(
			within(currentRow).getByRole("button", { name: "Delete" }),
		);
		await user.click(screen.getByRole("button", { name: "Delete chat" }));

		await waitFor(() =>
			expect(h.del).toHaveBeenCalledWith(
				`/projects/${PROJECT}/conversations/c-new`,
			),
		);
		await waitFor(() =>
			expect(onConversationChange).toHaveBeenCalledWith(null),
		);
	});

	// The list endpoint pages by 20; without the affordance an older site's
	// archive simply stops at the first screenful.
	it("loads the next page of the archive", async () => {
		const user = userEvent.setup();
		h.get.mockImplementation(
			async (_url: string, config?: { params?: { cursor?: string } }) => {
				if (config?.params?.cursor) {
					return {
						data: {
							data: {
								items: [conversation("c-older", "Even older")],
								page_size: 20,
								next_cursor: null,
							},
						},
					};
				}
				return {
					data: { data: { items: [], page_size: 20, next_cursor: null } },
				};
			},
		);
		renderChat({
			items: [conversation("c-new", "Newer")],
			nextCursor: "cursor-2",
		});
		await openHistory(user);

		expect(screen.queryByText("Even older")).not.toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: /show more/i }));

		expect(await screen.findByText("Even older")).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /show more/i })).toBeNull();
	});

	it("hides the archive actions from a reader", async () => {
		const user = userEvent.setup();
		renderChat({ items: [conversation("c-new", "Newer")], canWrite: false });
		await openHistory(user);

		expect(screen.getByText("Newer")).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Rename" })).toBeNull();
		expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
	});

	// The title the archive row shows: the studio names the chat after what its
	// owner typed, because the message it sends opens with the kit's boilerplate
	// and the server would otherwise derive that sentence as the name.
	it("names a new chat after the instruction", async () => {
		const user = userEvent.setup();
		renderChat({ items: [] });

		await user.type(
			screen.getByLabelText("What to change"),
			"Make the hero darker",
		);
		await user.click(screen.getByRole("button", { name: /send to agent/i }));

		await waitFor(() =>
			expect(h.post).toHaveBeenCalledWith(
				`/projects/${PROJECT}/agents/a1/chat-sessions`,
				expect.objectContaining({
					// The wrapper the message gets is not a name the archive should
					// show, so the row is titled from what the owner typed.
					title: "Make the hero darker",
					environment_id: ENVIRONMENT,
				}),
			),
		);
	});
});
