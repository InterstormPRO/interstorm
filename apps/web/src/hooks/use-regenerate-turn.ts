import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { useTranslation } from "react-i18next";
import {
	type AgentConversationEvent,
	type ConversationEventsTail,
	conversationEventsTailKey,
	conversationEventWindowKey,
	regenerateConversation,
	regenerateGlobalConversation,
} from "@/lib/agent-api";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { notifyError } from "@/lib/notify";

/** Which dialog to replay. `projectId` is null for a workspace (global) chat,
 *  whose routes have no project segment. */
export type RegenerateTurnTarget = {
	projectId: string | null;
	conversationId: string;
};

/**
 * Replay of a dialog's last turn — the "regenerate" action and the retry inside
 * the artifact-failure banner, which need the same call and the same cache
 * bookkeeping, so neither duplicates the other.
 *
 * The server never edits the transcript: it appends a `turn_restarted` marker
 * and re-dispatches the last user message, and `GET .../events` then hides the
 * answer the marker supersedes (see services/api's
 * postgres.AgentRepository.ListConversationEvents). Two caches therefore have to
 * be told: the paginated event window, which is what drops the old answer, and
 * the conversation row, whose status goes back to running/queued.
 *
 * The realtime tail buffer is emptied rather than invalidated. It is written
 * directly by the socket hooks and never fetched, so invalidating it would reset
 * it to the empty initial value through a different path than the one that fills
 * it again — and it still holds the superseded answer's chunks, which would keep
 * rendering on top of the refetched window.
 */
export function useRegenerateTurn(target: RegenerateTurnTarget | null) {
	const qc = useQueryClient();
	const { t } = useTranslation("projects");

	const mutation = useMutation({
		mutationFn: (next: RegenerateTurnTarget) =>
			next.projectId
				? regenerateConversation(next.projectId, next.conversationId)
				: regenerateGlobalConversation(next.conversationId),
		onSuccess: (_data, next) => {
			qc.invalidateQueries({
				queryKey: conversationEventWindowKey(next.conversationId),
			});
			qc.setQueryData(
				conversationEventsTailKey(next.conversationId),
				(prev: ConversationEventsTail | undefined) =>
					prev ? { ...prev, events: [] as AgentConversationEvent[] } : prev,
			);
			if (next.projectId) {
				qc.invalidateQueries({
					queryKey: ["projects", next.projectId, "conversations"],
				});
			} else {
				qc.invalidateQueries({
					queryKey: ["global-chat", "conversations"],
				});
			}
		},
		onError: (error) => {
			// "Still answering" is the user's own doing, not a defect: say so
			// instead of forwarding the server's generic message next to a
			// "report this issue" button.
			notifyError(
				error,
				getApiErrorCode(error) === ApiErrorCode.AgentConversationNotRegenerable
					? t("agents.thread.regenerateBusy")
					: t("agents.thread.regenerateFailed"),
			);
		},
	});

	const { mutate, isPending } = mutation;
	// `mutate` keeps a stable identity across renders, so the callback the
	// thread memoizes on doesn't change every time the dialog re-renders.
	const regenerate = useCallback(() => {
		if (!target) return;
		mutate(target);
	}, [mutate, target]);

	return { regenerate, isPending };
}
