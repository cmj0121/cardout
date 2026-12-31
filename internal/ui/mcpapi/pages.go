// Cutting a question to the user into pages that a client's dialog shows whole.

package mcpapi

import (
	"iter"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// The limits of a question. Claude Code does not scroll its dialog and cuts a field's description
// near 2,000 characters. In a terminal of 80 columns by 30 rows, the least page 1 asks for, it shows
// 19 rows of 66 columns with the whole of its dialog; it wraps a wider row itself, onto one without
// a quote mark.
const (
	maxPages     = 8
	maxPageChars = 1800 // UTF-16 code units, as a JavaScript client counts them
	maxPageRows  = 19
	pageColumns  = 64 // of a row, its quote mark included
)

// The marks that start each row of quoted text. The text itself starts after them, so it can hold
// none: its own first characters come after a mark.
const (
	quote       = "> "  // a line of the text starts here
	quoteSpaced = ">+ " // the row above goes on; it ends with a space or a tab
	quoteJoined = ">- " // the row above goes on; it ends without one
)

// columns is how many columns s, as visible wrote it, takes at most in Claude Code: from U+1100 up
// two a character, the halfwidth forms apart, and below it two a sign that some terminals or fonts
// draw so. The true width depends on the client, its Unicode version and the font, so this counts
// high: a row may end early, but none is wide enough for the client to wrap it. That is not
// promised of a client that counts more than two for a character, or that writes one out in a form
// of its own; visible marks those known to be so. Letters below U+1100 count one, though a terminal
// set to draw ambiguous characters wide gives Greek and Cyrillic two: Claude Code does not, and
// text in them would take twice the rows.
func columns(s string) int {
	n := 0
	for _, r := range s {
		kind := width.LookupRune(r).Kind()
		switch {
		case r == '\t':
			n += 8
		case kind == width.EastAsianHalfwidth:
			n++
		case r >= 0x1100,
			unicode.Is(unicode.So, r),
			kind == width.EastAsianAmbiguous && !unicode.In(r, unicode.L, unicode.M):
			n += 2
		default:
			n++
		}
	}
	return n
}

// ideographic reports whether r is of a script written without spaces in full-width cells, where a
// row may end at any character.
func ideographic(r rune) bool {
	kind := width.LookupRune(r).Kind()
	return kind == width.EastAsianWide || kind == width.EastAsianFullwidth
}

// regional reports whether r is half a flag.
func regional(r rune) bool { return 0x1F1E6 <= r && r <= 0x1F1FF }

// rareForms are the characters of the basic plane that rare is about: conjoining Hangul jamo, which
// Claude Code writes out as code points or joins; the Arabic presentation forms, some a whole phrase
// in one character; and the dashes two and three ems long.
var rareForms = &unicode.RangeTable{R16: []unicode.Range16{
	{Lo: 0x1100, Hi: 0x11FF, Stride: 1},
	{Lo: 0x2E3A, Hi: 0x2E3B, Stride: 1},
	{Lo: 0xA960, Hi: 0xA97F, Stride: 1},
	{Lo: 0xD7B0, Hi: 0xD7FF, Stride: 1},
	{Lo: 0xFB50, Hi: 0xFDFF, Stride: 1},
	{Lo: 0xFE70, Hi: 0xFEFF, Stride: 1},
}}

// rare reports whether the width of r cannot be relied on: rareForms and, beyond the basic plane,
// every character but the full-width ones and the blocks of pictographs. Ancient scripts and
// styled letters are such, and hardly in a card.
func rare(r rune) bool {
	if r > 0xFFFF {
		return !ideographic(r) && (r < 0x1F000 || r > 0x1FAFF)
	}
	return unicode.Is(rareForms, r)
}

// atoms cuts s, as visible wrote it, where a row may end: not within the mark of a character, nor
// between a character and the combining marks on it, nor within a flag.
func atoms(s string) []string {
	var out []string
	half := false // the last atom is the first half of a flag
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if strings.HasPrefix(s, "[U+") {
			n = strings.IndexByte(s, ']') + 1
		}
		if len(out) > 0 && (unicode.Is(unicode.M, r) || half && regional(r)) {
			out[len(out)-1] += s[:n]
			half = false
		} else {
			out = append(out, s[:n])
			half = regional(r)
		}
		s = s[n:]
	}
	return out
}

// quotedRows is one line of text, as visible wrote it, in rows of at most pageColumns that each
// start with a quote mark.
func quotedRows(line string) iter.Seq[string] {
	return func(yield func(string) bool) {
		mark := quote
		for rest := atoms(line); ; {
			n := rowEnd(rest, pageColumns-len(mark))
			row := strings.Join(rest[:n], "")
			if !yield(mark+row) || n == len(rest) {
				return
			}
			mark, rest = quoteJoined, rest[n:]
			if blankEnd(row) {
				mark = quoteSpaced
			}
		}
	}
}

// blankEnd reports whether s ends with a space or a tab.
func blankEnd(s string) bool { return strings.HasSuffix(s, " ") || strings.HasSuffix(s, "\t") }

// rowEnd is how many atoms of line fit in room columns, less the start of a word that does not
// end there when it is a short one.
func rowEnd(line []string, room int) int {
	const longWord = 20
	end := 0
	for ; end < len(line); end++ {
		if room -= columns(line[end]); room < 0 {
			break
		}
	}
	if end == len(line) {
		return end
	}
	wide := func(a string) bool {
		r, _ := utf8.DecodeRuneInString(a)
		return ideographic(r)
	}
	for i := end; i > max(0, end-longWord); i-- {
		if blankEnd(line[i-1]) || wide(line[i-1]) || wide(line[i]) {
			return i
		}
	}
	return end
}

// pager lays text out into pages within the limits. It stops at the first row past maxPages, which
// makes one page too many.
type pager struct {
	pages []string
	lines []string // of the page being filled
	chars int      // of lines, each with its line break
}

func (p *pager) tooLong() bool { return len(p.pages) == maxPages && len(p.lines) > 0 }

// flush ends the page being filled, if it holds anything.
func (p *pager) flush() {
	if len(p.lines) > 0 {
		p.pages = append(p.pages, strings.Join(p.lines, "\n"))
	}
	p.lines, p.chars = nil, 0
}

// add puts a block of rows on one page, a blank one before it when apart: the page being filled, or
// !ok when they do not fit there. An empty page takes any block of a heading and a row.
func (p *pager) add(apart bool, rows ...string) (ok bool) {
	if apart && len(p.lines) > 0 {
		rows = append([]string{""}, rows...)
	}
	chars := p.chars
	for _, r := range rows {
		chars += utf16Len(r) + 1
	}
	if len(p.lines)+len(rows) > maxPageRows || chars > maxPageChars {
		return false
	}
	p.lines, p.chars = append(p.lines, rows...), chars
	return true
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// section adds text under title, every row of it quoted; each page it reaches names it again.
func (p *pager) section(title, text string) {
	if p.tooLong() {
		return
	}
	if text == "" {
		if empty := title + ": (empty)"; !p.add(true, empty) {
			p.flush()
			p.add(true, empty)
		}
		return
	}
	started := false
	for line := range strings.SplitSeq(text, "\n") {
		for row := range quotedRows(visible(line)) {
			if p.tooLong() {
				return
			}
			switch {
			case started && p.add(false, row):
				continue
			case started:
				p.flush()
				p.add(true, title+", continued:", row)
			case !p.add(true, title+":", row):
				p.flush()
				p.add(true, title+":", row)
			}
			started = true
		}
	}
}
