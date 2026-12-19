// Package adminalert tells the CardOut admins, over a Slack incoming webhook and a Telegram bot,
// what happens on the server: admin sign-ins, new users and repositories, repositories waiting for
// review, deactivations and workspaces turning read only. One background sender posts them, so no request waits on it.
package adminalert

import (
	"cmp"
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/safego"
)

// Kind is what an Event reports.
type Kind string

const (
	AdminSignIn       Kind = "admin.signin"
	UserNew           Kind = "user.new"
	RepoNew           Kind = "repo.new"
	RepoReview        Kind = "repo.review" // in place of RepoNew for a repository that waits for an admin
	UserDeactivate    Kind = "user.deactivate"
	UserReactivate    Kind = "user.reactivate"
	WorkspaceReadOnly Kind = "workspace.read_only"
)

// merged reports whether events of k wait for a burst to merge with: they may come in numbers,
// and must not push out the others.
func (k Kind) merged() bool {
	return k == UserNew || k == RepoNew || k == RepoReview || k == WorkspaceReadOnly
}

// Event is one thing the admins are told.
type Event struct {
	Kind  Kind
	Actor string   // who did it; "" for the server
	Items []string // logins, repository names, URLs of those to review, or workspace slugs
	Where string   // the workspace slug of new repositories and of those to review
}

// Actor names by in an Event: an agent with the member whose token it acted with.
func Actor(by core.Actor) string {
	if by.Member != "" {
		return by.Name + " (" + by.Member + ")"
	}
	return by.Name
}

// ReposAdded is the event of by adding the repositories named names to workspace slug.
func ReposAdded(by core.Actor, slug string, names ...string) Event {
	return Event{Kind: RepoNew, Actor: Actor(by), Where: core.SlugOrDefault(slug), Items: names}
}

// ReviewAsked is the event of by turning the repositories at urls in workspace slug pending. It
// names the member alone, as the review request stored does: an agent picks its own name.
func ReviewAsked(by core.Actor, slug string, urls ...string) Event {
	return Event{Kind: RepoReview, Actor: cmp.Or(by.Member, by.Name), Where: core.SlugOrDefault(slug), Items: urls}
}

// RepoAdded is ReviewAsked for r, as the change that added it answered it, when that change asked for
// a review, else ReposAdded.
func RepoAdded(by core.Actor, r core.Repo) Event {
	if r.ReviewRequested {
		return ReviewAsked(by, r.Workspace, core.Deref(r.URL))
	}
	return ReposAdded(by, r.Workspace, r.Name)
}

// Config names the channels; each is on when its settings are set.
type Config struct {
	Server        string // the server's public URL, which names it in every message
	SlackWebhook  string // a Slack incoming webhook's URL, itself a secret
	TelegramToken string // a Telegram bot's token, with TelegramChat
	TelegramChat  string // a chat id or @channel
	TelegramAPI   string // the Bot API's base; "" = https://api.telegram.org
}

// Option sets up a Notifier as it is built.
type Option func(*Notifier)

// OnFailure makes the Notifier call fn with the channel's name, ChannelSlack or ChannelTelegram,
// each time it gives a message up on that channel: refused, or still failing after the last
// try. The metrics count it.
func OnFailure(fn func(channel string)) Option {
	return func(n *Notifier) { n.failed = fn }
}

// Result is one channel's answer to Test.
type Result struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Reason  string `json:"reason"`
}

// timing is how the sender queues, waits and retries.
type timing struct {
	queue    int           // events waiting, of the merged kinds and of the others each
	request  time.Duration // one request to a channel
	attempts int           // tries per message and channel
	backoff  time.Duration // before the second try; it doubles after
	maxWait  time.Duration // the longest Retry-After honoured; a longer one gives the message up
	burst    time.Duration // how long the merged kinds wait for more to merge with
	maxItems int           // names one message lists; the rest are counted
	test     time.Duration // Test's request
	dropLog  time.Duration // the least time between two log lines of dropped events
}

var defaultTiming = timing{
	queue: 64, request: 10 * time.Second, attempts: 3, backoff: time.Second,
	maxWait: 30 * time.Second, burst: 5 * time.Second, maxItems: 20, test: 5 * time.Second,
	dropLog: time.Minute,
}

// Notifier sends Events to every configured channel; a nil *Notifier does nothing.
type Notifier struct {
	server   string
	channels []channel
	logger   zerolog.Logger
	failed   func(channel string) // see OnFailure; never nil
	t        timing
	ctx      context.Context // the sends'; cancelled once Close gives up
	cancel   context.CancelFunc
	wake     chan struct{}
	stop     chan struct{}
	done     chan struct{}

	mu      sync.Mutex
	urgent  []Event   // the kinds that are not merged, oldest first
	bulk    []pending // the merged kinds, one per kind, workspace and actor
	bulkDue time.Time // when bulk is sent; zero while it is empty
	closed  bool
	dropped int       // events dropped since the last log line of them
	dropLog time.Time // when that line was written
}

// pending is a merged Event and how many names it holds beyond maxItems.
type pending struct {
	Event
	more int
	seen map[string]bool // the URLs to review already counted
}

// add lists items up to limit names and counts the rest. A URL to review counts once: within a
// workspace it names one repository, while two repositories may share a name.
func (p *pending) add(items []string, limit int) {
	for _, it := range items {
		if p.Kind == RepoReview {
			if p.seen[it] {
				continue
			}
			if p.seen == nil {
				p.seen = map[string]bool{}
			}
			p.seen[it] = true
		}
		if len(p.Items) < limit {
			p.Items = append(p.Items, it)
		} else {
			p.more++
		}
	}
}

// New starts the sender for cfg's channels; nil when none is set.
func New(cfg Config, logger zerolog.Logger, opts ...Option) *Notifier {
	return newNotifier(cfg, logger, defaultTiming, opts...)
}

func newNotifier(cfg Config, logger zerolog.Logger, t timing, opts ...Option) *Notifier {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var chs []channel
	if cfg.SlackWebhook != "" {
		chs = append(chs, slack{url: cfg.SlackWebhook, client: client})
	}
	if cfg.TelegramToken != "" && cfg.TelegramChat != "" {
		api := cfg.TelegramAPI
		if api == "" {
			api = "https://api.telegram.org"
		}
		chs = append(chs, telegram{url: api + "/bot" + cfg.TelegramToken + "/sendMessage", chat: cfg.TelegramChat, client: client})
	}
	if len(chs) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := &Notifier{
		server: cfg.Server, channels: chs, logger: logger.With().Str("component", "adminalert").Logger(), failed: func(string) {}, t: t,
		ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
	for _, opt := range opts {
		opt(n)
	}
	safego.Go(n.logger, "admin alerts", n.run)
	return n
}

// Channels names the channels that are on: "slack", "telegram".
func (n *Notifier) Channels() []string {
	if n == nil {
		return nil
	}
	out := make([]string, len(n.channels))
	for i, ch := range n.channels {
		out[i] = ch.name()
	}
	return out
}

// Send queues e for every channel and returns at once; a full queue drops it, counted in a log
// line at most once per dropLog.
func (n *Notifier) Send(e Event) {
	if n == nil || len(e.Items) == 0 {
		return
	}
	n.mu.Lock()
	queued := n.queue(e)
	dropped := 0
	if !queued {
		n.dropped++
		if now := time.Now(); now.Sub(n.dropLog) >= n.t.dropLog {
			dropped, n.dropped, n.dropLog = n.dropped, 0, now
		}
	}
	n.mu.Unlock()
	if dropped > 0 {
		n.logDropped(dropped)
	}
	if !queued {
		return
	}
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

// logDropped logs that count events were dropped.
func (n *Notifier) logDropped(count int) {
	n.logger.Warn().Int("events", count).Msg("admin alerts dropped: the queue is full or the server is stopping")
}

// queue adds e, merging a merged kind into the event of the same kind, workspace and actor. The
// caller holds n.mu.
func (n *Notifier) queue(e Event) bool {
	if n.closed {
		return false
	}
	if !e.Kind.merged() {
		if len(n.urgent) >= n.t.queue {
			return false
		}
		n.urgent = append(n.urgent, e)
		return true
	}
	for i := range n.bulk {
		p := &n.bulk[i]
		if p.Kind == e.Kind && p.Where == e.Where && p.Actor == e.Actor {
			p.add(e.Items, n.t.maxItems)
			return true
		}
	}
	if len(n.bulk) >= n.t.queue {
		return false
	}
	p := pending{Event: e}
	p.Items = nil // the caller's slice is not appended to
	p.add(e.Items, n.t.maxItems)
	n.bulk = append(n.bulk, p)
	if n.bulkDue.IsZero() {
		n.bulkDue = time.Now().Add(n.t.burst)
	}
	return true
}

// next takes the event to send now: the oldest unmerged one, else a merged one once its burst is
// over, or at once while draining. Without one, wait is how long until the merged ones are due,
// 0 for none.
func (n *Notifier) next(draining bool) (p pending, ok bool, wait time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.urgent) > 0 {
		e := n.urgent[0]
		n.urgent = n.urgent[1:]
		return pending{Event: e}, true, 0
	}
	if len(n.bulk) == 0 {
		return pending{}, false, 0
	}
	if wait := time.Until(n.bulkDue); wait > 0 && !draining {
		return pending{}, false, wait
	}
	p = n.bulk[0]
	n.bulk = n.bulk[1:]
	if len(n.bulk) == 0 {
		n.bulkDue = time.Time{}
	}
	return p, true, 0
}

// run is the sender: it posts each event in turn until Close, then drains what is queued.
func (n *Notifier) run() {
	defer close(n.done)
	for {
		if n.ctx.Err() != nil { // Close gave up while a send was in flight
			n.drain()
			return
		}
		p, ok, wait := n.next(false)
		if ok {
			n.deliver(p)
			continue
		}
		var due <-chan time.Time
		if wait > 0 {
			due = time.After(wait)
		}
		select {
		case <-n.wake:
		case <-due:
		case <-n.stop:
			n.drain()
			return
		}
	}
}

// drain posts what is queued until it is empty or Close gives up, and logs what is left.
func (n *Notifier) drain() {
	for n.ctx.Err() == nil {
		p, ok, _ := n.next(true)
		if !ok {
			return
		}
		n.deliver(p)
	}
	n.mu.Lock()
	left := len(n.urgent) + len(n.bulk)
	n.urgent, n.bulk = nil, nil
	n.mu.Unlock()
	if left > 0 {
		n.logger.Warn().Int("events", left).Msg("admin alerts dropped: the server stopped before they were sent")
	}
}

// deliver posts p to every channel.
func (n *Notifier) deliver(p pending) {
	text := n.text(p)
	for _, ch := range n.channels {
		n.post(ch, p.Kind, text)
	}
}

// post sends text to ch, retrying a failure that may pass: an error status but a refusal, no
// answer, or a 429 whose wait is within maxWait, which it honours.
func (n *Notifier) post(ch channel, kind Kind, text string) {
	pause := n.t.backoff
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(n.ctx, n.t.request)
		err := ch.send(ctx, text)
		cancel()
		if err == nil {
			return
		}
		if n.ctx.Err() != nil {
			n.logger.Warn().Str("channel", ch.name()).Str("kind", string(kind)).Msg("admin alert not sent: the server stopped")
			return
		}
		retry := attempt < n.t.attempts && err.reason != ReasonRefused
		wait := pause
		pause *= 2
		if err.reason == ReasonRateLimited && err.retryAfter > 0 {
			wait = err.retryAfter
			retry = retry && wait <= n.t.maxWait
		}
		ev := n.logger.Warn().Str("channel", ch.name()).Str("kind", string(kind)).Str("reason", err.reason).Int("attempt", attempt)
		if err.status != 0 {
			ev = ev.Int("status", err.status)
		}
		if !retry {
			ev.Msg("admin alert not sent")
			n.failed(ch.name())
			return
		}
		ev.Dur("retry_in", wait).Msg("admin alert failed; retrying")
		select {
		case <-time.After(wait):
		case <-n.ctx.Done():
			n.logger.Warn().Str("channel", ch.name()).Str("kind", string(kind)).Msg("admin alert not sent: the server stopped")
			return
		}
	}
}

// Test sends a test message, saying by asked for it, to every channel once, now, and answers
// each one's result.
func (n *Notifier) Test(ctx context.Context, by string) []Result {
	if n == nil {
		return []Result{}
	}
	text := n.header() + "Test notification from the CardOut admin panel, sent by " + quoted(by) + "."
	out := make([]Result, len(n.channels))
	for i, ch := range n.channels {
		c, cancel := context.WithTimeout(ctx, n.t.test)
		err := ch.send(c, text)
		cancel()
		out[i] = Result{Channel: ch.name(), OK: err == nil}
		if err != nil {
			out[i].Reason = err.reason
			n.logger.Warn().Str("channel", ch.name()).Str("reason", err.reason).Int("status", err.status).Msg("admin alert test not sent")
		}
	}
	return out
}

// Close stops taking events and drains the queue until it is empty or ctx ends; it answers
// ctx's error when what was left had to be dropped.
func (n *Notifier) Close(ctx context.Context) error {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	first := !n.closed
	n.closed = true
	n.mu.Unlock()
	if first {
		close(n.stop)
	}
	var err error
	select {
	case <-n.done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	n.cancel()
	<-n.done
	n.mu.Lock()
	dropped := n.dropped
	n.dropped = 0
	n.mu.Unlock()
	if dropped > 0 {
		n.logDropped(dropped)
	}
	return err
}
