// An agent's edit of a card's text: which cards allow it, what it changes and how it is recorded.

package core

import (
	"slices"
	"strings"
)

// CardText is the text of a card an agent may edit.
type CardText struct {
	Subject, Summary string
	AC               []string
}

// TextPatch names the new text; a nil field is unchanged.
type TextPatch struct {
	Subject, Summary *string
	AC               *[]string
}

// CardEdit is an edit as shown to the person who confirms it.
type CardEdit struct{ Before, After CardText }

// TextOf is c's text.
func TextOf(c Card) CardText { return CardText{Subject: c.Subject, Summary: c.Summary, AC: c.AC} }

// Equal reports whether t and o are the same text; no acceptance criteria equal an empty list.
func (t CardText) Equal(o CardText) bool {
	return t.Subject == o.Subject && t.Summary == o.Summary && slices.Equal(t.AC, o.AC)
}

// Edit is the edit p makes to t, its values trimmed; Invalid when one is over its limit, p
// changes nothing or the text it replaces does not fit in the activity.
func (t CardText) Edit(p TextPatch) (CardEdit, error) {
	e := CardEdit{Before: t, After: t}
	if p.Subject != nil {
		subject, err := RequireText(*p.Subject, "subject", MaxSubject)
		if err != nil {
			return CardEdit{}, err
		}
		e.After.Subject = subject
	}
	if p.Summary != nil {
		if err := CheckLength(*p.Summary, "summary", MaxSummary); err != nil {
			return CardEdit{}, err
		}
		e.After.Summary = strings.TrimSpace(*p.Summary)
	}
	if p.AC != nil {
		if err := CheckAC(*p.AC); err != nil {
			return CardEdit{}, err
		}
		e.After.AC = TrimAC(*p.AC)
	}
	if e.Before.Equal(e.After) {
		return CardEdit{}, Errorf(Invalid, "the edit changes nothing: give a new subject, summary or ac")
	}
	for _, text := range e.Events() {
		if err := CheckLength(text, "the activity entry keeping the old text", MaxEventText); err != nil {
			return CardEdit{}, err
		}
	}
	return e, nil
}

// Patch names the fields e changes.
func (e CardEdit) Patch() TextPatch {
	var p TextPatch
	if e.After.Subject != e.Before.Subject {
		p.Subject = &e.After.Subject
	}
	if e.After.Summary != e.Before.Summary {
		p.Summary = &e.After.Summary
	}
	if !slices.Equal(e.After.AC, e.Before.AC) {
		p.AC = &e.After.AC
	}
	return p
}

// Events are the activity texts recording e, one per changed field with its old text whole. The
// old text is fenced: nothing in it reads as part of the record or renders as Markdown.
func (e CardEdit) Events() []string {
	var out []string
	add := func(field, old string) {
		text := "Changed " + field + ", confirmed by the user; it was"
		if old == "" {
			text += " empty"
		} else {
			text += ":\n\n" + fenced(old)
		}
		out = append(out, text)
	}
	p := e.Patch()
	if p.Subject != nil {
		add("subject", e.Before.Subject)
	}
	if p.Summary != nil {
		add("summary", e.Before.Summary)
	}
	if p.AC != nil {
		items := make([]string, len(e.Before.AC))
		for i, item := range e.Before.AC {
			items[i] = "- " + item
		}
		add("ac", strings.Join(items, "\n"))
	}
	return out
}

// fenced is text in a Markdown code block that no run of backticks in it can close.
func fenced(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + "\n" + text + "\n" + fence
}

// CheckEditable rejects an agent's edit of c unless c is initial or queued and unpicked, and every
// card beneath it, at any depth, is initial, queued or closed and unpicked.
func CheckEditable(c Card, beneath []Card) error {
	if c.Status != "initial" && c.Status != "queued" {
		return Errorf(Forbidden, "cannot edit a %s card: an agent edits only an initial or queued one", c.Status)
	}
	if c.Pick != nil {
		return Errorf(Forbidden, "cannot edit %s: it is held by %s", c.Key, c.Pick.Agent)
	}
	for _, d := range beneath {
		if d.Pick != nil {
			return Errorf(Forbidden, "cannot edit %s: %s beneath it is held by %s", c.Key, d.Key, d.Pick.Agent)
		}
		if d.Status != "initial" && d.Status != "queued" && d.Status != "closed" {
			return Errorf(Forbidden, "cannot edit %s: %s beneath it is %s", c.Key, d.Key, d.Status)
		}
	}
	return nil
}
