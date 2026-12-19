package messaging

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// environmentCommandConsumerGroup is this service's own consumer group for
// StreamAgentEnvironmentCommands — a separate stream/group from
// StreamAgentTriggers' consumerGroup above: environment provisioning is a
// different concern with a different concurrency profile (a handful of
// long-running Pod-wait loops, not many short conversation turns).
const environmentCommandConsumerGroup = "agent-runner-environment-commands"

const (
	environmentCommandReadBlock = 5 * time.Second
	environmentCommandReadCount = 20
	// environmentCommandReplyTTL bounds how long an orphaned reply key
	// lingers (the caller already gave up, or crashed before popping) —
	// comfortably longer than services/api's own BRPOP timeout
	// (aiAgentProvisionHTTPTimeout, 10 minutes) so it never expires while a
	// caller might still be waiting, short enough not to leak keys under
	// sustained load.
	environmentCommandReplyTTL = 15 * time.Minute
	// environmentCommandOpTimeout bounds each dispatched command's own
	// context. Kept a couple of minutes *shorter* than services/api's paired
	// BRPOP wait (aiAgentProvisionHTTPTimeout, 10 minutes) on purpose: the
	// handler cancelling inside that margin means it RPushes a real error
	// reply the caller can surface and act on, and — what actually matters —
	// releases the semaphore slot and the environment's advisory start lock
	// it was holding. The previous larger-than-the-caller's-wait value gave
	// the opposite property: the caller gave up first, so the runner's own
	// 11-minute context could only ever expire in silence, and a handler
	// that ignored its context held those resources forever.
	environmentCommandOpTimeout = 8 * time.Minute
	// environmentCommandQueueTimeout bounds how long a command may sit
	// waiting for a semaphore slot before this consumer gives up on it and
	// answers with a busy error. No bound at all meant a wedged handler
	// silently stalled everything behind it, with the caller left waiting
	// out its full 10-minute BRPOP for an answer that was never coming.
	environmentCommandQueueTimeout = 2 * time.Minute
	// environmentCommandFinalizeTimeout bounds the RPush/Expire/XAck calls
	// that finalize a command — independent of Run's ctx (see process's
	// own doc comment), so these need their own short-lived timeout rather
	// than running unbounded.
	environmentCommandFinalizeTimeout = 5 * time.Second
	// environmentCommandReclaimRounds caps reclaimPending's read rounds, so
	// a PEL this consumer keeps failing to ack can't spin the startup path
	// forever — bounded loss beats a wedged boot.
	environmentCommandReclaimRounds = 10
)

// environmentCommandLostOnRestart is the error reply reclaimPending hands to
// every command a previous agent-runner process had read but never answered.
// The command is deliberately *not* re-dispatched — create/start/restart_ports
// have no idempotency guard (see EnvironmentCommandConsumer's own doc comment),
// so replaying one could act on state the caller has since changed. Answering
// instead of staying silent is the point: the caller's BRPOP resolves in
// milliseconds with a retriable message rather than after ten minutes of
// waiting, and the stream's PEL stops growing across restarts.
const environmentCommandLostOnRestart = "agent-runner restarted before the command finished; retry the operation"

// EnvironmentCommandHandler processes one decoded environment command
// (create/start/restart_ports — see events.EnvironmentCommand* in
// topics.go) and returns its JSON response payload.
type EnvironmentCommandHandler func(ctx context.Context, cmdType string, payload json.RawMessage) (json.RawMessage, error)

// EnvironmentCommandReply is the JSON envelope RPushed onto a command's
// own reply_key — see EnvironmentReplyKey's doc comment.
type EnvironmentCommandReply struct {
	OK      bool            `json:"ok"`
	Error   string          `json:"error,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// EnvironmentCommandConsumer reads StreamAgentEnvironmentCommands via its
// own consumer group — a distinct type from Consumer above (different
// stream, different concern), not an extension of it.
//
// Unlike Consumer, this never *re-executes* its PEL backlog (ensureGroup
// starts at "$", not "0" the way worker.EnvironmentCommandConsumer on the
// services/api side does): none of create/start/restart_ports has a
// row-status idempotency guard the way that api-side consumer's own
// ExecuteCreate/ExecuteStart do — replaying a stale command after a
// crash-restart could act on state a since-completed action already changed.
// It does, though, drain and answer that backlog on startup (reclaimPending),
// so a command orphaned by a restart resolves as a retriable error for its
// caller in milliseconds instead of burning the caller's whole BRPOP budget,
// and so the PEL stops growing across restarts.
type EnvironmentCommandConsumer struct {
	client       *redis.Client
	handler      EnvironmentCommandHandler
	log          *slog.Logger
	consumerName string
	sem          chan struct{}
	// queueTimeout is environmentCommandQueueTimeout as a field rather than a
	// constant only so the busy-path it guards can be exercised in a test at
	// a sane duration; nothing outside this package changes it.
	queueTimeout time.Duration
}

// NewEnvironmentCommandConsumer builds a consumer bounding concurrent
// command handling to maxConcurrency — sized separately from
// WorkerConcurrency (agent conversation turns) since this consumer's work
// is a small number of long-running Pod-wait loops, not many short turns.
func NewEnvironmentCommandConsumer(client *redis.Client, maxConcurrency int, handler EnvironmentCommandHandler, log *slog.Logger) *EnvironmentCommandConsumer {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "unknown"
	}
	if maxConcurrency <= 0 {
		maxConcurrency = 1
	}
	return &EnvironmentCommandConsumer{
		client:       client,
		handler:      handler,
		log:          log,
		consumerName: fmt.Sprintf("%s.%s", environmentCommandConsumerGroup, hostname),
		sem:          make(chan struct{}, maxConcurrency),
		queueTimeout: environmentCommandQueueTimeout,
	}
}

// Run blocks, reading from StreamAgentEnvironmentCommands until ctx is
// cancelled. Mirrors Consumer.Run's shape and its identical shutdown
// caveat: this returns as soon as the read loop itself exits, and does
// not wait for in-flight process goroutines — each of those already
// carries its own independent context (see process's own doc comment),
// so a command already accepted keeps running, and attempts delivery of
// its result, regardless of this function having already returned.
func (c *EnvironmentCommandConsumer) Run(ctx context.Context) {
	if err := c.ensureGroup(ctx); err != nil {
		c.log.Error("environment command consumer: failed to create consumer group", "error", err)
		return
	}
	c.reclaimPending(ctx)

	c.log.Info("environment command consumer: started", "stream", StreamAgentEnvironmentCommands, "group", environmentCommandConsumerGroup, "consumer", c.consumerName)

	for {
		select {
		case <-ctx.Done():
			c.log.Info("environment command consumer: stopping")
			return
		default:
		}

		streams, err := c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    environmentCommandConsumerGroup,
			Consumer: c.consumerName,
			Streams:  []string{StreamAgentEnvironmentCommands, ">"},
			Count:    environmentCommandReadCount,
			Block:    environmentCommandReadBlock,
		}).Result()
		if err != nil {
			if err == redis.Nil || ctx.Err() != nil {
				continue
			}
			c.log.Warn("environment command consumer: read error", "error", err)
			if strings.HasPrefix(err.Error(), "NOGROUP") {
				// Same self-heal reasoning as Consumer.Run's identical
				// branch — see that method's own doc comment.
				c.log.Warn("environment command consumer: self-healing consumer group after NOGROUP — any commands published in this gap were skipped, not replayed", "stream", StreamAgentEnvironmentCommands, "group", environmentCommandConsumerGroup)
				if reErr := c.ensureGroup(ctx); reErr != nil {
					c.log.Error("environment command consumer: failed to recreate consumer group after NOGROUP", "error", reErr)
				} else {
					// Normally a no-op — a group that was just recreated has
					// no PEL — but keeping it on every path that (re)establishes
					// the group means there is exactly one place where backlog
					// recovery happens.
					c.reclaimPending(ctx)
				}
			}
			time.Sleep(time.Second)
			continue
		}

		for _, stream := range streams {
			for _, msg := range stream.Messages {
				go c.process(ctx, msg)
			}
		}
	}
}

// ensureGroup creates environmentCommandConsumerGroup on
// StreamAgentEnvironmentCommands if it doesn't already exist, starting
// from "$" — see EnvironmentCommandConsumer's own doc comment for why
// this never replays history, mirroring Consumer.ensureGroup's identical
// "$" choice and reasoning.
func (c *EnvironmentCommandConsumer) ensureGroup(ctx context.Context) error {
	if err := c.client.XGroupCreateMkStream(ctx, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup, "$").Err(); err != nil {
		if err.Error() != "BUSYGROUP Consumer Group name already exists" {
			return err
		}
	}
	return nil
}

// reclaimPending drains this consumer's own PEL — the entries a previous
// agent-runner process on this host read off the stream and never answered,
// because it was killed mid-command or (worse) wedged inside one. Reading with
// the special ID "0" asks for already-delivered messages rather than new ones,
// so this only ever sees the leftovers; they are answered with
// environmentCommandLostOnRestart and acked, never re-dispatched (see that
// constant's own doc comment for why replay is off the table).
//
// XAUTOCLAIM would be the natural primitive and is deliberately not used: it
// claims entries owned by *other* consumers too, which matters little with one
// consumer name per host but buys nothing here, and it isn't implemented by
// every Redis-compatible server this service is deployed against. Draining
// only this consumer's own history is both simpler and exactly what a restart
// of the same process needs.
func (c *EnvironmentCommandConsumer) reclaimPending(ctx context.Context) {
	for round := 0; round < environmentCommandReclaimRounds; round++ {
		streams, err := c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    environmentCommandConsumerGroup,
			Consumer: c.consumerName,
			// The "0" pseudo-ID, not ">": read entries already delivered to
			// this consumer and still unacked, which is precisely the
			// leftover-PEL case, instead of waiting for new ones.
			Streams: []string{StreamAgentEnvironmentCommands, "0"},
			Count:   environmentCommandReadCount,
		}).Result()
		if err != nil {
			if err != redis.Nil {
				c.log.Warn("environment command consumer: pending-command read failed, leaving the rest of the backlog for the next start", "error", err)
			}
			return
		}

		recovered := 0
		for _, stream := range streams {
			for _, msg := range stream.Messages {
				recovered++
				replyKey, _ := msg.Values["reply_key"].(string)
				cmdType, _ := msg.Values["type"].(string)
				c.log.Warn("environment command consumer: recovering abandoned environment command",
					"id", msg.ID, "type", cmdType, "reply_key", replyKey)
				c.deliver(msg.ID, replyKey, cmdType, EnvironmentCommandReply{
					OK:    false,
					Error: environmentCommandLostOnRestart,
				})
			}
		}
		if recovered == 0 {
			return
		}
	}
	c.log.Warn("environment command consumer: stopped recovering pending commands after the round limit", "rounds", environmentCommandReclaimRounds)
}

// deliver answers one command and acks it: RPush + Expire on the caller's own
// reply key, then XAck. Runs on a fresh short-timeout context rather than the
// caller's, for the reason process's own doc comment gives — a shutdown racing
// a command's completion must not strand a result that was already computed.
// Every step is best-effort and logged: an expired reply key simply means the
// caller already gave up, and a failed ack only re-surfaces as an entry the
// next reclaimPending drains.
func (c *EnvironmentCommandConsumer) deliver(msgID, replyKey, cmdType string, reply EnvironmentCommandReply) {
	fctx, cancel := context.WithTimeout(context.Background(), environmentCommandFinalizeTimeout)
	defer cancel()
	if replyKey != "" {
		if replyBytes, err := json.Marshal(reply); err != nil {
			c.log.Error("environment command consumer: failed to marshal reply", "id", msgID, "type", cmdType, "error", err)
		} else if err := c.client.RPush(fctx, replyKey, replyBytes).Err(); err != nil {
			c.log.Warn("environment command consumer: failed to push reply", "id", msgID, "type", cmdType, "reply_key", replyKey, "error", err)
		} else if err := c.client.Expire(fctx, replyKey, environmentCommandReplyTTL).Err(); err != nil {
			c.log.Warn("environment command consumer: failed to set reply key ttl", "id", msgID, "reply_key", replyKey, "error", err)
		}
	}
	if err := c.client.XAck(fctx, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup, msgID).Err(); err != nil {
		c.log.Warn("environment command consumer: ack failed", "id", msgID, "error", err)
	}
}

// process decodes msg, dispatches it to c.handler under the bounded
// semaphore, and answers it through deliver. Only the semaphore-acquisition
// wait uses ctx (Run's own, tied to agent-runner's shutdown signal) —
// refusing to *start* new work once shutdown begins — and even that wait is
// capped, so a saturated pool produces a busy reply instead of an indefinite
// stall. Everything after a slot is acquired deliberately uses independent
// contexts instead:
// environmentCommandOpTimeout (not ctx) for the handler call itself, so a
// caller's own BRPOP giving up — or this process's own shutdown signal —
// can never abort an in-flight SandboxMgr mutation; and a short
// background-derived timeout for the final RPush/Expire/XAck, so a
// shutdown racing a command's completion doesn't strand a successfully
// computed result un-delivered and unacked.
//
// Always acks, regardless of outcome: like services/api's own
// worker.EnvironmentCommandConsumer's identical reasoning, the reply's own
// ok/error is the only outcome that matters to the caller — there is nothing
// left in the PEL worth retrying automatically. The one path that returns
// without acking is shutdown-before-a-slot, where the next process's
// reclaimPending is the thing that answers.
func (c *EnvironmentCommandConsumer) process(ctx context.Context, msg redis.XMessage) {
	cmdType, _ := msg.Values["type"].(string)
	replyKey, _ := msg.Values["reply_key"].(string)
	payloadRaw, _ := msg.Values["payload"].(string)

	if replyKey == "" {
		c.log.Error("environment command consumer: dropping message with no reply_key", "id", msg.ID, "type", cmdType)
		c.deliver(msg.ID, replyKey, cmdType, EnvironmentCommandReply{OK: false, Error: "malformed command: no reply_key"})
		return
	}

	c.log.Info("environment command consumer: waiting for a slot", "id", msg.ID, "type", cmdType, "reply_key", replyKey)

	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		// agent-runner is shutting down before this command ever started, so
		// nothing was mutated: leave it unacked and let the next process's
		// reclaimPending answer it, rather than claiming a result this
		// consumer never produced.
		c.log.Warn("environment command consumer: shutting down before a slot freed up", "id", msg.ID, "type", cmdType, "reply_key", replyKey)
		return
	case <-time.After(c.queueTimeout):
		// Every slot stayed busy for the whole wait. Answer rather than keep
		// the caller in the dark: the entry gets acked, so it also stops
		// occupying the PEL.
		c.log.Warn("environment command consumer: queue wait exceeded, replying busy",
			"id", msg.ID, "type", cmdType, "reply_key", replyKey, "queue_timeout", c.queueTimeout.String())
		c.deliver(msg.ID, replyKey, cmdType, EnvironmentCommandReply{
			OK:    false,
			Error: fmt.Sprintf("agent-runner is busy: command queue wait exceeded %s; retry the operation", c.queueTimeout),
		})
		return
	}
	defer func() { <-c.sem }()

	started := time.Now()
	c.log.Info("environment command consumer: handling command", "id", msg.ID, "type", cmdType, "reply_key", replyKey)

	opCtx, cancel := context.WithTimeout(context.Background(), environmentCommandOpTimeout)
	defer cancel()

	respPayload, err := c.handler(opCtx, cmdType, json.RawMessage(payloadRaw))
	reply := EnvironmentCommandReply{OK: err == nil, Payload: respPayload}
	if err != nil {
		reply.Error = err.Error()
	}
	c.log.Info("environment command consumer: command finished",
		"id", msg.ID, "type", cmdType, "reply_key", replyKey,
		"duration", time.Since(started).String(), "ok", reply.OK, "error", reply.Error)
	c.deliver(msg.ID, replyKey, cmdType, reply)
}
