package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/web"
)

func TestSkillIndexUsesRequestHost(t *testing.T) {
	h := New(zerolog.Nop(), web.Assets(), openStore(t))
	rec := serveWith(t, zerolog.Nop(), h, "/skill/", map[string]string{"Host": "localhost:8080"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != markdownType {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "claude mcp add --transport http cardout http://localhost:8080/mcp") {
		t.Errorf("index missing mcp add line:\n%s", body)
	}
	if strings.Contains(body, "127.0.0.1") {
		t.Errorf("index names a host other than the request's:\n%s", body)
	}
}

var skillURL = regexp.MustCompile(`http://127\.0\.0\.1:8080(/skill/cardout/\S+)`)

func TestSkillServesEveryListedFile(t *testing.T) {
	h := New(zerolog.Nop(), web.Assets(), openStore(t))
	index := serveWith(t, zerolog.Nop(), h, "/skill/", nil).Body.String()

	paths := skillURL.FindAllStringSubmatch(index, -1)
	if len(paths) < 5 {
		t.Fatalf("index lists %d files, want SKILL.md and 4 references:\n%s", len(paths), index)
	}
	for _, m := range paths {
		rec := serveWith(t, zerolog.Nop(), h, m[1], nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d", m[1], rec.Code)
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != markdownType {
			t.Errorf("GET %s Content-Type = %q", m[1], got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q", m[1], got)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("GET %s is empty", m[1])
		}
	}
}

func TestSkillUnknownFileIsJSON404(t *testing.T) {
	for _, path := range []string{
		"/skill/cardout/nope.md",
		"/skill/cardout/references",
		"/skill/cardout/",
		"/skill/cardout/../embed.go",
	} {
		rec := serve(t, path, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
			continue
		}
		var body struct {
			Error struct{ Code string } `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "not_found" {
			t.Errorf("GET %s body = %s", path, rec.Body)
		}
	}
}

func TestSkillRedirectsToIndex(t *testing.T) {
	rec := serve(t, "/skill", nil)
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/skill/" {
		t.Errorf("GET /skill = %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
}
