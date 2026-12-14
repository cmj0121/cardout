package sse_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/sse"
)

// rig serves sse.Streams alone, in workspace rigWorkspace, over a broker and a set of repos the
// test changes; it is the stream's Viewer too, answering what the test tells it to.
type rig struct {
	URL    string
	Broker *notify.Broker
	Drain  *reqctx.Drain
	Logs   *apptest.LogBuf
	stop   context.CancelFunc // begins the server's stop, as Run's context does

	mu      sync.Mutex
	hashes  []string
	listErr error
	reach   error
}

const rigWorkspace int64 = 7

func newRig(t *testing.T, caps notify.Caps, hashes ...string) *rig {
	t.Helper()
	g := &rig{Broker: notify.NewBroker(zerolog.Nop(), caps), Drain: &reqctx.Drain{}, Logs: &apptest.LogBuf{}, hashes: hashes}
	streams := sse.New(g, g.Broker, g.Drain, zerolog.New(g.Logs).Level(zerolog.DebugLevel))
	stopCtx, stop := context.WithCancel(context.Background())
	g.stop = stop
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(store.InWorkspace(reqctx.WithStop(c.Request.Context(), stopCtx), rigWorkspace))
	})
	r.GET("/events", func(c *gin.Context) { streams.All(c, g) })
	r.GET("/repos/:hash/events", func(c *gin.Context) { streams.Repo(c, c.Param("hash"), g) })
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	t.Cleanup(stop)
	g.URL = srv.URL
	return g
}

func (g *rig) ListRepos(context.Context) ([]core.Repo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []core.Repo
	for _, h := range g.hashes {
		out = append(out, core.Repo{Hash: h})
	}
	return out, g.listErr
}

func (g *rig) Member(*gin.Context) string { return "u:1" }

func (g *rig) Reach(_ *gin.Context, base context.Context) (context.Context, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return base, g.reach
}

// set replaces what the rig answers: the repos its caller sees, and the errors of listing them
// and of reading the caller's access again.
func (g *rig) set(listErr, reach error, hashes ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hashes, g.listErr, g.reach = hashes, listErr, reach
}

func (g *rig) publish(c notify.Change) {
	c.Workspace = rigWorkspace
	g.Broker.Publish(c)
}

// refused is the error a GET of url answers instead of a stream.
func refused(t *testing.T, url string) (status int, code, message string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("GET %s = %d, not an error object: %v", url, resp.StatusCode, err)
	}
	return resp.StatusCode, body.Error.Code, body.Error.Message
}

func TestEventsStreamCap(t *testing.T) {
	g := newRig(t, notify.Caps{Total: 64, Workspace: 64, Member: 64, Repo: 1}, apptest.RepoA)
	url := g.URL + "/repos/" + apptest.RepoA + "/events"

	s := uitest.OpenStream(t, url)
	if status, code, msg := refused(t, url); status != http.StatusServiceUnavailable || code != "unavailable" || msg != "too many live streams" {
		t.Fatalf("over the cap = %d %s %q, want 503 unavailable", status, code, msg)
	}

	s.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot not freed after the stream closed: status %d", resp.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"event stream started", "event stream ended", `"reason":"client gone"`, `"duration"`} {
		if !strings.Contains(g.Logs.String(), want) {
			t.Errorf("log missing %q: %s", want, g.Logs.String())
		}
	}
}

// TestStreamsRefusedWhileDraining: once the drain has begun no stream starts, of one repo or of all.
func TestStreamsRefusedWhileDraining(t *testing.T) {
	g := newRig(t, notify.DefaultCaps, apptest.RepoA)
	g.Drain.Start()
	for _, path := range []string{"/events", "/repos/" + apptest.RepoA + "/events"} {
		if status, code, msg := refused(t, g.URL+path); status != http.StatusServiceUnavailable || code != "unavailable" || msg != "server is draining" {
			t.Errorf("%s while draining = %d %s %q, want 503 unavailable", path, status, code, msg)
		}
	}
	if n := g.Broker.Streams(); n != 0 {
		t.Fatalf("%d streams opened while draining", n)
	}
}

// TestStreamUnreadableRepos: a stream whose repositories cannot be listed does not start.
func TestStreamUnreadableRepos(t *testing.T) {
	g := newRig(t, notify.DefaultCaps, apptest.RepoA)
	g.set(errors.New("database is down"), nil, apptest.RepoA)
	for _, path := range []string{"/events", "/repos/" + apptest.RepoA + "/events"} {
		if status, code, _ := refused(t, g.URL+path); status != http.StatusInternalServerError || code != "internal" {
			t.Errorf("%s = %d %s, want 500 internal", path, status, code)
		}
	}
	if !strings.Contains(g.Logs.String(), "database is down") {
		t.Fatalf("the hidden error is not logged: %s", g.Logs.String())
	}
}

// TestStreamSendsOnlyVisibleChanges: a stream of every repo sends the changes of the repos its
// caller sees, reads that set again on a change to the repositories, and reports a change of
// access as one to the repositories only when it changed what they see.
func TestStreamSendsOnlyVisibleChanges(t *testing.T) {
	sse.SetHeartbeat(t, time.Hour)
	g := newRig(t, notify.DefaultCaps, apptest.RepoA)
	s := uitest.OpenStream(t, g.URL+"/events")

	g.publish(notify.Change{Repo: apptest.RepoB, Kind: "cards"}) // not seen: skipped
	g.publish(notify.Change{Repo: apptest.RepoA, Kind: "cards", Keys: []string{apptest.KeyA(1)}})
	if c := s.Change(t); c.Repo != apptest.RepoA || c.Kind != "cards" {
		t.Fatalf("change = %+v, want %s's cards", c, apptest.RepoA)
	}
	g.publish(notify.Change{Kind: "resync"})
	if c := s.Change(t); c.Kind != "resync" {
		t.Fatalf("change = %+v, want the resync of every repo", c)
	}

	// a repo the caller does not see is added: nothing; one they now see: sent, and seen from then on
	g.publish(notify.Change{Kind: "repos", About: "OTHER"})
	g.set(nil, nil, apptest.RepoA, apptest.RepoB)
	g.publish(notify.Change{Kind: "repos", About: apptest.RepoB})
	if c := s.Change(t); c.Kind != "repos" {
		t.Fatalf("change = %+v, want repos", c)
	}
	g.publish(notify.Change{Repo: apptest.RepoB, Kind: "cards"})
	if c := s.Change(t); c.Repo != apptest.RepoB {
		t.Fatalf("change = %+v, want %s's cards", c, apptest.RepoB)
	}
	// a failed read keeps the set as it was
	g.set(errors.New("database is down"), nil)
	g.publish(notify.Change{Kind: "repos"})
	if c := s.Change(t); c.Kind != "repos" {
		t.Fatalf("change = %+v, want repos", c)
	}
	g.publish(notify.Change{Kind: "members"}) // the read fails: the stream stays as it was
	g.publish(notify.Change{Repo: apptest.RepoB, Kind: "cards"})
	if c := s.Change(t); c.Repo != apptest.RepoB {
		t.Fatalf("change after a failed read = %+v, want %s's cards", c, apptest.RepoB)
	}

	// access changed nothing: nothing is sent; access that cannot be read keeps the stream
	g.set(nil, nil, apptest.RepoA, apptest.RepoB)
	g.publish(notify.Change{Kind: "members"})
	g.set(nil, errors.New("database is down"), apptest.RepoA)
	g.publish(notify.Change{Kind: "members"})
	// access took a repo away: the board is told its repositories changed
	g.set(nil, nil, apptest.RepoA)
	g.publish(notify.Change{Kind: "members"})
	if c := s.Change(t); c.Kind != "repos" || c.Repo != "" {
		t.Fatalf("change = %+v, want repos after the access change", c)
	}
	g.publish(notify.Change{Repo: apptest.RepoB, Kind: "cards"}) // no longer seen
	g.publish(notify.Change{Repo: apptest.RepoA, Kind: "cards"})
	if c := s.Change(t); c.Repo != apptest.RepoA {
		t.Fatalf("change = %+v, want %s's cards only", c, apptest.RepoA)
	}

	// the caller no longer reaches the workspace: the stream ends
	g.set(nil, &core.Error{Code: core.NotFound, Message: "workspace default not found"}, apptest.RepoA)
	g.publish(notify.Change{Kind: "members"})
	s.Ends(t)
	apptest.WaitLog(t, g.Logs, `"reason":"access revoked"`)
}

// TestRepoStreamEndsWithItsRepo: a stream of one repo ends when its caller no longer sees it,
// found on an access change or on the next ping.
func TestRepoStreamEndsWithItsRepo(t *testing.T) {
	t.Run("access change", func(t *testing.T) {
		sse.SetHeartbeat(t, time.Hour)
		g := newRig(t, notify.DefaultCaps, apptest.RepoA, apptest.RepoB)
		s := uitest.OpenStream(t, g.URL+"/repos/"+apptest.RepoA+"/events")
		g.set(nil, nil, apptest.RepoB)
		g.publish(notify.Change{Kind: "members"})
		s.Ends(t)
	})
	t.Run("ping", func(t *testing.T) {
		sse.SetHeartbeat(t, 10*time.Millisecond)
		g := newRig(t, notify.DefaultCaps, apptest.RepoA)
		s := uitest.OpenStream(t, g.URL+"/repos/"+apptest.RepoA+"/events")
		if b := s.Next(t); b != ": ping" {
			t.Fatalf("block = %q, want a ping while the repo is seen", b)
		}
		g.set(nil, nil)
		s.Ends(t)
	})
	t.Run("unknown repo", func(t *testing.T) {
		g := newRig(t, notify.DefaultCaps, apptest.RepoA)
		if status, code, _ := refused(t, g.URL+"/repos/"+apptest.RepoB+"/events"); status != http.StatusNotFound || code != "not_found" {
			t.Fatalf("unseen repo = %d %s, want 404 not_found", status, code)
		}
	})
}

// TestStreamEndsOnServerStop: an open stream ends when the server begins to stop.
func TestStreamEndsOnServerStop(t *testing.T) {
	sse.SetHeartbeat(t, time.Hour)
	g := newRig(t, notify.DefaultCaps, apptest.RepoA)
	s := uitest.OpenStream(t, g.URL+"/events")
	g.stop()
	s.Ends(t)
	apptest.WaitLog(t, g.Logs, `"reason":"server stop"`)
}
