package chatloop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// mcpProtocolVersion is the revision this client speaks. MCP only requires
// the client and server to agree on a revision the server supports; every
// server implementation since 2024-11-05 accepts this one, and a server
// that prefers another answers with its own version in the initialize
// result (which this client accepts — see Initialize).
const mcpProtocolVersion = "2024-11-05"

// mcpStartupTimeout bounds the initialize handshake — a server that can't
// start in that time is broken, not slow, and holding the turn for longer
// only delays the visible failure.
const mcpStartupTimeout = 20 * time.Second

// rpcRequest/rpcResponse are JSON-RPC 2.0 frames, the wire format both MCP
// transports use.
type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *rpcError) Error() string {
	if len(e.Data) == 0 {
		return fmt.Sprintf("mcp error %d: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("mcp error %d: %s: %s", e.Code, e.Message, string(e.Data))
}

// mcpTool is one tool a server advertises.
type mcpTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type mcpToolsResult struct {
	Tools      []mcpTool `json:"tools"`
	NextCursor string    `json:"nextCursor"`
}

type mcpCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// text flattens a tool result's content into one string for the model.
func (r mcpCallResult) text() string {
	var b strings.Builder
	for _, c := range r.Content {
		if c.Type != "text" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(c.Text)
	}
	return b.String()
}

// mcpClient is one connected MCP server.
type mcpClient interface {
	// ListTools returns every tool the server advertises, following the
	// pagination cursor when it sends one.
	ListTools(ctx context.Context) ([]mcpTool, error)
	CallTool(ctx context.Context, name string, args json.RawMessage) (mcpCallResult, error)
	Close()
}

// connectMCP connects one configured server over its transport. "oauth" and
// "sse" are not supported by this client yet (the sandbox path can hand
// them to goose, which speaks both) — they are skipped by the caller with a
// warning rather than failing the whole turn.
func connectMCP(ctx context.Context, name, transport, command string, args []string, url string, env map[string]string, log *slog.Logger) (mcpClient, error) {
	var client mcpClient
	switch transport {
	case "stdio":
		c, err := startStdioMCP(ctx, name, command, args, env, log)
		if err != nil {
			return nil, err
		}
		client = c
	case "http":
		// For a remote server the row's env is repurposed as the request's
		// headers — the only carrier agent_mcp_servers has for a token an
		// HTTP MCP server asks for. (The sandbox path drops them: goose's ACP
		// schema keeps headers separate and that column doesn't exist.)
		client = newHTTPMCPClient(name, url, env, log)
	default:
		return nil, fmt.Errorf("chatloop: mcp transport %q is not supported for chat agents", transport)
	}
	return client, nil
}

// initializeMCP runs the MCP handshake every server requires before any
// tool listing or call.
func initializeMCP(ctx context.Context, client mcpClient, name string) error {
	initCtx, cancel := context.WithTimeout(ctx, mcpStartupTimeout)
	defer cancel()
	// The stdio/http clients send initialize themselves with the identity
	// block; this wrapper exists so both transports share one entry point.
	type initializer interface {
		initialize(ctx context.Context) error
	}
	if i, ok := client.(initializer); ok {
		if err := i.initialize(initCtx); err != nil {
			return fmt.Errorf("chatloop: initialize mcp server %q: %w", name, err)
		}
	}
	return nil
}

// ─── stdio transport ────────────────────────────────────────────────────────

// stdioMCPClient is an MCP server running as a child process, spoken to
// over newline-delimited JSON-RPC on its stdin/stdout.
type stdioMCPClient struct {
	name    string
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	stdin   io.WriteCloser
	log     *slog.Logger
	writeMu sync.Mutex
	nextID  int64

	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse
	readErr   error
	done      chan struct{}
}

func startStdioMCP(ctx context.Context, name, command string, args []string, env map[string]string, log *slog.Logger) (*stdioMCPClient, error) {
	if strings.TrimSpace(command) == "" {
		return nil, fmt.Errorf("chatloop: mcp server %q has no command", name)
	}
	// The child serves the whole turn, not just the connect call, so it is
	// deliberately not tied to ctx's 30s deadline — a context of its own,
	// cancelled in Close, is what CommandContext needs to satisfy noctx
	// without killing a healthy server midway through a reply.
	procCtx, procCancel := context.WithCancel(context.WithoutCancel(ctx))
	cmd := exec.CommandContext(procCtx, command, args...)
	cmd.Env = append(os.Environ(), envList(env)...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		procCancel()
		return nil, fmt.Errorf("chatloop: mcp server %q stderr: %w", name, err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return nil, fmt.Errorf("chatloop: mcp server %q stdin: %w", name, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		procCancel()
		return nil, fmt.Errorf("chatloop: mcp server %q stdout: %w", name, err)
	}
	if err := cmd.Start(); err != nil {
		procCancel()
		return nil, fmt.Errorf("chatloop: start mcp server %q (%s): %w", name, command, err)
	}
	c := &stdioMCPClient{
		name:    name,
		cmd:     cmd,
		cancel:  procCancel,
		stdin:   stdin,
		log:     log,
		pending: map[int64]chan rpcResponse{},
		done:    make(chan struct{}),
	}
	go c.readLoop(stdout)
	go c.logStderr(stderr)
	return c, nil
}

func (c *stdioMCPClient) readLoop(stdout io.Reader) {
	defer close(c.done)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			c.log.Warn("chatloop: ignoring unparsable mcp output", "server", c.name, "output", truncate(string(line), 300), "error", err)
			continue
		}
		if resp.ID == nil {
			// A server-initiated notification or request — nothing here
			// depends on one, so it is dropped rather than answered.
			continue
		}
		c.pendingMu.Lock()
		ch, ok := c.pending[*resp.ID]
		delete(c.pending, *resp.ID)
		c.pendingMu.Unlock()
		if ok {
			ch <- resp
		}
	}
	err := scanner.Err()
	c.pendingMu.Lock()
	c.readErr = err
	pending := c.pending
	c.pending = map[int64]chan rpcResponse{}
	c.pendingMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

func (c *stdioMCPClient) logStderr(stderr io.Reader) {
	scanner := bufio.NewScanner(stderr)
	for scanner.Scan() {
		c.log.Debug("chatloop: mcp server stderr", "server", c.name, "line", scanner.Text())
	}
}

// request sends one JSON-RPC call and waits for its response.
func (c *stdioMCPClient) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.writeMu.Lock()
	c.nextID++
	id := c.nextID
	frame, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: &id, Method: method, Params: params})
	c.writeMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("chatloop: encode mcp request %s: %w", method, err)
	}
	ch := make(chan rpcResponse, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()
	// The reader clears the entry when the answer arrives; this defer covers
	// the paths that give up first (context cancelled, write failed), which
	// would otherwise leave one dead channel per abandoned call behind.
	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}()
	if _, err := c.stdin.Write(append(frame, '\n')); err != nil {
		return nil, fmt.Errorf("chatloop: write mcp request %s: %w", method, err)
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, fmt.Errorf("chatloop: mcp server %q exited", c.name)
	case resp, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("chatloop: mcp server %q closed the connection", c.name)
		}
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	}
}

func (c *stdioMCPClient) notify(method string, params any) {
	c.writeMu.Lock()
	c.nextID++
	frame, _ := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: params})
	c.writeMu.Unlock()
	_, _ = c.stdin.Write(append(frame, '\n'))
}

func (c *stdioMCPClient) initialize(ctx context.Context) error {
	_, err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "interstorm-agent-runner", "version": "1"},
	})
	if err != nil {
		return err
	}
	c.notify("notifications/initialized", map[string]any{})
	return nil
}

func (c *stdioMCPClient) ListTools(ctx context.Context) ([]mcpTool, error) {
	return listMCPTools(ctx, c.request)
}

func (c *stdioMCPClient) CallTool(ctx context.Context, name string, args json.RawMessage) (mcpCallResult, error) {
	raw, err := c.request(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": argumentsObject(args),
	})
	if err != nil {
		return mcpCallResult{}, err
	}
	var result mcpCallResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return mcpCallResult{}, fmt.Errorf("chatloop: decode mcp tool result: %w", err)
	}
	return result, nil
}

func (c *stdioMCPClient) Close() {
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cancel != nil {
		c.cancel()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
}

// ─── http transport ─────────────────────────────────────────────────────────

// httpMCPClient speaks MCP's Streamable HTTP transport. A server may answer
// either with a plain JSON body or with an SSE stream; both are handled,
// since the spec allows either for a single response.
type httpMCPClient struct {
	name      string
	url       string
	headers   map[string]string
	log       *slog.Logger
	client    *http.Client
	nextID    int64
	sessionID string
}

func newHTTPMCPClient(name, url string, headers map[string]string, log *slog.Logger) *httpMCPClient {
	return &httpMCPClient{
		name:    name,
		url:     url,
		headers: headers,
		log:     log,
		client:  &http.Client{Timeout: 5 * time.Minute},
	}
}

func (c *httpMCPClient) post(ctx context.Context, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("chatloop: build mcp http request: %w", err)
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "application/json, text/event-stream")
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if c.sessionID != "" {
		req.Header.Set("mcp-session-id", c.sessionID)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("chatloop: mcp http request: %w", err)
	}
	if id := resp.Header.Get("mcp-session-id"); id != "" {
		c.sessionID = id
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		_ = resp.Body.Close()
		return nil, &providerStatusError{Status: resp.StatusCode, Body: string(body)}
	}
	return resp, nil
}

func (c *httpMCPClient) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID
	payload, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: &id, Method: method, Params: params})
	if err != nil {
		return nil, fmt.Errorf("chatloop: encode mcp request %s: %w", method, err)
	}
	resp, err := c.post(ctx, payload)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if strings.Contains(resp.Header.Get("content-type"), "text/event-stream") {
		var result json.RawMessage
		ferr := readSSE(resp.Body, func(data []byte) error {
			var frame rpcResponse
			if err := json.Unmarshal(data, &frame); err != nil {
				return nil
			}
			if frame.ID == nil || *frame.ID != id {
				return nil
			}
			if frame.Error != nil {
				return frame.Error
			}
			result = frame.Result
			return nil
		})
		if ferr != nil {
			return nil, ferr
		}
		if len(result) == 0 {
			return nil, fmt.Errorf("chatloop: mcp server %q sent no response for %s", c.name, method)
		}
		return result, nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("chatloop: read mcp http response: %w", err)
	}
	var frame rpcResponse
	if err := json.Unmarshal(body, &frame); err != nil {
		return nil, fmt.Errorf("chatloop: decode mcp http response: %w", err)
	}
	if frame.Error != nil {
		return nil, frame.Error
	}
	return frame.Result, nil
}

func (c *httpMCPClient) initialize(ctx context.Context) error {
	_, err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "interstorm-agent-runner", "version": "1"},
	})
	if err != nil {
		return err
	}
	c.nextID++
	frame, _ := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: "notifications/initialized"})
	resp, err := c.post(ctx, frame)
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
	}
	return nil
}

func (c *httpMCPClient) ListTools(ctx context.Context) ([]mcpTool, error) {
	return listMCPTools(ctx, c.request)
}

func (c *httpMCPClient) CallTool(ctx context.Context, name string, args json.RawMessage) (mcpCallResult, error) {
	raw, err := c.request(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": argumentsObject(args),
	})
	if err != nil {
		return mcpCallResult{}, err
	}
	var result mcpCallResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return mcpCallResult{}, fmt.Errorf("chatloop: decode mcp tool result: %w", err)
	}
	return result, nil
}

func (c *httpMCPClient) Close() {
	if c.sessionID == "" {
		return
	}
	// Best-effort session teardown — the spec makes it optional, and a
	// server that doesn't implement it just answers 405/404.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.url, nil)
	if err != nil {
		return
	}
	req.Header.Set("mcp-session-id", c.sessionID)
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if resp, err := c.client.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// ─── shared helpers ─────────────────────────────────────────────────────────

// requestFunc is one transport's JSON-RPC call.
type requestFunc func(ctx context.Context, method string, params any) (json.RawMessage, error)

// listMCPTools pages through tools/list until the server stops sending a
// cursor.
func listMCPTools(ctx context.Context, request requestFunc) ([]mcpTool, error) {
	var out []mcpTool
	cursor := ""
	for page := 0; page < 20; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := request(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var result mcpToolsResult
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, fmt.Errorf("chatloop: decode mcp tools/list: %w", err)
		}
		out = append(out, result.Tools...)
		if result.NextCursor == "" {
			return out, nil
		}
		cursor = result.NextCursor
	}
	return out, nil
}

// argumentsObject guarantees the arguments member is always a JSON object,
// which every MCP server expects even for a tool that takes none.
func argumentsObject(raw json.RawMessage) map[string]any {
	args := map[string]any{}
	if len(raw) == 0 {
		return args
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return map[string]any{}
	}
	return args
}

// envList renders an env map in exec.Cmd's KEY=VALUE form.
func envList(env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}
