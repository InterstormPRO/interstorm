package messaging

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// TestEnvironmentCommandConsumer_DispatchesAndReplies confirms the basic
// round trip: a command entry on StreamAgentEnvironmentCommands reaches
// the handler with its decoded type/payload, and a successful result comes
// back as an {"ok":true,"payload":...} envelope on reply_key.
func TestEnvironmentCommandConsumer_DispatchesAndReplies(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()

	var gotType string
	var gotPayload string
	handled := make(chan struct{}, 1)
	consumer := NewEnvironmentCommandConsumer(client, 5,
		func(_ context.Context, cmdType string, payload json.RawMessage) (json.RawMessage, error) {
			gotType = cmdType
			gotPayload = string(payload)
			handled <- struct{}{}
			return json.RawMessage(`{"backend_ref":"container-123"}`), nil
		},
		testLogger(),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go consumer.Run(ctx)
	waitForGroup(t, client, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup)

	replyKey := EnvironmentReplyKey("req-1")
	if err := client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamAgentEnvironmentCommands,
		Values: map[string]any{
			"type":       EnvironmentCommandCreate,
			"request_id": "req-1",
			"reply_key":  replyKey,
			"payload":    `{"environment_id":"env-1"}`,
		},
	}).Err(); err != nil {
		t.Fatalf("XAdd: %v", err)
	}

	waitOrFail(t, handled, "environment command handler")
	if gotType != EnvironmentCommandCreate {
		t.Errorf("gotType = %q, want %q", gotType, EnvironmentCommandCreate)
	}
	if gotPayload != `{"environment_id":"env-1"}` {
		t.Errorf("gotPayload = %q", gotPayload)
	}

	// Peek (don't pop) until the reply lands *and* its TTL is set, so this
	// can be checked while the key still holds it — BRPop below would
	// otherwise empty the list and Redis/miniredis auto-deletes an emptied
	// list key, making any TTL check after that point meaningless (always
	// "gone", never a real signal either way). Polls rather than a single
	// check: RPush and Expire are two separate calls in finalize, so a
	// single unlucky read could land in the brief gap between them (key
	// exists, TTL not yet set) — that's a timing artifact, not a real
	// "TTL never got set" failure.
	deadline := time.Now().Add(2 * time.Second)
	for {
		ttl, err := client.TTL(ctx, replyKey).Result()
		if err == nil && ttl > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reply key TTL never became positive (last: %v, err: %v)", ttl, err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	result, err := client.BRPop(ctx, 2*time.Second, replyKey).Result()
	if err != nil {
		t.Fatalf("BRPop reply: %v", err)
	}
	var reply EnvironmentCommandReply
	if err := json.Unmarshal([]byte(result[1]), &reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if !reply.OK || reply.Error != "" {
		t.Errorf("reply = %+v, want OK with no error", reply)
	}
	if string(reply.Payload) != `{"backend_ref":"container-123"}` {
		t.Errorf("reply.Payload = %s", reply.Payload)
	}
}

// TestEnvironmentCommandConsumer_HandlerError confirms a failing handler
// produces an {"ok":false,"error":...} reply rather than dropping the
// command silently.
func TestEnvironmentCommandConsumer_HandlerError(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()

	consumer := NewEnvironmentCommandConsumer(client, 5,
		func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
			return nil, errBoom
		},
		testLogger(),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go consumer.Run(ctx)
	waitForGroup(t, client, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup)

	replyKey := EnvironmentReplyKey("req-2")
	if err := client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamAgentEnvironmentCommands,
		Values: map[string]any{
			"type":       EnvironmentCommandStart,
			"request_id": "req-2",
			"reply_key":  replyKey,
			"payload":    `{}`,
		},
	}).Err(); err != nil {
		t.Fatalf("XAdd: %v", err)
	}

	result, err := client.BRPop(ctx, 2*time.Second, replyKey).Result()
	if err != nil {
		t.Fatalf("BRPop reply: %v", err)
	}
	var reply EnvironmentCommandReply
	if err := json.Unmarshal([]byte(result[1]), &reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if reply.OK || reply.Error != errBoom.Error() {
		t.Errorf("reply = %+v, want OK=false error=%q", reply, errBoom.Error())
	}
}

// TestEnvironmentCommandConsumer_BoundsConcurrency confirms maxConcurrency
// actually caps how many commands run their handler at once — today's HTTP
// handler-per-request model this consumer replaces had no such bound at
// all.
func TestEnvironmentCommandConsumer_BoundsConcurrency(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()

	const maxConcurrency = 2
	const numCommands = 5

	var inFlight int32
	var maxObserved int32
	release := make(chan struct{})
	started := make(chan struct{}, numCommands)

	consumer := NewEnvironmentCommandConsumer(client, maxConcurrency,
		func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
			n := atomic.AddInt32(&inFlight, 1)
			for {
				old := atomic.LoadInt32(&maxObserved)
				if n <= old || atomic.CompareAndSwapInt32(&maxObserved, old, n) {
					break
				}
			}
			started <- struct{}{}
			<-release
			atomic.AddInt32(&inFlight, -1)
			return json.RawMessage(`{}`), nil
		},
		testLogger(),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go consumer.Run(ctx)
	waitForGroup(t, client, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup)

	for i := 0; i < numCommands; i++ {
		if err := client.XAdd(ctx, &redis.XAddArgs{
			Stream: StreamAgentEnvironmentCommands,
			Values: map[string]any{
				"type":       EnvironmentCommandCreate,
				"request_id": uuidLike(i),
				"reply_key":  EnvironmentReplyKey(uuidLike(i)),
				"payload":    `{}`,
			},
		}).Err(); err != nil {
			t.Fatalf("XAdd %d: %v", i, err)
		}
	}

	// Exactly maxConcurrency handlers should start and then block on
	// release — wait for that many to actually report in.
	for i := 0; i < maxConcurrency; i++ {
		waitOrFail(t, started, "handler start")
	}
	// Give any (incorrectly) over-admitted handler a moment it could use
	// to start too, before asserting none did.
	select {
	case <-started:
		t.Fatal("more than maxConcurrency handlers started concurrently")
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	for i := maxConcurrency; i < numCommands; i++ {
		waitOrFail(t, started, "handler start")
	}

	if got := atomic.LoadInt32(&maxObserved); got > maxConcurrency {
		t.Errorf("max concurrent handlers = %d, want <= %d", got, maxConcurrency)
	}
}

// TestEnvironmentCommandConsumer_HandlerSurvivesRunCancellation is the
// regression test for the bug this consumer's design specifically avoids:
// today's http.Client.Timeout firing tears down the TCP connection, which
// cancels agent-runner's own r.Context() too, aborting in-flight k8s
// provisioning. Here, cancelling Run's ctx (agent-runner shutting down)
// while a handler is still in flight must NOT cancel that handler's own
// context, and the handler's result must still be delivered (RPushed +
// acked) once it finishes.
func TestEnvironmentCommandConsumer_HandlerSurvivesRunCancellation(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()

	handlerStarted := make(chan struct{})
	release := make(chan struct{})
	var sawCancellation atomic.Bool

	consumer := NewEnvironmentCommandConsumer(client, 5,
		func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
			close(handlerStarted)
			<-release
			if ctx.Err() != nil {
				sawCancellation.Store(true)
			}
			return json.RawMessage(`{}`), nil
		},
		testLogger(),
	)

	runCtx, cancelRun := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		consumer.Run(runCtx)
	}()
	waitForGroup(t, client, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup)

	replyKey := EnvironmentReplyKey("req-shutdown")
	if err := client.XAdd(context.Background(), &redis.XAddArgs{
		Stream: StreamAgentEnvironmentCommands,
		Values: map[string]any{
			"type":       EnvironmentCommandCreate,
			"request_id": "req-shutdown",
			"reply_key":  replyKey,
			"payload":    `{}`,
		},
	}).Err(); err != nil {
		t.Fatalf("XAdd: %v", err)
	}

	select {
	case <-handlerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("handler never started")
	}

	// Simulate agent-runner shutting down mid-command: Run's read loop
	// stops, but the already-admitted handler goroutine above is still
	// blocked on release.
	cancelRun()
	wg.Wait()

	close(release)

	result, err := client.BRPop(context.Background(), 2*time.Second, replyKey).Result()
	if err != nil {
		t.Fatalf("BRPop reply (should still arrive after Run stopped): %v", err)
	}
	var reply EnvironmentCommandReply
	if err := json.Unmarshal([]byte(result[1]), &reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if !reply.OK {
		t.Errorf("reply = %+v, want OK", reply)
	}
	if sawCancellation.Load() {
		t.Error("handler's own context was cancelled by Run's ctx — it should be independent")
	}
}

// TestEnvironmentCommandConsumer_ReclaimsPendingOnStart covers the leftover-PEL
// path: an entry a previous process read but never acked must come back as an
// error reply to its own caller and leave the PEL, instead of sitting there
// until the caller's BRPOP times out (and, on a long-lived deployment, piling
// up entry after entry across restarts).
func TestEnvironmentCommandConsumer_ReclaimsPendingOnStart(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// A handler that would succeed if ever re-dispatched: the point of this
	// test is that reclaim answers without running the command at all, so a
	// non-throwing handler is what proves it.
	var dispatched atomic.Int32
	consumer := NewEnvironmentCommandConsumer(client, 5,
		func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
			dispatched.Add(1)
			return json.RawMessage(`{}`), nil
		},
		testLogger(),
	)

	if err := client.XGroupCreateMkStream(ctx, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup, "0").Err(); err != nil {
		t.Fatalf("XGroupCreateMkStream: %v", err)
	}

	replyKey := EnvironmentReplyKey("req-orphan")
	if err := client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamAgentEnvironmentCommands,
		Values: map[string]any{
			"type":       EnvironmentCommandStart,
			"request_id": "req-orphan",
			"reply_key":  replyKey,
			"payload":    `{}`,
		},
	}).Err(); err != nil {
		t.Fatalf("XAdd: %v", err)
	}

	// Deliver the entry to the name this consumer will run under and *don't*
	// ack it — exactly the state an agent-runner killed mid-command leaves
	// behind, since the consumer name is derived from the group and hostname.
	if _, err := client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group:    environmentCommandConsumerGroup,
		Consumer: consumer.consumerName,
		Streams:  []string{StreamAgentEnvironmentCommands, ">"},
		Count:    1,
	}).Result(); err != nil {
		t.Fatalf("XReadGroup (seed pending): %v", err)
	}
	if pending := client.XPending(ctx, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup).Val(); pending.Count != 1 {
		t.Fatalf("seeded pending count = %d, want 1", pending.Count)
	}

	go consumer.Run(ctx)

	result, err := client.BRPop(ctx, 2*time.Second, replyKey).Result()
	if err != nil {
		t.Fatalf("BRPop reply (reclaim should have answered it): %v", err)
	}
	var reply EnvironmentCommandReply
	if err := json.Unmarshal([]byte(result[1]), &reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if reply.OK || reply.Error != environmentCommandLostOnRestart {
		t.Errorf("reply = %+v, want OK=false error=%q", reply, environmentCommandLostOnRestart)
	}
	if n := dispatched.Load(); n != 0 {
		t.Errorf("handler ran %d time(s) during reclaim — abandoned commands must be answered, never replayed", n)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		pending := client.XPending(ctx, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup).Val()
		if pending.Count == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("reclaimed entry still in the PEL after %d rounds", environmentCommandReclaimRounds)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestEnvironmentCommandConsumer_QueueTimeoutRepliesBusy confirms a command
// that can't get a semaphore slot is answered with a retriable error and
// acked, rather than waiting indefinitely behind a wedged handler. The queue
// timeout is shortened through the unexported field for the same reason
// io deadlines get shortened in tests generally — the production value is two
// minutes, which no unit test should spend.
func TestEnvironmentCommandConsumer_QueueTimeoutRepliesBusy(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	blocking := make(chan struct{}, 1)

	consumer := NewEnvironmentCommandConsumer(client, 1,
		func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
			blocking <- struct{}{}
			<-hold
			return json.RawMessage(`{}`), nil
		},
		testLogger(),
	)
	consumer.queueTimeout = 100 * time.Millisecond

	go consumer.Run(ctx)
	waitForGroup(t, client, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup)

	// First command takes the single slot and parks there.
	if err := client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamAgentEnvironmentCommands,
		Values: map[string]any{
			"type":       EnvironmentCommandCreate,
			"request_id": "req-busy-1",
			"reply_key":  EnvironmentReplyKey("req-busy-1"),
			"payload":    `{}`,
		},
	}).Err(); err != nil {
		t.Fatalf("XAdd 1: %v", err)
	}
	waitOrFail(t, blocking, "blocking handler")

	replyKey2 := EnvironmentReplyKey("req-busy-2")
	if err := client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamAgentEnvironmentCommands,
		Values: map[string]any{
			"type":       EnvironmentCommandStart,
			"request_id": "req-busy-2",
			"reply_key":  replyKey2,
			"payload":    `{}`,
		},
	}).Err(); err != nil {
		t.Fatalf("XAdd 2: %v", err)
	}

	result, err := client.BRPop(ctx, 3*time.Second, replyKey2).Result()
	if err != nil {
		t.Fatalf("BRPop reply (queue timeout should have answered it): %v", err)
	}
	var reply EnvironmentCommandReply
	if err := json.Unmarshal([]byte(result[1]), &reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if reply.OK || !strings.Contains(reply.Error, "agent-runner is busy") {
		t.Errorf("reply = %+v, want a busy error", reply)
	}

	// The busy reply is also an ack: the only entry allowed to stay pending is
	// the first command's, whose handler is still parked.
	deadline := time.Now().Add(2 * time.Second)
	for {
		summary := client.XPending(ctx, StreamAgentEnvironmentCommands, environmentCommandConsumerGroup).Val()
		if summary.Count <= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("queue-timeout entry left in the PEL: pending count %d, want the still-blocked command's 1", summary.Count)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var errBoom = errBoomError("boom")

type errBoomError string

func (e errBoomError) Error() string { return string(e) }

func uuidLike(i int) string {
	return "00000000-0000-0000-0000-00000000000" + string(rune('0'+i))
}
