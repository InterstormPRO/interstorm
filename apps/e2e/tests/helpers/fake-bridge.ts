import { expect } from "@playwright/test";
import { BASE_URL } from "./e2e-api";

type BridgeMessage = Record<string, unknown> & { type: string };

/** A minimal stand-in for the local interstorm-acp-bridge daemon. */
export class FakeBridge {
	private socket: WebSocket;
	private received: BridgeMessage[] = [];
	private pingTimer?: ReturnType<typeof setInterval>;

	private constructor(socket: WebSocket) {
		this.socket = socket;
		socket.addEventListener("message", (event) => {
			this.received.push(JSON.parse(String(event.data)) as BridgeMessage);
		});
	}

	static async connect(agentId: string, token: string): Promise<FakeBridge> {
		const url = `${BASE_URL.replace(/^http/, "ws")}/agent-bridge/ws`;
		const socket = new WebSocket(url);
		await new Promise<void>((resolve, reject) => {
			socket.addEventListener("open", () => resolve(), { once: true });
			socket.addEventListener(
				"error",
				() => reject(new Error(`could not open ${url}`)),
				{ once: true },
			);
		});
		const bridge = new FakeBridge(socket);
		socket.send(JSON.stringify({ type: "hello", agent_id: agentId, token }));
		await bridge.next("hello_ack");
		// The server drops a bridge whose presence key (45 s TTL) is not
		// refreshed; the real daemon pings every 20 s.
		bridge.pingTimer = setInterval(
			() => socket.send(JSON.stringify({ type: "ping" })),
			20_000,
		);
		return bridge;
	}

	/** Waits for (and consumes) the next message of the given type. */
	async next(type: string, conversationId?: string): Promise<BridgeMessage> {
		let found: BridgeMessage | undefined;
		await expect
			.poll(
				() => {
					const idx = this.received.findIndex(
						(m) =>
							m.type === type &&
							(conversationId === undefined ||
								m.conversation_id === conversationId),
					);
					if (idx >= 0) found = this.received.splice(idx, 1)[0];
					return found !== undefined;
				},
				{ message: `bridge never received ${type}`, timeout: 20_000 },
			)
			.toBe(true);
		return found as BridgeMessage;
	}

	/** Reports a turn status back to Interstorm PRO, as the real daemon would. */
	reportTurnStatus(conversationId: string, status: string): void {
		this.socket.send(
			JSON.stringify({
				type: "turn_status",
				conversation_id: conversationId,
				status,
			}),
		);
	}

	/** Streams a conversation event (user_message, agent_message_chunk, ...). */
	sendEvent(
		conversationId: string,
		projectId: string,
		eventType: string,
		eventSource: "user" | "agent" | "system",
		text: string,
	): void {
		this.sendRawEvent(conversationId, projectId, eventType, eventSource, {
			content: { type: "text", text },
		});
	}

	/**
	 * Streams an event with an arbitrary payload - what the real daemon sends
	 * for types that are not a plain text chunk (attachment, tool_call,
	 * tool_call_update, ...). The agent-runner persists and relays whatever the
	 * bridge writes here, exactly as the real acp-bridge daemon's events are.
	 */
	sendRawEvent(
		conversationId: string,
		projectId: string,
		eventType: string,
		eventSource: "user" | "agent" | "system",
		payload: Record<string, unknown>,
	): void {
		this.socket.send(
			JSON.stringify({
				type: "event",
				conversation_id: conversationId,
				project_id: projectId,
				event_type: eventType,
				event_source: eventSource,
				payload,
			}),
		);
	}

	close(): void {
		clearInterval(this.pingTimer);
		this.socket.close();
	}
}
