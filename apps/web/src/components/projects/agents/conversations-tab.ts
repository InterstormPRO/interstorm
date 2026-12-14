import { createContext, useContext } from "react";

/**
 * Which of the two lists the Conversations page (see conversations-layout.tsx)
 * is showing: "dialogs" — the chat with agents (source_channel = "chat", see
 * lib/agent-api.ts's listChatDialogs) — or "runs", the pre-existing history of
 * everything agents were triggered by (tasks, comments, automation).
 *
 * It lives in React context rather than on the layout's URL because the tab is
 * layout state while the component that has to honor it — the blank composer
 * rendered by the index route into the layout's Outlet
 * (new-conversation-thread.tsx) — is a grandchild, and routing both through
 * the router's search params would have meant redeclaring the same param on
 * every conversation route.
 */
export type ConversationsTab = "dialogs" | "runs";

/** Defaults to "dialogs": the page's own nav item is labelled "Диалоги",
 *  so that is what it opens on. */
export const ConversationsTabContext =
	createContext<ConversationsTab>("dialogs");

export function useConversationsTab(): ConversationsTab {
	return useContext(ConversationsTabContext);
}
