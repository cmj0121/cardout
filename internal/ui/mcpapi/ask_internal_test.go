package mcpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// callBy is the context of a tool call in sess by agent token id of workspace ws; id 0 is a call
// without an agent token.
func callBy(ws, id int64, sess *mcp.ServerSession) context.Context {
	ctx := context.WithValue(context.Background(), callKey{}, &mcp.CallToolRequest{Session: sess})
	if id == 0 {
		return ctx
	}
	return reqctx.WithToken(ctx, &core.TokenAuth{AgentToken: core.AgentToken{ID: id, Workspace: ws}})
}

// heldAsks counts the questions m holds a slot for.
func heldAsks(m *mcpTools) int64 {
	m.asks.mu.Lock()
	defer m.asks.mu.Unlock()
	return m.asks.held[serverSlots{}]
}

// TestAskCaps: each cap on open questions refuses the one past it with busy, leaves every caller
// outside it alone, and counts nothing for a refused call.
func TestAskCaps(t *testing.T) {
	for name, c := range map[string]struct {
		limit int
		held  func(i int64) context.Context // the i-th question, from 1
		over  context.Context
		other context.Context // not under the full cap; nil when all are
	}{
		"session, no token": {4, func() func(int64) context.Context {
			s := &mcp.ServerSession{}
			return func(int64) context.Context { return callBy(0, 0, s) }
		}(), nil, callBy(0, 0, &mcp.ServerSession{})},
		"token, any session": {4, func(int64) context.Context { return callBy(1, 1, &mcp.ServerSession{}) },
			callBy(1, 1, &mcp.ServerSession{}), callBy(1, 2, &mcp.ServerSession{})},
		"token, another workspace": {4, func(int64) context.Context { return callBy(1, 1, &mcp.ServerSession{}) },
			callBy(1, 1, &mcp.ServerSession{}), callBy(2, 2, &mcp.ServerSession{})},
		"workspace": {16, func(i int64) context.Context { return callBy(1, i, &mcp.ServerSession{}) },
			callBy(1, 99, &mcp.ServerSession{}), callBy(2, 100, &mcp.ServerSession{})},
		"server": {64, func(i int64) context.Context { return callBy(i, i, &mcp.ServerSession{}) },
			callBy(99, 99, &mcp.ServerSession{}), nil},
		"server, no token": {64, func(int64) context.Context { return callBy(0, 0, &mcp.ServerSession{}) },
			callBy(0, 0, &mcp.ServerSession{}), nil},
	} {
		t.Run(name, func(t *testing.T) {
			m := &mcpTools{waiters: new(atomic.Int64)}
			var releases []func()
			for i := range c.limit {
				release, err := m.holdAsk(c.held(int64(i + 1)))
				if err != nil {
					t.Fatalf("question %d of %d = %v", i+1, c.limit, err)
				}
				releases = append(releases, release)
			}
			over := c.over
			if over == nil {
				over = c.held(1)
			}
			if _, err := m.holdAsk(over); core.CodeOf(err) != core.Busy || !strings.Contains(err.Error(), "nothing was written") {
				t.Fatalf("question past the cap = %v, want busy", err)
			}
			if n := heldAsks(m); n != int64(c.limit) {
				t.Fatalf("held %d after a refusal, want %d", n, c.limit)
			}
			if c.other != nil {
				release, err := m.holdAsk(c.other)
				if err != nil {
					t.Fatalf("question of a caller outside the cap = %v", err)
				}
				release()
			}
			// card_wait's slots are counted apart
			free, err := m.holdWaiter(over)
			if err != nil {
				t.Fatalf("card_wait while the questions are at their cap = %v", err)
			}
			free()
			releases[0]()
			release, err := m.holdAsk(over)
			if err != nil {
				t.Fatalf("question after one ended = %v", err)
			}
			release()
			for _, release := range releases[1:] {
				release()
			}
			if len(m.asks.held) != 0 || len(m.waits.held) != 0 {
				t.Fatalf("slots left = %v %v", m.asks.held, m.waits.held)
			}
		})
	}
}

// TestWaitersLeaveQuestionsFree: every card_wait slot taken takes none of the questions'.
func TestWaitersLeaveQuestionsFree(t *testing.T) {
	m := &mcpTools{waiters: new(atomic.Int64)}
	ctx := callBy(0, 0, &mcp.ServerSession{})
	for range maxWaiters {
		if _, err := m.holdWaiter(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.holdWaiter(ctx); core.CodeOf(err) != core.Busy || err.Error() != errTooManyWaiters.Error() {
		t.Fatalf("card_wait past its cap = %v", err)
	}
	if _, err := m.holdAsk(ctx); err != nil {
		t.Fatalf("question while card_wait is at its cap = %v", err)
	}
}

// TestCardWaitCapsUnchanged: card_wait's limits are 16, 8 and 4.
func TestCardWaitCapsUnchanged(t *testing.T) {
	if maxWaiters != 16 || maxWorkspaceWaiters != 8 || maxTokenWaiters != 4 {
		t.Fatalf("card_wait caps = %d/%d/%d, want 16/8/4", maxWaiters, maxWorkspaceWaiters, maxTokenWaiters)
	}
}

// editStore previews and writes an edit of several pages from memory; preview, when set, runs first.
type editStore struct {
	store.Store
	preview func() error
	edits   atomic.Int64
}

func (s *editStore) ResolveKey(_ context.Context, key, _ string) (string, error) { return key, nil }

func (s *editStore) PreviewEdit(context.Context, string, core.TextPatch) (core.CardEdit, error) {
	if s.preview != nil {
		if err := s.preview(); err != nil {
			return core.CardEdit{}, err
		}
	}
	return core.CardEdit{Before: core.CardText{Subject: "old"}, After: core.CardText{Subject: "new", Summary: strings.Repeat("line\n", 30)}}, nil
}

func (s *editStore) EditCard(_ context.Context, key string, _ core.CardEdit, _ core.Actor) (core.Card, error) {
	s.edits.Add(1)
	return core.Card{Key: key}, nil
}

// TestAskSlotGivenBack: however a card_edit ends, its one slot is held while the store reads the card
// and the user is asked every page, and is free again after it.
func TestAskSlotGivenBack(t *testing.T) {
	type env struct {
		m      *mcpTools
		sess   *mcp.ClientSession
		cancel context.CancelFunc // of the call
	}
	reply := func(action string) func(env) (*mcp.ElicitResult, error) {
		return func(env) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: action, Content: map[string]any{tickField: true}}, nil
		}
	}
	for name, c := range map[string]struct {
		answer  func(env) (*mcp.ElicitResult, error) // nil never answers
		onAsk   func(env)
		preview error
		timeout time.Duration
		writes  int64
	}{
		"accept":       {answer: reply("accept"), writes: 1},
		"decline":      {answer: reply("decline")},
		"cancel":       {answer: reply("cancel")},
		"client error": {answer: func(env) (*mcp.ElicitResult, error) { return nil, errors.New("boom") }},
		"timeout":      {timeout: 500 * time.Millisecond},
		"drain":        {onAsk: func(e env) { e.m.drain.Start() }},
		"call ended":   {onAsk: func(e env) { e.cancel() }},
		"store error":  {preview: errors.New("no such card")},
	} {
		t.Run(name, func(t *testing.T) {
			if c.timeout > 0 {
				old := askTimeout
				askTimeout = c.timeout
				t.Cleanup(func() { askTimeout = old })
			}
			var e env
			st := &editStore{}
			e.m = &mcpTools{st: st, logger: zerolog.Nop(), drain: &reqctx.Drain{}, waiters: new(atomic.Int64)}
			var early atomic.Int64
			st.preview = func() error { early.Store(heldAsks(e.m)); return c.preview }
			s := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, nil)
			e.m.cardTools(s)
			srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
			t.Cleanup(srv.Close)
			over := make(chan struct{})
			var asking, pages atomic.Int64
			client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ClientOptions{
				ElicitationHandler: func(ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					asking.Store(max(asking.Load(), heldAsks(e.m)))
					pages.Add(1)
					if c.onAsk != nil {
						c.onAsk(e)
					}
					if c.answer != nil {
						return c.answer(e)
					}
					select {
					case <-over:
					case <-ctx.Done():
					}
					return nil, errors.New("too late")
				},
			})
			var err error
			if e.sess, err = client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = e.sess.Close() }()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			e.cancel = cancel
			_, _ = e.sess.CallTool(ctx, &mcp.CallToolParams{Name: "card_edit", Arguments: map[string]any{"agent": "a", "key": apptest.KeyA(1), "subject": "new"}})
			// the user is still at the question while the slot comes back
			for end := time.Now().Add(5 * time.Second); heldAsks(e.m) != 0; time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("slots still held = %d", heldAsks(e.m))
				}
			}
			close(over)
			if early.Load() != 1 || c.preview == nil && asking.Load() != 1 {
				t.Errorf("held %d while reading the card and %d while asking, want 1 and 1", early.Load(), asking.Load())
			}
			if n := pages.Load(); c.writes > 0 && n < 2 {
				t.Errorf("asked %d pages, want several", n)
			}
			if n := st.edits.Load(); n != c.writes {
				t.Errorf("wrote %d times, want %d", n, c.writes)
			}
			if len(e.m.asks.held) != 0 {
				t.Errorf("slots left = %v", e.m.asks.held)
			}
		})
	}

	t.Run("panic", func(t *testing.T) {
		m := &mcpTools{st: &editStore{preview: func() error { panic("boom") }}, drain: &reqctx.Drain{}}
		func() {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			_, _ = m.editCard(callBy(1, 1, &mcp.ServerSession{}), cardEditIn{Agent: "a", Key: apptest.KeyA(1)})
		}()
		if len(m.asks.held) != 0 {
			t.Errorf("slots left = %v", m.asks.held)
		}
	})
}

// TestAgentActorHiddenCharacters: a name with a character that does not show, or reorders what
// does, is refused by its code point; plain ones, spaces and slashes are not.
func TestAgentActorHiddenCharacters(t *testing.T) {
	for name, point := range map[string]string{
		"claude\u200b": "U+200B", "cl\u202eaude": "U+202E", "a\u2066b": "U+2066", "a\nb": "U+000A", "a\tb": "U+0009",
		"a\x00b": "U+0000", "a\x1b[2Jb": "U+001B", "a\u00a0b": "U+00A0", "\ufeffclaude": "U+FEFF", "a\U000e0041": "U+E0041",
	} {
		if _, err := agentActor(name); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), point) {
			t.Errorf("agentActor(%q) = %v, want invalid naming %s", name, err, point)
		}
	}
	for name, want := range map[string]string{
		"claude": "claude", " claude \n": "claude", "claude / worker 2": "claude / worker 2", "codex-5.1_x": "codex-5.1_x", "代理 é": "代理 é",
	} {
		if by, err := agentActor(name); err != nil || by.Name != want {
			t.Errorf("agentActor(%q) = %q, %v; want %q", name, by.Name, err, want)
		}
	}
}
