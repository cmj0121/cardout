// The event streams: what the broker publishes, sent to a board as Server-Sent Events.

package server

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// heartbeat is the interval between ": ping" comments on an idle event stream.
var heartbeat = 25 * time.Second

// streamCaps are the caps on open event streams New's broker enforces.
var streamCaps = notify.DefaultCaps

// events streams a repo's Changes as Server-Sent Events.
func (a *api) events(c *gin.Context) {
	if a.drain.Draining() {
		refuseDraining(c)
		return
	}
	hash := c.Param("hash")
	if _, err := store.FindRepo(c.Request.Context(), a.st, hash); err != nil {
		a.fail(c, err)
		return
	}
	a.stream(c, hash)
}

// allEvents streams the Changes of every repo as Server-Sent Events.
func (a *api) allEvents(c *gin.Context) {
	if a.drain.Draining() {
		refuseDraining(c)
		return
	}
	a.stream(c, notify.AllRepos)
}

// visible is the set of repos a stream's caller sees in its workspace, so a stream sends only
// their Changes; it is read again on each change to the repositories and to access.
type visible struct {
	st     store.Store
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

// recheck reads the caller's role in the stream's workspace again, with the repos it now sees:
// false when they are no longer a member, their session is signed out or expired, their agent
// token is revoked or expired, or they no longer see the stream's repo. changed reports whether
// the set of repos changed. A failed read keeps the stream as it was.
func (a *api) recheck(c *gin.Context, base context.Context, hash string, v *visible) (ok, changed bool) {
	if cred, _ := c.Get(credKey); cred == "session" && a.au != nil {
		ck, err := c.Request.Cookie(sessionCookie)
		if err != nil {
			return false, false
		}
		s, err := a.au.lookup(base, ck.Value)
		if core.CodeOf(err) == core.NotFound {
			return false, false
		}
		if err != nil {
			return true, false
		}
		c.Set(callerKey, a.au.caller(s))
	}
	if who := a.caller(c); who.Token != nil {
		_, value, _ := strings.Cut(c.Request.Header.Get("Authorization"), " ")
		t, err := a.st.AgentTokenAuth(base, value)
		if core.CodeOf(err) == core.NotFound {
			return false, false
		}
		if err != nil {
			return true, false
		}
		who.Token = &t
		c.Set(callerKey, who)
	}
	role, err := a.role(base, c, routeSlug(c))
	if core.CodeOf(err) == core.NotFound {
		return false, false
	}
	if err != nil {
		return true, false
	}
	before := v.hashes
	v.ctx = a.limit(base, c, role)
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
func (a *api) stream(c *gin.Context, hash string) {
	ctx := c.Request.Context()
	ws, _ := store.WorkspaceOf(ctx)
	v := &visible{st: a.st, ctx: ctx}
	if err := v.load(); err != nil {
		a.fail(c, err)
		return
	}
	base := store.InWorkspace(context.Background(), ws)
	who := a.caller(c)
	changes, cancel, ok := a.broker.Subscribe(notify.Subscriber{Workspace: ws, Member: notify.MemberKey(who.ID, who.Login), Repo: hash})
	if !ok {
		reqLog(c.Request.Context(), &a.logger).Debug().Str("repo", hash).Int64("workspace", ws).Msg("event stream refused: too many live streams")
		errorJSON(c, http.StatusServiceUnavailable, "unavailable", "too many live streams")
		return
	}
	defer cancel()
	start, reason := time.Now(), "write error"
	reqLog(c.Request.Context(), &a.logger).Debug().Str("repo", hash).Msg("event stream started")
	defer func() {
		reqLog(c.Request.Context(), &a.logger).Debug().Str("repo", hash).Dur("duration", time.Since(start)).Str("reason", reason).Msg("event stream ended")
	}()

	stop := stopDone(ctx)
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
				ok, changed := a.recheck(c, base, hash, v)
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
			if ok, _ := a.recheck(c, base, hash, v); !ok {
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
