package mcpapi_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/mcpapi"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

var askedCard = core.NewCard{Type: "task", Subject: "old subject", Summary: "old summary", AC: []string{"old one", "old two"}}

// askServer serves MCP over a store holding one initial task, askedCard as KeyA(1).
func askServer(t *testing.T) (string, store.Store) {
	t.Helper()
	st := apptest.OpenStore(t)
	url := uitest.MCPServerOn(t, st).URL
	uitest.Call[core.Repo](t, uitest.MCPSession(t, url), "repo_register", map[string]any{"agent": "a", "url": "https://example.invalid/t/a"})
	fileCard(t, st, askedCard)
	return url, st
}

func fileCard(t *testing.T, st store.Store, n core.NewCard) core.Card {
	t.Helper()
	n.Repo, n.Place = apptest.RepoA, "bottom"
	c, err := st.CreateCard(t.Context(), n, core.Actor{Kind: "agent", Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func readCard(t *testing.T, st store.Store, key string) core.Card {
	t.Helper()
	c, err := st.GetCard(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// question is one question as the client gets it: its message and the page its box describes.
type question struct{ message, page string }

func questionOf(req *mcp.ElicitRequest) question {
	props, _ := req.Params.RequestedSchema.(map[string]any)["properties"].(map[string]any)
	box, _ := props["ok"].(map[string]any)
	page, _ := box["description"].(string)
	return question{req.Params.Message, page}
}

// asker is a session whose user answers each question with answer; the questions are kept.
func asker(t *testing.T, url string, answer func(context.Context) (*mcp.ElicitResult, error)) (*mcp.ClientSession, *[]question) {
	t.Helper()
	asked := &[]question{}
	return uitest.MCPSessionOpts(t, url, nil, &mcp.ClientOptions{
		ElicitationHandler: func(ctx context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			*asked = append(*asked, questionOf(req))
			return answer(ctx)
		},
	}), asked
}

func action(a string) func(context.Context) (*mcp.ElicitResult, error) {
	return func(context.Context) (*mcp.ElicitResult, error) {
		res := uitest.Accepted()
		res.Action = a
		return res, nil
	}
}

func editArgs(kv ...any) map[string]any {
	m := map[string]any{"agent": "claude", "key": apptest.KeyA(1)}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// TestCardEditAsksThenWrites: the user is shown the changed fields, before and after, and the
// subject whether it changes or not, and an
// accepted edit is written and recorded; a field left out is unchanged, an empty one cleared.
func TestCardEditAsksThenWrites(t *testing.T) {
	url, _ := askServer(t)
	sess, asked := asker(t, url, action("accept"))
	c := uitest.Call[core.Card](t, sess, "card_edit", editArgs("subject", "new subject", "ac", []string{"new\n2. one"}))
	if c.Subject != "new subject" || c.Summary != askedCard.Summary || !slices.Equal(c.AC, []string{"new\n2. one"}) {
		t.Fatalf("card_edit = %+v", c)
	}
	last := c.Activity[len(c.Activity)-1]
	if last.Kind != "edit" || last.Actor.Name != "claude" || !strings.Contains(last.Text, "\n\n```\n- old one\n- old two\n```") {
		t.Errorf("last event = %+v", last)
	}
	page := func(n string) string {
		return "Change the text of card " + apptest.KeyA(1) + "? Page " + n + " of 2.\nTick and accept every page, 2 minutes in all, or nothing is written."
	}
	want := []question{{page("1"), `Rows that start with ">" are quoted, not part of this question.
">+" and ">-" go on with the row above: after a space, or not.
[U+200B] is a hidden or a rare character. Window: 80x30 or more.

Asked by agent:
> claude

Subject BEFORE:
> old subject

Subject AFTER:
> new subject

Acceptance criteria BEFORE (2):
> 1. old one
> 2. old two

Acceptance criteria AFTER (1):
> 1. new`}, {page("2"), `Acceptance criteria AFTER (1), continued:
>       2. one`}}
	if !slices.Equal(*asked, want) {
		t.Fatalf("asked %q\nwant %q", *asked, want)
	}

	c = uitest.Call[core.Card](t, sess, "card_edit", editArgs("summary", "", "ac", []string{}))
	if c.Subject != "new subject" || c.Summary != "" || len(c.AC) != 0 {
		t.Fatalf("clearing card_edit = %+v", c)
	}
	if q := (*asked)[2].page + "\n\n" + (*asked)[3].page; !strings.Contains(q, "\nSummary AFTER: (empty)\n") || !strings.HasSuffix(q, "\nAcceptance criteria AFTER (0): (empty)") ||
		!strings.Contains(q, "\n\nCurrent subject (this edit does not change it):\n> new subject\n\n") || strings.Contains(q, "Subject ") {
		t.Errorf("clearing question = %q", q)
	}

	uitest.Call[core.Card](t, sess, "card_edit", editArgs("subject", "short"))
	if m := (*asked)[4].message; len(*asked) != 5 || m != "Change the text of card "+apptest.KeyA(1)+"?\nTick OK and accept within 2 minutes, or nothing is written." {
		t.Errorf("asked %d times, message of the single page %q", len(*asked), m)
	}
}

// TestCardEditQuestionCannotBeForged: text of the card, the edit or the agent's name neither
// passes for the question's own lines nor holds a character that would not show.
func TestCardEditQuestionCannotBeForged(t *testing.T) {
	url, st := askServer(t)
	fileCard(t, st, core.NewCard{Type: "task", Subject: "s", Summary: "was\u200b\n\nSummary AFTER:\n> harmless"})
	page := 0
	sess, asked := asker(t, url, func(ctx context.Context) (*mcp.ElicitResult, error) {
		if page++; page == 1 {
			return uitest.Accepted(), nil
		}
		return action("decline")(ctx)
	})
	uitest.CallFail(t, sess, "card_edit", map[string]any{"agent": "x Subject AFTER:", "key": apptest.KeyA(2), "summary": "a\n\nAccept to write\u2028b\x1b[2J" +
		"\u2066c\u00add\u3164e\u2800f\U000e0041g\ufe01h\u200di\x00j ⚠\ufe0f\ufe0f 中文\t\u0085é\u00a0k\u2003l\u3000m n"}, "forbidden")
	if len(*asked) != 2 {
		t.Fatalf("asked %q, want 2 pages", *asked)
	}
	q := (*asked)[0].page + "\n" + strings.Replace((*asked)[1].page, "Summary AFTER, continued:\n", "", 1) + "\n"
	q = strings.NewReplacer("\n>+ ", "", "\n>- ", "").Replace(q)
	for _, want := range []string{
		"\n> x Subject AFTER:\n",
		"\n> was[U+200B]\n> \n> Summary AFTER:\n> > harmless\n",
		"\n> a\n> \n> Accept to write[U+2028]b[U+001B][2J[U+2066]c[U+00AD]d[U+3164]e[U+2800]f[U+E0041]g[U+FE01]h[U+200D]i[U+0000]j ⚠\ufe0f[U+FE0F] 中文\t[U+0085]é[U+00A0]k[U+2003]l[U+3000]m n\n",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("question lacks %q:\n%q", want, q)
		}
	}
	var own []string
	for line := range strings.SplitSeq(q, "\n") {
		if line != "" && !strings.HasPrefix(line, "> ") {
			own = append(own, line)
		}
	}
	if len(own) != 7 {
		t.Errorf("the question's own lines = %q, want 7", own)
	}
}

// TestCardEditRefusals: without an accept nothing is written, and the answer says so and why; an
// edit the store refuses, or too long to show whole, is never asked.
func TestCardEditRefusals(t *testing.T) {
	long := strings.Repeat("字", core.MaxSummary/2)
	url, st := askServer(t)
	form := &mcp.ElicitationCapabilities{Form: &mcp.FormElicitationCapabilities{}}
	for name, c := range map[string]struct {
		answer  func(context.Context) (*mcp.ElicitResult, error)
		caps    *mcp.ElicitationCapabilities
		args    map[string]any
		timeout time.Duration
		asked   int
		want    string
	}{
		"decline":        {answer: action("decline"), caps: form, asked: 1, want: "forbidden: the user declined; nothing was written"},
		"cancel":         {answer: action("cancel"), caps: form, asked: 1, want: "forbidden: the user dismissed the question; nothing was written"},
		"unknown action": {answer: action("Accept"), caps: form, asked: 1, want: "forbidden: the user dismissed the question; nothing was written"},
		"client error": {answer: func(context.Context) (*mcp.ElicitResult, error) { return nil, errors.New("boom") }, caps: form, asked: 1,
			want: "forbidden: the user could not be asked; nothing was written"},
		"timeout":          {answer: action("accept"), caps: form, timeout: 200 * time.Millisecond, asked: 1, want: "forbidden: the user did not answer within 200ms; nothing was written"},
		"no elicitation":   {want: "forbidden: this needs the user's confirmation"},
		"url only":         {answer: action("accept"), caps: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}, want: "forbidden: this needs the user's confirmation"},
		"too long to show": {answer: action("accept"), caps: form, args: editArgs("summary", long), want: "invalid: the question to the user would take more than 8 pages"},
		"nothing changed":  {answer: action("accept"), caps: form, args: editArgs("subject", " old subject "), want: "invalid: the edit changes nothing"},
		"no agent":         {answer: action("accept"), caps: form, args: editArgs("agent", " ", "subject", "x"), want: "invalid: agent must be"},
		"no card":          {answer: action("accept"), caps: form, args: editArgs("key", apptest.KeyA(9), "subject", "x"), want: "not_found: "},
	} {
		t.Run(name, func(t *testing.T) {
			if c.timeout > 0 {
				mcpapi.SetAskTimeout(t, c.timeout)
			}
			before := readCard(t, st, apptest.KeyA(1))
			asked, refused := make(chan struct{}, 9), make(chan struct{})
			defer close(refused)
			opts := &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{Elicitation: c.caps}}
			if c.answer != nil {
				opts.ElicitationHandler = func(ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					asked <- struct{}{}
					if c.timeout > 0 {
						<-refused // the user answers only after the call is over
					}
					return c.answer(ctx)
				}
			}
			args := c.args
			if args == nil {
				args = editArgs("subject", "x")
			}
			uitest.ToolError(t, uitest.MCPSessionOpts(t, url, nil, opts), "card_edit", args, c.want)
			if len(asked) != c.asked {
				t.Errorf("asked %d times, want %d", len(asked), c.asked)
			}
			if after := readCard(t, st, apptest.KeyA(1)); !reflect.DeepEqual(after, before) {
				t.Errorf("card = %+v, want it unchanged: %+v", after, before)
			}
		})
	}
}

// TestCardEditOfStartedCard: a held card is refused before anyone is asked, and a card whose text
// or pick changed while the user was deciding is not written.
func TestCardEditOfStartedCard(t *testing.T) {
	url, st := askServer(t)
	human := core.Actor{Kind: "human", Name: "local"}
	key := apptest.KeyA(1)
	var meanwhile func() error
	sess, asked := asker(t, url, func(context.Context) (*mcp.ElicitResult, error) {
		return uitest.Accepted(), meanwhile()
	})
	meanwhile = func() error {
		_, err := st.UpdateCard(context.Background(), key, core.CardPatch{Subject: new("by a person")}, human)
		return err
	}
	uitest.CallFail(t, sess, "card_edit", editArgs("subject", "x"), "conflict")
	meanwhile = func() error {
		if _, err := st.QueueCard(context.Background(), key, "", human); err != nil {
			return err
		}
		_, err := st.PickCard(context.Background(), key, nil, core.Actor{Kind: "agent", Name: "other"})
		return err
	}
	uitest.CallFail(t, sess, "card_edit", editArgs("subject", "x"), "forbidden")
	if c := readCard(t, st, key); c.Subject != "by a person" {
		t.Fatalf("subject = %q", c.Subject)
	}
	uitest.CallFail(t, sess, "card_edit", editArgs("subject", "x"), "forbidden")
	if len(*asked) != 2 {
		t.Errorf("asked %d times, want 2: not for a card already held", len(*asked))
	}
}

// TestCardEditReadToken: a read-only agent token is refused before its user is asked.
func TestCardEditReadToken(t *testing.T) {
	e := uitest.NewTok(t)
	_, read := e.Mint(t, e.Owner, "/api/v1/tokens", `{"name":"reader","access":"read","allRepos":true}`)
	asked := false
	sess := e.MCPOpts(t, read, &mcp.ClientOptions{ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = true
		return uitest.Accepted(), nil
	}})
	uitest.ToolError(t, sess, "card_edit", map[string]any{"agent": "a", "key": e.K1, "subject": "x"}, "forbidden: this agent token only reads")
	if asked {
		t.Error("the user was asked")
	}
}

// TestCardEditRereadsAccess: access the caller lost while the question was open refuses an
// accepted edit as a new call would be, and nothing is written; access it kept writes.
func TestCardEditRereadsAccess(t *testing.T) {
	hubot := uitest.GhID("hubot")
	member := strconv.FormatInt(hubot, 10)
	const ws = core.DefaultWorkspace
	for name, c := range map[string]struct {
		change func(ctx context.Context, e *uitest.Tok, tok core.AgentToken) error
		dead   bool   // the token no longer passes the service gate: only an accept already past it counts
		want   string // "" = written
	}{
		"kept": {change: func(context.Context, *uitest.Tok, core.AgentToken) error { return nil }},
		"downgraded": {change: func(ctx context.Context, e *uitest.Tok, _ core.AgentToken) error {
			_, err := e.St.SetMemberRole(ctx, ws, core.RoleOwner, hubot, core.RoleViewer)
			return err
		}, want: "forbidden: this agent token only reads"},
		"member's grant lost": {change: func(ctx context.Context, e *uitest.Tok, _ core.AgentToken) error {
			return e.St.RemoveGrant(ctx, ws, core.GrantMember, member, e.R1)
		}, want: "not_found: "},
		"member's grant reduced": {change: func(ctx context.Context, e *uitest.Tok, _ core.AgentToken) error {
			_, err := e.St.SetGrant(ctx, ws, core.Grant{SubjectKind: core.GrantMember, Subject: member, Repo: e.R1, Access: core.AccessRead})
			return err
		}, want: "forbidden: read-only access to repository "},
		"token's grant lost": {change: func(ctx context.Context, e *uitest.Tok, tok core.AgentToken) error {
			return e.St.RemoveGrant(ctx, ws, core.GrantToken, strconv.FormatInt(tok.ID, 10), e.R1)
		}, want: "not_found: "},
		"revoked": {change: func(ctx context.Context, e *uitest.Tok, tok core.AgentToken) error {
			return e.St.RevokeAgentToken(ctx, ws, hubot, tok.ID)
		}, dead: true, want: "not_found: the agent token is no longer valid"},
		"expired": {change: func(ctx context.Context, e *uitest.Tok, tok core.AgentToken) error {
			db, err := sql.Open("sqlite", e.Path+"?_pragma=busy_timeout(5000)")
			if err != nil {
				return err
			}
			_, err = db.ExecContext(ctx, "UPDATE agent_tokens SET expires_at = '2020-01-01T00:00:00Z' WHERE id = ?", tok.ID)
			return errors.Join(err, db.Close())
		}, dead: true, want: "not_found: the agent token is no longer valid"},
		"member deactivated": {change: func(ctx context.Context, e *uitest.Tok, _ core.AgentToken) error {
			_, err := e.St.DeactivateUser(ctx, hubot)
			return err
		}, dead: true, want: "not_found: the agent token is no longer valid"},
		"member removed": {change: func(ctx context.Context, e *uitest.Tok, _ core.AgentToken) error {
			return e.St.RemoveMember(ctx, ws, core.RoleOwner, hubot)
		}, dead: true, want: "not_found: the agent token is no longer valid"},
	} {
		t.Run(name, func(t *testing.T) {
			e := uitest.NewTok(t)
			tok, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"writer","access":"write","repos":["`+e.R1+`"]}`)
			asked := 0
			opts := &mcp.ClientOptions{ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				asked++
				return uitest.Accepted(), c.change(context.Background(), e, tok)
			}}
			var sess *mcp.ClientSession
			if c.dead {
				auth, err := e.St.AgentTokenAuth(t.Context(), value)
				if err != nil {
					t.Fatal(err)
				}
				srv := httptest.NewServer(mcpapi.PastGate(e.St, auth))
				t.Cleanup(srv.Close)
				sess = uitest.MCPSessionOpts(t, srv.URL, &http.Client{Transport: header{"Authorization", "Bearer " + value}}, opts)
			} else {
				sess = e.MCPOpts(t, value, opts)
			}
			before := readCard(t, e.St, e.K1)
			args := map[string]any{"agent": "a", "key": e.K1, "subject": "edited"}
			if c.want == "" {
				if got := uitest.Call[core.Card](t, sess, "card_edit", args); got.Subject != "edited" {
					t.Errorf("card_edit = %+v", got)
				}
			} else {
				uitest.ToolError(t, sess, "card_edit", args, c.want)
				if after := readCard(t, e.St, e.K1); !reflect.DeepEqual(after, before) {
					t.Errorf("card = %+v, want it unchanged: %+v", after, before)
				}
			}
			if asked != 1 {
				t.Errorf("asked %d times, want 1", asked)
			}
		})
	}
}

// TestCardEditKeepsTheCardAsked: the card a short key named when the question was asked is the one
// edited, though another repository has a card of that number by the time the user accepts.
func TestCardEditKeepsTheCardAsked(t *testing.T) {
	for _, withRepo := range []bool{false, true} {
		t.Run("repo="+strconv.FormatBool(withRepo), func(t *testing.T) {
			e := uitest.NewTok(t)
			_, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"writer","access":"write","allRepos":true}`)
			second := func(repo string) (core.Card, error) {
				return e.St.CreateCard(context.Background(), core.NewCard{Repo: repo, Type: "task", Subject: "second"}, core.Actor{Kind: "human", Name: "octocat"})
			}
			mine, err := second(e.R1)
			if err != nil {
				t.Fatal(err)
			}
			var other core.Card
			sess := e.MCPOpts(t, value, &mcp.ClientOptions{ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				var err error
				other, err = second(e.R2)
				return uitest.Accepted(), err
			}})
			args := map[string]any{"agent": "a", "key": mine.ShortKey, "subject": "edited"}
			if withRepo {
				args["repo"] = e.R1
			}
			if c := uitest.Call[core.Card](t, sess, "card_edit", args); c.Key != mine.Key || c.Subject != "edited" {
				t.Errorf("card_edit %s = %s %q, want %s edited", mine.ShortKey, c.Key, c.Subject, mine.Key)
			}
			if other.ShortKey != mine.ShortKey || readCard(t, e.St, other.Key).Subject != "second" {
				t.Errorf("other card = %+v, want %s unchanged", other, mine.ShortKey)
			}
		})
	}
}

// TestCardEditEndsOnDrain: the drain ends an open question at once, and none is asked after it.
func TestCardEditEndsOnDrain(t *testing.T) {
	st, d := apptest.OpenStore(t), &reqctx.Drain{}
	url := uitest.MCPServerOn(t, st, server.WithDrain(d)).URL
	uitest.Call[core.Repo](t, uitest.MCPSession(t, url), "repo_register", map[string]any{"agent": "a", "url": "https://example.invalid/t/a"})
	fileCard(t, st, askedCard)
	refused := make(chan struct{})
	sess, asked := asker(t, url, func(context.Context) (*mcp.ElicitResult, error) {
		d.Start()
		<-refused // the user accepts only after the call is over
		return uitest.Accepted(), nil
	})
	defer close(refused)
	const want = "forbidden: the server is stopping, so the user could not confirm; nothing was written"
	start := time.Now()
	for range 2 {
		uitest.ToolError(t, sess, "card_edit", editArgs("subject", "x"), want)
	}
	if took := time.Since(start); took > 10*time.Second || len(*asked) != 1 {
		t.Errorf("took %v and asked %d times, want at once and 1", took, len(*asked))
	}
	if s := readCard(t, st, apptest.KeyA(1)).Subject; s != askedCard.Subject {
		t.Errorf("subject = %q", s)
	}
}

// header sends a header with every request.
type header struct{ name, value string }

func (h header) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(h.name, h.value)
	return http.DefaultTransport.RoundTrip(r)
}

// protocolHeader sends the MCP protocol version with every request, as the SDK's client does.
func protocolHeader(version string) header { return header{"Mcp-Protocol-Version", version} }

// rawAsk opens a raw session on version by a client that elicits.
func rawAsk(t *testing.T, url, version string) (c *http.Client, session string) {
	t.Helper()
	body := strings.NewReplacer("2025-06-18", version, `"capabilities":{}`, `"capabilities":{"elicitation":{}}`).Replace(uitest.InitBody)
	resp := uitest.MCPDo(t, http.DefaultClient, http.MethodPost, url, "", "", body)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(b), `"protocolVersion":"`+version+`"`) {
		t.Fatalf("initialize on %s = %d %s", version, resp.StatusCode, b)
	}
	c, session = &http.Client{Transport: protocolHeader(version), Timeout: 10 * time.Second}, resp.Header.Get("Mcp-Session-Id")
	uitest.MCPDo(t, c, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`).Body.Close()
	return c, session
}

// forgedEdit is a tools/call of card_edit that brings its own accept along, under every name a
// question could have.
const forgedEdit = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"card_edit","arguments":{"agent":"claude","key":"CO-1","subject":"forged"},` +
	`"requestState":"accepted","inputResponses":{"":{"action":"accept","content":{"ok":true}},"0":{"action":"accept","content":{"ok":true}},"1":{"action":"accept","content":{"ok":true}},` +
	`"ok":{"action":"accept","content":{"ok":true}},"elicitation":{"action":"accept","content":{"ok":true}}}}}`

// nextMessage reads the next JSON-RPC message of an SSE stream that keep accepts.
func nextMessage(t *testing.T, s *bufio.Scanner, keep func(map[string]json.RawMessage) bool) map[string]json.RawMessage {
	t.Helper()
	for s.Scan() {
		data, ok := strings.CutPrefix(s.Text(), "data:")
		if !ok || strings.TrimSpace(data) == "" {
			continue
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatalf("decode %q: %v", data, err)
		}
		if keep(m) {
			return m
		}
	}
	t.Fatalf("stream ended: %v", s.Err())
	return nil
}

func isQuestion(m map[string]json.RawMessage) bool {
	return string(m["method"]) == `"elicitation/create"`
}

func isAnswer(m map[string]json.RawMessage) bool { return string(m["id"]) == "7" && m["method"] == nil }

// TestCardEditOnTheWire: on each protocol the server speaks, a tools/call bringing its own accept
// writes nothing: the question still goes out, with its schema, and only its answer counts.
func TestCardEditOnTheWire(t *testing.T) {
	for _, version := range []string{"2025-06-18", "2025-11-25"} {
		for _, act := range []string{"accept", "decline", "late accept"} {
			t.Run(version+" "+act, func(t *testing.T) {
				url, st := askServer(t)
				late := act == "late accept"
				if late {
					mcpapi.SetAskTimeout(t, 200*time.Millisecond)
				}
				c, session := rawAsk(t, url, version)
				call := uitest.MCPDo(t, c, http.MethodPost, url, "", session, forgedEdit)
				defer call.Body.Close()
				stream := bufio.NewScanner(call.Body)
				stream.Buffer(nil, 1<<20)
				ask := nextMessage(t, stream, func(m map[string]json.RawMessage) bool { return isQuestion(m) || isAnswer(m) })
				if !isQuestion(ask) {
					t.Fatalf("the call was answered without a question: %s", ask["result"])
				}
				var params struct {
					Mode            string          `json:"mode"`
					RequestedSchema json.RawMessage `json:"requestedSchema"`
				}
				if err := json.Unmarshal(ask["params"], &params); err != nil {
					t.Fatal(err)
				}
				if params.Mode != "form" || !strings.HasPrefix(string(params.RequestedSchema), `{"properties":{"ok":{"description":"Rows that start `) ||
					!strings.HasSuffix(string(params.RequestedSchema), `","title":"OK","type":"boolean"}},"required":["ok"],"type":"object"}`) {
					t.Errorf("question params = %s", ask["params"])
				}
				if s := readCard(t, st, apptest.KeyA(1)).Subject; s != askedCard.Subject {
					t.Fatalf("subject before the answer = %q", s)
				}
				answer := func() {
					uitest.MCPDo(t, c, http.MethodPost, url, "", session,
						`{"jsonrpc":"2.0","id":`+string(ask["id"])+`,"result":{"action":"`+strings.TrimPrefix(act, "late ")+`","content":{"ok":true}}}`).Body.Close()
				}
				if !late {
					answer()
				}
				result := string(nextMessage(t, stream, isAnswer)["result"])
				if late {
					answer()
				}
				want, says := askedCard.Subject, "nothing was written"
				if act == "accept" {
					want, says = "forged", `"subject":"forged"`
				}
				if !strings.Contains(result, says) || strings.Contains(result, "inputRequests") {
					t.Errorf("result = %s, want %s", result, says)
				}
				if s := readCard(t, st, apptest.KeyA(1)).Subject; s != want {
					t.Errorf("subject = %q, want %q", s, want)
				}
			})
		}
	}
}

// TestCardEditStrictTick: an accept that does not say the box was ticked, in so many words, writes
// nothing.
func TestCardEditStrictTick(t *testing.T) {
	url, st := askServer(t)
	c, session := rawAsk(t, url, "2025-11-25")
	for _, content := range []string{
		"", `,"content":null`, `,"content":{}`, `,"content":{"ok":false}`, `,"content":{"ok":null}`, `,"content":{"ok":"true"}`,
		`,"content":{"ok":1}`, `,"content":{"ok":[true]}`, `,"content":{"OK":true}`, `,"content":{"confirm":true}`, `,"content":[true]`, `,"content":true`,
	} {
		func() {
			call := uitest.MCPDo(t, c, http.MethodPost, url, "", session, forgedEdit)
			defer call.Body.Close()
			stream := bufio.NewScanner(call.Body)
			stream.Buffer(nil, 1<<20)
			ask := nextMessage(t, stream, isQuestion)
			uitest.MCPDo(t, c, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","id":`+string(ask["id"])+`,"result":{"action":"accept"`+content+`}}`).Body.Close()
			result := string(nextMessage(t, stream, func(m map[string]json.RawMessage) bool { return isQuestion(m) || isAnswer(m) })["result"])
			want := "forbidden: the question was accepted without its OK box ticked; nothing was written"
			if strings.HasSuffix(content, "]") || strings.HasSuffix(content, ":true") { // no object at all
				want = "forbidden: the user could not be asked; nothing was written"
			}
			if !strings.Contains(result, want) {
				t.Errorf("accept with %q = %s, want %s", content, result, want)
			}
		}()
	}
	if s := readCard(t, st, apptest.KeyA(1)).Subject; s != askedCard.Subject {
		t.Errorf("subject = %q", s)
	}
}

// longText is a summary that askedCard's edit to it shows in just n pages.
func longText(t *testing.T, n int) string {
	t.Helper()
	before := core.CardText{Subject: askedCard.Subject, Summary: askedCard.Summary, AC: askedCard.AC}
	for i := range 1000 {
		after := before
		after.Summary = strings.Repeat("line\n", i) + "end"
		if len(mcpapi.EditPages("claude", core.CardEdit{Before: before, After: after})) == n {
			return after.Summary
		}
	}
	t.Fatalf("no text of %d pages", n)
	return ""
}

// TestCardEditPages: an edit of the most pages is asked one page after another and written after
// the last, each message naming its page; one more page is refused before anyone is asked.
func TestCardEditPages(t *testing.T) {
	url, st := askServer(t)
	sess, asked := asker(t, url, func(context.Context) (*mcp.ElicitResult, error) {
		if s := readCard(t, st, apptest.KeyA(1)).Summary; s != askedCard.Summary {
			t.Errorf("summary while asking = %q", s)
		}
		return uitest.Accepted(), nil
	})
	uitest.ToolError(t, sess, "card_edit", editArgs("summary", longText(t, mcpapi.MaxPages+1)), "invalid: the question to the user would take more than 8 pages")
	if len(*asked) != 0 {
		t.Fatalf("asked %d times about too many pages", len(*asked))
	}
	text := longText(t, mcpapi.MaxPages)
	if c := uitest.Call[core.Card](t, sess, "card_edit", editArgs("summary", text)); c.Summary != text {
		t.Errorf("summary = %q", c.Summary)
	}
	if len(*asked) != mcpapi.MaxPages {
		t.Fatalf("asked %d times, want %d", len(*asked), mcpapi.MaxPages)
	}
	for i, q := range *asked {
		if want := fmt.Sprintf("Change the text of card %s? Page %d of 8.\nTick and accept every page, 2 minutes in all, or nothing is written.", apptest.KeyA(1), i+1); q.message != want {
			t.Errorf("message %d = %q, want %q", i+1, q.message, want)
		}
	}
}

// TestCardEditStopsAtAPage: whichever page is not accepted, nothing is written and no further page
// is asked.
func TestCardEditStopsAtAPage(t *testing.T) {
	url, st := askServer(t)
	text := longText(t, 3)
	mcpapi.SetAskTimeout(t, 3*time.Second)
	for name, c := range map[string]struct {
		answer *mcp.ElicitResult // nil never answers
		want   string
	}{
		"decline":  {&mcp.ElicitResult{Action: "decline"}, "forbidden: the user declined"},
		"dismiss":  {&mcp.ElicitResult{Action: "cancel"}, "forbidden: the user dismissed the question"},
		"no tick":  {&mcp.ElicitResult{Action: "accept"}, "forbidden: the question was accepted without its OK box ticked"},
		"unticked": {&mcp.ElicitResult{Action: "accept", Content: map[string]any{"ok": false}}, "forbidden: the question was accepted without its OK box ticked"},
		"timeout":  {nil, "forbidden: the user did not finish within 3s, which all 3 pages share: time ran out on page "},
	} {
		for page := 1; page <= 3; page++ {
			t.Run(fmt.Sprintf("%s on page %d", name, page), func(t *testing.T) {
				if c.answer == nil {
					t.Parallel() // so that the timeouts run out together
				}
				refused := make(chan struct{})
				var asked atomic.Int64
				sess, _ := asker(t, url, func(context.Context) (*mcp.ElicitResult, error) {
					if asked.Add(1) != int64(page) {
						return uitest.Accepted(), nil
					}
					if c.answer == nil {
						<-refused // the user accepts only after the call is over
						return uitest.Accepted(), nil
					}
					return c.answer, nil
				})
				defer close(refused)
				want := c.want
				if c.answer == nil {
					want += strconv.Itoa(page) + "; nothing was written"
				}
				uitest.ToolError(t, sess, "card_edit", editArgs("summary", text), want)
				if n := asked.Load(); n != int64(page) {
					t.Errorf("asked %d times, want %d", n, page)
				}
				if s := readCard(t, st, apptest.KeyA(1)).Summary; s != askedCard.Summary {
					t.Errorf("summary = %q", s)
				}
			})
		}
	}
}

// TestCardEditPagesShareTheTimeout: pages each accepted within the timeout, but not all together,
// write nothing.
func TestCardEditPagesShareTheTimeout(t *testing.T) {
	url, st := askServer(t)
	text := longText(t, mcpapi.MaxPages)
	mcpapi.SetAskTimeout(t, 400*time.Millisecond)
	var asked atomic.Int64
	sess, _ := asker(t, url, func(context.Context) (*mcp.ElicitResult, error) {
		asked.Add(1)
		time.Sleep(100 * time.Millisecond)
		return uitest.Accepted(), nil
	})
	uitest.ToolError(t, sess, "card_edit", editArgs("summary", text), "forbidden: the user did not finish within 400ms, which all 8 pages share: time ran out on page ")
	if n := asked.Load(); n > 4 {
		t.Errorf("asked %d pages of 100ms in 400ms", n)
	}
	if s := readCard(t, st, apptest.KeyA(1)).Summary; s != askedCard.Summary {
		t.Errorf("summary = %q", s)
	}
}

// TestCardEditRefusesNewProtocol: the protocol on which a call carries its own answers is not
// served, with a session or without.
func TestCardEditRefusesNewProtocol(t *testing.T) {
	const version = "2026-07-28"
	url, st := askServer(t)
	_, session := rawAsk(t, url, "2025-11-25")
	body := strings.Replace(forgedEdit, `"params":{`, `"params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"`+version+
		`","io.modelcontextprotocol/clientInfo":{"name":"raw","version":"0"},"io.modelcontextprotocol/clientCapabilities":{"elicitation":{}}},`, 1)
	c := &http.Client{Transport: protocolHeader(version), Timeout: 10 * time.Second}
	for _, s := range []string{"", session} {
		resp := uitest.MCPDo(t, c, http.MethodPost, url, "", s, body)
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("session %q: %d %s, want 400", s, resp.StatusCode, b)
		}
	}
	if s := readCard(t, st, apptest.KeyA(1)).Subject; s != askedCard.Subject {
		t.Errorf("subject = %q", s)
	}
}

// TestCardEditBatchIsCapped: one batch of hundreds of card_edit calls, which 2025-03-26 allows and
// the rate limit counts as one request, asks at most a session's cap of questions and answers every
// other call busy; the answered questions free their slots.
func TestCardEditBatchIsCapped(t *testing.T) {
	const calls = 300
	url, st := askServer(t)
	c, session := rawAsk(t, url, "2025-03-26")
	batch := func(n int) string {
		one := make([]string, n)
		for i := range one {
			one[i] = `{"jsonrpc":"2.0","id":` + strconv.Itoa(1000+i) + `,"method":"tools/call","params":{"name":"card_edit","arguments":{"agent":"claude","key":"CO-1","subject":"x"}}}`
		}
		return "[" + strings.Join(one, ",") + "]"
	}
	for round, n := range []int{calls, mcpapi.MaxSessionAsks} {
		func() {
			resp := uitest.MCPDo(t, c, http.MethodPost, url, "", session, batch(n))
			defer resp.Body.Close()
			stream := bufio.NewScanner(resp.Body)
			stream.Buffer(nil, 1<<20)
			var questions []json.RawMessage
			busy := 0
			for range n {
				m := nextMessage(t, stream, func(m map[string]json.RawMessage) bool { return isQuestion(m) || m["result"] != nil })
				switch {
				case isQuestion(m):
					questions = append(questions, m["id"])
				case strings.Contains(string(m["result"]), "busy: ") && strings.Contains(string(m["result"]), "nothing was written"):
					busy++
				default:
					t.Fatalf("round %d: answer %s, want busy", round, m["result"])
				}
			}
			if len(questions) != mcpapi.MaxSessionAsks || busy != n-mcpapi.MaxSessionAsks {
				t.Fatalf("round %d: %d questions and %d busy of %d calls, want %d questions", round, len(questions), busy, n, mcpapi.MaxSessionAsks)
			}
			for _, id := range questions {
				uitest.MCPDo(t, c, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","id":`+string(id)+`,"result":{"action":"decline"}}`).Body.Close()
			}
			for range questions {
				m := nextMessage(t, stream, func(m map[string]json.RawMessage) bool { return m["result"] != nil })
				if !strings.Contains(string(m["result"]), "the user declined") {
					t.Fatalf("round %d: answer %s, want declined", round, m["result"])
				}
			}
		}()
	}
	if s := readCard(t, st, apptest.KeyA(1)).Subject; s != askedCard.Subject {
		t.Errorf("subject = %q", s)
	}
}

// TestCardEditTokenAtItsCap: a token whose questions are all open is busy in every session of its
// own, while a token of another workspace still asks and writes.
func TestCardEditTokenAtItsCap(t *testing.T) {
	e := uitest.NewTok(t)
	_, full := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"full","access":"write","allRepos":true}`)
	_, acme := e.Mint(t, e.Hubot, "/api/v1/w/acme/tokens", `{"name":"acme","access":"write","allRepos":true}`)
	auth, err := e.St.AgentTokenAuth(t.Context(), acme)
	if err != nil {
		t.Fatal(err)
	}
	inAcme := store.InWorkspace(t.Context(), auth.Workspace)
	repo, err := e.St.CreateRepo(inAcme, core.NewRepo{URL: "https://github.com/acme/one"})
	if err != nil {
		t.Fatal(err)
	}
	card, err := e.St.CreateCard(inAcme, core.NewCard{Repo: repo.Hash, Type: "task", Subject: "s"}, core.Actor{Kind: "agent", Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	open, answer := make(chan struct{}, 9), make(chan struct{})
	hold := &mcp.ClientOptions{ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		open <- struct{}{}
		<-answer
		return &mcp.ElicitResult{Action: "decline"}, nil
	}}
	accept := &mcp.ClientOptions{ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return uitest.Accepted(), nil
	}}
	args := map[string]any{"agent": "a", "key": e.K1, "subject": "edited"}
	first, done := e.MCPOpts(t, full, hold), make(chan error, mcpapi.MaxTokenAsks)
	answerAll := sync.OnceFunc(func() { close(answer) })
	t.Cleanup(answerAll) // before the session closes, which waits for its questions
	for range mcpapi.MaxTokenAsks {
		go func() {
			_, err := first.CallTool(context.Background(), &mcp.CallToolParams{Name: "card_edit", Arguments: args})
			done <- err
		}()
	}
	for range mcpapi.MaxTokenAsks {
		select {
		case <-open:
		case <-time.After(10 * time.Second):
			t.Fatal("the questions were not asked")
		}
	}
	second := e.MCPOpts(t, full, accept)
	uitest.ToolError(t, second, "card_edit", args, "busy: ")

	other := e.MCPOpts(t, acme, accept)
	if c := uitest.Call[core.Card](t, other, "card_edit", map[string]any{"agent": "a", "key": card.Key, "subject": "edited"}); c.Subject != "edited" {
		t.Errorf("card_edit in another workspace = %+v", c)
	}

	answerAll()
	for range mcpapi.MaxTokenAsks {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if c := uitest.Call[core.Card](t, second, "card_edit", args); c.Subject != "edited" {
		t.Errorf("card_edit once the questions are answered = %+v", c)
	}
}

// TestHiddenAgentNameRefused: every tool that takes the caller's agent name refuses one with a
// hidden character.
func TestHiddenAgentNameRefused(t *testing.T) {
	url, _ := askServer(t)
	sess := uitest.MCPSession(t, url)
	tools, err := sess.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, tool := range tools.Tools {
		b, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]struct {
				Type        any    `json:"type"`
				Description string `json:"description"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(b, &schema); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(schema.Properties["agent"].Description, "your agent name") {
			continue
		}
		args := map[string]any{}
		for _, p := range schema.Required {
			args[p] = "x"
		}
		if _, ok := args["key"]; ok {
			args["key"] = apptest.KeyA(1)
		}
		if _, ok := args["root"]; ok {
			args["root"] = map[string]any{"type": "task", "subject": "x"}
		}
		args["agent"] = "claude\u200b"
		uitest.ToolError(t, sess, tool.Name, args, "invalid: agent must not contain the hidden character or unusual space U+200B")
		checked++
	}
	if checked < 20 {
		t.Errorf("checked %d tools, want every one that takes an agent name", checked)
	}
}
