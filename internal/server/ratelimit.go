package server

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

// RateLimits are requests per minute, each a bucket that refills evenly over the minute; 0
// turns one off. Token counts each credential (agent token, the static bearer, a session's
// account), Workspace each workspace in service mode, and IP each address (an IPv6 one by its /64)
// of a request that carries no credential or a bad one; a request remoteGate lets through as local
// is never limited outside service mode.
type RateLimits struct {
	Token, Workspace, IP int
}

// DefaultRateLimits are the limits when WithRateLimits is not given.
var DefaultRateLimits = RateLimits{Token: 600, Workspace: 3000, IP: 120}

// WithRateLimits sets the request rate limits.
func WithRateLimits(l RateLimits) Option {
	return func(o *options) { o.limits = l }
}

// rateNow is the clock of the rate limits.
var rateNow = time.Now

// maxBuckets caps the buckets of one rate limit, bounding its memory; past it a new key drops a
// full bucket among the first evictScan it looks at, which loses nothing, else an arbitrary one,
// whose key then starts over with a full bucket. Looking further would cost every insert more.
var maxBuckets = 100_000

const evictScan = 8

// evict drops one bucket, a full one when the first evictScan hold one.
func (k *keyed) evict(now time.Time) {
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

// keyed is one rate limit, a bucket per key; a nil one allows everything.
type keyed struct {
	perMinute int
	mu        sync.Mutex
	buckets   map[string]*bucket
	swept     time.Time
}

type bucket struct {
	lim  *rate.Limiter
	seen time.Time
}

func newKeyed(perMinute int) *keyed {
	if perMinute <= 0 {
		return nil
	}
	return &keyed{perMinute: perMinute, buckets: map[string]*bucket{}}
}

// allow takes one request from key's bucket; when it is empty, ok is false and wait is how long
// until it holds one again.
func (k *keyed) allow(key string) (wait time.Duration, ok bool) {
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

// limiter holds the server's three rate limits.
type limiter struct {
	token, workspace, ip *keyed
	service              *service        // nil outside service mode
	public               map[string]bool // the public URL's hosts, as remoteGate has them
}

func newLimiter(l RateLimits, svc *service, public map[string]bool) *limiter {
	return &limiter{token: newKeyed(l.Token), workspace: newKeyed(l.Workspace), ip: newKeyed(l.IP), service: svc, public: public}
}

// tooMany answers 429 with Retry-After, in whole seconds rounded up.
func tooMany(c *gin.Context, wait time.Duration, what string) {
	c.Header("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	errorJSON(c, http.StatusTooManyRequests, "rate_limited", "too many requests for this "+what+": retry later")
}

// middleware limits each request by its credential, which the service gate recorded, else by
// its address; the probes and the board's files are never limited. An agent token outside the API also counts against its workspace (the API counts
// it once it knows the workspace, in enter).
func (l *limiter) middleware(c *gin.Context) {
	if cred := c.GetString(credKey); cred != "" {
		who, _ := c.Get(callerKey)
		w, _ := who.(caller)
		if wait, ok := l.token.allow(credentialKey(cred, w)); !ok {
			tooMany(c, wait, "credential")
			return
		}
		if w.Token != nil && !isAPIPath(c.Request.URL.Path) {
			l.inWorkspace(c, w.Token.Workspace)
		}
		return
	}
	if !ipLimited(c.Request.URL.Path) || l.service == nil && localRequest(c.Request, l.public) {
		return
	}
	l.byAddress(c)
}

// byAddress counts c against its address; false when it answered 429.
func (l *limiter) byAddress(c *gin.Context) bool {
	if wait, ok := l.ip.allow("ip:" + addressKey(l.clientIP(c.Request))); !ok {
		tooMany(c, wait, "address")
		return false
	}
	return true
}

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
	return protectedPath(p) || isSEOPath(p) || strings.HasPrefix(p, "/auth/") || oauthPath(p)
}

// inWorkspace counts c against workspace id; false when it answered 429.
func (l *limiter) inWorkspace(c *gin.Context, id int64) bool {
	if wait, ok := l.workspace.allow("ws:" + strconv.FormatInt(id, 10)); !ok {
		tooMany(c, wait, "workspace")
		return false
	}
	return true
}

// credentialKey names the bucket of a credential: an agent token by its id, a session by its
// account, the static bearer as one.
func credentialKey(cred string, w caller) string {
	switch {
	case w.Token != nil:
		return "agent:" + strconv.FormatInt(w.Token.ID, 10)
	case cred == "session" && w.ID > 0:
		return "user:" + strconv.FormatInt(w.ID, 10)
	case cred == "session":
		return "login:" + strings.ToLower(w.Login)
	}
	return cred
}

// clientIP is r's peer address or, behind a trusted proxy, the address it reports last in
// X-Forwarded-For: the one it saw, which a client cannot forge.
func (l *limiter) clientIP(r *http.Request) string {
	if l.service != nil && l.service.trustedPeer(r) {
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
