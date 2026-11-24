package chatloop

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The stdio client is exercised against a real child process: the test
// binary re-executed as a tiny MCP server (TestMCPHelperProcess below). That
// covers the JSON-RPC framing, the reader goroutine's id dispatch and the
// tool round-trip over actual pipes — the parts a pure unit test would only
// pretend to exercise.

const (
	mcpHelperEnv = "CHATLOOP_TEST_MCP_HELPER"
	// mcpExitEnv makes the helper exit before serving anything — a server
	// that is already dead when the handshake starts.
	mcpExitEnv = "CHATLOOP_TEST_MCP_EXIT"
)

// TestMCPHelperProcess is not a test — with mcpHelperEnv set it behaves as an
// MCP server over stdin/stdout. Without the variable it is a no-op so the
// normal test run stays quiet.
func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv(mcpExitEnv) == "1" {
		// Stands in for the `true` binary without depending on one being on
		// PATH, so the test also holds in a minimal runner image.
		os.Exit(0)
	}
	if os.Getenv(mcpHelperEnv) != "1" {
		return
	}
	runFakeMCPServer(os.Stdin, os.Stdout)
	// The process exists to serve the parent; exiting through os.Exit keeps
	// testing's own "PASS" line off the MCP stream.
	os.Exit(0)
}

// runFakeMCPServer answers the three methods a turn actually uses.
func runFakeMCPServer(in io.Reader, out io.Writer) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     *int64          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if req.ID == nil {
			continue // a notification, e.g. notifications/initialized
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities":    map[string]any{},
				"serverInfo":      map[string]any{"name": "fake", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name":        "echo",
				"description": "echo the value back",
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"value": map[string]any{"type": "string"}},
				},
			}}}
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &params)
			result = map[string]any{"content": []map[string]any{{
				"type": "text",
				"text": fmt.Sprintf("echo: %v", params.Arguments["value"]),
			}}}
		default:
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			})
			continue
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestStdioMCPClientRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := connectMCP(ctx, "fake", "stdio", os.Args[0],
		[]string{"-test.run=TestMCPHelperProcess"}, "",
		map[string]string{mcpHelperEnv: "1"}, discardLogger())
	if err != nil {
		t.Fatalf("connectMCP: %v", err)
	}
	defer client.Close()

	if err := initializeMCP(ctx, client, "fake"); err != nil {
		t.Fatalf("initializeMCP: %v", err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools = %#v, want the fake server's echo", tools)
	}
	if len(tools[0].InputSchema) == 0 || !json.Valid(tools[0].InputSchema) {
		t.Fatalf("input schema = %q, want valid JSON", tools[0].InputSchema)
	}

	result, err := client.CallTool(ctx, "echo", json.RawMessage(`{"value":"ping"}`))
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if got := result.text(); got != "echo: ping" {
		t.Fatalf("tool result = %q", got)
	}
}

func TestStdioMCPClientReportsAnExitedServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// A helper that exits immediately, so the handshake can never complete.
	client, err := connectMCP(ctx, "gone", "stdio", os.Args[0],
		[]string{"-test.run=TestMCPHelperProcess"}, "",
		map[string]string{mcpExitEnv: "1"}, discardLogger())
	if err != nil {
		t.Fatalf("connectMCP: %v", err)
	}
	defer client.Close()

	if err := initializeMCP(ctx, client, "gone"); err == nil {
		t.Fatal("initializeMCP succeeded against a dead server, want an error")
	}
}

func TestConnectMCPRejectsUnsupportedTransports(t *testing.T) {
	ctx := context.Background()
	if _, err := connectMCP(ctx, "sse-server", "sse", "", nil, "https://example.test/sse", nil, discardLogger()); err == nil {
		t.Fatal("connectMCP accepted sse, want an error")
	}
}

func TestHTTPMCPClientRoundTrip(t *testing.T) {
	var sawSessionHeader atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     *int64          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(body, &req)
		if req.ID == nil {
			// notifications/initialized — answered with an empty 202.
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if r.Header.Get("mcp-session-id") != "" {
			sawSessionHeader.Store(true)
		}
		w.Header().Set("content-type", "application/json")
		w.Header().Set("mcp-session-id", "session-1")
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": mcpProtocolVersion, "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name":        "create_task",
				"description": "create a task",
				"inputSchema": map[string]any{"type": "object"},
			}}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "created"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := connectMCP(ctx, "http-server", "http", "", nil, server.URL, nil, discardLogger())
	if err != nil {
		t.Fatalf("connectMCP: %v", err)
	}
	defer client.Close()

	if err := initializeMCP(ctx, client, "http-server"); err != nil {
		t.Fatalf("initializeMCP: %v", err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "create_task" {
		t.Fatalf("tools = %#v", tools)
	}
	result, err := client.CallTool(ctx, "create_task", json.RawMessage(`{"title":"x"}`))
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if got := result.text(); got != "created" {
		t.Fatalf("tool result = %q", got)
	}
	if !sawSessionHeader.Load() {
		t.Fatal("the client never echoed mcp-session-id back on a later request")
	}
}

func TestListMCPToolsFollowsTheCursor(t *testing.T) {
	pages := 0
	request := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != "tools/list" {
			return nil, fmt.Errorf("unexpected method %s", method)
		}
		pages++
		cursor, _ := params.(map[string]any)["cursor"].(string)
		if pages == 1 {
			if cursor != "" {
				return nil, fmt.Errorf("first page carried cursor %q", cursor)
			}
			return json.RawMessage(`{"tools":[{"name":"a"}],"nextCursor":"page2"}`), nil
		}
		if cursor != "page2" {
			return nil, fmt.Errorf("second page cursor = %q", cursor)
		}
		return json.RawMessage(`{"tools":[{"name":"b"}]}`), nil
	}
	tools, err := listMCPTools(context.Background(), request)
	if err != nil {
		t.Fatalf("listMCPTools: %v", err)
	}
	if len(tools) != 2 || tools[0].Name != "a" || tools[1].Name != "b" {
		t.Fatalf("tools = %#v, want both pages in order", tools)
	}
}

func TestArgumentsObjectIsAlwaysAnObject(t *testing.T) {
	for _, raw := range []string{"", "null", "not json", `[1,2]`} {
		if got := argumentsObject(json.RawMessage(raw)); len(got) != 0 {
			t.Errorf("argumentsObject(%q) = %#v, want an empty object", raw, got)
		}
	}
	got := argumentsObject(json.RawMessage(`{"a":1}`))
	if got["a"] != float64(1) {
		t.Fatalf("argumentsObject = %#v", got)
	}
}
