// Run reports: a coordinator's account of one run and its checks.

package core

import "strings"

// RunReport is a coordinator's report of one run over a repository.
type RunReport struct {
	ID     int64     `json:"id"`
	Repo   string    `json:"repo"`
	Agent  string    `json:"agent"`  // who filed it
	Run    string    `json:"run"`    // the run's name
	Reason string    `json:"reason"` // why the run ended
	Text   string    `json:"text"`   // Markdown; "" when none
	Cards  []RunCard `json:"cards"`  // never nil; in the given order
	At     string    `json:"at"`
}

// RunCard is the outcome of one card in a run.
type RunCard struct {
	Key     string `json:"key"`
	Outcome string `json:"outcome"`          // e.g. landed, passed, blocked, closed, skipped, failed
	Reason  string `json:"reason,omitempty"` // one line on why
}

// NewRunReport files a run report; Run "" takes the filing agent's name.
type NewRunReport struct {
	Repo, Run, Reason, Text string
	Cards                   []RunCard
}

// Run report limits, in runes after trimming, and the reports kept per repository.
const (
	MaxRunName    = 100
	MaxRunReason  = 1000
	MaxRunText    = 20000
	MaxRunCards   = 200
	MaxRunOutcome = 40
	MaxRunReports = 100
)

// CheckRunReport trims and checks a run report filed by the agent named agent.
func CheckRunReport(in NewRunReport, agent string) (NewRunReport, error) {
	out := NewRunReport{Repo: in.Repo, Cards: make([]RunCard, 0, len(in.Cards))}
	var err error
	run := in.Run
	if strings.TrimSpace(run) == "" {
		run = agent
	}
	if out.Run, err = RequireText(run, "run", MaxRunName); err != nil {
		return out, err
	}
	if out.Reason, err = RequireText(in.Reason, "reason", MaxRunReason); err != nil {
		return out, err
	}
	out.Text = strings.TrimSpace(in.Text)
	if err := CheckLength(out.Text, "text", MaxRunText); err != nil {
		return out, err
	}
	if len(in.Cards) > MaxRunCards {
		return out, Errorf(Invalid, "a run report holds at most %d cards", MaxRunCards)
	}
	for _, c := range in.Cards {
		key := strings.TrimSpace(c.Key)
		m := fullKeyPattern.FindStringSubmatch(key)
		if m == nil || m[1] != in.Repo {
			return out, Errorf(Invalid, "card key %q is not a card of repository %s", key, in.Repo)
		}
		outcome, err := RequireText(c.Outcome, "outcome of "+key, MaxRunOutcome)
		if err != nil {
			return out, err
		}
		reason := strings.TrimSpace(c.Reason)
		if err := CheckLength(reason, "reason of "+key, MaxRunReason); err != nil {
			return out, err
		}
		out.Cards = append(out.Cards, RunCard{Key: key, Outcome: outcome, Reason: reason})
	}
	return out, nil
}
