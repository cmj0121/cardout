package store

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
)

// sessionsLock is the write lock of GitHub accounts and sessions.
const sessionsLock = "sessions"

// accountAAD binds a sealed account token to its login, so a row-swapped cipher does not open.
func accountAAD(login string) []byte { return []byte("github:" + login) }

// sessionID is what the database keys a session by: the hex SHA-256 of its cookie.
func sessionID(cookie string) string {
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:])
}

func (s *SQL) SignIn(ctx context.Context, a GitHubAccount, ttl time.Duration) (string, error) {
	login, err := requireText(a.Login, "login", MaxRepoName)
	if err != nil {
		return "", err
	}
	token, err := requireText(a.Token, "token", MaxToken)
	if err != nil {
		return "", err
	}
	if ttl <= 0 {
		return "", fail(Invalid, "a session needs a positive lifetime")
	}
	if s.box == nil {
		return "", fail(Invalid, "set CARDOUT_SECRET to sign in with GitHub")
	}
	ct, salt, nonce, err := s.box.Seal([]byte(token), accountAAD(login))
	if err != nil {
		return "", err
	}
	cookie, err := newSessionValue()
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	at := now.Format(timeLayout)
	err = s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM sessions WHERE expires_at <= ?"), at); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("INSERT INTO github_accounts (login, name, avatar_url, token_ct, token_salt, token_nonce, updated_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (login) DO UPDATE SET name = excluded.name, avatar_url = excluded.avatar_url, "+
			"token_ct = excluded.token_ct, token_salt = excluded.token_salt, token_nonce = excluded.token_nonce, updated_at = excluded.updated_at"),
			login, strings.TrimSpace(a.Name), strings.TrimSpace(a.AvatarURL), ct, salt, nonce, at); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.q("INSERT INTO sessions (id_hash, login, created_at, expires_at, owner_email) VALUES (?, ?, ?, ?, ?)"),
			sessionID(cookie), login, at, now.Add(ttl).Format(timeLayout), strings.TrimSpace(a.OwnerEmail))
		return err
	})
	if err != nil {
		return "", err
	}
	return cookie, nil
}

func (s *SQL) IssueSession(ctx context.Context, login, ownerEmail string, ttl time.Duration) (string, error) {
	login, err := requireText(login, "login", MaxRepoName)
	if err != nil {
		return "", err
	}
	if ttl <= 0 {
		return "", fail(Invalid, "a session needs a positive lifetime")
	}
	cookie, err := newSessionValue()
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	at := now.Format(timeLayout)
	err = s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		if err := s.mustAccount(ctx, tx, login); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM sessions WHERE expires_at <= ?"), at); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.q("INSERT INTO sessions (id_hash, login, created_at, expires_at, owner_email) VALUES (?, ?, ?, ?, ?)"),
			sessionID(cookie), login, at, now.Add(ttl).Format(timeLayout), strings.TrimSpace(ownerEmail))
		return err
	})
	if err != nil {
		return "", err
	}
	return cookie, nil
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
func (s *SQL) sessionRow(ctx context.Context, cookie string) (Session, sealedToken, error) {
	var out Session
	var tok sealedToken
	var expires string
	err := s.db.QueryRowContext(ctx, s.q("SELECT a.login, a.name, a.avatar_url, s.expires_at, s.owner_email, a.token_ct, a.token_salt, a.token_nonce "+
		"FROM sessions s JOIN github_accounts a ON a.login = s.login WHERE s.id_hash = ? AND s.expires_at > ?"),
		sessionID(cookie), s.stamp()).Scan(&out.Login, &out.Name, &out.AvatarURL, &expires, &out.OwnerEmail, &tok.cipher, &tok.salt, &tok.nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, sealedToken{}, fail(NotFound, "no session")
	}
	if err != nil {
		return Session{}, sealedToken{}, err
	}
	if out.ExpiresAt, err = time.Parse(timeLayout, expires); err != nil {
		return Session{}, sealedToken{}, fmt.Errorf("session expiry: %w", err)
	}
	return out, tok, nil
}

func (s *SQL) Session(ctx context.Context, cookie string) (Session, error) {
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

func (s *SQL) OwnerLogin(ctx context.Context, ownerEmail string) (string, error) {
	var login string
	err := s.db.QueryRowContext(ctx, s.q("SELECT login FROM sessions WHERE owner_email <> '' AND lower(owner_email) = lower(?) "+
		"ORDER BY created_at DESC, id_hash LIMIT 1"), strings.TrimSpace(ownerEmail)).Scan(&login)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return login, err
}

func (s *SQL) SignOut(ctx context.Context, cookie string, forgetToken bool) error {
	id := sessionID(cookie)
	return s.write(ctx, sessionsLock, func(tx *sql.Tx) error {
		if forgetToken {
			_, err := tx.ExecContext(ctx, s.q("DELETE FROM github_accounts WHERE login = (SELECT login FROM sessions WHERE id_hash = ?)"), id)
			return err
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
		return fail(Invalid, "GitHub account %s is not signed in", login)
	}
	return nil
}
