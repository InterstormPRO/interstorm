import { createContext, useContext } from "react";
import type { StagedSend } from "@/lib/chat-attachments-store";

export type ChatContextValue = {
	/** The agent is mid-turn. */
	isRunning: boolean;
	/** Id of the newest message, so a leaf can tell it is still live without
	 *  walking the whole message list. */
	lastMessageId: string | undefined;
	/** Sends `text` as the user's next message. `staged` carries the files the
	 *  composer uploaded for this turn, and the draft dialog it had to create
	 *  to hold them (absent when nothing went along). */
	send: (text: string, staged?: StagedSend) => Promise<void> | void;
};

const ChatContext = createContext<ChatContextValue | null>(null);

export const ChatProvider = ChatContext.Provider;

export function useChat(): ChatContextValue {
	const value = useContext(ChatContext);
	if (!value) throw new Error("useChat must be used inside <Thread>");
	return value;
}
