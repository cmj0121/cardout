// Asking the person behind an MCP tool call: the questions a card_edit puts to them and their answers.

package mcpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// askTimeout bounds the wait for the answers to every page together, below the server's
// writeTimeout; a variable so tests can shorten it.
var askTimeout = 2 * time.Minute

// notWritten ends every refusal of askUser.
const notWritten = "; nothing was written. A person can edit the card on the board"

// The caps on the card_edit calls that wait for their user's answer: server-wide; of agent tokens,
// those of one workspace and of one token; and, whoever calls, those of one MCP session. One request
// may be a batch of thousands of calls, which the rate limit counts as one. More are Busy.
const (
	maxAsks          = 64
	maxWorkspaceAsks = 16
	maxTokenAsks     = 4
	maxSessionAsks   = 4
)

var errTooManyAsks = core.Errorf(core.Busy, "too many questions wait for the user's answer; nothing was written. Try again once an open question is answered")

// holdAsk takes a slot for a question to the user behind ctx's call, Busy past a cap; release
// gives it back.
func (m *mcpTools) holdAsk(ctx context.Context) (release func(), err error) {
	caps := callerCaps(ctx, maxAsks, maxWorkspaceAsks, maxTokenAsks)
	if req := callOf(ctx); req != nil && req.Session != nil {
		caps = append(caps, slotCap{req.Session, maxSessionAsks})
	}
	release, ok := m.asks.take(caps...)
	if !ok {
		return nil, errTooManyAsks
	}
	return release, nil
}

// callKey carries, in a tool call's context, its *mcp.CallToolRequest.
type callKey struct{}

// callOf is the call ctx was handed to a tool for; nil without one.
func callOf(ctx context.Context) *mcp.CallToolRequest {
	req, _ := ctx.Value(callKey{}).(*mcp.CallToolRequest)
	return req
}

// askUser asks the person behind ctx's call to accept agent's edit e of the card key, one question
// a page and one after another. It is nil only when they ticked and accepted every page, all before
// askTimeout and before the server drains or stops; the first page not accepted ends it. The
// answers are those the client's session gives to these questions: the call's own InputResponses
// and RequestState are never read, as any caller can fill them in. The caller's access may have
// changed meanwhile: see rescope.
func (m *mcpTools) askUser(ctx context.Context, agent, key string, e core.CardEdit) error {
	req := callOf(ctx)
	if req == nil || req.Session == nil || !asksForms(req.ClientCapabilities()) {
		return core.Errorf(core.Forbidden, "this needs the user's confirmation and this MCP client cannot ask for it (no form elicitation)"+notWritten)
	}
	pages := editPages(agent, e)
	if len(pages) > maxPages {
		return core.Errorf(core.Invalid, "the question to the user would take more than %d pages, the most they are asked to read. "+
			"It shows the old text of each changed field as well as the new: change one field per call, or make the new text shorter"+notWritten, maxPages)
	}
	if m.stopping(ctx) {
		return errStopping
	}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case <-m.drain.Done():
		case <-reqctx.StopDone(ctx):
		case <-ctx.Done():
		}
		cancel()
	}()
	defer func() { cancel(); <-watched }()
	for i, page := range pages {
		if err := m.askPage(ctx, req.Session, key, page, i+1, len(pages)); err != nil {
			return err
		}
	}
	return nil
}

// tickField is the required boolean of a page's form. Its description carries the page: a client
// may show only the first lines of a question's message, and shows a field's description whole.
const tickField = "ok"

// pageMessage is the message of page n of total of an edit of the card key: two lines of the
// server's own words, short enough that Claude Code does not cut them in 80 columns. The 2 minutes
// are askTimeout.
func pageMessage(key string, n, total int) string {
	title := "Change the text of card " + key + "?"
	if total == 1 {
		return title + "\nTick OK and accept within 2 minutes, or nothing is written."
	}
	return fmt.Sprintf("%s Page %d of %d.\nTick and accept every page, 2 minutes in all, or nothing is written.", title, n, total)
}

// askPage puts page n of total to the user of sess; nil only when they ticked its box and accepted it.
func (m *mcpTools) askPage(ctx context.Context, sess *mcp.ServerSession, key, page string, n, total int) error {
	res, err := sess.Elicit(ctx, &mcp.ElicitParams{
		Message: pageMessage(key, n, total),
		RequestedSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{tickField: map[string]any{"type": "boolean", "title": "OK", "description": page}},
			"required":   []string{tickField},
		},
	})
	switch {
	case m.stopping(ctx): // an accept that raced with the stop included
		return errStopping
	case errors.Is(ctx.Err(), context.DeadlineExceeded) && total > 1:
		return core.Errorf(core.Forbidden, "the user did not finish within %s, which all %d pages share: time ran out on page %d"+notWritten, askTimeout, total, n)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return core.Errorf(core.Forbidden, "the user did not answer within %s"+notWritten, askTimeout)
	case ctx.Err() == nil && err != nil && strings.Contains(err.Error(), "does not match requested schema"):
		return errNotTicked // the SDK checks an accept's content; it has no error value for this
	case err != nil || ctx.Err() != nil:
		return core.Errorf(core.Forbidden, "the user could not be asked"+notWritten)
	case res.Action == "accept":
		if ticked, _ := res.Content[tickField].(bool); !ticked {
			return errNotTicked
		}
		return nil
	case res.Action == "decline":
		return core.Errorf(core.Forbidden, "the user declined"+notWritten)
	default:
		return core.Errorf(core.Forbidden, "the user dismissed the question"+notWritten)
	}
}

// errNotTicked answers an accept that does not say the page's box was ticked.
var errNotTicked = core.Errorf(core.Forbidden, "the question was accepted without its OK box ticked"+notWritten)

// errStopping answers questions the server's drain or stop ended.
var errStopping = core.Errorf(core.Forbidden, "the server is stopping, so the user could not confirm"+notWritten)

// stopping reports whether the server drains, or stops as ctx sees it.
func (m *mcpTools) stopping(ctx context.Context) bool {
	select {
	case <-reqctx.StopDone(ctx):
		return true
	default:
		return m.drain.Draining()
	}
}

// asksForms reports whether a client with caps can put a form question to its user; one naming
// neither mode can, as before the modes existed.
func asksForms(caps *mcp.ClientCapabilities) bool {
	return caps != nil && caps.Elicitation != nil && (caps.Elicitation.Form != nil || caps.Elicitation.URL == nil)
}

// editPages shows edit e by agent, page by page: each changed field before and after, and the
// card's current subject when it stays, so that an edit of the wrong card shows. Every row of text
// the agent or the card supplies starts with a quote mark and fits a client's dialog, so none of it
// can pass for the question's own words. Past maxPages the rest is left out: askUser refuses that
// many.
func editPages(agent string, e core.CardEdit) []string {
	var p pager
	p.add(false,
		`Rows that start with ">" are quoted, not part of this question.`,
		`">+" and ">-" go on with the row above: after a space, or not.`,
		"[U+200B] is a hidden or a rare character. Window: 80x30 or more.")
	p.section("Asked by agent", agent)
	patch := e.Patch()
	if patch.Subject != nil {
		p.section("Subject BEFORE", e.Before.Subject)
		p.section("Subject AFTER", e.After.Subject)
	} else {
		p.section("Current subject (this edit does not change it)", e.Before.Subject)
	}
	if patch.Summary != nil {
		p.section("Summary BEFORE", e.Before.Summary)
		p.section("Summary AFTER", e.After.Summary)
	}
	if patch.AC != nil {
		p.section(fmt.Sprintf("Acceptance criteria BEFORE (%d)", len(e.Before.AC)), numbered(e.Before.AC))
		p.section(fmt.Sprintf("Acceptance criteria AFTER (%d)", len(e.After.AC)), numbered(e.After.AC))
	}
	p.flush()
	return p.pages
}

// numbered lists items one per line; an item's further lines are indented, so that they do not
// pass for items.
func numbered(items []string) string {
	lines := make([]string, len(items))
	for i, item := range items {
		lines[i] = fmt.Sprintf("%d. %s", i+1, strings.ReplaceAll(item, "\n", "\n      "))
	}
	return strings.Join(lines, "\n")
}

// visible is s with each character that does not show, that moves or reorders what does, or whose
// width cannot be relied on (see rare), and each space but U+0020, written as its code point.
// Newlines and tabs stay. So do the first combining marks on a character that shows, one emoji or
// text variation selector among them, and the two halves of a flag. A bracket that starts such a
// mark in s itself is written so too: "[U+", which would pass for ours, and "<U+", which Claude Code
// makes longer. Right-to-left letters are not marked, though they reorder a row: tried in Claude
// Code, its quote mark stays at the left. Markdown and HTML are not escaped: a client that renders
// the question may hide some of the text, such as a comment or a link's target.
func visible(s string) string {
	const maxMarks = 4
	selector := func(r rune) bool { return r == '\uFE0E' || r == '\uFE0F' }
	var b strings.Builder
	base := false     // the previous character is, or is on, one that shows
	marks := 0        // on it
	selected := false // one of them is a selector
	half := false     // the previous character is the first half of a flag
	for i, r := range s {
		flag := false
		if regional(r) {
			next, _ := utf8.DecodeRuneInString(s[i+utf8.RuneLen(r):])
			flag = half || regional(next)
		}
		switch {
		case r == '\n' || r == '\t' || r == ' ':
			b.WriteRune(r)
			base = false
		case unicode.Is(unicode.M, r) && base && marks < maxMarks && (selector(r) && !selected || !hidden(r) && !rare(r)):
			b.WriteRune(r)
			marks++
			selected = selected || selector(r)
		case unicode.Is(unicode.M, r) || hidden(r) || rare(r) || regional(r) && !flag || startsMark(s[i:]):
			fmt.Fprintf(&b, "[U+%04X]", r)
			base = false
		default:
			b.WriteRune(r)
			base, marks, selected = true, 0, false
		}
		half = flag && !half
	}
	return b.String()
}

// startsMark reports whether s starts as the mark of a character does, in either bracket and case.
func startsMark(s string) bool {
	return len(s) >= 3 && (s[0] == '[' || s[0] == '<') && (s[1] == 'U' || s[1] == 'u') && s[2] == '+'
}

// hidden reports whether r shows nothing by itself: control, format (bidi, zero-width, tags),
// line separator, private and unassigned characters, the letters and marks that are blank, and
// every space but U+0020.
func hidden(r rune) bool {
	return !unicode.IsGraphic(r) || r == '\u2800' || r != ' ' && unicode.Is(unicode.Zs, r) ||
		slices.ContainsFunc([]*unicode.RangeTable{unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector},
			func(t *unicode.RangeTable) bool { return unicode.Is(t, r) })
}
