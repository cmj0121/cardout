package issuesync

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cmj0121/cardout/internal/core"
)

func TestOpenFence(t *testing.T) {
	for text, want := range map[string]string{
		"":                               "",
		"```go\ncode":                    "```",
		"```go\ncode\n```":               "",
		"````\n```\ncode":                "````",
		"~~~ `x`\ncode\n```":             "~~~",
		"```\ncode\n``` x":               "```",
		"```\ncode\n`````":               "",
		"```inline``` text":              "",
		"    ```\nindented code":         "",
		"   ```\ncode":                   "```",
		"- item\n\n  ```\n  code":        "",
		"- ```\n  code":                  "",
		"1. ```\n   code\nafter\n```":    "```",
		"- a\n  - ```\n    code\n\nb":    "",
		"- item\n\ntext\n\n```\ncode":    "```",
		"> ```\n> code":                  "",
		"- a\n\n  ```\n  x\n  ```\n\nb":  "",
		"```\n- item\n  ```\n\n~~~\nend": "~~~",
	} {
		if got := openFence(text); got != want {
			t.Errorf("openFence(%q) = %q, want %q", text, got, want)
		}
	}
}

const testNonce = "0123456789abcdef0123456789abcdef"

func TestIssueBody(t *testing.T) {
	const key = "CO-12345678-1"
	const head, marker = "Card `" + key + "` (story)", "\n\n<!-- cardout:" + key + ":" + testNonce + " -->"
	for _, tc := range []struct {
		name, summary, want string
		ac                  []string
	}{
		{"bare", "", "", nil},
		{"open fence", "```\ncode", "\n\n```\ncode\n```\n\n## Acceptance criteria\n\n- a", []string{"a"}},
		{"hidden text", "a <!-- b\r\n<?php", "\n\na <" + zwj + "!-- b\n<" + zwj + "?php", nil},
		{"criterion of several lines", "", "\n\n## Acceptance criteria\n\n- a\n  ```\n  b\n- cc @" + zwj + "ada", []string{"a\n```\nb", "cc @ada"}},
	} {
		c := core.Card{Key: key, Type: "story", Summary: tc.summary, AC: tc.ac}
		if got, want := issueBody(c, testNonce), head+tc.want+marker; got != want {
			t.Errorf("%s: body = %q, want %q", tc.name, got, want)
		}
	}
	// a marker in the card's own text is no marker
	c := core.Card{Key: key, Type: "task", Summary: core.IssueMarker("CO-12345678-2", testNonce)}
	if got := issueBody(c, testNonce); strings.Count(got, "<!--") != 1 {
		t.Errorf("body = %q", got)
	}
}

func TestCutText(t *testing.T) {
	if got := cutText("short", 100); got != "short" {
		t.Errorf("cutText left alone = %q", got)
	}
	for _, text := range []string{
		strings.Repeat("a", 300), strings.Repeat("卡", 100), "x" + strings.Repeat("卡", 100),
		"```\n" + strings.Repeat("卡片\n", 60), strings.Repeat("`", 90) + "\n" + strings.Repeat("a", 300),
	} {
		got := cutText(text, 200)
		if len(got) > 200 || !utf8.ValidString(got) || !strings.HasSuffix(got, cutNote) || !strings.Contains(got, "…") {
			t.Errorf("cutText(%.20q) = %d bytes, %q", text, len(got), got)
		}
		if openFence(got) != "" {
			t.Errorf("cutText(%.20q) leaves a fence open: %q", text, got)
		}
	}
}
