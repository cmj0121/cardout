// The title and body of the issue created for a card.

package issuesync

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/cmj0121/cardout/internal/core"
)

const (
	maxTitle = 256   // runes; GitHub refuses a longer title
	maxText  = 60000 // bytes of a body before its marker; GitHub takes 65536 characters
	cutNote  = "\n\n_Cut: the full text is on the card._"
)

// issueTitle is c's subject as the title of its issue.
func issueTitle(c core.Card) string {
	title := []rune(inert(c.Subject))
	return string(title[:min(len(title), maxTitle)])
}

// issueBody is c as the body of its issue: what it is, its summary and its acceptance criteria, cut
// to maxText, then the marker, which is never cut and stays a hidden comment.
func issueBody(c core.Card, nonce string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Card `%s` (%s)", c.Key, c.Type)
	if s := markdown(c.Summary); s != "" {
		b.WriteString("\n\n" + s)
		if fence := openFence(s); fence != "" {
			b.WriteString("\n" + fence)
		}
	}
	if len(c.AC) > 0 {
		b.WriteString("\n\n## Acceptance criteria\n")
		for _, item := range c.AC {
			// indented, so that nothing left open in an item reaches past it
			b.WriteString("\n- " + strings.ReplaceAll(markdown(item), "\n", "\n  "))
		}
	}
	return cutText(b.String(), maxText) + "\n\n" + core.IssueMarker(c.Key, nonce)
}

// newlines makes every Markdown line ending a \n.
var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// htmlOpen starts an HTML comment or declaration; one left open would hide all that follows it.
var htmlOpen = regexp.MustCompile(`<([!?])`)

// markdown is card text as it goes into a body: inert, and hiding nothing.
func markdown(text string) string {
	return htmlOpen.ReplaceAllString(inert(newlines.Replace(strings.TrimSpace(text))), "<"+zwj+"$1")
}

// cutText cuts text to size bytes, on a rune boundary, saying so at its end and closing a code
// fence the cut leaves open.
func cutText(text string, size int) string {
	if len(text) <= size {
		return text
	}
	for end := size - len("…") - len(cutNote); ; {
		for !utf8.RuneStart(text[end]) {
			end--
		}
		out := text[:end] + "…"
		if fence := openFence(out); fence != "" {
			out += "\n" + fence
		}
		out += cutNote
		over := len(out) - size
		if over <= 0 {
			return out
		}
		end -= over // only a fence longer than the room left gets here
	}
}

var (
	listItem  = regexp.MustCompile(`^(?:[-+*]|[0-9]{1,9}[.)]) +`)
	fenceLine = regexp.MustCompile("^(`{3,}|~{3,})(.*)$")
)

// openFence returns the line that closes the code fence text leaves open, "" when it leaves none. A
// fence in a list item or a quote needs no closing: it ends with the item or the quote.
func openFence(text string) string {
	var items []int // the content columns of the list items around the current line
	var fence string
	var column int // the content column fence is in; 0 outside a list
	for line := range strings.SplitSeq(text, "\n") {
		rest := strings.TrimLeft(strings.ReplaceAll(line, "\t", "    "), " ")
		if rest == "" {
			continue
		}
		at := len(strings.ReplaceAll(line, "\t", "    ")) - len(rest)
		if fence != "" && at >= column {
			m := fenceLine.FindStringSubmatch(rest)
			if m != nil && at-column <= 3 && strings.HasPrefix(m[1], fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
			continue
		}
		fence = "" // the list item it was in has ended
		for len(items) > 0 && items[len(items)-1] > at {
			items = items[:len(items)-1]
		}
		column = 0
		if len(items) > 0 {
			column = items[len(items)-1]
		}
		for at-column <= 3 {
			m := listItem.FindString(rest)
			if m == "" {
				break
			}
			at += len(m)
			column, rest = at, rest[len(m):]
			items = append(items, column)
		}
		if m := fenceLine.FindStringSubmatch(rest); m != nil && at-column <= 3 && (m[1][0] == '~' || !strings.Contains(m[2], "`")) {
			fence = m[1]
		}
	}
	if column > 0 {
		return ""
	}
	return fence
}
