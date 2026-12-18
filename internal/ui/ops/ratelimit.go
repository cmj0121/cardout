// The request rate limits: by credential, by workspace and by address.

package ops

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/surface"
	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

// RateLimits are requests per minute, each a bucket that refills evenly over the minute; 0
// turns one off. Token counts each credential (agent token, the static bearer, a session's
// account), Workspace each workspace in service mode, and IP each address (an IPv6 one by its /64)
// of a request that carries no credential or a bad one; a request the remote gate lets through as local
// is never limited outside service mode.
type RateLimits struct {
	Token, Workspace, IP int
}

// DefaultRateLimits are the limits a server has unless it is given others.
var DefaultRateLimits = RateLimits{Token: 600, Workspace: 3000, IP: 120}

// loginPerMinute is the tighter limit of GitHub sign-ins one address starts a minute, under the IP
// limit: each one keeps a login in flight on the server.
const loginPerMinute = 20

// loginPath starts a GitHub sign-in.
const loginPath = "/auth/github/login"

// rateNow is the clock of the rate limits.
var rateNow = time.Now

// maxBuckets caps the buckets of one rate limit, bounding its memory; past it a new key drops a
// full bucket among the first evictScan it looks at, which loses nothing, else an arbitrary one,
// whose key then starts over with a full bucket. Looking further would cost every insert more.
var maxBuckets = 100_000

const evictScan = 8

// evict drops one bucket, a full one when the first evictScan hold one.
func (k *Keyed) evict(now time.Time) {
	var victim string
	n := 0
	for old, b := range k.buckets {
		if n == 0 {
			victim = old
		}
		if b.lim.TokensAt(now) >= float64(k.perMinute) {
			victim = old
			break
		}
		if n++; n == evictScan {
			break
		}
	}
	delete(k.buckets, victim)
}

// Keyed is one rate limit, a bucket per key; a nil one allows everything.
type Keyed struct {
	perMinute int
	mu        sync.Mutex
	buckets   map[string]*bucket
	swept     time.Time
}

type bucket struct {
	lim  *rate.Limiter
	seen time.Time
}

// NewKeyed is a limit of perMinute requests a minute for each key; nil, which allows everything,
// when perMinute is not positive.
func NewKeyed(perMinute int) *Keyed {
	if perMinute <= 0 {
		return nil
	}
	return &Keyed{perMinute: perMinute, buckets: map[string]*bucket{}}
}

// Allow takes one request from key's bucket; when it is empty, ok is false and wait is how long
// until it holds one again.
func (k *Keyed) Allow(key string) (wait time.Duration, ok bool) {
	if k == nil {
		return 0, true
	}
	now := rateNow()
	k.mu.Lock()
	defer k.mu.Unlock()
	// a bucket idle for a minute is full again, so dropping it changes nothing
	if now.Sub(k.swept) >= time.Minute {
		for key, b := range k.buckets {
			if now.Sub(b.seen) >= time.Minute {
				delete(k.buckets, key)
			}
		}
		k.swept = now
	}
	b := k.buckets[key]
	if b == nil {
		if len(k.buckets) >= maxBuckets {
			k.evict(now)
		}
		b = &bucket{lim: rate.NewLimiter(rate.Limit(float64(k.perMinute)/60), k.perMinute)}
		k.buckets[key] = b
	}
	b.seen = now
	r := b.lim.ReserveN(now, 1)
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return d, false
	}
	return 0, true
}

// Limiter holds the server's three rate limits, and the sign-ins' share of the IP one.
type Limiter struct {
	token, workspace, ip *Keyed
	login                *Keyed                   // the sign-ins one address starts; nil when the IP limit is off
	trusted              func(*http.Request) bool // reports a trusted proxy; nil outside service mode
	public               map[string]bool          // the public URL's hosts, as the remote gate has them
	noLocal              bool                     // a loopback peer is limited by address like any peer
}

// NewLimiter holds the limits l. trusted, nil outside service mode, reports whether a request's
// peer is a trusted proxy; public is surface.PublicHostSet's.
func NewLimiter(l RateLimits, trusted func(*http.Request) bool, public map[string]bool) *Limiter {
	return &Limiter{token: NewKeyed(l.Token), workspace: NewKeyed(l.Workspace), ip: NewKeyed(l.IP), login: NewKeyed(min(l.IP, loginPerMinute)),
		trusted: trusted, public: public}
}

// NoLocalOwner limits a loopback peer by its address like any peer, as the remote gate treats it
// when a loopback request is not the owner.
func (l *Limiter) NoLocalOwner() { l.noLocal = true }

// TooMany answers 429 with Retry-After, in whole seconds rounded up.
func TooMany(c *gin.Context, wait time.Duration, what string) {
	c.Header("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	reqctx.ErrorJSON(c, http.StatusTooManyRequests, "rate_limited", "too many requests for this "+what+": retry later")
}

// Middleware limits each request by its credential, which the service gate recorded, else by
// its address; the probes and the board's files are never limited. An agent token outside the API
// also counts against its workspace (the API counts it once it knows the workspace).
func (l *Limiter) Middleware(c *gin.Context) {
	if cred := reqctx.Cred(c); cred != "" {
		w, _ := reqctx.CallerOf(c)
		if wait, ok := l.token.Allow(credentialKey(cred, w)); !ok {
			TooMany(c, wait, "credential")
			return
		}
		if w.Token != nil && !surface.IsAPI(c.Request.URL.Path) {
			l.InWorkspace(c, w.Token.Workspace)
		}
		return
	}
	if !ipLimited(c.Request.URL.Path) || l.trusted == nil && surface.LocalRequest(c.Request, l.public, !l.noLocal) {
		return
	}
	if l.ByAddress(c) && c.Request.URL.Path == loginPath {
		if wait, ok := l.login.Allow("login:" + l.AddressKey(c.Request)); !ok {
			TooMany(c, wait, "address")
		}
	}
}

// ByAddress counts c against its address; false when it answered 429.
func (l *Limiter) ByAddress(c *gin.Context) bool {
	if wait, ok := l.ip.Allow("ip:" + l.AddressKey(c.Request)); !ok {
		TooMany(c, wait, "address")
		return false
	}
	return true
}

// AddressKey is the client address r counts against: ClientIP's, an IPv6 one by its /64.
func (l *Limiter) AddressKey(r *http.Request) string { return addressKey(l.ClientIP(r)) }

// addressKey is ip's bucket: an IPv6 address's /64, which one client usually holds whole, else ip.
func addressKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if a = a.Unmap(); a.Is4() {
		return a.String()
	}
	p, _ := a.WithZone("").Prefix(64)
	return p.String()
}

// ipLimited reports whether a request to p without a credential counts against its address: the
// API, MCP, the skill, metrics, the SEO pages and sign-in, which reach the store or GitHub. The
// probes and the board's embedded files, which a signed-in board also loads without one, do not.
func ipLimited(p string) bool {
	return surface.IsProtected(p) || surface.IsSEO(p) || strings.HasPrefix(p, "/auth/") || surface.IsOAuth(p)
}

// InWorkspace counts c against workspace id; false when it answered 429.
func (l *Limiter) InWorkspace(c *gin.Context, id int64) bool {
	if wait, ok := l.workspace.Allow("ws:" + strconv.FormatInt(id, 10)); !ok {
		TooMany(c, wait, "workspace")
		return false
	}
	return true
}

// credentialKey names the bucket of a credential: an agent token by its id, a session by its
// account, the static bearer as one.
func credentialKey(cred string, w reqctx.Caller) string {
	switch {
	case w.Token != nil:
		return "agent:" + strconv.FormatInt(w.Token.ID, 10)
	case cred == reqctx.CredSession && w.ID > 0:
		return "user:" + strconv.FormatInt(w.ID, 10)
	case cred == reqctx.CredSession:
		return "login:" + strings.ToLower(w.Login)
	}
	return cred
}

// ClientIP is r's peer address or, behind a trusted proxy, the address it reports last in
// X-Forwarded-For: the one it saw, which a client cannot forge.
func (l *Limiter) ClientIP(r *http.Request) string {
	if l.trusted != nil && l.trusted(r) {
		ff := r.Header.Values("X-Forwarded-For")
		if len(ff) > 0 {
			parts := strings.Split(ff[len(ff)-1], ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
