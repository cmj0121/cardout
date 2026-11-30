package store

import (
	"context"
	"database/sql"
	"net/url"
	"slices"
	"strings"
)

// MaxIssues bounds one ImportIssues call.
const MaxIssues = 5000

// checkIssue rejects an issue whose number is not positive or whose URL is not an https URL with a host.
func checkIssue(i Issue) (Issue, error) {
	if i.Number <= 0 {
		return i, fail(Invalid, "issue number must be positive")
	}
	u, err := requireText(i.URL, "issue url", MaxPR)
	if err != nil {
		return i, err
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return i, fail(Invalid, "issue url must be an https URL")
	}
	return Issue{Number: i.Number, URL: u}, nil
}

func (s *SQL) ImportIssues(ctx context.Context, repo string, issues []NewIssue, by Actor) (IssueImport, error) {
	out := IssueImport{Imported: []Card{}}
	if by.Kind != "human" {
		return out, fail(Forbidden, "only a signed-in person can import issues")
	}
	if len(issues) > MaxIssues {
		return out, fail(Invalid, "at most %d issues can be imported at once", MaxIssues)
	}
	issues = slices.Clone(issues)
	for i := range issues {
		issue, err := checkIssue(issues[i].Issue)
		if err != nil {
			return out, err
		}
		issues[i].Issue = issue
		if err := validateFields(issues[i].Type, issues[i].Subject, issues[i].Summary, nil); err != nil {
			return out, err
		}
	}
	err := s.write(ctx, repo, func(tx *sql.Tx) error {
		out = IssueImport{Imported: []Card{}}
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		linked, err := s.linkedIssues(ctx, tx, repo)
		if err != nil {
			return err
		}
		order, err := s.rankedKeys(ctx, tx, repo)
		if err != nil {
			return err
		}
		var keys []string
		for _, in := range issues {
			if linked[in.Number] {
				out.Skipped++
				continue
			}
			linked[in.Number] = true
			issue := in.Issue
			key, err := s.insertRow(ctx, tx, NewCard{Repo: repo, Type: in.Type, Subject: in.Subject,
				Summary: strings.TrimSpace(in.Summary), Issue: &issue}, by)
			if err != nil {
				return err
			}
			keys = append(keys, key)
		}
		if len(keys) == 0 {
			return nil
		}
		if err := s.renumber(ctx, tx, append(order, keys...)); err != nil {
			return err
		}
		added := make(map[string]bool, len(keys))
		for _, k := range keys {
			added[k] = true
		}
		cards, err := s.loadCards(ctx, tx, "repo = ? AND issue_number IS NOT NULL", repo)
		for _, c := range cards {
			if added[c.Key] {
				out.Imported = append(out.Imported, c)
			}
		}
		return err
	})
	return out, err
}

// linkedIssues returns the issue numbers some card of repo links to.
func (s *SQL) linkedIssues(ctx context.Context, q querier, repo string) (map[int]bool, error) {
	rows, err := q.QueryContext(ctx, s.q("SELECT issue_number FROM cards WHERE repo = ? AND issue_number IS NOT NULL"), repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	linked := map[int]bool{}
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		linked[n] = true
	}
	return linked, rows.Err()
}
