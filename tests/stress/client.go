// The client the scenarios drive cardout with: the card API, /metrics and MCP sessions.

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// client talks to the cardout under test over its card API, /metrics and /mcp.
type client struct {
	base string
	hc   *http.Client
	ws   string // the workspace its card API calls go to: "" for the default one
}

// newClient returns a client of the cardout at base.
func newClient(base string) *client {
	return &client{base: base, hc: &http.Client{Timeout: 3 * time.Minute}}
}

// in returns c with its card API calls in workspace slug ("" the default one).
func (c *client) in(slug string) *client {
	return &client{base: c.base, hc: c.hc, ws: slug}
}

// api sends body as JSON to the card API path and decodes the answer into out; a non-2xx
// answer is an error naming its status and body.
func (c *client) api(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	if c.ws != "" {
		path = "/w/" + c.ws + path
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1"+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// registerRepo registers the github.com repository owner/name, which the fake GitHub serves,
// and returns its hash.
func (c *client) registerRepo(ctx context.Context, owner, name string) (string, error) {
	var repo struct {
		Hash string `json:"hash"`
	}
	err := c.api(ctx, http.MethodPost, "/repos", map[string]string{"url": "https://github.com/" + owner + "/" + name}, &repo)
	return repo.Hash, err
}

// fileTask files a task in repo, with one acceptance criterion so no rule blocks its pick, and
// returns its key.
func (c *client) fileTask(ctx context.Context, repo, subject string) (string, error) {
	var card struct {
		Key string `json:"key"`
	}
	in := map[string]any{"type": "task", "subject": subject, "ac": []string{"cardout-stress"}}
	err := c.api(ctx, http.MethodPost, "/repos/"+repo+"/cards", in, &card)
	return card.Key, err
}

func (c *client) queue(ctx context.Context, key string) error {
	return c.api(ctx, http.MethodPost, "/cards/"+key+"/queue", map[string]string{}, nil)
}

func (c *client) closeCard(ctx context.Context, key string) error {
	return c.api(ctx, http.MethodPost, "/cards/"+key+"/close", map[string]string{"text": "cardout-stress"}, nil)
}

// gauge reads the unlabelled metric name from /metrics.
func (c *client) gauge(ctx context.Context, name string) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/metrics", nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GET /metrics: %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), name+" "); ok {
			return strconv.ParseFloat(strings.TrimSpace(v), 64)
		}
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	return 0, fmt.Errorf("metric %s not found", name)
}

// session opens an MCP session on /mcp.
func (c *client) session(ctx context.Context) (*mcp.ClientSession, error) {
	cl := mcp.NewClient(&mcp.Implementation{Name: "cardout-stress", Version: "0"}, nil)
	return cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: c.base + "/mcp", HTTPClient: c.hc}, nil)
}

// toolText is the text of a tool result: the JSON output, or the error message.
func toolText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
