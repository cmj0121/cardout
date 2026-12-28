//go:build e2e

// The board's card actions in a browser: reorder, queue, unblock and close, and the
// dependency flow.

package e2e

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// cardDetail is what the flow tests read of one card: its rank and its activity.
type cardDetail struct {
	card
	Rank     int64 `json:"rank"`
	Activity []struct {
		Kind  string `json:"kind"`
		Actor struct {
			Kind string `json:"kind"`
		} `json:"actor"`
	} `json:"activity"`
}

// getCard reads key through the card API.
func getCard(t *testing.T, key string) cardDetail {
	t.Helper()
	var c cardDetail
	api(t, http.MethodGet, "/cards/"+key, nil, &c)
	return c
}

// rankOrder lists the keys of repo's cards in status, in the card API's rank order.
func rankOrder(t *testing.T, repo, status string) []string {
	t.Helper()
	var cards []cardDetail
	api(t, http.MethodGet, "/repos/"+repo+"/cards", nil, &cards)
	slices.SortStableFunc(cards, func(a, b cardDetail) int { return cmp.Compare(a.Rank, b.Rank) })
	var keys []string
	for _, c := range cards {
		if c.Status == status {
			keys = append(keys, c.Key)
		}
	}
	return keys
}

// waitRankOrder waits until the card API lists keys, in that rank order, as repo's cards in
// status: the board may show a move before the server has stored it.
func waitRankOrder(t *testing.T, repo, status string, keys ...string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		got := rankOrder(t, repo, status)
		if slices.Equal(got, keys) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the card API's rank order in %s is %v, want %v", status, got, keys)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// columnJS is a JavaScript expression for the keys tab shows in the column of status, in order.
func columnJS(status string) string {
	return fmt.Sprintf(`[...document.querySelectorAll('.stack[data-status=%q] > [data-key]')].map((el) => el.dataset.key)`, status)
}

// waitColumn waits until tab shows exactly keys, in that order, in the column of status.
func waitColumn(t *testing.T, tab context.Context, status string, keys ...string) {
	t.Helper()
	want, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	do(t, tab, fmt.Sprintf("wait for %s to read %v", status, keys),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`JSON.stringify(%s) === %q`, columnJS(status), want)))
}

// openMenu opens the tile menu of key in tab and returns the selector of its panel.
func openMenu(t *testing.T, tab context.Context, status, key string) string {
	t.Helper()
	panel := fmt.Sprintf(`[id=%q]`, "menu-"+key)
	do(t, tab, "open the menu of "+key,
		chromedp.Click(chromedp.CSS(cardIn(status, key)+" .tile-menu-button")),
		chromedp.WaitVisible(chromedp.CSS(panel)),
	)
	return panel
}

// A card moved in its column with the tile menu's Down and with Alt+↑ keeps its place after
// a reload, and the card API's rank order is the same.
func TestBoardReorder(t *testing.T) {
	repo := newRepo(t, "reorder")
	a := newCard(t, repo, "First")
	b := newCard(t, repo, "Second")
	c := newCard(t, repo, "Third")
	tab := newBrowser(t)
	openBoard(t, tab, repo)
	waitColumn(t, tab, "initial", a.Key, b.Key, c.Key)

	panel := openMenu(t, tab, "initial", a.Key)
	do(t, tab, "move the first card down",
		chromedp.Click(chromedp.CSS(panel+` [data-move="down"]`)))
	waitColumn(t, tab, "initial", b.Key, a.Key, c.Key)

	do(t, tab, "move the third card up with Alt+↑",
		chromedp.Focus(chromedp.CSS(cardIn("initial", c.Key)+" .card-subject")),
		chromedp.KeyEvent(kb.ArrowUp, chromedp.KeyModifiers(chromedp.ModifierAlt)),
	)
	waitColumn(t, tab, "initial", b.Key, c.Key, a.Key)

	waitRankOrder(t, repo, "initial", b.Key, c.Key, a.Key)
	do(t, tab, "reload the board",
		chromedp.Reload(),
		chromedp.WaitVisible(chromedp.CSS(`#live.live-live`)),
	)
	waitColumn(t, tab, "initial", b.Key, c.Key, a.Key)
}

// A card queued from its tile menu is queued, by a human.
func TestBoardQueue(t *testing.T) {
	repo := newRepo(t, "queue")
	c := newCard(t, repo, "Queue me")
	tab := newBrowser(t)
	openBoard(t, tab, repo)
	waitCard(t, tab, "initial", c.Key)

	panel := openMenu(t, tab, "initial", c.Key)
	do(t, tab, "queue the card",
		chromedp.Click(chromedp.CSS(panel+` button:has(.icon-queue)`)))
	waitCard(t, tab, "queued", c.Key)

	got := getCard(t, c.Key)
	if got.Status != "queued" {
		t.Fatalf("the card API reads status %q, want queued", got.Status)
	}
	var actor string
	for _, ev := range got.Activity {
		if ev.Kind == "queue" {
			actor = ev.Actor.Kind
		}
	}
	if actor != "human" {
		t.Fatalf("the queue event's actor is %q, want human (activity %+v)", actor, got.Activity)
	}
}

// A card an agent blocked over MCP goes to the status picked in the board's unblock form.
func TestBoardUnblock(t *testing.T) {
	repo := newRepo(t, "unblock")
	c := newCard(t, repo, "Blocked by an agent")
	api(t, http.MethodPost, "/cards/"+c.Key+"/queue", map[string]string{}, nil)
	sess := mcpSession(t)
	var pick struct {
		Token string `json:"pick_token"`
	}
	callTool(t, sess, "card_pick", map[string]any{"agent": "e2e", "key": c.Key}, &pick)
	callTool(t, sess, "card_block", map[string]any{
		"agent": "e2e", "key": c.Key, "pick_token": pick.Token, "cause": "question", "text": "which way?",
	}, nil)
	if got := getCard(t, c.Key); got.Status != "blocked" {
		t.Fatalf("after card_block the card API reads status %q, want blocked", got.Status)
	}

	tab := newBrowser(t)
	openBoard(t, tab, repo)
	form := `#dialog .card-action[data-action="unblock"]`
	do(t, tab, "open the unblock form",
		chromedp.Navigate(server.URL+"/#/card/"+c.Key),
		chromedp.Click(chromedp.CSS(`.modal-foot [data-action="unblock"]`)),
		chromedp.WaitVisible(chromedp.CSS(form+` [name=text]`)),
	)
	do(t, tab, "unblock to planning",
		chromedp.SetValue(chromedp.CSS(form+` select[name=to]`), "planning"),
		chromedp.SendKeys(chromedp.CSS(form+` [name=text]`), "go this way"),
		chromedp.Click(chromedp.CSS(form+` [type=submit]`)),
		chromedp.WaitNotVisible(chromedp.CSS(form)),
	)
	if got := getCard(t, c.Key); got.Status != "planning" {
		t.Fatalf("after the unblock the card API reads status %q, want planning", got.Status)
	}
}

// A card closed from its tile menu is closed and leaves the board.
func TestBoardClose(t *testing.T) {
	repo := newRepo(t, "close")
	c := newCard(t, repo, "Close me")
	tab := newBrowser(t)
	openBoard(t, tab, repo)
	waitCard(t, tab, "initial", c.Key)

	panel := openMenu(t, tab, "initial", c.Key)
	form := `#dialog .card-action[data-action="close"]`
	do(t, tab, "open the close form",
		chromedp.Click(chromedp.CSS(panel+` a[href*="action=close"]`)),
		chromedp.WaitVisible(chromedp.CSS(form+` [name=text]`)),
	)
	do(t, tab, "close the card",
		chromedp.SendKeys(chromedp.CSS(form+` [name=text]`), "not needed"),
		chromedp.Click(chromedp.CSS(form+` [type=submit]`)),
		chromedp.WaitNotVisible(chromedp.CSS(form)),
	)
	if got := getCard(t, c.Key); got.Status != "closed" {
		t.Fatalf("after the close the card API reads status %q, want closed", got.Status)
	}
	do(t, tab, "wait for the tile to leave the board",
		chromedp.WaitNotPresent(chromedp.CSS(`.stack .board-card[data-key="`+c.Key+`"]`)))
}

// The dependency flow, opened from the navbar, shows a card, the one waiting on it and their
// arrow; a card filed there with n joins it live, without leaving the flow.
func TestDependencyFlow(t *testing.T) {
	repo := newRepo(t, "deps")
	first := newCard(t, repo, "Goes first")
	var second card
	api(t, http.MethodPost, "/repos/"+repo+"/cards", map[string]any{
		"type": "task", "subject": "Waits on it", "ac": []string{"done"}, "dependsOn": []string{first.Key},
	}, &second)
	tab := newBrowser(t)
	openBoard(t, tab, repo)
	waitCard(t, tab, "initial", second.Key)

	node := func(key string) string { return fmt.Sprintf(`.flow-map .flow-node[data-key=%q]`, key) }
	link := `.navbar .nav-view[data-view="deps"]`
	do(t, tab, "open the dependency flow from the navbar",
		// The link names the repository once the navbar has loaded its own list.
		chromedp.Click(chromedp.CSS(link+`[href*="repo=`+repo+`"]`)),
		chromedp.WaitVisible(chromedp.CSS(link+`[aria-current="page"]`)),
		chromedp.WaitVisible(chromedp.CSS(node(first.Key))),
		chromedp.WaitVisible(chromedp.CSS(node(second.Key))),
		chromedp.WaitVisible(chromedp.CSS(fmt.Sprintf(
			`.flow-arrow.flow-waiting[data-from=%q][data-to=%q] .flow-line`, first.Key, second.Key))),
	)

	subject := "Filed from the flow"
	do(t, tab, "open the New card dialog with n",
		chromedp.WaitVisible(chromedp.CSS(`.navbar .nav-new:not([aria-disabled])`)),
		chromedp.KeyEvent("n"),
		chromedp.WaitVisible(chromedp.CSS(`#dialog .create-form [name=subject]`)),
		chromedp.WaitReady(chromedp.CSS(`#dialog .create-form [name=repo] option[value="`+repo+`"]`)),
	)
	do(t, tab, "fill and file the card",
		chromedp.SendKeys(chromedp.CSS(`#dialog .create-form [name=subject]`), subject),
		chromedp.SendKeys(chromedp.CSS(`#dialog .create-form [name=ac]`), "it shows on the flow"),
		chromedp.Click(chromedp.CSS(`#dialog .create-form [type=submit]`)),
		chromedp.WaitNotVisible(chromedp.CSS(`#dialog .create-form`)),
	)
	var found []card
	api(t, http.MethodGet, "/repos/"+repo+"/cards?q="+url.QueryEscape(subject), nil, &found)
	if len(found) != 1 {
		t.Fatalf("the card API lists %d cards with subject %q, want 1", len(found), subject)
	}
	do(t, tab, "wait for the card on the flow",
		// It has no dependencies, so it lands in the fold under the map, which stays closed.
		chromedp.WaitReady(chromedp.CSS(fmt.Sprintf(`.flow-loose .flow-node[data-key=%q] .card-subject`, found[0].Key))),
		chromedp.WaitVisible(chromedp.CSS(link+`[aria-current="page"]`)),
	)
	stillLoaded(t, tab)
}
