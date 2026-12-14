// Command chat-load drives the chat tab under load: N conversations running in
// parallel, each sending M messages in sequence, measuring how long the first
// fragment of every reply takes to show up in the conversation's own event log.
//
// It talks to the public HTTP API only — the same routes the web app uses — so
// it measures the whole production path (gateway, api, agent-runner, the
// model) without a browser. Replies are observed by polling a conversation's
// events rather than by opening a realtime socket: the agent-runner buffers
// streamed text and flushes it per paragraph (see
// services/agent-runner/internal/handler/handler.go), and every flush is both
// persisted as an `agent_message_chunk` event and published to the socket — so
// the first persisted chunk is the moment the first text becomes visible.
//
// Usage (from the repository root, against a running stack):
//
//	go run scripts/perf/chat-load.go -project <id> -agent <id>[,<id>...]
//
// Both ids can be omitted: the first project and its first agent_type=chat
// agent are used. See docs/perf/chat-tab.md for the full stand setup and the
// recorded results.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const apiPrefix = "/api/v1"

func main() {
	var (
		base        = flag.String("base", "http://localhost", "base URL of the deployment (the gateway, not the api container)")
		username    = flag.String("user", "admin", "login username")
		password    = flag.String("pass", "", "login password (defaults to $INTERSTORM_PASSWORD)")
		projectID   = flag.String("project", "", "project id (default: the first project on the instance)")
		agentID     = flag.String("agent", "", "comma-separated ids of agent_type=chat agents, round-robined across conversations (default: the project's first chat agent)")
		convs       = flag.Int("conversations", 50, "how many conversations run in parallel")
		turns       = flag.Int("turns", 5, "messages per conversation")
		pollEvery   = flag.Duration("poll", 100*time.Millisecond, "event-poll interval")
		pollIdle    = flag.Duration("poll-idle", 300*time.Millisecond, "poll interval while waiting for a reply to finish (turn end is not measured)")
		turnTimeout = flag.Duration("turn-timeout", 120*time.Second, "how long one turn may take before it counts as an error")
		p95Budget   = flag.Duration("p95", 2*time.Second, "failure threshold for the p95 first-fragment latency")
		out         = flag.String("out", "", "write the machine-readable results here (default: stdout only)")
		verbose     = flag.Bool("v", false, "log per-turn progress")
	)
	flag.Parse()

	if *password == "" {
		*password = os.Getenv("INTERSTORM_PASSWORD")
	}
	if *password == "" {
		fail("-pass or $INTERSTORM_PASSWORD is required")
	}

	client, err := newClient(*base)
	if err != nil {
		fail("http client: %v", err)
	}
	if err := login(client, *username, *password); err != nil {
		fail("login as %q: %v", *username, err)
	}

	pid := *projectID
	if pid == "" {
		pid, err = firstProject(client)
		if err != nil {
			fail("discover project: %v", err)
		}
	}
	agents := splitIDs(*agentID)
	if len(agents) == 0 {
		first, discoverErr := firstChatAgent(client, pid)
		if discoverErr != nil {
			fail("discover chat agent: %v", discoverErr)
		}
		agents = []string{first}
	}
	fmt.Printf("project %s, %d agent(s) %s, %d conversations x %d turns\n",
		pid, len(agents), strings.Join(agents, ","), *convs, *turns)

	run := &run{
		client:        client,
		pid:           pid,
		agents:        agents,
		conversations: *convs,
		turns:         *turns,
		poll:          *pollEvery,
		idle:          *pollIdle,
		turnTO:        *turnTimeout,
		debug:         *verbose,
	}
	started := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < *convs; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			run.conversation(i)
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(started)

	report := run.report(elapsed, *p95Budget)
	report.print(os.Stdout)
	if *out != "" {
		if err := writeJSON(*out, report); err != nil {
			fmt.Fprintf(os.Stderr, "write %s: %v\n", *out, err)
		}
	}
	if report.Failed(*p95Budget) {
		os.Exit(1)
	}
}

// ---------------------------------------------------------------------------
// HTTP plumbing
// ---------------------------------------------------------------------------

type api struct {
	base   string
	client *http.Client
}

func newClient(base string) (*api, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &api{
		base: strings.TrimRight(base, "/") + apiPrefix,
		client: &http.Client{
			Jar: jar,
			// The load generator times turns itself; a request-level timeout
			// would sit on top of that and turn a slow-but-working turn into a
			// transport error.
			Timeout: 0,
		},
	}, nil
}

// do sends one request and returns the decoded `data` field of the response
// envelope. A non-2xx status is an error carrying the status code, so callers
// can tell 5xx apart from 4xx.
func (a *api) do(method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.base+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &statusError{code: resp.StatusCode, body: truncate(raw, 300)}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return nil
	}
	return json.Unmarshal(envelope.Data, out)
}

type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string { return fmt.Sprintf("http %d: %s", e.code, e.body) }

func statusOf(err error) int {
	var se *statusError
	if errors.As(err, &se) {
		return se.code
	}
	return 0
}

func truncate(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func login(a *api, username, password string) error {
	return a.do(http.MethodPost, "/auth/login", map[string]any{
		"username":   username,
		"password":   password,
		"rememberMe": false,
	}, nil)
}

func firstProject(a *api) (string, error) {
	var page struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := a.do(http.MethodGet, "/projects?page=1&page_size=1", nil, &page); err != nil {
		return "", err
	}
	if len(page.Items) == 0 {
		return "", errors.New("no projects on this instance")
	}
	return page.Items[0].ID, nil
}

func firstChatAgent(a *api, projectID string) (string, error) {
	var page struct {
		Items []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			AgentType string `json:"agent_type"`
		} `json:"items"`
	}
	if err := a.do(http.MethodGet, "/projects/"+projectID+"/agents?page=1&page_size=100", nil, &page); err != nil {
		return "", err
	}
	for _, agent := range page.Items {
		if agent.AgentType == "chat" {
			return agent.ID, nil
		}
	}
	return "", fmt.Errorf("project %s has no agent_type=chat agent", projectID)
}

// ---------------------------------------------------------------------------
// The run itself
// ---------------------------------------------------------------------------

// splitIDs parses the comma-separated -agent value.
func splitIDs(raw string) []string {
	var ids []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			ids = append(ids, part)
		}
	}
	return ids
}

type run struct {
	client        *api
	pid           string
	agents        []string
	conversations int
	turns         int
	poll          time.Duration
	idle          time.Duration
	turnTO        time.Duration
	debug         bool

	mu       sync.Mutex
	latency  []time.Duration // successful turns only
	failures []turnFailure
	server5x int
	client4x int
}

type turnFailure struct {
	Conversation int
	Turn         int
	Reason       string
}

func (r *run) conversation(n int) {
	// Round-robin across the agents: each one caps its own parallel dialogs
	// (agents.parallelism_limit, 1 by default and 10 at most), so a single
	// agent would turn this measurement into a queueing test.
	agent := r.agents[n%len(r.agents)]
	message := fmt.Sprintf("Load-test turn %d: summarise the project's current state in one paragraph.", n)
	conversationID, err := r.startDialog(agent, message)
	if err != nil {
		r.recordFailure(n, 1, fmt.Sprintf("start dialog: %v", err))
		return
	}
	r.timeTurn(n, 1, conversationID, "", 0)

	for turn := 2; turn <= r.turns; turn++ {
		// The conversation's own event log is the timeline everything is
		// measured against, so the next baseline is simply the tail the
		// previous turn left behind: the cursor to resume polling from and
		// the event_index to compare against.
		cursor, base, err := r.tail(conversationID)
		if err != nil {
			r.recordFailure(n, turn, fmt.Sprintf("read baseline: %v", err))
			continue
		}
		msg := fmt.Sprintf("Load-test turn %d: and what changed since then?", turn)
		if err := r.sendMessage(conversationID, msg); err != nil {
			r.recordFailure(n, turn, fmt.Sprintf("send: %v", err))
			continue
		}
		r.timeTurn(n, turn, conversationID, cursor, base)
	}
}

func (r *run) startDialog(agent, message string) (string, error) {
	var conversation struct {
		ID string `json:"id"`
	}
	err := r.client.do(http.MethodPost, "/projects/"+r.pid+"/chat/dialogs", map[string]any{
		"agent_id": agent,
		"message":  message,
	}, &conversation)
	if err != nil {
		r.noteStatus(err)
		return "", err
	}
	if conversation.ID == "" {
		return "", errors.New("dialog response carried no id")
	}
	return conversation.ID, nil
}

func (r *run) sendMessage(conversationID, message string) error {
	// on_busy=queue keeps every conversation moving when the agent's own
	// parallelism_limit is lower than the number of parallel conversations:
	// the API queues the turn instead of rejecting it, so the measurement is
	// about latency, not about the limit.
	err := r.postMessage(conversationID, message)
	if statusOf(err) == http.StatusConflict {
		// The conversation still held its previous turn: on_busy=queue only
		// covers the agent's parallelism limit, not a reply in flight. Wait
		// for that turn to finish and send once more.
		r.waitTurnEnd(conversationID)
		err = r.postMessage(conversationID, message)
	}
	if err != nil {
		r.noteStatus(err)
	}
	return err
}

func (r *run) postMessage(conversationID, message string) error {
	return r.client.do(http.MethodPost, "/projects/"+r.pid+"/conversations/"+conversationID+"/messages", map[string]any{
		"message": message,
		"on_busy": "queue",
	}, nil)
}

// timeTurn waits for the turn's first persisted chunk and records how long it
// took. cursor is where the previous turn's events ended and afterIndex the
// highest event_index present before this turn started: the cursor keeps the
// poll from re-reading the log, the index keeps the comparison exact.
func (r *run) timeTurn(n, turn int, conversationID, cursor string, afterIndex int) {
	started := time.Now()
	deadline := started.Add(r.turnTO)
	for time.Now().Before(deadline) {
		events, next, err := r.events(conversationID, cursor)
		if err != nil {
			r.noteStatus(err)
			r.recordFailure(n, turn, fmt.Sprintf("poll: %v", err))
			return
		}
		cursor = next
		for _, event := range events {
			if event.EventIndex <= afterIndex {
				continue
			}
			if event.EventType != "agent_message_chunk" {
				continue
			}
			took := time.Since(started)
			// A chunk with empty text is the paragraph boundary the runner
			// writes on its own; the first chunk carrying text is the first
			// thing a user sees.
			if strings.TrimSpace(event.text()) == "" {
				continue
			}
			r.recordLatency(n, turn, took)
			// The reply keeps streaming after its first chunk, and the API
			// rejects a second message while the agent is still answering
			// (AGENT_CONVERSATION_BUSY), so the turn is only over once the
			// conversation leaves "running". Polled on the slower interval:
			// this part is not measured, and at 50 conversations a 100 ms
			// cadence here would spend the stand's CPU on the generator.
			r.waitTurnEnd(conversationID)
			return
		}
		time.Sleep(r.poll)
	}
	r.recordFailure(n, turn, fmt.Sprintf("no reply within %s", r.turnTO))
}

// waitTurnEnd blocks until the runner marks the turn finished (or failed).
func (r *run) waitTurnEnd(conversationID string) {
	deadline := time.Now().Add(r.turnTO)
	for time.Now().Before(deadline) {
		var conversation struct {
			Status string `json:"status"`
		}
		err := r.client.do(http.MethodGet,
			"/projects/"+r.pid+"/conversations/"+conversationID, nil, &conversation)
		if err == nil && conversation.Status != "" &&
			conversation.Status != "running" && conversation.Status != "queued" {
			return
		}
		time.Sleep(r.idle)
	}
}

type event struct {
	EventIndex int             `json:"event_index"`
	EventType  string          `json:"event_type"`
	EventSrc   string          `json:"event_source"`
	Payload    json.RawMessage `json:"payload"`
}

// text pulls the chunk's text out of the acp payload:
// {"content":{"type":"text","text":"..."}}
func (e event) text() string {
	var payload struct {
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		return ""
	}
	if payload.Content.Text != "" {
		return payload.Content.Text
	}
	return payload.Text
}

// events reads a page of a conversation's log. cursor, when set, is the
// opaque next_cursor of an earlier page (the API's `after` parameter), so the
// call returns only what arrived since -- which is what a poll wants. The
// returned cursor is where the next page should resume.
func (r *run) events(conversationID, cursor string) ([]event, string, error) {
	var page struct {
		Items      []event `json:"items"`
		NextCursor *string `json:"next_cursor"`
	}
	path := "/projects/" + r.pid + "/conversations/" + conversationID + "/events?limit=50"
	if cursor != "" {
		path += "&after=" + url.QueryEscape(cursor)
	}
	if err := r.client.do(http.MethodGet, path, nil, &page); err != nil {
		return nil, cursor, err
	}
	next := cursor
	if page.NextCursor != nil {
		next = *page.NextCursor
	}
	return page.Items, next, nil
}

// tail reads the conversation's newest page and returns the cursor to resume
// from plus the highest event_index it holds.
func (r *run) tail(conversationID string) (string, int, error) {
	events, cursor, err := r.events(conversationID, "")
	if err != nil {
		return "", 0, err
	}
	max := 0
	for _, e := range events {
		if e.EventIndex > max {
			max = e.EventIndex
		}
	}
	return cursor, max, nil
}

func (r *run) noteStatus(err error) {
	switch code := statusOf(err); {
	case code >= 500:
		r.mu.Lock()
		r.server5x++
		r.mu.Unlock()
	case code >= 400:
		r.mu.Lock()
		r.client4x++
		r.mu.Unlock()
	}
}

func (r *run) recordLatency(n, turn int, d time.Duration) {
	r.mu.Lock()
	r.latency = append(r.latency, d)
	r.mu.Unlock()
	if r.debug {
		fmt.Printf("conversation %d turn %d: %s\n", n, turn, d.Round(time.Millisecond))
	}
}

func (r *run) recordFailure(n, turn int, reason string) {
	r.mu.Lock()
	r.failures = append(r.failures, turnFailure{Conversation: n, Turn: turn, Reason: reason})
	r.mu.Unlock()
	if r.debug {
		fmt.Printf("conversation %d turn %d: FAILED: %s\n", n, turn, reason)
	}
}

// ---------------------------------------------------------------------------
// Reporting
// ---------------------------------------------------------------------------

type report struct {
	Conversations int           `json:"conversations"`
	Turns         int           `json:"turns"`
	Elapsed       time.Duration `json:"-"`
	ElapsedMS     int64         `json:"elapsed_ms"`
	Samples       int           `json:"samples"`
	P50MS         int64         `json:"p50_ms"`
	P95MS         int64         `json:"p95_ms"`
	P99MS         int64         `json:"p99_ms"`
	MaxMS         int64         `json:"max_ms"`
	Server5xx     int           `json:"server_5xx"`
	Client4xx     int           `json:"client_4xx"`
	FailedTurns   int           `json:"failed_turns"`
	Failures      []string      `json:"failures,omitempty"`
}

func (r *run) report(elapsed time.Duration, p95Budget time.Duration) report {
	r.mu.Lock()
	defer r.mu.Unlock()
	sorted := append([]time.Duration(nil), r.latency...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	rep := report{
		Conversations: r.conversations,
		Turns:         r.turns,
		Elapsed:       elapsed,
		ElapsedMS:     elapsed.Milliseconds(),
		Samples:       len(sorted),
		Server5xx:     r.server5x,
		Client4xx:     r.client4x,
		FailedTurns:   len(r.failures),
	}
	if len(sorted) > 0 {
		rep.P50MS = percentile(sorted, 50).Milliseconds()
		rep.P95MS = percentile(sorted, 95).Milliseconds()
		rep.P99MS = percentile(sorted, 99).Milliseconds()
		rep.MaxMS = sorted[len(sorted)-1].Milliseconds()
	}
	for _, f := range r.failures {
		rep.Failures = append(rep.Failures, fmt.Sprintf("conversation %d turn %d: %s", f.Conversation, f.Turn, f.Reason))
	}
	return rep
}

// percentile uses the nearest-rank method, which is what a "p95 < 2s" budget
// means in practice: the 95th slowest turn out of every 100.
func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100 // ceil(p/100 * n)
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

func (rep report) print(w io.Writer) {
	fmt.Fprintf(w, "\nchats:      %d conversations x %d turns\n", rep.Conversations, rep.Turns)
	fmt.Fprintf(w, "samples:    %d measured turns, %d failed\n", rep.Samples, rep.FailedTurns)
	fmt.Fprintf(w, "elapsed:    %s\n", rep.Elapsed.Round(time.Millisecond))
	fmt.Fprintf(w, "first frag: p50 %d ms   p95 %d ms   p99 %d ms   max %d ms\n",
		rep.P50MS, rep.P95MS, rep.P99MS, rep.MaxMS)
	fmt.Fprintf(w, "http:       %d server 5xx, %d client 4xx\n", rep.Server5xx, rep.Client4xx)
	for _, f := range rep.Failures {
		fmt.Fprintf(w, "  ! %s\n", f)
	}
}

func (rep report) Failed(p95Budget time.Duration) bool {
	if rep.Server5xx > 0 || rep.FailedTurns > 0 || rep.Samples == 0 {
		return true
	}
	return time.Duration(rep.P95MS)*time.Millisecond >= p95Budget
}

func writeJSON(path string, rep report) error {
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(path, raw, 0o644)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "chat-load: "+format+"\n", args...)
	os.Exit(2)
}
