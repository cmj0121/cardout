package mcpapi_test

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func mcpRequest(t *testing.T, method, url, host, session, body string) *http.Response {
	t.Helper()
	return uitest.MCPDo(t, http.DefaultClient, method, url, host, session, body)
}

func TestMCPPostGetDelete(t *testing.T) {
	url := uitest.MCPServer(t).URL
	session, stream := uitest.OpenSSE(t, http.DefaultClient, url)

	resp := mcpRequest(t, http.MethodDelete, url, "", session, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: status %d", resp.StatusCode)
	}
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, stream.Body); done <- err }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SSE stream still open after DELETE")
	}
	stream.Body.Close()

	resp = mcpRequest(t, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST after DELETE: status %d, want 404", resp.StatusCode)
	}
}

func TestMCPIsExplicitRoute(t *testing.T) {
	url := uitest.MCPServer(t).URL
	resp := mcpRequest(t, http.MethodGet, url, "", "", "")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK || strings.Contains(string(body), "<html") {
		t.Fatalf("GET /mcp without session: status %d, body %q (served by NoRoute?)", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Error("security headers missing on /mcp")
	}
}

func TestMCPHostGuard(t *testing.T) {
	url := uitest.MCPServer(t).URL
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(url, "http://"))

	for _, host := range []string{"127.0.0.1", "localhost", "[::1]"} {
		resp := mcpRequest(t, http.MethodPost, url, host+":"+port, "", uitest.InitBody)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("Host %s: status %d, want 200 (SDK and hostGuard must agree)", host, resp.StatusCode)
		}
	}
	for _, host := range []string{"evil.example:" + port, "127.0.0.1:1", "127.0.0.2:" + port} {
		resp := mcpRequest(t, http.MethodPost, url, host, "", uitest.InitBody)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("Host %s: status %d, want 403", host, resp.StatusCode)
		}
	}

	req, _ := http.NewRequest(http.MethodPost, url+"/mcp", strings.NewReader(uitest.InitBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Origin", "http://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign Origin: status %d, want 403", resp.StatusCode)
	}
}

func TestMCPBodyCap(t *testing.T) {
	url := uitest.MCPServer(t).URL
	pad := strings.Repeat("x", mcpapi.MaxBody)
	body := strings.Replace(uitest.InitBody, `"capabilities":{}`, `"capabilities":{},"pad":"`+pad+`"`, 1)
	resp := mcpRequest(t, http.MethodPost, url, "", "", body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized POST: status %d, want 413", resp.StatusCode)
	}
}
