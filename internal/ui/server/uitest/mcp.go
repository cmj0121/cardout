// The MCP client of the tests: a server to connect to, a session, and tool calls.

package uitest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server"
)

// MCPServer serves the full handler stack (guard and headers included) on a loopback httptest server.
func MCPServer(t *testing.T) *httptest.Server {
	t.Helper()
	return MCPServerWith(t, apptest.NewReader())
}

// MCPServerWith is MCPServer reading repositories through rd.
func MCPServerWith(t *testing.T, rd *apptest.Reader) *httptest.Server {
	t.Helper()
	return MCPServerOn(t, apptest.OpenStore(t), server.WithReader(rd))
}

// MCPServerOn is MCPServer over st with opts.
func MCPServerOn(t *testing.T, st store.Store, opts ...server.Option) *httptest.Server {
	t.Helper()
	return Serve(t, zerolog.Nop(), NewServer(zerolog.Nop(), st, opts...))
}

// MCPSession connects an MCP client to the server at url.
func MCPSession(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	return MCPSessionWith(t, url, nil)
}

// MCPSessionWith is MCPSession sending its requests through c; nil is the default client.
func MCPSessionWith(t *testing.T, url string, c *http.Client) *mcp.ClientSession {
	t.Helper()
	return MCPSessionOpts(t, url, c, nil)
}

// MCPSessionOpts is MCPSessionWith by a client with opts, such as an ElicitationHandler that
// answers the server's questions.
func MCPSessionOpts(t *testing.T, url string, c *http.Client, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, opts)
	sess, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: url + "/mcp", HTTPClient: c}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

// Accepted is the answer of a user who ticked a question's box and accepted it.
func Accepted() *mcp.ElicitResult {
	return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"ok": true}}
}

// CallTool calls a tool and returns its result, a tool error included.
func CallTool(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// Call calls a tool that must succeed and decodes its structured content into T.
func Call[T any](t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res := CallTool(t, sess, name, args)
	if res.IsError {
		t.Fatalf("%s: tool error %s", name, ResultText(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s: decode %s: %v", name, b, err)
	}
	return out
}

// ResultText is the text of res's first content, "" when it has none.
func ResultText(res *mcp.CallToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	if tc, ok := res.Content[0].(*mcp.TextContent); ok {
		return tc.Text
	}
	return ""
}

// ToolError calls a tool that must fail with a text starting with want.
func ToolError(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any, want string) {
	t.Helper()
	res := CallTool(t, sess, name, args)
	if !res.IsError || !strings.HasPrefix(ResultText(res), want) {
		t.Fatalf("%s: isError = %v, text = %q, want %s...", name, res.IsError, ResultText(res), want)
	}
}

// CallFail calls a tool that must fail with the error code.
func CallFail(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any, code string) {
	t.Helper()
	ToolError(t, sess, name, args, code+": ")
}

// InitBody is the initialize request of a raw MCP client.
const InitBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"0"}}}`

// MCPDo sends one raw request to url's /mcp through c; host and session are sent when not empty.
func MCPDo(t *testing.T, c *http.Client, method, url, host, session, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s /mcp: %v", method, err)
	}
	return resp
}

// OpenSSE initializes a session over raw HTTP and opens its standalone SSE GET stream.
func OpenSSE(t *testing.T, c *http.Client, url string) (session string, stream *http.Response) {
	t.Helper()
	resp := MCPDo(t, c, http.MethodPost, url, "", "", InitBody)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	session = resp.Header.Get("Mcp-Session-Id")
	if resp.StatusCode != http.StatusOK || session == "" {
		t.Fatalf("initialize: status %d, session %q", resp.StatusCode, session)
	}
	resp = MCPDo(t, c, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("initialized: status %d", resp.StatusCode)
	}
	stream = MCPDo(t, c, http.MethodGet, url, "", session, "")
	if stream.StatusCode != http.StatusOK || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("GET: status %d, content type %q", stream.StatusCode, stream.Header.Get("Content-Type"))
	}
	return session, stream
}
