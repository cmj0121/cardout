// The fake repository readers: one serving from memory, one that also checks the token, one that waits.

package apptest

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cmj0121/cardout/internal/gitsrc"
)

// Reader serves repositories from memory: every URL is readable on branch "main" with no
// .cardout.yaml and no commits unless files, history or errs say otherwise. It never touches
// the network.
type Reader struct {
	Mu      sync.Mutex
	files   map[string][]byte          // canonical URL -> .cardout.yaml
	errs    map[string]error           // canonical URL -> error of every read
	history map[string][]gitsrc.Commit // canonical URL -> commits of the branch, newest first in branch order
	ScanErr error                      // error of Range and Commits only
	Probes  []gitsrc.Source
	Scans   []gitsrc.Cursor
}

// NewReader returns a Reader with nothing set.
func NewReader() *Reader {
	return &Reader{files: map[string][]byte{}, errs: map[string]error{}, history: map[string][]gitsrc.Commit{}}
}

// Push adds a commit at the head of url's branch.
func (f *Reader) Push(url string, c gitsrc.Commit) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.history[url] = append([]gitsrc.Commit{c}, f.history[url]...)
}

// SetFile makes text the .cardout.yaml of url.
func (f *Reader) SetFile(url, text string) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.files[url] = []byte(text)
}

// DropFile removes the .cardout.yaml of url: ReadFile then finds no file.
func (f *Reader) DropFile(url string) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	delete(f.files, url)
}

// SetErr fails every read of url with err; nil lets them through again.
func (f *Reader) SetErr(url string, err error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if err == nil {
		delete(f.errs, url)
		return
	}
	f.errs[url] = err
}

// Probed returns the source of every Probe so far.
func (f *Reader) Probed() []gitsrc.Source {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return append([]gitsrc.Source(nil), f.Probes...)
}

// Probe records src and answers the branch main, or url's error.
func (f *Reader) Probe(_ context.Context, src gitsrc.Source) (string, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.Probes = append(f.Probes, src)
	if err := f.errs[src.URL]; err != nil {
		return "", err
	}
	return "main", nil
}

// Head returns the newest commit of the history; unsupported when it is empty.
func (f *Reader) Head(_ context.Context, src gitsrc.Source, _ string) (string, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if err := f.errs[src.URL]; err != nil {
		return "", err
	}
	if h := f.history[src.URL]; len(h) > 0 {
		return h[0].SHA, nil
	}
	return "", &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}
}

// before returns the commits of url newer than sha in branch order; ok false when sha is absent.
func (f *Reader) before(url, sha string) ([]gitsrc.Commit, bool) {
	h := f.history[url]
	for i, c := range h {
		if c.SHA == sha {
			return h[:i], true
		}
	}
	return nil, false
}

// ReadFile returns url's .cardout.yaml; nil when it has none.
func (f *Reader) ReadFile(_ context.Context, src gitsrc.Source, _, _ string) ([]byte, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if err := f.errs[src.URL]; err != nil {
		return nil, err
	}
	return f.files[src.URL], nil
}

// Range returns the commits newer than base; not_found when base is not in the history.
func (f *Reader) Range(_ context.Context, src gitsrc.Source, base, _, _ string) ([]gitsrc.Commit, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.ScanErr != nil {
		return nil, f.ScanErr
	}
	cs, ok := f.before(src.URL, base)
	if !ok {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return cs, nil
}

// Commits returns the commits after cur, or those at or after since when cur is zero.
func (f *Reader) Commits(_ context.Context, src gitsrc.Source, _, _ string, since time.Time, cur gitsrc.Cursor) ([]gitsrc.Commit, gitsrc.Cursor, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.Scans = append(f.Scans, cur)
	if f.ScanErr != nil {
		return nil, gitsrc.Cursor{}, f.ScanErr
	}
	h := f.history[src.URL]
	var cs []gitsrc.Commit
	if cur.SHA != "" {
		cs, _ = f.before(src.URL, cur.SHA)
	} else {
		for _, c := range h {
			if !c.At.Before(since) {
				cs = append(cs, c)
			}
		}
	}
	next := cur
	if len(h) > 0 {
		next = gitsrc.Cursor{SHA: h[0].SHA, At: h[0].At}
	}
	return cs, next, nil
}

// InstallReader serves the repositories in private only to reads carrying InstToken.
type InstallReader struct {
	*Reader
	Private map[string]bool
	Mu      sync.Mutex
	Tokens  []string // the token of every Commits and ReadFile call
}

func (p *InstallReader) check(src gitsrc.Source) error {
	p.Mu.Lock()
	p.Tokens = append(p.Tokens, src.Token)
	p.Mu.Unlock()
	if p.Private[src.URL] && src.Token != InstToken {
		return &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return nil
}

func (p *InstallReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if err := p.check(src); err != nil {
		return "", err
	}
	return p.Reader.Probe(ctx, src)
}

func (p *InstallReader) ReadFile(ctx context.Context, src gitsrc.Source, branch, path string) ([]byte, error) {
	if err := p.check(src); err != nil {
		return nil, err
	}
	return p.Reader.ReadFile(ctx, src, branch, path)
}

func (p *InstallReader) Commits(ctx context.Context, src gitsrc.Source, branch, key string, since time.Time, cur gitsrc.Cursor) ([]gitsrc.Commit, gitsrc.Cursor, error) {
	if err := p.check(src); err != nil {
		return nil, cur, err
	}
	return p.Reader.Commits(ctx, src, branch, key, since, cur)
}

// GatedReader holds every Probe until Open is closed, counting the probes in flight.
type GatedReader struct {
	*Reader
	Open chan struct{}

	mu             sync.Mutex
	inFlight, peak int
}

// Probe waits for Open, or for ctx to end.
func (g *GatedReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	g.mu.Lock()
	g.inFlight++
	g.peak = max(g.peak, g.inFlight)
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.inFlight--
		g.mu.Unlock()
	}()
	select {
	case <-g.Open:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return g.Reader.Probe(ctx, src)
}

// Counts returns the probes in flight now, and the most there were at once.
func (g *GatedReader) Counts() (int, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inFlight, g.peak
}

// CountingReader counts every read of any kind that reaches its Reader.
type CountingReader struct {
	gitsrc.Reader
	Reads atomic.Int64
}

func (r *CountingReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	r.Reads.Add(1)
	return r.Reader.Probe(ctx, src)
}

func (r *CountingReader) Head(ctx context.Context, src gitsrc.Source, branch string) (string, error) {
	r.Reads.Add(1)
	return r.Reader.Head(ctx, src, branch)
}

func (r *CountingReader) ReadFile(ctx context.Context, src gitsrc.Source, branch, path string) ([]byte, error) {
	r.Reads.Add(1)
	return r.Reader.ReadFile(ctx, src, branch, path)
}

func (r *CountingReader) Range(ctx context.Context, src gitsrc.Source, base, branch, key string) ([]gitsrc.Commit, error) {
	r.Reads.Add(1)
	return r.Reader.Range(ctx, src, base, branch, key)
}

func (r *CountingReader) Commits(ctx context.Context, src gitsrc.Source, branch, key string, since time.Time, cur gitsrc.Cursor) ([]gitsrc.Commit, gitsrc.Cursor, error) {
	r.Reads.Add(1)
	return r.Reader.Commits(ctx, src, branch, key, since, cur)
}
