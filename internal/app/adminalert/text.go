// The messages' text: one line naming the server and what happened.

package adminalert

import (
	"strconv"
	"strings"
	"unicode"
)

// maxText is the most runes one message holds, below Telegram's 4096 characters.
const maxText = 4000

// header names the server, so an admin of several tells their messages apart.
func (n *Notifier) header() string {
	if n.server == "" {
		return "[CardOut] "
	}
	return "[CardOut " + n.server + "] "
}

// oneLine replaces each control character and line or paragraph separator in s with a space, so
// a name cannot start a line of its own that reads as another alert.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

// text is p's message, cut to maxText runes. The names, the actor and the workspace come from
// users, so each is kept to one line.
func (n *Notifier) text(p pending) string {
	count := len(p.Items) + p.more
	items := make([]string, len(p.Items))
	for i, it := range p.Items {
		items[i] = oneLine(it)
	}
	p.Actor, p.Where = oneLine(p.Actor), oneLine(p.Where)
	names := strings.Join(items, ", ")
	if p.more > 0 {
		names += " and " + strconv.Itoa(p.more) + " more"
	}
	by := ""
	if p.Actor != "" {
		by = " by " + p.Actor
	}
	var body string
	switch p.Kind {
	case AdminSignIn:
		body = "Admin signed in: " + names
	case UserNew:
		body = plural(count, "New user", "new users") + ": " + names
	case RepoNew:
		body = plural(count, "New repository", "new repositories") + " in workspace " + p.Where + by + ": " + names
	case UserDeactivate:
		body = "User deactivated" + by + ": " + names
	case UserReactivate:
		body = "User reactivated" + by + ": " + names
	case WorkspaceReadOnly:
		body = "Workspace turned read only, over its plan past its grace period: " + names
	default:
		body = string(p.Kind) + by + ": " + names
	}
	s := n.header() + body
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText-1]) + "…"
	}
	return s
}

// plural is one for a count of 1, else the count and many.
func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return strconv.Itoa(count) + " " + many
}
