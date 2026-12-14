// Fixtures more than one package's tests build on: a server's decoded log lines and listening
// address, a route that panics and the three repositories of the SEO pages.

package uitest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// LogLine is the part of a JSON log line the tests read.
type LogLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
	Status  int    `json:"status"`
	Host    string `json:"host"`
	Origin  string `json:"origin"`
	Remote  string `json:"remote"`
	Panic   string `json:"panic"`
}

// LogLines decodes the JSON log lines written to buf so far.
func LogLines(t *testing.T, buf *bytes.Buffer) []LogLine {
	t.Helper()
	var lines []LogLine
	for _, raw := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var l LogLine
		if err := json.Unmarshal(raw, &l); err != nil {
			t.Fatalf("decode log %q: %v", raw, err)
		}
		lines = append(lines, l)
	}
	return lines
}

// AddrWriter is a log writer that sends the address of each "listening on" line server.Run
// logs in JSON; give it a buffer, or a reader, since Write blocks until the address is taken.
type AddrWriter chan string

func (w AddrWriter) Write(p []byte) (int, error) {
	var l struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(p, &l) == nil {
		if addr, ok := strings.CutPrefix(l.Message, "listening on http://"); ok {
			w <- addr
		}
	}
	return len(p), nil
}

// Panicky is a server on an empty store whose GET /api/panic panics with "boom".
func Panicky(t *testing.T, logger zerolog.Logger) http.Handler {
	h := NewServer(logger, apptest.OpenStore(t))
	h.(*gin.Engine).GET("/api/panic", func(*gin.Context) { panic("boom") })
	return h
}

// SeedSEO registers the three repositories the SEO tests read, the second (apptest.RepoB)
// with a name that needs escaping and one task; none is public yet.
func SeedSEO(t *testing.T, st store.Store) {
	t.Helper()
	for _, r := range []core.NewRepo{
		{URL: "https://example.invalid/cmj/cardout"},
		{URL: "https://example.invalid/cmj/wisdom", Name: "cmj/wisdom<b>"},
		{URL: "https://example.invalid/cmj/secret"},
	} {
		if _, err := st.CreateRepo(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateCard(t.Context(), core.NewCard{Repo: apptest.RepoB, Type: "task", Subject: "one"}, reqctx.LocalActor); err != nil {
		t.Fatal(err)
	}
}
