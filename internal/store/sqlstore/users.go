// Everyone who has signed in, their deactivation, and the pinned ids of the CardOut admins.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// deactivated is the condition that the user whose id the SQL expression user names is deactivated.
func deactivated(user string) string {
	return "EXISTS (SELECT 1 FROM users u WHERE u.user_id = " + user + " AND u.deactivated_at IS NOT NULL)"
}

// knownUser is whether user ?1 signing in as login ?2 is known: they have a row, or an account
// from before user ids does.
const knownUser = "(EXISTS (SELECT 1 FROM users WHERE user_id = ?1) OR EXISTS (SELECT 1 FROM github_accounts WHERE login = ?2 AND user_id IS NULL))"

// userAudit is the audit detail of a change to a user.
type userAudit struct {
	UserID   int64  `json:"userId"`
	Login    string `json:"login"`
	Sessions int    `json:"sessions,omitempty"`
}

// recordUser keeps the sign-in of a, as login at at, in its user's row, and reports whether it is
// their first: the user was not known before. Forbidden when they are deactivated. The caller
// holds sessionsLock, so two sign-ins of one user cannot both be the first.
func (s *SQL) recordUser(ctx context.Context, tx *sql.Tx, a core.GitHubAccount, login, at string) (first bool, err error) {
	var refused, known bool
	if err := tx.QueryRowContext(ctx, s.q("SELECT "+deactivated("?1")+", "+knownUser), a.UserID, login).Scan(&refused, &known); err != nil {
		return false, err
	}
	if refused {
		return false, core.Errorf(core.Forbidden, "GitHub account %s is deactivated on this server", login)
	}
	_, err = tx.ExecContext(ctx, s.q("INSERT INTO users (user_id, login, first_sign_in_at, last_sign_in_at, owner_email) VALUES (?1, ?2, ?3, ?3, ?4) "+
		"ON CONFLICT (user_id) DO UPDATE SET login = excluded.login, last_sign_in_at = excluded.last_sign_in_at, owner_email = excluded.owner_email"),
		a.UserID, login, at, strings.TrimSpace(a.OwnerEmail))
	return !known, err
}

func (s *SQL) UserState(ctx context.Context, user int64, login string) (core.UserState, error) {
	var out core.UserState
	err := s.db.QueryRowContext(ctx, s.q("SELECT "+knownUser+", "+deactivated("?1")), user, login).
		Scan(&out.Known, &out.Deactivated)
	return out, err
}

func (s *SQL) OwnerUsers(ctx context.Context, ownerEmail string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT user_id FROM users WHERE owner_email <> '' AND lower(owner_email) = lower(?) ORDER BY user_id"),
		strings.TrimSpace(ownerEmail))
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// user reads user id with their account, if it was not forgotten; NotFound when they never signed in.
func (s *SQL) user(ctx context.Context, q querier, id int64) (core.User, error) {
	now := s.stamp()
	// both counts read user id's rows alone, as writeUser runs this twice under sessionsLock
	query := userSQL(" AND login IN (SELECT login FROM github_accounts WHERE user_id = ?)", " AND user_id = ?") + " WHERE p.user_id = ? AND p.user_id > 0"
	u, err := scanUser(q.QueryRowContext(ctx, s.q(query), now, id, now, id, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return core.User{}, core.Errorf(core.NotFound, "user %d not found", id)
	}
	return u, err
}

// writeUser runs fn on user id under sessionsLock, which a sign-in holds too, and returns them as
// fn left them. It drops ctx's workspace: a user and their audit rows belong to the whole server.
func (s *SQL) writeUser(ctx context.Context, id int64, fn func(ctx context.Context, tx *sql.Tx, u core.User) error) (core.User, error) {
	ctx = store.Unscoped(ctx)
	var out core.User
	err := s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		u, err := s.user(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := fn(ctx, tx, u); err != nil {
			return err
		}
		out, err = s.user(ctx, tx, id)
		return err
	})
	if err != nil {
		return core.User{}, err
	}
	return out, nil
}

// endSessions deletes the sessions of user id's account.
func (s *SQL) endSessions(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, s.q("DELETE FROM sessions WHERE login IN (SELECT login FROM github_accounts WHERE user_id = ?)"), id)
	return err
}

func (s *SQL) DeactivateUser(ctx context.Context, user int64) (core.User, error) {
	return s.writeUser(ctx, user, func(ctx context.Context, tx *sql.Tx, u core.User) error {
		if u.DeactivatedAt != nil {
			return nil
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE users SET deactivated_at = ?, deactivated_by = ? WHERE user_id = ?"),
			s.stamp(), store.AuditActor(ctx).Name, user); err != nil {
			return err
		}
		if err := s.endSessions(ctx, tx, user); err != nil {
			return err
		}
		return s.audit(ctx, tx, 0, core.AuditUserDeactivate, userAudit{UserID: user, Login: u.Login})
	})
}

func (s *SQL) ReactivateUser(ctx context.Context, user int64) (core.User, error) {
	return s.writeUser(ctx, user, func(ctx context.Context, tx *sql.Tx, u core.User) error {
		if u.DeactivatedAt == nil {
			return nil
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE users SET deactivated_at = NULL, deactivated_by = NULL WHERE user_id = ?"), user); err != nil {
			return err
		}
		return s.audit(ctx, tx, 0, core.AuditUserReactivate, userAudit{UserID: user, Login: u.Login})
	})
}

func (s *SQL) EndSessions(ctx context.Context, user int64) (int, error) {
	ended := 0
	_, err := s.writeUser(ctx, user, func(ctx context.Context, tx *sql.Tx, u core.User) error {
		if u.Sessions == 0 {
			return nil
		}
		ended = u.Sessions
		if err := s.endSessions(ctx, tx, user); err != nil {
			return err
		}
		return s.audit(ctx, tx, 0, core.AuditUserSignOut, userAudit{UserID: user, Login: u.Login, Sessions: ended})
	})
	if err != nil {
		return 0, err
	}
	return ended, nil
}

func (s *SQL) AccountUser(ctx context.Context, login string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, s.q("SELECT COALESCE(user_id, 0) FROM github_accounts WHERE lower(login) = lower(?) ORDER BY updated_at DESC LIMIT 1"),
		strings.TrimSpace(login)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (s *SQL) AdminPins(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT login, user_id FROM admin_pins")
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := map[string]int64{}
	for rows.Next() {
		var login string
		var id int64
		if err := rows.Scan(&login, &id); err != nil {
			return nil, err
		}
		out[login] = id
	}
	return out, rows.Err()
}

func (s *SQL) SetAdminPin(ctx context.Context, login string, user int64) error {
	login, err := core.RequireText(login, "login", core.MaxRepoName)
	if err != nil {
		return err
	}
	if user <= 0 {
		return core.Errorf(core.Invalid, "an admin is pinned to a GitHub user id")
	}
	return s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.q("INSERT INTO admin_pins (login, user_id, pinned_at) VALUES (?, ?, ?) "+
			"ON CONFLICT (login) DO UPDATE SET user_id = excluded.user_id, pinned_at = excluded.pinned_at"), strings.ToLower(login), user, s.stamp())
		return err
	})
}

func (s *SQL) DropAdminPin(ctx context.Context, login string) error {
	return s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.q("DELETE FROM admin_pins WHERE login = ?"), strings.ToLower(strings.TrimSpace(login)))
		return err
	})
}
