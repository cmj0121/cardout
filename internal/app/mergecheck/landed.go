// The scan for landed work: which passed cards have their trailer on the default branch.

package mergecheck

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// ScanBranch is the branch trailers land on: the rules' git.default_branch when it is set
// (differs from the default), else the discovered default branch.
func ScanBranch(rules core.Rules, discovered string) string {
	if rules.DefaultBranch != core.DefaultRules().DefaultBranch || discovered == "" {
		return rules.DefaultBranch
	}
	return discovered
}

// scan merges the repo's due passed cards whose trailer landed and counts a check for the
// others. A card with a verify base counts only trailers in base..branch; one without counts the
// full window (oldest such card's creation minus 24 h). A card whose base is no longer on the
// branch is not landed and its check says so. Any other read failure returns read as unreadable
// and counts nothing, with the failure as cause; a store failure is returned as err.
func (m *Checker) scan(ctx context.Context, repo core.Repo, src gitsrc.Source, read core.RepoRead) (_ core.RepoRead, cause, err error) {
	due, _, err := m.st.MergeDue(ctx, repo.Hash)
	if err != nil || len(due) == 0 {
		return read, nil, err
	}
	rules, err := m.st.GetRules(ctx, repo.Hash)
	if err != nil {
		return read, nil, err
	}
	branch := ScanBranch(rules, read.DefaultBranch)
	sc, next, err := m.landed(ctx, src, branch, rules.Trailer, due)
	if err != nil {
		return core.RepoRead{Status: core.ReadUnreadable, Error: err.Error(), DefaultBranch: read.DefaultBranch}, err, nil
	}
	if next.SHA != "" {
		read.CursorSHA, read.CursorAt = next.SHA, &next.At
	}
	res, err := m.st.MergeCheck(ctx, repo.Hash, sc, core.System)
	if err != nil {
		return read, nil, err
	}
	m.log.Of(ctx, &m.logger).Info().Str("repo", repo.Hash).Strs("merged", res.Merged).Strs("counted", res.Counted).
		Strs("blocked", res.Blocked).Msg("merge check")
	return read, nil, nil
}

// landed returns the merge scan of due on branch and the cursor after the window read, if one was.
// Its errors are read failures.
func (m *Checker) landed(ctx context.Context, src gitsrc.Source, branch, key string,
	due []core.Card) (core.MergeScan, gitsrc.Cursor, error) {
	sc := core.MergeScan{Notes: map[string]string{}}
	var next gitsrc.Cursor
	var since time.Time
	for _, c := range due {
		sc.Checked = append(sc.Checked, c.Key)
		if c.VerifyBase != nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, c.CreatedAt)
		if err != nil {
			return sc, next, fmt.Errorf("card %s created at %q: %w", c.Key, c.CreatedAt, err)
		}
		if since.IsZero() || at.Before(since) {
			since = at
		}
	}
	var window map[string]bool // trailer values in the full window
	if !since.IsZero() {
		cs, n, err := m.rd.Commits(ctx, src, branch, key, since.Add(-24*time.Hour), gitsrc.Cursor{})
		if err != nil {
			return sc, next, err
		}
		window, next = trailerSet(cs), n
	}
	ranges := map[string]map[string]bool{} // verify base -> trailer values in base..branch; nil = base gone
	for _, c := range due {
		set := window
		if c.VerifyBase != nil {
			base := *c.VerifyBase
			if _, ok := ranges[base]; !ok {
				cs, err := m.rd.Range(ctx, src, base, branch, key)
				if e, nf := errors.AsType[*gitsrc.ReadError](err); nf && e.Reason == gitsrc.ReasonNotFound {
					ranges[base] = nil
				} else if err != nil {
					return sc, next, err
				} else {
					ranges[base] = trailerSet(cs)
				}
			}
			if set = ranges[base]; set == nil {
				sc.Notes[c.Key] = fmt.Sprintf("verify base %s is no longer on %s", base[:min(len(base), 7)], branch)
			}
		}
		if set[c.Key] {
			sc.Landed = append(sc.Landed, core.Landing{Key: c.Key, Base: c.VerifyBase})
		}
	}
	return sc, next, nil
}

// trailerSet returns the trailer values of cs that have the card key form CO-<HASH>-<n>.
func trailerSet(cs []gitsrc.Commit) map[string]bool {
	set := map[string]bool{}
	for _, c := range cs {
		for _, v := range c.Trailers {
			v = strings.ToUpper(strings.TrimSpace(v))
			if _, ok := core.KeyRepo(v); ok {
				set[v] = true
			}
		}
	}
	return set
}
