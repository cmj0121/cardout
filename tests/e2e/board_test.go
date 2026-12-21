//go:build e2e

// The board's basics in a browser: creating a card and seeing another client's changes live.

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A card filed in the New card dialog, opened from the navbar, shows in the initial column and
// the card API reads it.
func TestBoardCreateCard(t *testing.T) {
	repo := newRepo(t, "create")
	seed := newCard(t, repo, "Already on the board")
	tab := newBrowser(t)
	openBoard(t, tab, repo)
	waitCard(t, tab, "initial", seed.Key)

	subject := "Filed from the board " + time.Now().Format("150405.000")
	do(t, tab, "open the New card dialog",
		// The navbar loads its repositories on its own; New card is off until it has.
		chromedp.WaitVisible(chromedp.CSS(`.navbar .nav-new:not([aria-disabled])`)),
		chromedp.Click(chromedp.CSS(`.navbar .nav-new:not([aria-disabled])`)),
		chromedp.WaitVisible(chromedp.CSS(`#dialog .create-form [name=subject]`)),
		// The repository list loads after the dialog opens; a submit before it files to no repository.
		chromedp.WaitReady(chromedp.CSS(`#dialog .create-form [name=repo] option[value="`+repo+`"]`)),
	)
	do(t, tab, "fill the New card dialog",
		chromedp.SendKeys(chromedp.CSS(`#dialog .create-form [name=subject]`), subject),
		chromedp.SendKeys(chromedp.CSS(`#dialog .create-form [name=ac]`), "it shows on the board"),
	)
	do(t, tab, "file the card",
		chromedp.Click(chromedp.CSS(`#dialog .create-form [type=submit]`)),
		chromedp.WaitNotVisible(chromedp.CSS(`#dialog .create-form`)),
	)

	var found []card
	api(t, http.MethodGet, "/repos/"+repo+"/cards?q="+url.QueryEscape(subject), nil, &found)
	if len(found) != 1 {
		t.Fatalf("the card API lists %d cards with subject %q, want 1", len(found), subject)
	}
	var got card
	api(t, http.MethodGet, "/cards/"+found[0].Key, nil, &got)
	if got.Subject != subject || got.Status != "initial" || got.Repo != repo {
		t.Fatalf("the card API reads %+v, want subject %q, status initial in %s", got, subject, repo)
	}
	waitCard(t, tab, "initial", got.Key)
}

// A board already open in another tab shows what the card API and MCP change, without a reload.
func TestBoardLiveUpdates(t *testing.T) {
	repo := newRepo(t, "live")
	first := newBrowser(t)
	openBoard(t, first, repo)
	tab := newTab(t, first)
	openBoard(t, tab, repo)

	c := newCard(t, repo, "Filed through the card API")
	waitCard(t, tab, "initial", c.Key)

	api(t, http.MethodPost, "/cards/"+c.Key+"/queue", map[string]string{}, nil)
	waitCard(t, tab, "queued", c.Key)

	sess := mcpSession(t)
	var pick struct {
		Token string `json:"pick_token"`
	}
	callTool(t, sess, "card_pick", map[string]any{"agent": "e2e", "key": c.Key}, &pick)
	callTool(t, sess, "card_status", map[string]any{
		"agent": "e2e", "key": c.Key, "pick_token": pick.Token, "to": "planning", "text": "planning",
	}, nil)
	waitCard(t, tab, "planning", c.Key)
	waitCard(t, first, "planning", c.Key)

	stillLoaded(t, tab)
	stillLoaded(t, first)
}

// mcpSession opens an MCP session on cardout's /mcp, closed when the test ends.
func mcpSession(t *testing.T) *mcp.ClientSession {
	t.Helper()
	cl := mcp.NewClient(&mcp.Implementation{Name: "cardout-e2e", Version: "0"}, nil)
	sess, err := cl.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect to /mcp: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

// callTool calls tool with args and decodes its JSON answer into out, failing t on an error.
func callTool(t *testing.T, sess *mcp.ClientSession, tool string, args map[string]any, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	if res.IsError {
		t.Fatalf("%s: %s", tool, b.String())
	}
	if out != nil {
		if err := json.Unmarshal([]byte(b.String()), out); err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
	}
}
