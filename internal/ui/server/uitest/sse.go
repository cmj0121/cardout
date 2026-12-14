// The event-stream client of the tests.

package uitest

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/app/notify"
)

// Stream is an open event stream, read block by block.
type Stream struct {
	resp   *http.Response
	blocks chan string
}

// OpenEvents opens the event stream of repo on the server at url.
func OpenEvents(t *testing.T, url, repo string) *Stream {
	t.Helper()
	return OpenStream(t, url+"/api/v1/repos/"+repo+"/events")
}

// OpenStream opens the event stream at url.
func OpenStream(t *testing.T, url string) *Stream {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return OpenStreamOf(t, req)
}

// StreamAs opens the event stream at url with cookie's session.
func StreamAs(t *testing.T, url string, cookie *http.Cookie) *Stream {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	return OpenStreamOf(t, req)
}

// OpenStreamOf sends req and checks it opens an event stream: its headers, then the retry and
// ready blocks.
func OpenStreamOf(t *testing.T, req *http.Request) *Stream {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for k, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no",
	} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	s := &Stream{resp: resp, blocks: make(chan string)}
	go func() {
		defer close(s.blocks)
		r := bufio.NewReader(resp.Body)
		var block strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if line == "\n" {
				s.blocks <- strings.TrimSuffix(block.String(), "\n")
				block.Reset()
				continue
			}
			block.WriteString(line)
		}
	}()
	if got := s.Next(t); got != "retry: 3000" {
		t.Fatalf("first block = %q", got)
	}
	if got := s.Next(t); got != "event: ready\ndata: {}" {
		t.Fatalf("second block = %q", got)
	}
	return s
}

// Blocks is the stream's blocks as they arrive; it is closed when the stream ends.
func (s *Stream) Blocks() <-chan string { return s.blocks }

// Close ends the stream from the client's side.
func (s *Stream) Close() { s.resp.Body.Close() }

// Next is the next block, failing when the stream ended or sends none within 5 seconds.
func (s *Stream) Next(t *testing.T) string {
	t.Helper()
	select {
	case b, ok := <-s.blocks:
		if !ok {
			t.Fatal("stream ended")
		}
		return b
	case <-time.After(5 * time.Second):
		t.Fatal("no event within 5s")
	}
	return ""
}

// Change is the next block, which must be a change.
func (s *Stream) Change(t *testing.T) notify.Change {
	t.Helper()
	b := s.Next(t)
	data, ok := strings.CutPrefix(b, "event: change\ndata: ")
	if !ok {
		t.Fatalf("block = %q, want a change", b)
	}
	var c notify.Change
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		t.Fatalf("decode %q: %v", data, err)
	}
	return c
}

// Ends waits for the stream to end, skipping what it still sends.
func (s *Stream) Ends(t *testing.T) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-s.blocks:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("the stream is still open")
		}
	}
}
