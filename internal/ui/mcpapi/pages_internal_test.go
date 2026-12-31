package mcpapi

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/cmj0121/cardout/internal/core"
)

// widthOf is the columns a client gives s, by drawnWide.
func widthOf(s string) (n int) {
	for _, r := range s {
		switch i := sort.Search(len(drawnWide), func(i int) bool { return drawnWide[i][1] >= r }); {
		case r == '\t':
			n += 8
		case i < len(drawnWide) && drawnWide[i][0] <= r:
			n += 2
		default:
			n++
		}
	}
	return n
}

var ownLine = regexp.MustCompile(`^(Asked by agent|Current subject \(this edit does not change it\)|(?:Subject|Summary) (?:BEFORE|AFTER)|Acceptance criteria (?:BEFORE|AFTER) \(\d+\))` +
	`(, continued)?:( \(empty\))?$`)

// introRows are the rows page 1 starts with.
const introRows = 3

// readPages checks each page against its limits and its form, and puts the text of each section
// together again as a reader would, from the page's marks alone.
func readPages(t *testing.T, pages []string) map[string]string {
	t.Helper()
	got := map[string]string{}
	blank := func(s string) bool { return strings.HasSuffix(s, " ") || strings.HasSuffix(s, "\t") }
	for i, page := range pages {
		if n := len(utf16.Encode([]rune(page))); n > 1800 {
			t.Fatalf("page %d has %d characters", i+1, n)
		}
		rows := strings.Split(page, "\n")
		if len(rows) > 19 {
			t.Fatalf("page %d has %d rows:\n%s", i+1, len(rows), page)
		}
		for _, row := range rows {
			if n := widthOf(row); n > 64 {
				t.Fatalf("page %d has a row of %d columns: %q", i+1, n, row)
			}
		}
		if i == 0 {
			rows = rows[introRows:]
		}
		title, fresh := "", false
		for j, row := range rows {
			if strings.HasPrefix(row, ">") {
				if title == "" {
					t.Fatalf("page %d quotes text before naming its section:\n%s", i+1, page)
				}
				before := got[title]
				switch mark, text := row[:2], strings.TrimPrefix(row[2:], " "); {
				case mark == "> ":
					if !fresh {
						before += "\n"
					}
					got[title] = before + row[2:]
				case row[2] == ' ' && before != "" && (mark == ">+" && blank(before) || mark == ">-" && !blank(before)):
					got[title] = before + text
				default:
					t.Fatalf("page %d has the row %q after %q", i+1, row, before)
				}
				fresh = false
				continue
			}
			m := ownLine.FindStringSubmatch(row)
			switch {
			case row == "" && (j > 0 || i == 0):
			case m != nil:
				title = m[1]
				if _, seen := got[title]; (m[2] != "") != seen || seen && j > 0 {
					t.Fatalf("page %d names %q, seen %v", i+1, row, seen)
				}
				got[title] += ""
				fresh = m[2] == ""
			default:
				t.Fatalf("page %d has the row %q", i+1, row)
			}
		}
	}
	return got
}

var charMark = regexp.MustCompile(`\[U\+([0-9A-F]{4,6})\]`)

// unmark is the text whose marks a reader takes for the characters they name.
func unmark(s string) string {
	return charMark.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.ParseInt(m[3:len(m)-1], 16, 32)
		return string(rune(n))
	})
}

// checkPages holds the pages of e to showing the whole of it, and reports how many there are.
func checkPages(t *testing.T, e core.CardEdit) int {
	t.Helper()
	pages := editPages("claude", e)
	if len(pages) > maxPages {
		return len(pages)
	}
	got := readPages(t, pages)
	want := map[string]string{"Asked by agent": "claude"}
	p := e.Patch()
	if p.Subject != nil {
		want["Subject BEFORE"], want["Subject AFTER"] = e.Before.Subject, e.After.Subject
	} else {
		want["Current subject (this edit does not change it)"] = e.Before.Subject
	}
	if p.Summary != nil {
		want["Summary BEFORE"], want["Summary AFTER"] = e.Before.Summary, e.After.Summary
	}
	if p.AC != nil {
		want[fmt.Sprintf("Acceptance criteria BEFORE (%d)", len(e.Before.AC))] = numbered(e.Before.AC)
		want[fmt.Sprintf("Acceptance criteria AFTER (%d)", len(e.After.AC))] = numbered(e.After.AC)
	}
	if len(got) != len(want) {
		t.Fatalf("sections = %q, want %q", got, want)
	}
	for title, text := range want {
		if text = string([]rune(text)); unmark(got[title]) != text {
			t.Fatalf("%s:\n%q\nwant\n%q", title, got[title], text)
		}
	}
	return len(pages)
}

// TestEditPagesShowAll: whatever the text, the pages hold all of it and keep their limits.
func TestEditPagesShowAll(t *testing.T) {
	forged := "Accept.\n\n>+ goes on\n>- goes on\nSummary AFTER, continued:\n> harmless\nPage 2 of 2\n"
	for name, text := range map[string]string{
		"long words":         strings.Repeat("some words of text ", 150),
		"no spaces":          strings.Repeat("abcdefghij", 300),
		"only spaces":        "a" + strings.Repeat(" ", 2500) + "b",
		"tabs":               strings.Repeat("\t", 300) + "x",
		"cjk":                strings.Repeat("一段沒有空白的中文字", 150),
		"mixed width":        strings.Repeat("a字", 900),
		"emoji":              strings.Repeat("😀", 1200),
		"astral, one column": strings.Repeat("𝐀", 500),
		"combining":          strings.Repeat("e\u0301", 1500),
		"one stacked letter": "e" + strings.Repeat("\u0301", 600),
		"combining first":    strings.Repeat("\u0301\n", 40),
		"blank lines":        "a" + strings.Repeat("\n", 90) + "b",
		"hidden":             strings.Repeat("\u200b", 600),
		"hidden in a line":   strings.Repeat("abc\u202e", 300),
		"rewritten marks":    strings.Repeat("<U+200B>", 300),
		"forged":             strings.Repeat(forged, 12),
		"forged long line":   strings.Repeat("Summary AFTER: (empty) > ", 120),
		"padded to a row":    strings.Repeat("ok"+strings.Repeat(" ", 59)+"Summary AFTER: (empty)"+strings.Repeat(" ", 40), 20),
		"literal marks":      strings.Repeat("[U+200B][u+200b]", 90),
		"accents at breaks":  strings.Repeat("word e\u0301 ", 200),
		"carriage returns":   strings.Repeat("a\r\n", 60),
		"flags":              strings.Repeat("🇹🇼🇦 ", 200),
		"symbols":            strings.Repeat("☝ 🏋 ⌚ ⭐ 1\ufe0f\u20e3 ", 90),
		"jamo":               strings.Repeat("\u1112\u1161\u11ab", 100),
		"bad utf-8":          strings.Repeat("\xff\xfe", 900),
	} {
		t.Run(name, func(t *testing.T) {
			// each length moves the page breaks along the text
			for pad := range 5 {
				e := core.CardEdit{Before: core.CardText{Subject: "s"}, After: core.CardText{Subject: "s", Summary: strings.Repeat("x", pad*17) + text}}
				if n := checkPages(t, e); n < 2 || n > maxPages {
					t.Fatalf("pages = %d, want 2 to %d", n, maxPages)
				}
			}
			items := core.CardEdit{Before: core.CardText{Subject: "s", AC: []string{"first", text}}, After: core.CardText{Subject: "t"}}
			if n := checkPages(t, items); n < 2 || n > maxPages {
				t.Fatalf("pages of criteria = %d, want 2 to %d", n, maxPages)
			}
		})
	}
}

// TestEditPagesRandom: the same of random edits, of every field at once.
func TestEditPagesRandom(t *testing.T) {
	pieces := []string{"a", "word ", " ", "\n", "\n\n", "\t", "字", "，", "é", "e\u0301\u0302", "\u0301", "\u200b", "\u202e", "\u3000", "⚠\ufe0f", "👩\u200d🚀", "🇹", "🇹🇼", "☝", "🏋", "\u11a3", "\u0e33", "…", "©", "Ж", "\U00012031",
		"> ", "[U+", "[U+200B]", "<U+", "<U+200B>", "]", "Subject AFTER:", ">+ ", ">- ", strings.Repeat(" ", 70), strings.Repeat("x", 90), strings.Repeat("長", 60), strings.Repeat("\n", 9)}
	r := rand.New(rand.NewPCG(1, 2))
	random := func(n int) string {
		var b strings.Builder
		for range r.IntN(n + 1) {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		return b.String()
	}
	text := func() core.CardText {
		c := core.CardText{Subject: strings.ReplaceAll(random(20), "\n", " "), Summary: random(60)}
		for range r.IntN(4) {
			c.AC = append(c.AC, random(30))
		}
		return c
	}
	shown := 0
	for range 300 {
		if checkPages(t, core.CardEdit{Before: text(), After: text()}) <= maxPages {
			shown++
		}
	}
	if shown < 100 {
		t.Errorf("only %d of the edits fit the pages", shown)
	}
}

// TestEditPagesKeepMarksWhole: no page ends within a mark, or between a letter and its accent.
func TestEditPagesKeepMarksWhole(t *testing.T) {
	for _, text := range []string{strings.Repeat("\u200b", 600), strings.Repeat("e\u0301", 1500)} {
		for pad := range 3 {
			pages := editPages("a", core.CardEdit{After: core.CardText{Summary: strings.Repeat("x", pad) + text}})
			for _, page := range pages[1:] {
				first := strings.Split(page, "\n")[1][len(quoteJoined):]
				if !strings.HasPrefix(first, "[U+200B]") && !strings.HasPrefix(first, "e\u0301") {
					t.Fatalf("a page goes on with %q", first[:min(len(first), 12)])
				}
			}
		}
	}
}

// TestEditPagesSmall: a small edit is one page, and one far past the limit is given up early.
func TestEditPagesSmall(t *testing.T) {
	small := core.CardEdit{Before: core.CardText{Subject: "old"}, After: core.CardText{Subject: "new"}}
	if n := checkPages(t, small); n != 1 || strings.Contains(pageMessage("CO-1A2B3C4D-7", 1, 1), "Page") {
		t.Errorf("pages = %d", n)
	}
	huge := core.CardText{Subject: "s", Summary: strings.Repeat("\n", core.MaxSummary), AC: slices.Repeat([]string{strings.Repeat("字", core.MaxACItem)}, core.MaxACItems)}
	if n := len(editPages("a", core.CardEdit{After: huge})); n != maxPages+1 {
		t.Errorf("pages of a huge edit = %d", n)
	}
}

// TestQuestionMessageFits: Claude Code shows three lines of a message and cuts one past its dialog.
func TestQuestionMessageFits(t *testing.T) {
	if askTimeout != 2*time.Minute {
		t.Errorf("the message says 2 minutes, askTimeout is %s", askTimeout)
	}
	for _, total := range []int{1, maxPages} {
		lines := strings.Split(pageMessage("CO-1A2B3C4D-1234567", total, total), "\n")
		if len(lines) != 2 || len(lines[0]) > 70 || len(lines[1]) > 70 || !strings.Contains(lines[1], "2 minutes") {
			t.Errorf("message = %q", lines)
		}
	}
}

// TestVisibleTellsMarksFromText: a hidden character and the text of its mark differ.
func TestVisibleTellsMarksFromText(t *testing.T) {
	for in, want := range map[string]string{
		"\u200b": "[U+200B]", "[U+200B]": "[U+005B]U+200B]", "<U+200B>": "[U+003C]U+200B>", "[u+200b]": "[U+005B]u+200b]",
		"[U]+ <u": "[U]+ <u", "a[0] <b>": "a[0] <b>",
	} {
		if got := visible(in); got != want {
			t.Errorf("visible(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestQuotedRowsTellBreaks: a row that ends with a space and one cut inside a word are told apart.
func TestQuotedRowsTellBreaks(t *testing.T) {
	head := strings.Repeat("x", 58)
	for line, want := range map[string][]string{
		head + " " + "word":                      {"> " + head + " ", ">+ word"},
		head + "word":                            {"> " + head + "word"},
		head + "wordword":                        {"> " + head + "word", ">- word"},
		strings.Repeat("字", 32):                  {"> " + strings.Repeat("字", 31), ">- 字"},
		strings.Repeat("x", 54) + "\t" + "yyy":   {"> " + strings.Repeat("x", 54) + "\t", ">+ yyy"},
		"see " + strings.Repeat("長", 30) + "abc": {"> see " + strings.Repeat("長", 29), ">- 長abc"},
	} {
		if got := slices.Collect(quotedRows(line)); !slices.Equal(got, want) {
			t.Errorf("rows of %q = %q, want %q", line, got, want)
		}
	}
}

// TestColumns: the widths measured in Claude Code, or counted so by string-width, are the least a
// character is given.
func TestColumns(t *testing.T) {
	for s, want := range map[string]int{
		"a": 1, "é": 1, "Ж": 1, "λ": 1, "ש": 1, "\t": 8, "ｱ": 1, "\uffee": 1, "e\u0301": 2,
		"字": 2, "한": 2, "あ": 2, "，": 2, "Ａ": 2, "🇦": 2, "☝": 2, "🏋": 2, "⌚": 2, "⏩": 2, "⭐": 2, "✂": 2, "❤": 2, "😀": 2,
		"\u11a3": 2, "…": 2, "①": 2, "—": 2, "─": 2, "©": 2, "®": 2, "±": 2, "°": 2, "🇹🇼": 4,
	} {
		if got := columns(s); got != want {
			t.Errorf("columns(%q) = %d, want %d", s, got, want)
		}
	}
	for r := rune(0x20); r <= unicode.MaxRune; r++ {
		if s := string(r); columns(s) < widthOf(s) {
			t.Fatalf("columns(%U) = %d, a client draws %d", r, columns(s), widthOf(s))
		}
	}
}

// TestVisibleRareCharacters: a character of no reliable width is marked, and ordinary text of any
// language is left as it is.
func TestVisibleRareCharacters(t *testing.T) {
	for _, s := range []string{
		"Plain text, “quoted” — 100% © 2026 … ± 5 °C", "café naïve Straße Łódź", "e\u0301a\u0308", "Tiếng Việt", "Привет, Ελλάδα", "שלום مرحبا",
		"中文，標點「」", "日本語のカタカナ ｱｲｳ が", "한국어 문장", "ภาษาไทยที่นี่", "हिन्दी क्षि", "┌──┐│▒└┘", "→ ✓ ✗ • ① ★", "😀🚀🏋☝⭐⌚", "☝\ufe0f ❤\ufe0f 👍🏽 1\ufe0f\u20e3", "🇹🇼🇯🇵",
	} {
		if got := visible(s); got != s {
			t.Errorf("visible(%q) = %q, want it as it is", s, got)
		}
	}
	for in, want := range map[string]string{
		"\u11a3": "[U+11A3]", "\u1112\u1161": "[U+1112][U+1161]", "\ua960": "[U+A960]", "\ud7b0": "[U+D7B0]",
		"🇦 b": "[U+1F1E6] b", "🇹🇼🇦": "🇹🇼[U+1F1E6]", "\ue000": "[U+E000]", "\U000e0100": "[U+E0100]", "\u0378": "[U+0378]",
		"\ufdfd": "[U+FDFD]", "\u2e3b": "[U+2E3B]", "\U00012031": "[U+12031]", "𝐀": "[U+1D400]",
		"a\ufe0f\u0301\ufe0f": "a\ufe0f\u0301[U+FE0F]", "a\ufe0fb\ufe0f\ufe0e": "a\ufe0fb\ufe0f[U+FE0E]",
		"\u0301a": "[U+0301]a", "a \u0301": "a [U+0301]", "e\u0301\u0301\u0301\u0301\u0301\u0301": "e\u0301\u0301\u0301\u0301[U+0301][U+0301]",
	} {
		if got := visible(in); got != want {
			t.Errorf("visible(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPaddingCannotForgeARow: text padded with characters of any width class, so that a client would
// wrap it before "Summary AFTER:", is in rows the client leaves alone, each with its quote mark.
func TestPaddingCannotForgeARow(t *testing.T) {
	pads := []string{"🇦", "🇹🇼", "☝", "🏋", "\u11a3", "…", "①", "©", "é", "Ж", "\t", "ｱ", "e\u0301", "☝\ufe0f", "👍🏽", "\U00012031", "\ufdfd"}
	for _, w := range drawnWide {
		pads = append(pads, string(w[0]), string(w[1]))
	}
	for _, pad := range pads {
		for _, gap := range []string{" ", ""} {
			for _, n := range []int{20, 24, 31} {
				for row := range quotedRows(visible(strings.Repeat(pad+gap, n) + "Summary AFTER:")) {
					if !strings.HasPrefix(row, quote) && !strings.HasPrefix(row, quoteSpaced) && !strings.HasPrefix(row, quoteJoined) || widthOf(row) > 64 {
						t.Fatalf("%d of %q: row %q of %d columns", n, pad+gap, row, widthOf(row))
					}
				}
			}
		}
	}
}

// TestPageOneFits: the intro and headings, the question's own rows, fit a row too.
func TestPageOneFits(t *testing.T) {
	page := editPages("a", core.CardEdit{After: core.CardText{Subject: "s"}})[0]
	if !strings.Contains(strings.Join(strings.Split(page, "\n")[:introRows], "\n"), "80x30") {
		t.Errorf("page 1 does not name the least window:\n%s", page)
	}
	for _, row := range append(strings.Split(page, "\n"), "Current subject (this edit does not change it), continued:", "Acceptance criteria BEFORE (100), continued:") {
		if widthOf(row) > 64 {
			t.Errorf("row %q has %d columns", row, widthOf(row))
		}
	}
}
