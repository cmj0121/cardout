// A repository's rules: reading them, syncing them and auditing what changed.

package sqlstore

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

func (s *SQL) rules(ctx context.Context, q querier, repo string) (core.Rules, error) {
	var text string
	err := q.QueryRowContext(ctx, s.q("SELECT rules FROM repo_rules WHERE repo = ?"), repo).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return core.DefaultRules(), nil
	}
	if err != nil {
		return core.Rules{}, err
	}
	r := core.DefaultRules()
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return core.Rules{}, fmt.Errorf("repo %s rules: %w", repo, err)
	}
	if r.Visibility == "" {
		r.Visibility = "private"
	}
	if r.Parallel == 0 {
		r.Parallel = core.DefaultRules().Parallel
	}
	if r.Skills == nil {
		r.Skills = []string{}
	}
	if r.AutoQueuedBy == "" {
		r.AutoQueuedBy = core.DefaultRules().AutoQueuedBy
	}
	if r.MergeMethod == "" {
		r.MergeMethod = core.DefaultRules().MergeMethod
	}
	if r.MaxReviewRounds == 0 {
		r.MaxReviewRounds = core.DefaultRules().MaxReviewRounds
	}
	if r.IssueSync == "" {
		r.IssueSync = core.DefaultRules().IssueSync
	}
	return r, nil
}

func (s *SQL) GetRules(ctx context.Context, repo string) (core.Rules, error) {
	var r core.Rules
	err := s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		var err error
		r, err = s.rules(ctx, q, repo)
		return err
	})
	return r, err
}

func (s *SQL) SyncRules(ctx context.Context, repo string, text []byte, source string, by core.Actor) (core.Repo, core.Rules, error) {
	by, err := core.WorkerActor(by)
	if err != nil {
		return core.Repo{}, core.Rules{}, err
	}
	if source != core.SourceRemote && source != core.SourceAgent {
		return core.Repo{}, core.Rules{}, core.Errorf(core.Invalid, "bad rules source %s", source)
	}
	if text != nil {
		if _, _, _, err := core.ParseRules(text); err != nil {
			return core.Repo{}, core.Rules{}, err
		}
	}
	var out core.Repo
	var r core.Rules
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		if err := s.approved(ctx, tx, repo); err != nil {
			return err
		}
		row, err := s.rulesRow(ctx, tx, repo)
		if err != nil {
			return err
		}
		if source == core.SourceRemote && text == nil && row.source.String == core.SourceAgent {
			// The default branch has no .cardout.yaml: the rules an agent sent stay in force, but for
			// being public and filing issues, which only that file may ask for.
			if err := s.lowerFileOnly(ctx, tx, repo, row, by); err != nil {
				return err
			}
			if r, err = s.rules(ctx, tx, repo); err != nil {
				return err
			}
			out, err = s.getRepo(ctx, tx, repo)
			return err
		}
		defaults := nullBytes(row.defaults)
		if r, err = s.storeRules(ctx, tx, repo, row, text, defaults, row.defaultsBy.String, source, by); err != nil {
			if core.CodeOf(err) == core.Invalid {
				return cmp.Or(checkDefaults(defaults), err)
			}
			return err
		}
		out, err = s.getRepo(ctx, tx, repo)
		return err
	})
	if err != nil {
		return core.Repo{}, core.Rules{}, err
	}
	return out, r, nil
}

// SyncDefaults stores the home defaults an agent sent (nil = none) and rebuilds the rules in force
// from them and the repository file they were last built from. Unchanged defaults write nothing;
// rows synced before the file was kept get the defaults on their next SyncRules, and so do rows
// whose stored defaults and file both no longer parse, which neither sync could replace alone.
func (s *SQL) SyncDefaults(ctx context.Context, repo string, defaults []byte, by core.Actor) (core.Repo, core.Rules, error) {
	by, err := core.WorkerActor(by)
	if err != nil {
		return core.Repo{}, core.Rules{}, err
	}
	if defaults != nil {
		if err := core.ParseDefaults(defaults); err != nil {
			return core.Repo{}, core.Rules{}, err
		}
	}
	var out core.Repo
	var r core.Rules
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		if err := s.approved(ctx, tx, repo); err != nil {
			return err
		}
		row, err := s.rulesRow(ctx, tx, repo)
		if err != nil {
			return err
		}
		switch {
		case row.defaults.Valid == (defaults != nil) && row.defaults.String == string(defaults):
			r, err = s.rules(ctx, tx, repo)
		case row.exists && !row.text.Valid, checkDefaults(nullBytes(row.defaults)) != nil && !parses(nullBytes(row.text)):
			if _, err = tx.ExecContext(ctx, s.q("UPDATE repo_rules SET defaults = ?, defaults_by = ? WHERE repo = ?"),
				core.NonEmpty(string(defaults)), by.Name, repo); err == nil {
				r, err = s.rules(ctx, tx, repo)
			}
		default:
			source := cmp.Or(row.source.String, core.SourceRemote)
			r, err = s.storeRules(ctx, tx, repo, row, nullBytes(row.text), defaults, by.Name, source, by)
		}
		if err != nil {
			return err
		}
		out, err = s.getRepo(ctx, tx, repo)
		return err
	})
	if err != nil {
		return core.Repo{}, core.Rules{}, err
	}
	return out, r, nil
}

// CheckDefaults answers invalid, saying how to replace them, when the stored home defaults no
// longer parse.
func (s *SQL) CheckDefaults(ctx context.Context, repo string) error {
	var defaults sql.NullString
	err := s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		err := q.QueryRowContext(ctx, s.q("SELECT defaults FROM repo_rules WHERE repo = ?"), repo).Scan(&defaults)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	return checkDefaults(nullBytes(defaults))
}

// checkDefaults is CheckDefaults for the stored text, nil for none.
func checkDefaults(defaults []byte) error {
	if defaults == nil {
		return nil
	}
	if err := core.ParseDefaults(defaults); err != nil {
		return core.Errorf(core.Invalid, "the home defaults stored for this repository no longer parse: %s; an owner or admin must run repo_sync with a fixed defaults_yaml, or without one to clear them", err)
	}
	return nil
}

// parses reports whether text, nil for none, is a valid repository file.
func parses(text []byte) bool {
	if text == nil {
		return true
	}
	_, _, _, err := core.ParseRules(text)
	return err == nil
}

// RulesSources returns the source of each of RuleKeys in force, and the agent that sent the home
// defaults when a key in force comes from them; sources is nil for rules synced before sources
// were kept.
func (s *SQL) RulesSources(ctx context.Context, repo string) (sources map[string]string, defaultsBy string, err error) {
	err = s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		var raw, by sql.NullString
		err := q.QueryRowContext(ctx, s.q("SELECT sources, defaults_by FROM repo_rules WHERE repo = ?"), repo).Scan(&raw, &by)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			sources = core.BuiltInSources()
			return nil
		case err != nil || !raw.Valid:
			return err
		}
		if json.Unmarshal([]byte(raw.String), &sources) != nil {
			sources = nil
		}
		for _, from := range sources {
			if from == core.FromHome {
				defaultsBy = by.String
			}
		}
		return nil
	})
	return sources, defaultsBy, err
}

// rulesRow is the stored repo_rules row of a repository; exists is false when none.
type rulesRow struct {
	exists                                    bool
	rules, source, text, defaults, defaultsBy sql.NullString
}

func (s *SQL) rulesRow(ctx context.Context, tx *sql.Tx, repo string) (rulesRow, error) {
	var row rulesRow
	err := tx.QueryRowContext(ctx, s.q("SELECT rules, source, text, defaults, defaults_by FROM repo_rules WHERE repo = ?"), repo).
		Scan(&row.rules, &row.source, &row.text, &row.defaults, &row.defaultsBy)
	if errors.Is(err, sql.ErrNoRows) {
		return rulesRow{}, nil
	}
	row.exists = err == nil
	return row, err
}

// nullBytes is a nullable text column as MergeRules input: nil for NULL or the empty file.
func nullBytes(v sql.NullString) []byte {
	if !v.Valid || v.String == "" {
		return nil
	}
	return []byte(v.String)
}

// storeRules builds the rules from defaults (sent by defaultsBy) and text, nil = none, and writes
// them, both texts and each key's source over row, logging the change.
func (s *SQL) storeRules(ctx context.Context, tx *sql.Tx, repo string, row rulesRow, text, defaults []byte,
	defaultsBy, source string, by core.Actor) (core.Rules, error) {
	yamlHash, name, r, sources, err := core.MergeRules(defaults, text)
	if err != nil {
		return core.Rules{}, err
	}
	if r.Visibility == "public" && (sources[visibilityKey] == core.FromHome ||
		agentSent(source, sources, visibilityKey) && !wasPublic(row.rules)) {
		r.Visibility, sources[visibilityKey] = "private", core.FromBuiltIn
	}
	oldMode := issueMode(row.rules)
	if r.IssueSync == core.IssueSyncAll && (sources[issueSyncKey] == core.FromHome ||
		agentSent(source, sources, issueSyncKey) && oldMode != core.IssueSyncAll) {
		r.IssueSync, sources[issueSyncKey] = core.IssueSyncLinked, core.FromBuiltIn
	}
	newJSON, err := json.Marshal(r)
	if err != nil {
		return core.Rules{}, err
	}
	sourcesJSON, err := json.Marshal(sources)
	if err != nil {
		return core.Rules{}, err
	}
	var defaultsText, sentBy *string
	if defaults != nil {
		defaultsText, sentBy = new(string(defaults)), &defaultsBy
	}
	at := s.stamp()
	if _, err := tx.ExecContext(ctx,
		s.q(`INSERT INTO repo_rules (repo, rules, synced_at, synced_by, source, text, defaults, defaults_by, sources, issue_sync)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (repo) DO UPDATE SET rules = excluded.rules,
			synced_at = excluded.synced_at, synced_by = excluded.synced_by, source = excluded.source,
			text = excluded.text, defaults = excluded.defaults, defaults_by = excluded.defaults_by,
			sources = excluded.sources, issue_sync = excluded.issue_sync`),
		repo, string(newJSON), at, by.Name, source, string(text), defaultsText, sentBy, string(sourcesJSON), r.IssueSync); err != nil {
		return core.Rules{}, err
	}
	if err := s.rulesChanged(ctx, tx, repo, row.rules, newJSON, r.IssueSync, at, yamlHash, source, by); err != nil {
		return core.Rules{}, err
	}
	if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET rules_hash = ? WHERE hash = ?"), core.NonEmpty(yamlHash), repo); err != nil {
		return core.Rules{}, err
	}
	if name != "" {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET name = ? WHERE hash = ?"), name, repo); err != nil {
			return core.Rules{}, err
		}
	}
	return r, nil
}

// rulesChanged settles the cards of repo, logs and audits once its stored rules went from old to
// next, whose issue sync mode is mode.
func (s *SQL) rulesChanged(ctx context.Context, tx *sql.Tx, repo string, old sql.NullString, next []byte, mode, at, yamlHash, source string, by core.Actor) error {
	if err := s.leaveIssueMode(ctx, tx, repo, issueMode(old), mode); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		s.q("INSERT INTO repo_rules_log (repo, at, actor_kind, actor_name, actor_member, old_rules, new_rules, source) VALUES (?, ?, ?, ?, ?, ?, ?, ?)"),
		repo, at, by.Kind, by.Name, cmp.Or(by.Member, store.TokenMember(ctx)), old, string(next), source); err != nil {
		return err
	}
	return s.auditRules(ctx, tx, repo, old, next, yamlHash, source, by)
}

// lowerFileOnly makes repo private and turns filing issues off, down to linked, in the rules of row,
// which an agent sent, once a read of the default branch found no file asking for either. The rest of
// the rules stays, and so does who sent them.
func (s *SQL) lowerFileOnly(ctx context.Context, tx *sql.Tx, repo string, row rulesRow, by core.Actor) error {
	public, files := wasPublic(row.rules), issueMode(row.rules) == core.IssueSyncAll
	if !public && !files {
		return nil
	}
	r, err := s.rules(ctx, tx, repo)
	if err != nil {
		return err
	}
	var lowered []string
	if public {
		r.Visibility, lowered = "private", append(lowered, visibilityKey)
	}
	if files {
		r.IssueSync, lowered = core.IssueSyncLinked, append(lowered, issueSyncKey)
	}
	next, err := json.Marshal(r)
	if err != nil {
		return err
	}
	var raw, yamlHash sql.NullString
	if err := tx.QueryRowContext(ctx, s.q("SELECT rr.sources, r.rules_hash FROM repo_rules rr JOIN repos r ON r.hash = rr.repo WHERE rr.repo = ?"), repo).
		Scan(&raw, &yamlHash); err != nil {
		return err
	}
	var sources map[string]string
	if raw.Valid && json.Unmarshal([]byte(raw.String), &sources) == nil && sources != nil {
		for _, key := range lowered {
			sources[key] = core.FromBuiltIn
		}
		text, err := json.Marshal(sources)
		if err != nil {
			return err
		}
		raw.String = string(text)
	}
	if _, err := tx.ExecContext(ctx, s.q("UPDATE repo_rules SET rules = ?, sources = ?, issue_sync = ? WHERE repo = ?"),
		string(next), raw, r.IssueSync, repo); err != nil {
		return err
	}
	return s.rulesChanged(ctx, tx, repo, row.rules, next, r.IssueSync, s.stamp(), yamlHash.String, core.SourceRemote, by)
}

// auditRules writes, when the rules of repo change from old to next, a rules.change row naming
// the keys that changed, where the rules came from and who sent them, and a repo.visibility row
// when its visibility changed. The texts themselves stay in repo_rules_log.
func (s *SQL) auditRules(ctx context.Context, tx *sql.Tx, repo string, old sql.NullString, next []byte, yamlHash, source string, by core.Actor) error {
	var before, after map[string]json.RawMessage
	if old.Valid {
		if err := json.Unmarshal([]byte(old.String), &before); err != nil {
			return err
		}
	}
	if err := json.Unmarshal(next, &after); err != nil {
		return err
	}
	changed := []string{}
	for k, v := range after {
		if !bytes.Equal(before[k], v) {
			changed = append(changed, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			changed = append(changed, k)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	slices.Sort(changed)
	var workspace int64
	if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), repo).Scan(&workspace); err != nil {
		return err
	}
	by.Member = cmp.Or(by.Member, store.TokenMember(ctx))
	if err := s.auditBy(ctx, tx, workspace, by, core.AuditRulesChange, map[string]any{
		"repo": repo, "source": source, "rulesHash": yamlHash, "changed": changed,
	}); err != nil {
		return err
	}
	from, to := "private", "private"
	if wasPublic(old) {
		from = "public"
	}
	if wasPublic(sql.NullString{String: string(next), Valid: true}) {
		to = "public"
	}
	if from == to {
		return nil
	}
	return s.auditBy(ctx, tx, workspace, by, core.AuditRepoVisibility, map[string]string{"repo": repo, "source": source, "from": from, "to": to})
}

// leaveIssueMode settles the cards of repo when its issue sync mode changes from old to next: what
// happened to the linked ones while it was off is never sent, turning it off drops their recorded
// failures, and leaving all drops the issues still to be created.
func (s *SQL) leaveIssueMode(ctx context.Context, tx *sql.Tx, repo, old, next string) error {
	if old == core.IssueSyncAll && next != old {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET "+dropIssueCreate+" WHERE repo = ? AND "+issuePending), repo); err != nil {
			return err
		}
	}
	var set string
	switch {
	case old == next:
		return nil
	case old == core.IssueSyncOff:
		set = noIssueFailure + `, issue_sync_seq = COALESCE(
			(SELECT MAX(a.seq) FROM activity a WHERE a.card = cards.key AND a.seq > cards.issue_sync_seq), issue_sync_seq)`
	case next == core.IssueSyncOff:
		set = noIssueFailure
	default:
		return nil
	}
	_, err := tx.ExecContext(ctx, s.q("UPDATE cards SET "+set+" WHERE repo = ? AND issue_number IS NOT NULL"), repo)
	return err
}

// The RuleKeys entries an agent may keep or lower, but never raise. The home defaults do not even
// keep them: only rules_yaml does, which may stand in for a file the server cannot read for a while.
const (
	visibilityKey = "seo.visibility"
	issueSyncKey  = "github.issue_sync"
)

// agentSent reports whether the value of key in force came from an agent: its home defaults, or
// rules_yaml standing in for the repository's file.
func agentSent(source string, sources map[string]string, key string) bool {
	from := sources[key]
	return from == core.FromHome || from == core.FromRepo && source == core.SourceAgent
}

// wasPublic reports whether the stored rules made the repository public.
func wasPublic(rules sql.NullString) bool {
	var r struct {
		Visibility string `json:"visibility"`
	}
	return rules.Valid && json.Unmarshal([]byte(rules.String), &r) == nil && r.Visibility == "public"
}

// issueMode is the github.issue_sync of the stored rules, linked when they have none.
func issueMode(rules sql.NullString) string {
	var r struct {
		IssueSync string `json:"issueSync"`
	}
	if !rules.Valid || json.Unmarshal([]byte(rules.String), &r) != nil {
		return core.IssueSyncLinked
	}
	return cmp.Or(r.IssueSync, core.IssueSyncLinked)
}
