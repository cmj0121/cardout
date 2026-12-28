//go:build e2e

// The headless Chrome the browser tests share, and their page helpers.

package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// ChromeEnv names the Chrome or Chromium executable; unset, chromedp looks in the usual places.
const ChromeEnv = "CARDOUT_E2E_CHROME"

// waitTimeout bounds each wait for the board to show something.
var waitTimeout = 15 * time.Second

// newBrowser starts a headless Chrome of the test's own and returns its first tab; the
// browser is closed when the test ends. A Chrome that cannot start fails t, saying how to
// point at one.
func newBrowser(t *testing.T) context.Context {
	t.Helper()
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.WindowSize(1600, 1000),
		chromedp.UserDataDir(t.TempDir()),
	)
	if path := os.Getenv(ChromeEnv); path != "" {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s=%s: %v", ChromeEnv, path, err)
		}
		opts = append(opts, chromedp.ExecPath(path))
	}
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancel := chromedp.NewContext(alloc)
	t.Cleanup(func() {
		cancel()
		cancelAlloc()
	})
	if err := chromedp.Do(ctx); err != nil {
		t.Fatalf("start Chrome: %v; install Chrome or Chromium, or set %s to its executable", err, ChromeEnv)
	}
	screenshotOnFailure(t, ctx)
	return ctx
}

// newTab opens another tab in the browser of tab.
func newTab(t *testing.T, tab context.Context) context.Context {
	t.Helper()
	ctx, cancel := chromedp.NewContext(tab)
	t.Cleanup(cancel)
	if err := chromedp.Do(ctx); err != nil {
		t.Fatalf("open a tab: %v", err)
	}
	screenshotOnFailure(t, ctx)
	return ctx
}

// shots numbers the screenshots of one run, so two tabs of a test never share a file.
var shots atomic.Int64

// screenshotOnFailure saves what tab shows when t fails, as <test>-<n>.png next to the
// cardout serve log, which a failed run keeps. It must be called after the tab's own cleanup
// is registered, so it runs while the tab is still open.
func screenshotOnFailure(t *testing.T, tab context.Context) {
	t.Helper()
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		ctx, cancel := context.WithTimeout(tab, 5*time.Second)
		defer cancel()
		png, err := chromedp.Run(ctx, chromedp.FullScreenshot(100))
		if err != nil {
			t.Logf("screenshot: %v", err)
			return
		}
		name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
		path := filepath.Join(filepath.Dir(logPath), fmt.Sprintf("%s-%d.png", name, shots.Add(1)))
		if err := os.WriteFile(path, png, 0o600); err != nil {
			t.Logf("screenshot: %v", err)
			return
		}
		t.Logf("screenshot: %s", path)
	})
}

// do runs actions in tab, each wait bounded by waitTimeout, failing t with what as context.
func do(t *testing.T, tab context.Context, what string, actions ...chromedp.Action[chromedp.Void]) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, waitTimeout)
	defer cancel()
	if err := chromedp.Do(ctx, actions...); err != nil {
		t.Fatalf("%s: %v (cardout serve log: %s)", what, err, logPath)
	}
}

// openBoard loads repo's board in tab, waits until it shows its columns and its live stream
// is connected, and marks the page, so stillLoaded can tell it was never reloaded.
func openBoard(t *testing.T, tab context.Context, repo string) {
	t.Helper()
	do(t, tab, "open the board",
		chromedp.Navigate(server.URL+"/#/board?repo="+repo),
		chromedp.WaitVisible(chromedp.CSS(`.board .pile-initial`)),
		chromedp.WaitVisible(chromedp.CSS(`#live.live-live`)),
		chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := chromedp.Evaluate[bool](`window.e2eLoaded = true`)(ctx, tg)
			return err
		}),
	)
}

// cardIn is the selector of the tile of key in the column of status.
func cardIn(status, key string) string {
	return fmt.Sprintf(`.stack[data-status=%q] .board-card[data-key=%q]`, status, key)
}

// clickAt clicks where the element of selector is, as a person does. chromedp.Click looks the
// node up first, and fails when a live redraw of the board replaces it before the click.
func clickAt(selector string) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		at, err := chromedp.Evaluate[[]float64](fmt.Sprintf(`(() => {
			const box = document.querySelector(%q).getBoundingClientRect();
			return [box.x + box.width / 2, box.y + box.height / 2];
		})()`, selector))(ctx, tg)
		if err != nil {
			return err
		}
		_, err = chromedp.MouseClickXY(at[0], at[1])(ctx, tg)
		return err
	})
}

// waitCard waits until tab shows the tile of key in the column of status.
func waitCard(t *testing.T, tab context.Context, status, key string) {
	t.Helper()
	do(t, tab, fmt.Sprintf("wait for %s in %s", key, status),
		chromedp.WaitVisible(chromedp.CSS(cardIn(status, key))))
}

// stillLoaded fails t when tab's page was reloaded since openBoard.
func stillLoaded(t *testing.T, tab context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, waitTimeout)
	defer cancel()
	loaded, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`window.e2eLoaded === true`))
	if err != nil {
		t.Fatalf("read the page mark: %v", err)
	}
	if !loaded {
		t.Fatal("the board page was reloaded")
	}
}
