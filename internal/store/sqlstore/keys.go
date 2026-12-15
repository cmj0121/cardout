// Sealing tokens with each workspace's data key, and re-sealing them when the secret changes.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
)

// How a repository token is sealed (repos.token_version).
const (
	tokenMaster  = 1 // with the master secret, bound to the repo hash: before workspace data keys
	tokenDataKey = 2 // with its workspace's data key, bound to the workspace and the repo hash
)

// workspaceKeyAAD binds a workspace's wrapped data key to the workspace, so a key copied to
// another workspace's row does not open.
func workspaceKeyAAD(workspace int64) []byte {
	return []byte("workspace:" + strconv.FormatInt(workspace, 10))
}

// repoTokenAAD binds a sealed repository token to its workspace and repo hash, so a cipher
// copied to another repository, in this workspace or another, does not open. Anything else a
// workspace ever stores sealed, an installation's included, is bound to the workspace the same way.
func repoTokenAAD(workspace int64, hash string) []byte {
	return []byte("repo:" + strconv.FormatInt(workspace, 10) + ":" + hash)
}

// dataKey returns workspace's data key, creating and storing one when it has none yet.
func (s *SQL) dataKey(ctx context.Context, tx *sql.Tx, workspace int64) (*secret.DataKey, error) {
	var wrapped []byte
	if err := tx.QueryRowContext(ctx, s.q("SELECT key_cipher FROM workspaces WHERE id = ?"), workspace).Scan(&wrapped); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, core.Errorf(core.NotFound, "workspace %d not found", workspace)
		}
		return nil, err
	}
	if wrapped != nil {
		k, _, err := s.box.Unwrap(wrapped, workspaceKeyAAD(workspace))
		if err != nil {
			return nil, fmt.Errorf("workspace %d data key: %w", workspace, err)
		}
		return k, nil
	}
	k := secret.NewDataKey()
	wrapped, err := s.box.Wrap(k, workspaceKeyAAD(workspace))
	if err != nil {
		return nil, err
	}
	// only while it has none: a write that made one meanwhile keeps its key, which seals this too
	res, err := tx.ExecContext(ctx, s.q("UPDATE workspaces SET key_cipher = ? WHERE id = ? AND key_cipher IS NULL"), wrapped, workspace)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 1 {
		return k, s.audit(ctx, tx, workspace, core.AuditDataKeyCreate, struct{}{})
	}
	return s.dataKey(ctx, tx, workspace)
}

// seal encrypts a checked token with the data key of workspace, bound to it and the repo hash.
func (s *SQL) seal(ctx context.Context, tx *sql.Tx, workspace int64, hash, token string) (sealedToken, error) {
	k, err := s.dataKey(ctx, tx, workspace)
	if err != nil {
		return sealedToken{}, err
	}
	c, salt, nonce, err := k.Seal([]byte(token), repoTokenAAD(workspace, hash))
	return sealedToken{c, salt, nonce}, err
}

// openRepoToken decrypts the token of repo hash in workspace, sealed as version with the data
// key the workspace wraps in wrapped.
func (s *SQL) openRepoToken(workspace int64, hash string, version int, wrapped []byte, tok sealedToken) (string, error) {
	if version != tokenDataKey {
		return "", fmt.Errorf("repository %s token: sealed before workspace data keys; start the server with the CARDOUT_SECRET it was stored with to re-seal it", hash)
	}
	if wrapped == nil {
		return "", fmt.Errorf("repository %s token: its workspace has no data key", hash)
	}
	k, _, err := s.box.Unwrap(wrapped, workspaceKeyAAD(workspace))
	if err != nil {
		return "", fmt.Errorf("repository %s token: %w", hash, err)
	}
	plain, err := k.Open(tok.cipher, tok.salt, tok.nonce, repoTokenAAD(workspace, hash))
	if err != nil {
		return "", fmt.Errorf("repository %s token: %w", hash, err)
	}
	return string(plain), nil
}

// KeyUpgrade counts what UpgradeKeys changed; it never holds a key or a token.
type KeyUpgrade struct {
	Created    int // workspaces given a data key
	Rewrapped  int // data keys and account tokens a previous secret opened, sealed again with the current one
	Resealed   int // repository tokens moved from the master secret onto their workspace's data key
	Unreadable int // keys and tokens no configured secret opens, left as they are
}

// UpgradeKeys brings the stored secrets up to the current CARDOUT_SECRET: every workspace gets a
// data key, a data key or account token only a previous secret opens is sealed again with the
// current one, and a repository token sealed before workspace data keys moves onto its
// workspace's data key, the default workspace's after an upgrade. Without a secret it does
// nothing. It runs at start, before the server serves, unscoped: a read-only workspace's keys
// and tokens are re-sealed too, as they would otherwise stop opening.
func (s *SQL) UpgradeKeys(ctx context.Context) (KeyUpgrade, error) {
	var out KeyUpgrade
	if s.box == nil {
		return out, nil
	}
	ctx = store.Unscoped(ctx)
	err := s.write(ctx, workspacesLock, func(tx *sql.Tx) error {
		out = KeyUpgrade{}
		for _, l := range []string{reposLock, sessionsLock} {
			if err := s.d.lock(ctx, tx, l); err != nil {
				return err
			}
		}
		keys, err := s.upgradeDataKeys(ctx, tx, &out)
		if err != nil {
			return err
		}
		if err := s.upgradeAccounts(ctx, tx, &out); err != nil {
			return err
		}
		return s.upgradeRepoTokens(ctx, tx, keys, &out)
	})
	return out, err
}

// upgradeDataKeys creates or rewraps every workspace's data key and returns those it can open.
func (s *SQL) upgradeDataKeys(ctx context.Context, tx *sql.Tx, out *KeyUpgrade) (map[int64]*secret.DataKey, error) {
	type row struct {
		id      int64
		wrapped []byte
	}
	var all []row
	err := eachRow(ctx, tx, s.q("SELECT id, key_cipher FROM workspaces ORDER BY id"), func(scan func(...any) error) error {
		var r row
		err := scan(&r.id, &r.wrapped)
		all = append(all, r)
		return err
	})
	if err != nil {
		return nil, err
	}
	keys := map[int64]*secret.DataKey{}
	for _, r := range all {
		var k *secret.DataKey
		stale := r.wrapped == nil
		action := core.AuditDataKeyCreate
		if r.wrapped != nil {
			if k, stale, err = s.box.Unwrap(r.wrapped, workspaceKeyAAD(r.id)); err != nil {
				// a key no secret opens is replaced only while it seals nothing
				var sealed int
				if err := tx.QueryRowContext(ctx, s.q("SELECT count(*) FROM repos WHERE workspace_id = ? AND token_cipher IS NOT NULL AND token_version = ?"),
					r.id, tokenDataKey).Scan(&sealed); err != nil {
					return nil, err
				}
				if sealed > 0 {
					out.Unreadable++
					continue
				}
				k, stale = nil, true
				action = core.AuditDataKeyReplace
			} else if stale {
				out.Rewrapped++
				action = core.AuditDataKeyRewrap
			}
		}
		if k == nil {
			k = secret.NewDataKey()
			out.Created++
		}
		keys[r.id] = k
		if !stale {
			continue
		}
		if err := s.audit(ctx, tx, r.id, action, struct{}{}); err != nil {
			return nil, err
		}
		wrapped, err := s.box.Wrap(k, workspaceKeyAAD(r.id))
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE workspaces SET key_cipher = ? WHERE id = ?"), wrapped, r.id); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

// upgradeAccounts seals again with the current secret each account token and refresh token a
// previous one opens.
func (s *SQL) upgradeAccounts(ctx context.Context, tx *sql.Tx, out *KeyUpgrade) error {
	type row struct {
		login        string
		tok, refresh sealedToken
	}
	var all []row
	err := eachRow(ctx, tx, "SELECT login, token_ct, token_salt, token_nonce, refresh_ct, refresh_salt, refresh_nonce FROM github_accounts ORDER BY login",
		func(scan func(...any) error) error {
			var r row
			err := scan(&r.login, &r.tok.cipher, &r.tok.salt, &r.tok.nonce, &r.refresh.cipher, &r.refresh.salt, &r.refresh.nonce)
			all = append(all, r)
			return err
		})
	if err != nil {
		return err
	}
	for _, r := range all {
		cols := []struct {
			tok  sealedToken
			aad  []byte
			cols string
		}{
			{r.tok, accountAAD(r.login), "token_ct = ?, token_salt = ?, token_nonce = ?"},
			{r.refresh, refreshAAD(r.login), "refresh_ct = ?, refresh_salt = ?, refresh_nonce = ?"},
		}
		for _, c := range cols {
			if c.tok.cipher == nil {
				continue
			}
			plain, stale, err := s.box.Unseal(c.tok.cipher, c.tok.salt, c.tok.nonce, c.aad)
			if err != nil {
				out.Unreadable++
				continue
			}
			if !stale {
				continue
			}
			ct, salt, nonce, err := s.box.Seal(plain, c.aad)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.q("UPDATE github_accounts SET "+c.cols+" WHERE login = ?"), ct, salt, nonce, r.login); err != nil {
				return err
			}
			out.Rewrapped++
		}
	}
	return nil
}

// upgradeRepoTokens moves each repository token sealed with the master secret onto the data
// key of its workspace.
func (s *SQL) upgradeRepoTokens(ctx context.Context, tx *sql.Tx, keys map[int64]*secret.DataKey, out *KeyUpgrade) error {
	type row struct {
		hash      string
		workspace int64
		tok       sealedToken
	}
	var all []row
	err := eachRow(ctx, tx, s.q("SELECT hash, workspace_id, token_cipher, token_salt, token_nonce FROM repos "+
		"WHERE token_cipher IS NOT NULL AND token_version = ? ORDER BY hash"), func(scan func(...any) error) error {
		var r row
		err := scan(&r.hash, &r.workspace, &r.tok.cipher, &r.tok.salt, &r.tok.nonce)
		all = append(all, r)
		return err
	}, tokenMaster)
	if err != nil {
		return err
	}
	for _, r := range all {
		k := keys[r.workspace]
		if k == nil {
			out.Unreadable++
			continue
		}
		plain, _, err := s.box.Unseal(r.tok.cipher, r.tok.salt, r.tok.nonce, []byte(r.hash))
		if err != nil {
			out.Unreadable++
			continue
		}
		c, salt, nonce, err := k.Seal(plain, repoTokenAAD(r.workspace, r.hash))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET token_cipher = ?, token_salt = ?, token_nonce = ?, token_version = ? WHERE hash = ?"),
			c, salt, nonce, tokenDataKey, r.hash); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, r.workspace, core.AuditDataKeyReseal, map[string]string{"repo": r.hash}); err != nil {
			return err
		}
		out.Resealed++
	}
	return nil
}

// eachRow runs query on q and calls fn with each row's Scan, closing the rows before it returns,
// so the caller may run another statement on q afterwards.
func eachRow(ctx context.Context, q querier, query string, fn func(scan func(...any) error) error, args ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer closeQuietly(rows)
	for rows.Next() {
		if err := fn(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}
