package safego

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
)

func TestCallReturnsPanic(t *testing.T) {
	err := Call("job", func() { panic("boom") })
	var p *PanicError
	if !errors.As(err, &p) || p.Name != "job" || p.Value != "boom" || !strings.Contains(string(p.Stack), "safego_test.go") {
		t.Fatalf("Call = %v", err)
	}
	if err.Error() != "job panicked: boom" {
		t.Fatalf("Error() = %q", err.Error())
	}
	if err := Call("job", func() {}); err != nil {
		t.Fatalf("Call without a panic = %v", err)
	}
}

func TestDoLogsOneErrorWithStack(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	if !Do(logger, "merge check", func() { panic(errors.New("nil map")) }) {
		t.Fatal("Do reported no panic")
	}
	var line map[string]string
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("log = %q: %v", buf.String(), err)
	}
	if line["level"] != "error" || line["goroutine"] != "merge check" || line["panic"] != "nil map" ||
		!strings.Contains(line["stack"], "safego_test.go") {
		t.Fatalf("log = %v", line)
	}
	buf.Reset()
	if Do(logger, "quiet", func() {}) || buf.Len() != 0 {
		t.Fatalf("Do without a panic logged %q", buf.String())
	}
}

// TestGoKeepsTheProcess: a panic in a goroutine started with Go is logged, and the test
// process, which a bare panic would end, carries on.
func TestGoKeepsTheProcess(t *testing.T) {
	var (
		mu  sync.Mutex
		buf bytes.Buffer
	)
	done := make(chan struct{})
	logger := zerolog.New(zerolog.SyncWriter(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		defer close(done)
		return buf.Write(p)
	})))
	Go(logger, "signal watch", func() { panic("boom") })
	<-done
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(buf.String(), `"goroutine":"signal watch"`) {
		t.Fatalf("log = %q", buf.String())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
