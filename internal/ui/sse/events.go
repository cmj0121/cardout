// Package sse sends what the broker publishes to a board as Server-Sent Events.
package sse

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// heartbeat is the interval between ": ping" comments on an idle event stream.
var heartbeat = 25 * time.Second

// Viewer is what a stream asks about its caller, answered by the API that authenticated them.
type Viewer interface {
	// Member is the caller's notify.MemberKey, which the caps on open streams count by.
	Member(c *gin.Context) string
	// Reach reads again what the caller reaches: base, the stream's workspace, limited to the
	// repositories they see now. A core.NotFound error says they no longer reach the workspace
	// (no longer a member, signed out, token revoked) and ends the stream; any other keeps it
	// as it was.
	Reach(c *gin.Context, base context.Context) (context.Context, error)
}

// Streams serves the event streams of the repositories in st from broker.
type Streams struct {
	st     store.RepoLister
	broker *notify.Broker
	drain  *reqctx.Drain
	logger zerolog.Logger
}

// New serves streams of broker's Changes; none starts once drain has begun.
func New(st store.RepoLister, broker *notify.Broker, drain *reqctx.Drain, logger zerolog.Logger) *Streams {
	return &Streams{st: st, broker: broker, drain: drain, logger: logger}
}

// Repo streams the Changes of repo hash that who sees.
func (s *Streams) Repo(c *gin.Context, hash string, who Viewer) {
	if s.drain.Draining() {
		reqctx.RefuseDraining(c)
		return
	}
	if _, err := store.FindRepo(c.Request.Context(), s.st, hash); err != nil {
		reqctx.Fail(c, &s.logger, err)
		return
	}
	s.stream(c, hash, who)
}

// All streams the Changes of every repo that who sees.
func (s *Streams) All(c *gin.Context, who Viewer) {
	if s.drain.Draining() {
		reqctx.RefuseDraining(c)
		return
	}
	s.stream(c, notify.AllRepos, who)
}

// visible is the set of repos a stream's caller sees in its workspace, so a stream sends only
// their Changes; it is read again on each change to the repositories and to access.
type visible struct {
	st     store.RepoLister
	ctx    context.Context // the request's, scoped to the workspace and limited to the caller's grants
	hashes map[string]bool
}

func (v *visible) load() error {
	repos, err := v.st.ListRepos(v.ctx)
	if err != nil {
		return err
	}
	v.hashes = make(map[string]bool, len(repos))
	for _, r := range repos {
		v.hashes[r.Hash] = true
	}
	return nil
}

// sees reports whether ch belongs on the stream. A change to the repositories reloads the set
// and does when it concerns no one repo, or one seen before or after; a resync of every repo
// does; a change to one repo only when it is seen.
func (v *visible) sees(ch notify.Change) bool {
	if ch.Kind == "repos" {
		before := v.hashes
		_ = v.load() // a failed read keeps the set as it was
		return ch.About == "" || before[ch.About] || v.hashes[ch.About]
	}
	if ch.Repo == "" {
		return true
	}
	return v.hashes[ch.Repo]
}

// recheck reads again what the caller reaches: false when who says they no longer reach the
// workspace, or they no longer see the stream's repo. changed reports whether the set of repos
// changed. A failed read keeps the stream as it was.
func recheck(c *gin.Context, base context.Context, hash string, v *visible, who Viewer) (ok, changed bool) {
	ctx, err := who.Reach(c, base)
	if core.CodeOf(err) == core.NotFound {
		return false, false
	}
	if err != nil {
		return true, false
	}
	before := v.hashes
	v.ctx = ctx
	if v.load() != nil {
		return true, false
	}
	if hash != notify.AllRepos && !v.hashes[hash] {
		return false, false
	}
	return true, !maps.Equal(before, v.hashes)
}

// stream sends hash's Changes (notify.AllRepos for every repo's) that the caller sees, until the client
// goes away, the server begins shutting down, or the caller no longer reaches the stream, which
// an access change (Kind "members") and each ping check; no stream starts once the drain has
// begun.
func (s *Streams) stream(c *gin.Context, hash string, who Viewer) {
	ctx := c.Request.Context()
	ws, _ := store.WorkspaceOf(ctx)
	v := &visible{st: s.st, ctx: ctx}
	if err := v.load(); err != nil {
		reqctx.Fail(c, &s.logger, err)
		return
	}
	base := store.InWorkspace(context.Background(), ws)
	changes, cancel, ok := s.broker.Subscribe(notify.Subscriber{Workspace: ws, Member: who.Member(c), Repo: hash})
	if !ok {
		reqctx.Log(c.Request.Context(), &s.logger).Debug().Str("repo", hash).Int64("workspace", ws).Msg("event stream refused: too many live streams")
		reqctx.ErrorJSON(c, http.StatusServiceUnavailable, "unavailable", "too many live streams")
		return
	}
	defer cancel()
	start, reason := time.Now(), "write error"
	reqctx.Log(c.Request.Context(), &s.logger).Debug().Str("repo", hash).Msg("event stream started")
	defer func() {
		reqctx.Log(c.Request.Context(), &s.logger).Debug().Str("repo", hash).Dur("duration", time.Since(start)).Str("reason", reason).Msg("event stream ended")
	}()

	stop := reqctx.StopDone(ctx)
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Time{}) // ErrNotSupported leaves no deadline to lift

	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	send := func(block string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(2 * heartbeat)) // without deadlines, the write error ends the stream
		if _, err := c.Writer.WriteString(block); err != nil {
			return false
		}
		c.Writer.Flush()
		return true
	}
	if !send("retry: 3000\n\nevent: ready\ndata: {}\n\n") {
		return
	}
	change := func(ch notify.Change) string {
		data, _ := json.Marshal(ch)
		return "event: change\ndata: " + string(data) + "\n\n"
	}

	ping := time.NewTicker(heartbeat)
	defer ping.Stop()
	for {
		var block string
		select {
		case <-ctx.Done():
			reason = "client gone"
			return
		case <-stop:
			reason = "server stop"
			return
		case ch := <-changes:
			if ch.Kind == "members" {
				ok, changed := recheck(c, base, hash, v, who)
				if !ok {
					reason = "access revoked"
					return
				}
				if !changed {
					continue
				}
				block = change(notify.Change{Kind: "repos"})
				break
			}
			if !v.sees(ch) {
				continue
			}
			block = change(ch)
		case <-ping.C:
			if ok, _ := recheck(c, base, hash, v, who); !ok {
				reason = "access revoked"
				return
			}
			block = ": ping\n\n"
		}
		if !send(block) {
			return
		}
	}
}
