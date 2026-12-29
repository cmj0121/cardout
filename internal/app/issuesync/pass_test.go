package issuesync

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// queryAt is the text query q answers on the SQLite database at path.
func queryAt(t *testing.T, path, q string) (out string) {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow(q).Scan(&out); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return out
}

// TestLookupTrustsNoOlderMarker: an outsider's issue from before the create, with the card's marker
// copied into it later, is not taken for the card's, though its number is lower.
func TestLookupTrustsNoOlderMarker(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	key := e.file(t, "crash")
	e.api.LoseCreate = true
	wantCalls(t, e.turn(t), "create crash")
	e.api.LoseCreate = false
	mine := e.api.Created[0]
	outsider := mine
	outsider.Number, outsider.CreatedAt = 5, mine.CreatedAt.Add(-time.Hour)
	list := []gitsrc.Issue{outsider}
	e.sync.gh = lookAPI{e.api, func(context.Context) ([]gitsrc.Issue, error) { return list, nil }}
	e.later(t)
	list = append(list, mine)
	wantCalls(t, e.turn(t))
	e.wantLinked(t, key, 101)

	other := e.file(t, "other")
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	wantCalls(t, e.turn(t), "create other")
	e.api.FailCreate = nil
	outsider.Body = core.IssueMarker(other, e.nonce(t, other))
	list = []gitsrc.Issue{outsider}
	e.later(t)
	wantCalls(t, e.turn(t), "create other")
	e.wantLinked(t, other, 102)
}

// nonce is the nonce of the waiting card key.
func (e *syncEnv) nonce(t *testing.T, key string) string {
	t.Helper()
	return queryAt(t, e.path, "SELECT issue_nonce FROM cards WHERE key = '"+key+"'")
}
