package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/skill"
)

func TestSkillIndexUsesRequestHost(t *testing.T) {
	h := newTestServer(zerolog.Nop(), openStore(t))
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

func TestSkillIndexServiceMode(t *testing.T) {
	e := newSvcEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/skill/", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Authorization", "Bearer "+svcToken)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`curl -fsS --create-dirs -H "Authorization: Bearer $CARDOUT_TOKEN"`,
		svcPublic + "/skill/cardout/SKILL.md",
		`claude mcp add --transport http cardout ` + svcPublic + `/mcp --header "Authorization: Bearer $CARDOUT_TOKEN"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, svcToken) || strings.Contains(body, "127.0.0.1") {
		t.Errorf("index leaks the token or the request host:\n%s", body)
	}
}

func TestSkillIndexPublicModeUsesRequestHost(t *testing.T) {
	h := newTestServer(zerolog.Nop(), openStore(t), WithPublicURL(svcPublic))
	body := serveWith(t, zerolog.Nop(), h, "/skill/", nil).Body.String()
	if !strings.Contains(body, "claude mcp add --transport http cardout http://127.0.0.1:8080/mcp\n") ||
		strings.Contains(body, "Authorization") {
		t.Errorf("public-mode index changed:\n%s", body)
	}
}

var skillURL = regexp.MustCompile(`http://127\.0\.0\.1:8080(/skill/cardout/\S+)`)

func TestSkillServesEveryListedFile(t *testing.T) {
	h := newTestServer(zerolog.Nop(), openStore(t))
	index := serveWith(t, zerolog.Nop(), h, "/skill/", nil).Body.String()

	paths := skillURL.FindAllStringSubmatch(index, -1)
	if len(paths) < 4 {
		t.Fatalf("index lists %d files, want SKILL.md and 3 references:\n%s", len(paths), index)
	}
	for _, m := range paths {
		rec := serveWith(t, zerolog.Nop(), h, m[1], nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d", m[1], rec.Code)
			continue
		}
		want := markdownType
		if m[1] == "/skill/cardout/VERSION" {
			want = textType
		}
		if got := rec.Header().Get("Content-Type"); got != want {
			t.Errorf("GET %s Content-Type = %q, want %q", m[1], got, want)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q", m[1], got)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("GET %s is empty", m[1])
		}
	}
}

func TestSkillServesItsVersion(t *testing.T) {
	h := newTestServer(zerolog.Nop(), openStore(t))
	index := serveWith(t, zerolog.Nop(), h, "/skill/", nil).Body.String()
	if !strings.Contains(index, "Skill version: `"+skill.Version()+"`") {
		t.Errorf("index does not name skill version %s:\n%s", skill.Version(), index)
	}
	if !strings.Contains(index, "-o ~/.claude/skills/cardout/VERSION http://127.0.0.1:8080/skill/cardout/VERSION") {
		t.Errorf("index does not install VERSION:\n%s", index)
	}
	rec := serveWith(t, zerolog.Nop(), h, "/skill/cardout/VERSION", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != skill.Version()+"\n" {
		t.Errorf("GET VERSION = %d %q, want %q", rec.Code, rec.Body, skill.Version()+"\n")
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
