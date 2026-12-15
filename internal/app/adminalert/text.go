// The messages' text: one line naming the server and what happened.

package adminalert

import (
	"regexp"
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

// scheme is an http or https URL's scheme in any case, which quoted writes as hxxp.
var scheme = regexp.MustCompile(`(?i)(h)tt(ps?:)`)

// defangs breaks what Slack and Telegram would link in a name: a URL's "://", which command has
// made ":[/]/", every dot of a host name and the lookalikes IDNA reads as one, and a Telegram
// mention's "@".
var defangs = strings.NewReplacer(
	":[/]/", "[:]//", "@", "[@]",
	".", "[.]", "\u3002", "[.]", "\uFF0E", "[.]", "\uFF61", "[.]", "\u2024", "[.]", "\uFE52", "[.]",
)

// command is a "/" that no letter, digit or underscore comes before, which Telegram reads as a
// bot command.
var command = regexp.MustCompile(`(^|[^\pL\pN_])/`)

// quoted is a value from a user as the message shows it: on one line, nothing in it linked, and
// in double quotes, its own quotes escaped, so it cannot read as the message's own words.
func quoted(s string) string {
	s = command.ReplaceAllString(scheme.ReplaceAllString(oneLine(s), "${1}xx${2}"), "${1}[/]")
	return strconv.Quote(defangs.Replace(s))
}

// text is p's message, cut to maxText runes. The names, the actor and the workspace come from
// users, so each is quoted.
func (n *Notifier) text(p pending) string {
	count := len(p.Items) + p.more
	items := make([]string, len(p.Items))
	for i, it := range p.Items {
		items[i] = quoted(it)
	}
	p.Where = quoted(p.Where)
	names := strings.Join(items, ", ")
	if p.more > 0 {
		names += " and " + strconv.Itoa(p.more) + " more"
	}
	by := ""
	if p.Actor != "" {
		by = " by " + quoted(p.Actor)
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
		if count > 1 {
			body = strconv.Itoa(count) + " workspaces turned read only, over their plans past their grace periods: " + names
		}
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
