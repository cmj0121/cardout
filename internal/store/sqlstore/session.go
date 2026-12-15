// GitHub accounts, their sealed tokens and their sessions.

package sqlstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// sessionsLock is the write lock of GitHub accounts and sessions.
const sessionsLock = "sessions"

// accountAAD binds a sealed account token to its login, so a row-swapped cipher does not open.
func accountAAD(login string) []byte { return []byte("github:" + login) }

// refreshAAD binds a sealed refresh token to its login, apart from the access token.
func refreshAAD(login string) []byte { return []byte("github-refresh:" + login) }

// sealedGrant is an account grant as its row stores it: the refresh token sealed (all nil
// when there is none) and the expiries as text (NULL when zero).
type sealedGrant struct {
	refresh                      sealedToken
	tokenExpires, refreshExpires sql.NullString
}

// sealGrant seals g's refresh token for login and formats its expiries.
func (s *SQL) sealGrant(login string, g core.AccountGrant) (sealedGrant, error) {
	var out sealedGrant
	if g.RefreshToken != "" {
		tok, err := core.RequireText(g.RefreshToken, "refresh token", core.MaxToken)
		if err != nil {
			return out, err
		}
		if out.refresh.cipher, out.refresh.salt, out.refresh.nonce, err = s.box.Seal([]byte(tok), refreshAAD(login)); err != nil {
			return out, err
		}
	}
	out.tokenExpires, out.refreshExpires = expiryText(g.TokenExpiry), expiryText(g.RefreshExpiry)
	return out, nil
}

// expiryText is t in the store's time layout; NULL when t is zero.
func expiryText(t time.Time) sql.NullString {
	if t.IsZero() {
		return sql.NullString{}
	}
	return sql.NullString{String: t.UTC().Format(core.TimeLayout), Valid: true}
}

// expiryTime parses a stored expiry; zero for NULL.
func expiryTime(v sql.NullString) (time.Time, error) {
	if !v.Valid {
		return time.Time{}, nil
	}
	return time.Parse(core.TimeLayout, v.String)
}

// sessionID is what the database keys a session by: the hex SHA-256 of its cookie.
func sessionID(cookie string) string {
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:])
}

func (s *SQL) SignIn(ctx context.Context, a core.GitHubAccount, ttl time.Duration) (string, error) {
	cookie, _, err := s.SignInNew(ctx, a, ttl)
	return cookie, err
}

func (s *SQL) SignInNew(ctx context.Context, a core.GitHubAccount, ttl time.Duration) (cookie string, first bool, err error) {
	cookie, err = s.signIn(ctx, a, ttl, &first)
	return cookie, first, err
}

// signIn is SignIn, setting *first when the sign-in is the user's first.
func (s *SQL) signIn(ctx context.Context, a core.GitHubAccount, ttl time.Duration, first *bool) (string, error) {
	login, err := core.RequireText(a.Login, "login", core.MaxRepoName)
	if err != nil {
		return "", err
	}
	if a.UserID <= 0 {
		return "", core.Errorf(core.Invalid, "a sign-in needs the GitHub user id")
	}
	token, err := core.RequireText(a.Token, "token", core.MaxToken)
	if err != nil {
		return "", err
	}
	if ttl <= 0 {
		return "", core.Errorf(core.Invalid, "a session needs a positive lifetime")
	}
	if s.box == nil {
		return "", core.Errorf(core.Invalid, "set CARDOUT_SECRET to sign in with GitHub")
	}
	ct, salt, nonce, err := s.box.Seal([]byte(token), accountAAD(login))
	if err != nil {
		return "", err
	}
	grant, err := s.sealGrant(login, core.AccountGrant{RefreshToken: a.RefreshToken, TokenExpiry: a.TokenExpiry, RefreshExpiry: a.RefreshExpiry})
	if err != nil {
		return "", err
	}
	cookie, err := newSessionValue()
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	at := now.Format(core.TimeLayout)
	err = s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		isFirst, err := s.recordUser(ctx, tx, a, login, at)
		if err != nil {
			return err
		}
		*first = isFirst
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM sessions WHERE expires_at <= ?"), at); err != nil {
			return err
		}
		old, err := s.reconcileAccount(ctx, tx, a.UserID, login)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("INSERT INTO github_accounts (login, user_id, name, avatar_url, token_ct, token_salt, token_nonce, updated_at, "+
			"token_expires_at, refresh_ct, refresh_salt, refresh_nonce, refresh_expires_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (login) DO UPDATE SET user_id = excluded.user_id, name = excluded.name, "+
			"avatar_url = excluded.avatar_url, token_ct = excluded.token_ct, token_salt = excluded.token_salt, "+
			"token_nonce = excluded.token_nonce, updated_at = excluded.updated_at, token_expires_at = excluded.token_expires_at, "+
			"refresh_ct = excluded.refresh_ct, refresh_salt = excluded.refresh_salt, refresh_nonce = excluded.refresh_nonce, "+
			"refresh_expires_at = excluded.refresh_expires_at"),
			login, a.UserID, strings.TrimSpace(a.Name), strings.TrimSpace(a.AvatarURL), ct, salt, nonce, at,
			grant.tokenExpires, grant.refresh.cipher, grant.refresh.salt, grant.refresh.nonce, grant.refreshExpires); err != nil {
			return err
		}
		if err := s.renamedAccount(ctx, tx, a.UserID, login, old); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q("INSERT INTO sessions (id_hash, login, created_at, expires_at, owner_email) VALUES (?, ?, ?, ?, ?)"),
			sessionID(cookie), login, at, now.Add(ttl).Format(core.TimeLayout), strings.TrimSpace(a.OwnerEmail))
		return err
	})
	if err != nil {
		return "", err
	}
	return cookie, nil
}

// reconcileAccount readies the accounts for user signing in as login, before its row is
// upserted, and returns the login user had before when it differs (a rename), else "". When
// another user id held login (renamed away, then taken), that account's sessions end and its
// repository links are cleared, and its members keep their user id, so none of it passes to
// user. A renamed user's old row lets go of the id until renamedAccount removes it. Member
// rows kept from before user ids get user's id only when login's account has no id yet, or
// user has no account at all: the person who signed in as login before ids were kept.
func (s *SQL) reconcileAccount(ctx context.Context, tx *sql.Tx, user int64, login string) (string, error) {
	var held sql.NullInt64
	err := tx.QueryRowContext(ctx, s.q("SELECT user_id FROM github_accounts WHERE login = ?"), login).Scan(&held)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if held.Valid && held.Int64 != user {
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM sessions WHERE login = ?"), login); err != nil {
			return "", err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET token_login = NULL WHERE token_login = ?"), login); err != nil {
			return "", err
		}
	}
	var old string
	err = tx.QueryRowContext(ctx, s.q("SELECT login FROM github_accounts WHERE user_id = ? AND login <> ?"), user, login).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if old != "" {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE github_accounts SET user_id = NULL WHERE login = ?"), old); err != nil {
			return "", err
		}
	}
	if (found && !held.Valid) || (!found && old == "") {
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM members WHERE user_id IS NULL AND login = ? AND workspace_id IN "+
			"(SELECT workspace_id FROM members WHERE user_id = ?)"), login, user); err != nil {
			return "", err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE members SET user_id = ? WHERE user_id IS NULL AND login = ?"), user, login); err != nil {
			return "", err
		}
	}
	return old, nil
}

// renamedAccount finishes sign-in after user's row for login is upserted: on a rename from
// old, the repositories linked to old follow to login and old's row goes with its sessions;
// user's member rows show login.
func (s *SQL) renamedAccount(ctx context.Context, tx *sql.Tx, user int64, login, old string) error {
	if old != "" {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET token_login = ? WHERE token_login = ?"), login, old); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM github_accounts WHERE login = ?"), old); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, s.q("UPDATE members SET login = ? WHERE user_id = ?"), login, user)
	return err
}

// newSessionValue is a fresh random session value: 32 bytes, base64url.
func newSessionValue() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// sessionRow reads the live session of cookie with its account's sealed token.
func (s *SQL) sessionRow(ctx context.Context, cookie string) (core.Session, sealedToken, error) {
	var out core.Session
	var tok sealedToken
	var expires string
	err := s.db.QueryRowContext(ctx, s.q("SELECT COALESCE(a.user_id, 0), a.login, a.name, a.avatar_url, s.expires_at, s.owner_email, a.token_ct, a.token_salt, a.token_nonce "+
		"FROM sessions s JOIN github_accounts a ON a.login = s.login WHERE s.id_hash = ? AND s.expires_at > ?"),
		sessionID(cookie), s.stamp()).Scan(&out.UserID, &out.Login, &out.Name, &out.AvatarURL, &expires, &out.OwnerEmail, &tok.cipher, &tok.salt, &tok.nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return core.Session{}, sealedToken{}, core.Errorf(core.NotFound, "no session")
	}
	if err != nil {
		return core.Session{}, sealedToken{}, err
	}
	if out.ExpiresAt, err = time.Parse(core.TimeLayout, expires); err != nil {
		return core.Session{}, sealedToken{}, fmt.Errorf("session expiry: %w", err)
	}
	return out, tok, nil
}

func (s *SQL) Session(ctx context.Context, cookie string) (core.Session, error) {
	out, _, err := s.sessionRow(ctx, cookie)
	return out, err
}

func (s *SQL) SessionToken(ctx context.Context, cookie string) (string, error) {
	out, tok, err := s.sessionRow(ctx, cookie)
	if err != nil {
		return "", err
	}
	return s.openAccount(out.Login, tok)
}

// openAccount decrypts the sealed token of the account login.
func (s *SQL) openAccount(login string, tok sealedToken) (string, error) {
	plain, err := s.box.Open(tok.cipher, tok.salt, tok.nonce, accountAAD(login))
	if err != nil {
		return "", fmt.Errorf("github account %s token: %w", login, err)
	}
	return string(plain), nil
}

func (s *SQL) AccountGrant(ctx context.Context, login string) (core.AccountGrant, error) {
	g, err := s.accountGrant(ctx, s.db, login)
	if err != nil {
		return core.AccountGrant{}, err
	}
	// asked after the grant is read, so one read before a deactivation is not handed out after it
	var refused bool
	if err := s.db.QueryRowContext(ctx, s.q("SELECT EXISTS (SELECT 1 FROM github_accounts a WHERE a.login = ? AND "+deactivated("a.user_id")+")"), login).
		Scan(&refused); err != nil {
		return core.AccountGrant{}, err
	}
	if refused {
		return core.AccountGrant{}, core.Errorf(core.NotFound, "GitHub account %s is deactivated", login)
	}
	return g, nil
}

// accountGrant reads and opens login's grant through q, a deactivated user's too: SetAccountGrant
// must still store what a renewal got for it.
func (s *SQL) accountGrant(ctx context.Context, q querier, login string) (core.AccountGrant, error) {
	var tok sealedToken
	var g sealedGrant
	err := q.QueryRowContext(ctx, s.q("SELECT token_ct, token_salt, token_nonce, token_expires_at, refresh_ct, refresh_salt, refresh_nonce, refresh_expires_at "+
		"FROM github_accounts WHERE login = ?"), login).
		Scan(&tok.cipher, &tok.salt, &tok.nonce, &g.tokenExpires, &g.refresh.cipher, &g.refresh.salt, &g.refresh.nonce, &g.refreshExpires)
	if errors.Is(err, sql.ErrNoRows) {
		return core.AccountGrant{}, core.Errorf(core.NotFound, "GitHub account %s is not signed in", login)
	}
	if err != nil {
		return core.AccountGrant{}, err
	}
	if s.box == nil {
		return core.AccountGrant{}, core.Errorf(core.Invalid, "set CARDOUT_SECRET to read a GitHub sign-in")
	}
	var out core.AccountGrant
	if out.Token, err = s.openAccount(login, tok); err != nil {
		return core.AccountGrant{}, err
	}
	if g.refresh.cipher != nil {
		plain, err := s.box.Open(g.refresh.cipher, g.refresh.salt, g.refresh.nonce, refreshAAD(login))
		if err != nil {
			return core.AccountGrant{}, fmt.Errorf("github account %s refresh token: %w", login, err)
		}
		out.RefreshToken = string(plain)
	}
	if out.TokenExpiry, err = expiryTime(g.tokenExpires); err != nil {
		return core.AccountGrant{}, fmt.Errorf("github account %s token expiry: %w", login, err)
	}
	if out.RefreshExpiry, err = expiryTime(g.refreshExpires); err != nil {
		return core.AccountGrant{}, fmt.Errorf("github account %s refresh expiry: %w", login, err)
	}
	return out, nil
}

func (s *SQL) SetAccountGrant(ctx context.Context, login, prevRefresh string, g core.AccountGrant) (bool, error) {
	token, err := core.RequireText(g.Token, "token", core.MaxToken)
	if err != nil {
		return false, err
	}
	if s.box == nil {
		return false, core.Errorf(core.Invalid, "set CARDOUT_SECRET to sign in with GitHub")
	}
	ct, salt, nonce, err := s.box.Seal([]byte(token), accountAAD(login))
	if err != nil {
		return false, err
	}
	sealed, err := s.sealGrant(login, g)
	if err != nil {
		return false, err
	}
	renewed := false
	err = s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		cur, err := s.accountGrant(ctx, tx, login)
		if err != nil || cur.RefreshToken != prevRefresh {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q("UPDATE github_accounts SET token_ct = ?, token_salt = ?, token_nonce = ?, token_expires_at = ?, "+
			"refresh_ct = ?, refresh_salt = ?, refresh_nonce = ?, refresh_expires_at = ?, updated_at = ? WHERE login = ?"),
			ct, salt, nonce, sealed.tokenExpires, sealed.refresh.cipher, sealed.refresh.salt, sealed.refresh.nonce, sealed.refreshExpires,
			s.stamp(), login)
		renewed = err == nil
		return err
	})
	return renewed, err
}

func (s *SQL) OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error) {
	var login string
	var user int64
	err := s.db.QueryRowContext(ctx, s.q("SELECT s.login, COALESCE(a.user_id, 0) FROM sessions s JOIN github_accounts a ON a.login = s.login "+
		"WHERE s.owner_email <> '' AND lower(s.owner_email) = lower(?) ORDER BY s.created_at DESC, s.id_hash LIMIT 1"),
		strings.TrimSpace(ownerEmail)).Scan(&login, &user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return login, user, err
}

func (s *SQL) SignOut(ctx context.Context, cookie string, forgetToken bool) error {
	id := sessionID(cookie)
	return s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		if forgetToken {
			// an expired cookie still signs itself out, but forgets no account
			if _, err := tx.ExecContext(ctx, s.q("DELETE FROM github_accounts WHERE login = (SELECT login FROM sessions WHERE id_hash = ? AND expires_at > ?)"),
				id, s.stamp()); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, s.q("DELETE FROM sessions WHERE id_hash = ?"), id)
		return err
	})
}

// mustAccount fails with Invalid unless the GitHub account login exists.
func (s *SQL) mustAccount(ctx context.Context, q querier, login string) error {
	var n int
	if err := q.QueryRowContext(ctx, s.q("SELECT count(*) FROM github_accounts WHERE login = ?"), login).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return core.Errorf(core.Invalid, "GitHub account %s is not signed in", login)
	}
	return nil
}
