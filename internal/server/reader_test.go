package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/web"
)

// fakeReader serves repositories from memory: every URL is readable on branch "main" with no
// .cardout.yaml and no commits unless files, history or errs say otherwise. It never touches
// the network.
type fakeReader struct {
	mu      sync.Mutex
	files   map[string][]byte          // canonical URL -> .cardout.yaml
	errs    map[string]error           // canonical URL -> error of every read
	history map[string][]gitsrc.Commit // canonical URL -> commits of the branch, newest first in branch order
	scanErr error                      // error of Range and Commits only
	probes  []gitsrc.Source
	ranges  []string // bases Range was called with
	scans   []gitsrc.Cursor
}

func newFakeReader() *fakeReader {
	return &fakeReader{files: map[string][]byte{}, errs: map[string]error{}, history: map[string][]gitsrc.Commit{}}
}

// push adds a commit at the head of url's branch.
func (f *fakeReader) push(url string, c gitsrc.Commit) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.history[url] = append([]gitsrc.Commit{c}, f.history[url]...)
}

func (f *fakeReader) setFile(url, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[url] = []byte(text)
}

// dropFile removes the .cardout.yaml of url: ReadFile then finds no file.
func (f *fakeReader) dropFile(url string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, url)
}

func (f *fakeReader) setErr(url string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.errs, url)
		return
	}
	f.errs[url] = err
}

func (f *fakeReader) probed() []gitsrc.Source {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]gitsrc.Source(nil), f.probes...)
}

func (f *fakeReader) Probe(_ context.Context, src gitsrc.Source) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probes = append(f.probes, src)
	if err := f.errs[src.URL]; err != nil {
		return "", err
	}
	return "main", nil
}

// Head returns the newest commit of the history; unsupported when it is empty.
func (f *fakeReader) Head(_ context.Context, src gitsrc.Source, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errs[src.URL]; err != nil {
		return "", err
	}
	if h := f.history[src.URL]; len(h) > 0 {
		return h[0].SHA, nil
	}
	return "", &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}
}

// before returns the commits of url newer than sha in branch order; ok false when sha is absent.
func (f *fakeReader) before(url, sha string) ([]gitsrc.Commit, bool) {
	h := f.history[url]
	for i, c := range h {
		if c.SHA == sha {
			return h[:i], true
		}
	}
	return nil, false
}

func (f *fakeReader) ReadFile(_ context.Context, src gitsrc.Source, _, _ string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errs[src.URL]; err != nil {
		return nil, err
	}
	return f.files[src.URL], nil
}

func (f *fakeReader) Range(_ context.Context, src gitsrc.Source, base, _, _ string) ([]gitsrc.Commit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ranges = append(f.ranges, base)
	if f.scanErr != nil {
		return nil, f.scanErr
	}
	cs, ok := f.before(src.URL, base)
	if !ok {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return cs, nil
}

// Commits returns the commits after cur, or those at or after since when cur is zero.
func (f *fakeReader) Commits(_ context.Context, src gitsrc.Source, _, _ string, since time.Time, cur gitsrc.Cursor) ([]gitsrc.Commit, gitsrc.Cursor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scans = append(f.scans, cur)
	if f.scanErr != nil {
		return nil, gitsrc.Cursor{}, f.scanErr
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

// newTestServer is New over st with a fresh fakeReader (later opts may replace it).
func newTestServer(logger zerolog.Logger, st store.Store, opts ...Option) http.Handler {
	return New(logger, web.Assets(), st, append([]Option{WithReader(newFakeReader())}, opts...)...)
}
