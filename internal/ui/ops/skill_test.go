package ops_test

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/ops"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/skill"
)

func TestSkillIndexUsesRequestHost(t *testing.T) {
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t))
	rec := serveWith(t, zerolog.Nop(), h, "/skill/", map[string]string{"Host": "localhost:8080"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != ops.MarkdownType {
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
	e := uitest.NewSvc(t)
	req := httptest.NewRequest(http.MethodGet, "/skill/", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Authorization", "Bearer "+uitest.SvcToken)
	rec := httptest.NewRecorder()
	e.H.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`curl -fsS --create-dirs -H "Authorization: Bearer $CARDOUT_TOKEN"`,
		uitest.SvcPublic + "/skill/cardout/SKILL.md",
		`claude mcp add --transport http cardout ` + uitest.SvcPublic + `/mcp --header "Authorization: Bearer $CARDOUT_TOKEN"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, uitest.SvcToken) || strings.Contains(body, "127.0.0.1") {
		t.Errorf("index leaks the token or the request host:\n%s", body)
	}
}

func TestSkillIndexPublicModeUsesRequestHost(t *testing.T) {
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithPublicURL(uitest.SvcPublic))
	body := serveWith(t, zerolog.Nop(), h, "/skill/", nil).Body.String()
	if !strings.Contains(body, "claude mcp add --transport http cardout http://127.0.0.1:8080/mcp\n") ||
		strings.Contains(body, "Authorization") {
		t.Errorf("public-mode index changed:\n%s", body)
	}
}

var skillURL = regexp.MustCompile(`http://127\.0\.0\.1:8080(/skill/cardout/\S+)`)

func TestSkillServesEveryListedFile(t *testing.T) {
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t))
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
		want := ops.MarkdownType
		if m[1] == "/skill/cardout/VERSION" {
			want = ops.TextType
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
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t))
	index := serveWith(t, zerolog.Nop(), h, "/skill/", nil).Body.String()
	if !strings.Contains(index, "Skill version: `"+skill.Default().Version()+"`") {
		t.Errorf("index does not name skill version %s:\n%s", skill.Default().Version(), index)
	}
	if !strings.Contains(index, "-o ~/.claude/skills/cardout/VERSION http://127.0.0.1:8080/skill/cardout/VERSION") {
		t.Errorf("index does not install VERSION:\n%s", index)
	}
	rec := serveWith(t, zerolog.Nop(), h, "/skill/cardout/VERSION", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != skill.Default().Version()+"\n" {
		t.Errorf("GET VERSION = %d %q, want %q", rec.Code, rec.Body, skill.Default().Version()+"\n")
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

func TestSkillServesEachAgent(t *testing.T) {
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t))
	root := serveWith(t, zerolog.Nop(), h, "/skill/", nil).Body.String()
	for _, name := range skill.AgentNames() {
		if want := "- `" + name + "`: http://127.0.0.1:8080/skill/" + name + "/"; !strings.Contains(root, want) {
			t.Errorf("root index does not list %q:\n%s", want, root)
		}
	}

	for _, a := range skill.Agents() {
		rec := serveWith(t, zerolog.Nop(), h, "/skill/"+a.Name+"/", nil)
		want, err := a.Index("http://127.0.0.1:8080", false)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || rec.Body.String() != string(want) || rec.Header().Get("Content-Type") != ops.MarkdownType {
			t.Errorf("GET /skill/%s/ = %d %q, want its own index", a.Name, rec.Code, rec.Header().Get("Content-Type"))
		}
		for _, name := range a.InstallFiles() {
			path := "/skill/" + a.Name + "/" + name
			rec := serveWith(t, zerolog.Nop(), h, path, nil)
			want := a.Version() + "\n"
			if name != skill.VersionFile {
				data, err := fs.ReadFile(a.Files(), name)
				if err != nil {
					t.Fatal(err)
				}
				want = string(data)
			}
			if rec.Code != http.StatusOK || rec.Body.String() != want {
				t.Errorf("GET %s = %d, want the agent's file", path, rec.Code)
			}
		}
	}

	// The default agent's own index lists no other agent: that list is the root index's.
	if own := serveWith(t, zerolog.Nop(), h, "/skill/"+skill.DefaultAgent+"/", nil).Body.String(); strings.Contains(own, "has its own install index") {
		t.Errorf("/skill/%s/ lists the agents:\n%s", skill.DefaultAgent, own)
	}
	// /skill/cardout/ keeps serving the default agent's files, byte for byte.
	for _, name := range skill.Default().InstallFiles() {
		legacy := serveWith(t, zerolog.Nop(), h, "/skill/cardout/"+name, nil)
		own := serveWith(t, zerolog.Nop(), h, "/skill/"+skill.DefaultAgent+"/"+name, nil)
		if legacy.Code != http.StatusOK || legacy.Body.String() != own.Body.String() {
			t.Errorf("GET /skill/cardout/%s = %d, differs from /skill/%s/%s", name, legacy.Code, skill.DefaultAgent, name)
		}
	}
}

// TestSkillServesAgentTemplate: the agent-neutral instructions template has a fixed path, with its version.
func TestSkillServesAgentTemplate(t *testing.T) {
	a, ok := skill.Lookup("agent")
	if !ok {
		t.Fatal("no agent-neutral agent")
	}
	want, err := fs.ReadFile(a.Files(), "AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(t, "/skill/agent/AGENTS.md", nil); rec.Code != http.StatusOK || rec.Body.String() != string(want) ||
		rec.Header().Get("Content-Type") != ops.MarkdownType {
		t.Errorf("GET /skill/agent/AGENTS.md = %d %q, want the template", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := serve(t, "/skill/agent/VERSION", nil); rec.Code != http.StatusOK || rec.Body.String() != a.Version()+"\n" {
		t.Errorf("GET /skill/agent/VERSION = %d %q, want %s", rec.Code, rec.Body, a.Version())
	}
	if rec := serve(t, "/skill/agent/SKILL.md", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /skill/agent/SKILL.md = %d, want 404", rec.Code)
	}
}

// TestSkillServesGrok: Grok's skill has a fixed path, with its version and its own install index.
func TestSkillServesGrok(t *testing.T) {
	a, ok := skill.Lookup("grok")
	if !ok {
		t.Fatal("no grok agent")
	}
	want, err := fs.ReadFile(a.Files(), "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(t, "/skill/grok/SKILL.md", nil); rec.Code != http.StatusOK || rec.Body.String() != string(want) ||
		rec.Header().Get("Content-Type") != ops.MarkdownType {
		t.Errorf("GET /skill/grok/SKILL.md = %d %q, want Grok's skill", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := serve(t, "/skill/grok/VERSION", nil); rec.Code != http.StatusOK || rec.Body.String() != a.Version()+"\n" {
		t.Errorf("GET /skill/grok/VERSION = %d %q, want %s", rec.Code, rec.Body, a.Version())
	}
	if rec := serve(t, "/skill/grok/", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "~/.grok/skills/cardout/") {
		t.Errorf("GET /skill/grok/ = %d, want Grok's install index:\n%s", rec.Code, rec.Body)
	}
	if rec := serve(t, "/skill/grok/AGENTS.md", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /skill/grok/AGENTS.md = %d, want 404", rec.Code)
	}
}

// TestSkillServesCodex: Codex's instructions have a fixed path, with their version and their own install index.
func TestSkillServesCodex(t *testing.T) {
	a, ok := skill.Lookup("codex")
	if !ok {
		t.Fatal("no codex agent")
	}
	want, err := fs.ReadFile(a.Files(), "AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(t, "/skill/codex/AGENTS.md", nil); rec.Code != http.StatusOK || rec.Body.String() != string(want) ||
		rec.Header().Get("Content-Type") != ops.MarkdownType {
		t.Errorf("GET /skill/codex/AGENTS.md = %d %q, want Codex's instructions", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := serve(t, "/skill/codex/VERSION", nil); rec.Code != http.StatusOK || rec.Body.String() != a.Version()+"\n" {
		t.Errorf("GET /skill/codex/VERSION = %d %q, want %s", rec.Code, rec.Body, a.Version())
	}
	if rec := serve(t, "/skill/codex/", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "~/.codex/cardout/") {
		t.Errorf("GET /skill/codex/ = %d, want Codex's install index:\n%s", rec.Code, rec.Body)
	}
	if rec := serve(t, "/skill/codex/SKILL.md", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /skill/codex/SKILL.md = %d, want 404", rec.Code)
	}
}

func TestSkillUnknownAgentIs404(t *testing.T) {
	for _, path := range []string{"/skill/nope/", "/skill/nope/SKILL.md", "/skill/nope/VERSION", "/skill/claude/nope.md", "/skill/claude/references"} {
		if rec := serve(t, path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}
