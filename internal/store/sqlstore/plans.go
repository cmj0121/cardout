// Plans, a workspace's usage against its plan, and the quota checks.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// plansLock is the write lock of defining plans; it is taken after workspacesLock.
const plansLock = "plans"

func (s *SQL) SetPlan(ctx context.Context, p core.Plan) (core.Plan, error) {
	if !core.ValidPlanName(p.Name) {
		return core.Plan{}, core.Errorf(core.Invalid, "plan name must be 2 to 40 characters of a-z, 0-9 and -, starting with a letter")
	}
	if core.BuiltinPlan(p.Name) {
		return core.Plan{}, core.Errorf(core.Conflict, "the built-in plan %s cannot be changed", p.Name)
	}
	if err := core.CheckPlanLimit(p.MaxRepos, "maxRepos", 0); err != nil {
		return core.Plan{}, err
	}
	if err := core.CheckPlanLimit(p.MaxMembers, "maxMembers", 1); err != nil {
		return core.Plan{}, err
	}
	if err := core.CheckPlanLimit(p.MaxCards, "maxCards", 0); err != nil {
		return core.Plan{}, err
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
		if err := s.audit(ctx, tx, 0, core.AuditPlanSet, p); err != nil {
			return err
		}
		// a new plan settles too: a workspace may name a plan before it is defined, held to
		// PlanFree's limits until then
		return s.settleAll(ctx, tx, p.Name)
	})
	if err != nil {
		return core.Plan{}, err
	}
	return p, nil
}

func (s *SQL) AssignPlan(ctx context.Context, slug, plan string) (core.WorkspacePlan, error) {
	var id int64
	err := s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, plansLock); err != nil {
			return err
		}
		if _, err := s.plan(ctx, tx, plan); err != nil {
			return err
		}
		var from string
		err := tx.QueryRowContext(ctx, s.q("SELECT id, plan FROM workspaces WHERE slug = ?"), core.SlugOrDefault(slug)).Scan(&id, &from)
		if errors.Is(err, sql.ErrNoRows) {
			return core.Errorf(core.NotFound, "workspace %s not found", core.SlugOrDefault(slug))
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.q("UPDATE workspaces SET plan = ? WHERE id = ?"), plan, id); err != nil {
			return err
		}
		// in the workspace's own log, and in the server-wide one as every change of a CardOut admin
		for _, log := range []int64{id, 0} {
			if err := s.audit(ctx, tx, log, core.AuditPlanAssign, map[string]string{"workspace": core.SlugOrDefault(slug), "from": from, "to": plan}); err != nil {
				return err
			}
		}
		_, err = s.settle(ctx, tx, id)
		return err
	})
	if err != nil {
		return core.WorkspacePlan{}, err
	}
	return s.WorkspacePlan(ctx, id)
}

func (s *SQL) ListPlans(ctx context.Context) ([]core.AdminPlan, error) {
	ctx = store.Unscoped(ctx)
	out := []core.AdminPlan{}
	err := s.read(ctx, func(q querier) error {
		return eachRow(ctx, q, "SELECT p.name, p.max_repos, p.max_members, p.max_cards, (SELECT COUNT(*) FROM workspaces w WHERE w.plan = p.name) "+
			"FROM plans p ORDER BY p.name"+s.d.collate(), func(scan func(...any) error) error {
			var p core.AdminPlan
			var repos, members, cards sql.NullInt64
			if err := scan(&p.Name, &repos, &members, &cards, &p.Workspaces); err != nil {
				return err
			}
			p.MaxRepos, p.MaxMembers, p.MaxCards = limit(repos), limit(members), limit(cards)
			p.Builtin = core.BuiltinPlan(p.Name)
			out = append(out, p)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// plan reads plan name; NotFound when it is not defined.
func (s *SQL) plan(ctx context.Context, q querier, name string) (core.Plan, error) {
	p := core.Plan{Name: name}
	var repos, members, cards sql.NullInt64
	err := q.QueryRowContext(ctx, s.q("SELECT max_repos, max_members, max_cards FROM plans WHERE name = ?"), name).
		Scan(&repos, &members, &cards)
	if errors.Is(err, sql.ErrNoRows) {
		return core.Plan{}, core.Errorf(core.NotFound, "plan %s not found", name)
	}
	if err != nil {
		return core.Plan{}, err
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
func (s *SQL) workspacePlan(ctx context.Context, q querier, workspace int64) (core.Plan, error) {
	var name string
	err := q.QueryRowContext(ctx, s.q("SELECT plan FROM workspaces WHERE id = ?"), workspace).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return core.Plan{}, core.Errorf(core.NotFound, "workspace %d not found", workspace)
	}
	if err != nil {
		return core.Plan{}, err
	}
	p, err := s.plan(ctx, q, name)
	if core.CodeOf(err) == core.NotFound {
		p, err = s.plan(ctx, q, core.PlanFree)
		p.Name = name
	}
	return p, err
}

// usage counts workspace's repositories, members and cards, whatever repositories ctx's
// grantee reaches.
func (s *SQL) usage(ctx context.Context, q querier, workspace int64) (core.Usage, error) {
	var u core.Usage
	err := q.QueryRowContext(ctx, s.q("SELECT (SELECT COUNT(*) FROM repos WHERE workspace_id = ?), "+
		"(SELECT COUNT(*) FROM members WHERE workspace_id = ?), "+
		"(SELECT COUNT(*) FROM cards WHERE repo IN (SELECT hash FROM repos WHERE workspace_id = ?))"),
		workspace, workspace, workspace).Scan(&u.Repos, &u.Members, &u.Cards)
	return u, err
}

func (s *SQL) WorkspacePlan(ctx context.Context, workspace int64) (core.WorkspacePlan, error) {
	var out core.WorkspacePlan
	err := s.read(ctx, func(q querier) error {
		var grace sql.NullString
		if err := q.QueryRowContext(ctx, s.q("SELECT slug, state, grace_until FROM workspaces WHERE id = ?"), workspace).
			Scan(&out.Workspace, &out.State, &grace); errors.Is(err, sql.ErrNoRows) {
			return core.Errorf(core.NotFound, "workspace %d not found", workspace)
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
	pick func(core.Plan) *int, have func(core.Usage) int) error {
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
		return core.Errorf(core.Quota, "the %s plan allows %d %s, and this would make %d", p.Name, *max, what, have(u)+n)
	}
	return nil
}

func (s *SQL) repoQuota(ctx context.Context, tx *sql.Tx, workspace int64) error {
	return s.quota(ctx, tx, workspace, "repositories", 1,
		func(p core.Plan) *int { return p.MaxRepos }, func(u core.Usage) int { return u.Repos })
}

func (s *SQL) memberQuota(ctx context.Context, tx *sql.Tx, workspace int64) error {
	return s.quota(ctx, tx, workspace, "members", 1,
		func(p core.Plan) *int { return p.MaxMembers }, func(u core.Usage) int { return u.Members })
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
		func(p core.Plan) *int { return p.MaxCards }, func(u core.Usage) int { return u.Cards })
}
