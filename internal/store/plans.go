package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
)

// Built-in plans: every new workspace starts on PlanFree, and the default workspace is on
// PlanUnlimited. Neither can be changed through SetPlan.
const (
	PlanFree      = "free"
	PlanUnlimited = "unlimited"
)

// Plan is what a workspace may hold; a nil limit is no limit.
type Plan struct {
	Name       string `json:"name"`
	MaxRepos   *int   `json:"maxRepos"`
	MaxMembers *int   `json:"maxMembers"`
	MaxCards   *int   `json:"maxCards"`
}

// Usage is how much of its plan a workspace holds.
type Usage struct {
	Repos   int `json:"repos"`
	Members int `json:"members"`
	Cards   int `json:"cards"`
}

// WorkspacePlan is a workspace's plan with its usage, its state and, in grace, when that ends.
type WorkspacePlan struct {
	Workspace  string  `json:"workspace"`
	Plan       Plan    `json:"plan"`
	Usage      Usage   `json:"usage"`
	State      string  `json:"state"`
	GraceUntil *string `json:"graceUntil"`
}

// planPattern: 2–40 characters of [a-z0-9-], starting with a letter.
var planPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)

// validPlanName reports whether name may name a plan.
func validPlanName(name string) bool { return planPattern.MatchString(name) }

// plansLock is the write lock of defining plans; it is taken after workspacesLock.
const plansLock = "plans"

func checkLimit(v *int, what string, least int) error {
	if v != nil && *v < least {
		return fail(Invalid, "%s must be %d or more, or null for no limit", what, least)
	}
	return nil
}

func (s *SQL) SetPlan(ctx context.Context, p Plan) (Plan, error) {
	if !validPlanName(p.Name) {
		return Plan{}, fail(Invalid, "plan name must be 2 to 40 characters of a-z, 0-9 and -, starting with a letter")
	}
	if p.Name == PlanFree || p.Name == PlanUnlimited {
		return Plan{}, fail(Conflict, "the built-in plan %s cannot be changed", p.Name)
	}
	if err := checkLimit(p.MaxRepos, "maxRepos", 0); err != nil {
		return Plan{}, err
	}
	if err := checkLimit(p.MaxMembers, "maxMembers", 1); err != nil {
		return Plan{}, err
	}
	if err := checkLimit(p.MaxCards, "maxCards", 0); err != nil {
		return Plan{}, err
	}
	// workspacesLock first, as AssignPlan takes it: the change settles every workspace on p
	err := s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, plansLock); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, s.q("UPDATE plans SET max_repos = ?, max_members = ?, max_cards = ? WHERE name = ?"),
			p.MaxRepos, p.MaxMembers, p.MaxCards, p.Name)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			if _, err = tx.ExecContext(ctx, s.q("INSERT INTO plans (name, max_repos, max_members, max_cards) VALUES (?, ?, ?, ?)"),
				p.Name, p.MaxRepos, p.MaxMembers, p.MaxCards); err != nil {
				return err
			}
		}
		if err := s.audit(ctx, tx, 0, AuditPlanSet, p); err != nil {
			return err
		}
		// a new plan settles too: a workspace may name a plan before it is defined, held to
		// PlanFree's limits until then
		return s.settleAll(ctx, tx, p.Name)
	})
	if err != nil {
		return Plan{}, err
	}
	return p, nil
}

func (s *SQL) AssignPlan(ctx context.Context, slug, plan string) (WorkspacePlan, error) {
	var id int64
	err := s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, plansLock); err != nil {
			return err
		}
		if _, err := s.plan(ctx, tx, plan); err != nil {
			return err
		}
		var from string
		err := tx.QueryRowContext(ctx, s.q("SELECT id, plan FROM workspaces WHERE slug = ?"), cmpSlug(slug)).Scan(&id, &from)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(NotFound, "workspace %s not found", cmpSlug(slug))
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.q("UPDATE workspaces SET plan = ? WHERE id = ?"), plan, id); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, id, AuditPlanAssign, map[string]string{"workspace": cmpSlug(slug), "from": from, "to": plan}); err != nil {
			return err
		}
		_, err = s.settle(ctx, tx, id)
		return err
	})
	if err != nil {
		return WorkspacePlan{}, err
	}
	return s.WorkspacePlan(ctx, id)
}

// cmpSlug is the stored slug of a request's workspace: "" is the default one.
func cmpSlug(slug string) string {
	if slug == "" {
		return "default"
	}
	return slug
}

// plan reads plan name; NotFound when it is not defined.
func (s *SQL) plan(ctx context.Context, q querier, name string) (Plan, error) {
	p := Plan{Name: name}
	var repos, members, cards sql.NullInt64
	err := q.QueryRowContext(ctx, s.q("SELECT max_repos, max_members, max_cards FROM plans WHERE name = ?"), name).
		Scan(&repos, &members, &cards)
	if errors.Is(err, sql.ErrNoRows) {
		return Plan{}, fail(NotFound, "plan %s not found", name)
	}
	if err != nil {
		return Plan{}, err
	}
	p.MaxRepos, p.MaxMembers, p.MaxCards = limit(repos), limit(members), limit(cards)
	return p, nil
}

func limit(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}

// workspacePlan is the plan workspace is on. A workspace naming a plan that is not defined
// is held to PlanFree's limits.
func (s *SQL) workspacePlan(ctx context.Context, q querier, workspace int64) (Plan, error) {
	var name string
	err := q.QueryRowContext(ctx, s.q("SELECT plan FROM workspaces WHERE id = ?"), workspace).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return Plan{}, fail(NotFound, "workspace %d not found", workspace)
	}
	if err != nil {
		return Plan{}, err
	}
	p, err := s.plan(ctx, q, name)
	if CodeOf(err) == NotFound {
		p, err = s.plan(ctx, q, PlanFree)
		p.Name = name
	}
	return p, err
}

// usage counts workspace's repositories, members and cards, whatever repositories ctx's
// grantee reaches.
func (s *SQL) usage(ctx context.Context, q querier, workspace int64) (Usage, error) {
	var u Usage
	err := q.QueryRowContext(ctx, s.q("SELECT (SELECT COUNT(*) FROM repos WHERE workspace_id = ?), "+
		"(SELECT COUNT(*) FROM members WHERE workspace_id = ?), "+
		"(SELECT COUNT(*) FROM cards WHERE repo IN (SELECT hash FROM repos WHERE workspace_id = ?))"),
		workspace, workspace, workspace).Scan(&u.Repos, &u.Members, &u.Cards)
	return u, err
}

func (s *SQL) WorkspacePlan(ctx context.Context, workspace int64) (WorkspacePlan, error) {
	var out WorkspacePlan
	err := s.read(ctx, func(q querier) error {
		var grace sql.NullString
		if err := q.QueryRowContext(ctx, s.q("SELECT slug, state, grace_until FROM workspaces WHERE id = ?"), workspace).
			Scan(&out.Workspace, &out.State, &grace); errors.Is(err, sql.ErrNoRows) {
			return fail(NotFound, "workspace %d not found", workspace)
		} else if err != nil {
			return err
		}
		if grace.Valid {
			out.GraceUntil = &grace.String
		}
		p, err := s.workspacePlan(ctx, q, workspace)
		if err != nil {
			return err
		}
		out.Plan = p
		out.Usage, err = s.usage(ctx, q, workspace)
		return err
	})
	return out, err
}

// quota fails with Quota when workspace, adding n of what to the count have reads, would hold
// more than its plan's limit, which pick reads.
func (s *SQL) quota(ctx context.Context, tx *sql.Tx, workspace int64, what string, n int,
	pick func(Plan) *int, have func(Usage) int) error {
	p, err := s.workspacePlan(ctx, tx, workspace)
	if err != nil {
		return err
	}
	max := pick(p)
	if max == nil {
		return nil
	}
	u, err := s.usage(ctx, tx, workspace)
	if err != nil {
		return err
	}
	if have(u)+n > *max {
		return fail(Quota, "the %s plan allows %d %s, and this would make %d", p.Name, *max, what, have(u)+n)
	}
	return nil
}

func (s *SQL) repoQuota(ctx context.Context, tx *sql.Tx, workspace int64) error {
	return s.quota(ctx, tx, workspace, "repositories", 1,
		func(p Plan) *int { return p.MaxRepos }, func(u Usage) int { return u.Repos })
}

func (s *SQL) memberQuota(ctx context.Context, tx *sql.Tx, workspace int64) error {
	return s.quota(ctx, tx, workspace, "members", 1,
		func(p Plan) *int { return p.MaxMembers }, func(u Usage) int { return u.Members })
}

// cardQuota checks n new cards of repo against its workspace's plan; the workspace's card lock
// keeps two repositories of it from passing the limit together. It is taken after the repo's.
func (s *SQL) cardQuota(ctx context.Context, tx *sql.Tx, repo string, n int) error {
	var workspace int64
	if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), repo).Scan(&workspace); err != nil {
		return err
	}
	if err := s.d.lock(ctx, tx, "cards:"+strconv.FormatInt(workspace, 10)); err != nil {
		return err
	}
	return s.quota(ctx, tx, workspace, "cards", n,
		func(p Plan) *int { return p.MaxCards }, func(u Usage) int { return u.Cards })
}
