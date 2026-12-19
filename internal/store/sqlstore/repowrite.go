// Creating, changing and deleting repositories, and their tokens.

package sqlstore

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// hashAttempts is how many generated hashes CreateRepo tries before it gives up.
const hashAttempts = 5

func (s *SQL) newHash() (string, error) {
	b := make([]byte, 4)
	if _, err := io.ReadFull(s.rand, b); err != nil {
		return "", err
	}
	return strings.ToUpper(hex.EncodeToString(b)), nil
}

// sealedToken is an encrypted token; every field is nil when there is none.
type sealedToken struct{ cipher, salt, nonce []byte }

// checkToken validates a token for the repository at u and returns it trimmed.
func (s *SQL) checkToken(u core.RepoURL, token string) (string, error) {
	if !u.GitHub {
		return "", core.Errorf(core.Invalid, "a token is only accepted for github.com repositories")
	}
	t, err := core.RequireText(token, "token", core.MaxToken)
	if err != nil {
		return "", err
	}
	if s.box == nil {
		return "", core.Errorf(core.Invalid, "set CARDOUT_SECRET to store a token")
	}
	return t, nil
}

// claimURL fails with Conflict when another repo in workspace already has the canonical URL.
func (s *SQL) claimURL(ctx context.Context, q querier, workspace int64, canonical string) error {
	var other string
	err := q.QueryRowContext(ctx, s.q("SELECT hash FROM repos WHERE workspace_id = ? AND url = ?"), workspace, canonical).Scan(&other)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return core.Errorf(core.Conflict, "repository %s already exists as %s", canonical, other)
}

func (s *SQL) CreateRepo(ctx context.Context, in core.NewRepo) (core.Repo, error) {
	u, err := core.ParseRepoURL(in.URL)
	if err != nil {
		return core.Repo{}, err
	}
	name := u.DisplayName()
	if strings.TrimSpace(in.Name) != "" {
		name = in.Name
	}
	if name, err = core.RequireText(name, "name", core.MaxRepoName); err != nil {
		return core.Repo{}, err
	}
	var token string
	if in.Token != nil {
		if in.TokenLogin != nil {
			return core.Repo{}, core.Errorf(core.Invalid, "give a token or a linked GitHub account, not both")
		}
		if token, err = s.checkToken(u, *in.Token); err != nil {
			return core.Repo{}, err
		}
	}
	if in.TokenLogin != nil && !u.GitHub {
		return core.Repo{}, core.Errorf(core.Invalid, "a GitHub account is only linked to github.com repositories")
	}
	scoped, _ := store.WorkspaceOf(ctx)
	workspace := cmp.Or(in.Workspace, scoped, core.DefaultWorkspace)
	var repo core.Repo
	// workspacesLock keeps a workspace from being created while the host is checked
	err = s.write(ctx, workspacesLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, reposLock); err != nil {
			return err
		}
		if err := s.gitHost(ctx, tx, workspace, u.Host); err != nil {
			return err
		}
		if err := s.claimURL(ctx, tx, workspace, u.Canonical); err != nil {
			return err
		}
		if err := s.repoQuota(ctx, tx, workspace); err != nil {
			return err
		}
		if in.TokenLogin != nil {
			// sessionsLock keeps the account from being forgotten before the link is written
			if err := s.d.lock(ctx, tx, sessionsLock); err != nil {
				return err
			}
			if err := s.mustAccount(ctx, tx, *in.TokenLogin); err != nil {
				return err
			}
		}
		for range hashAttempts {
			hash, err := s.newHash()
			if err != nil {
				return err
			}
			if err := s.d.lock(ctx, tx, hash); err != nil {
				return err
			}
			taken, err := s.repoExists(ctx, tx, hash)
			if err != nil {
				return err
			}
			if taken {
				continue
			}
			var tok sealedToken
			if in.Token != nil {
				if tok, err = s.seal(ctx, tx, workspace, hash, token); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx,
				s.q("INSERT INTO repos (hash, workspace_id, name, next_id, url, token_cipher, token_salt, token_nonce, token_version, token_login) VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?, ?)"),
				hash, workspace, name, u.Canonical, tok.cipher, tok.salt, tok.nonce, tokenDataKey, in.TokenLogin); err != nil {
				return err
			}
			if in.Pending {
				if err := s.requestReview(ctx, tx, hash); err != nil {
					return err
				}
			}
			if repo, err = s.getRepo(ctx, tx, hash); err != nil {
				return err
			}
			repo.ReviewRequested = in.Pending
			return s.audit(ctx, tx, workspace, core.AuditRepoCreate, map[string]any{
				"repo": hash, "name": name, "url": u.Canonical, "token": in.Token != nil, "tokenLogin": in.TokenLogin != nil,
			})
		}
		return fmt.Errorf("no free repository hash after %d attempts", hashAttempts)
	})
	return repo, err
}

// requestReview turns repo hash pending, requested now by the member behind ctx's request, or by
// its actor when there is none: an agent picks its own name. An earlier decision is forgotten.
func (s *SQL) requestReview(ctx context.Context, tx *sql.Tx, hash string) error {
	by := store.AuditActor(ctx)
	_, err := tx.ExecContext(ctx, s.q("UPDATE repos SET review = ?, review_requested_by = ?, review_requested_at = ?, reviewed_by = NULL, reviewed_at = NULL WHERE hash = ?"),
		core.ReviewPending, cmp.Or(by.Member, by.Name), s.stamp(), hash)
	return err
}

// resetRead marks a repo as not read since its URL or token changed.
const resetRead = ", read_status = 'unknown', last_read_error = NULL"

func (s *SQL) UpdateRepo(ctx context.Context, hash string, p core.RepoPatch) (core.Repo, error) {
	if p.SetToken && p.SetTokenLogin {
		return core.Repo{}, core.Errorf(core.Invalid, "give a token or a linked GitHub account, not both")
	}
	// setting the URL claims it across repos, and linking an account keeps it from being
	// forgotten meanwhile, so each takes its lock before the repo's own
	var locks []string
	if p.SetURL {
		locks = append(locks, workspacesLock, reposLock)
	}
	if p.SetTokenLogin {
		locks = append(locks, sessionsLock)
	}
	locks = append(locks, hash)
	var repo core.Repo
	err := s.write(ctx, locks[0], func(tx *sql.Tx) error {
		for _, l := range locks[1:] {
			if err := s.d.lock(ctx, tx, l); err != nil {
				return err
			}
		}
		cur, err := s.getRepo(ctx, tx, hash)
		if err != nil {
			return err
		}
		// an import that replaces the repo takes the lock on hash too, so the URL stays this one
		if p.CheckedURL != nil && core.Deref(cur.URL) != *p.CheckedURL {
			return core.Errorf(core.Conflict, "the URL of repository %s changed while the credential was checked; try again", hash)
		}
		before, requested := cur, false
		if p.SetURL {
			u, err := core.ParseRepoURL(p.URL)
			if err != nil {
				return err
			}
			if cur.URL != nil && *cur.URL != u.Canonical {
				return core.Errorf(core.Invalid, "repository %s already has a URL; it cannot be changed", hash)
			}
			if cur.URL == nil {
				var workspace int64
				if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&workspace); err != nil {
					return err
				}
				if err := s.gitHost(ctx, tx, workspace, u.Host); err != nil {
					return err
				}
				if err := s.claimURL(ctx, tx, workspace, u.Canonical); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET url = ?"+resetRead+" WHERE hash = ?"), u.Canonical, hash); err != nil {
					return err
				}
				if requested = p.Pending || cur.Review != core.ReviewApproved; requested {
					if err := s.requestReview(ctx, tx, hash); err != nil {
						return err
					}
				}
				cur.URL = &u.Canonical
			}
		}
		if p.SetName {
			name := p.Name
			if strings.TrimSpace(name) == "" && cur.URL != nil {
				u, err := core.ParseRepoURL(*cur.URL)
				if err != nil {
					return err
				}
				name = u.DisplayName()
			}
			name, err := core.RequireText(name, "name", core.MaxRepoName)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET name = ? WHERE hash = ?"), name, hash); err != nil {
				return err
			}
		}
		if p.SetToken {
			var tok sealedToken
			if p.Token != nil {
				if cur.URL == nil {
					return core.Errorf(core.Invalid, "add the repository URL before a token")
				}
				u, err := core.ParseRepoURL(*cur.URL)
				if err != nil {
					return err
				}
				t, err := s.checkToken(u, *p.Token)
				if err != nil {
					return err
				}
				var workspace int64
				if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&workspace); err != nil {
					return err
				}
				if tok, err = s.seal(ctx, tx, workspace, hash, t); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET token_cipher = ?, token_salt = ?, token_nonce = ?, token_version = ?, token_login = NULL"+resetRead+" WHERE hash = ?"),
				tok.cipher, tok.salt, tok.nonce, tokenDataKey, hash); err != nil {
				return err
			}
		}
		if p.SetTokenLogin {
			if err := s.linkLogin(ctx, tx, cur, p.TokenLogin); err != nil {
				return err
			}
		}
		if repo, err = s.getRepo(ctx, tx, hash); err != nil {
			return err
		}
		repo.ReviewRequested = requested
		fields := repoChanges(before, repo, p)
		if len(fields) == 0 {
			return nil
		}
		var workspace int64
		if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&workspace); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, core.AuditRepoUpdate, map[string]any{"repo": hash, "changed": fields})
	})
	return repo, err
}

// repoChanges names the fields of a repo that patch p changed from before to after, never
// their values; setting a token counts as a change even when it replaces another.
func repoChanges(before, after core.Repo, p core.RepoPatch) []string {
	var fields []string
	if !core.EqualPtr(before.URL, after.URL) {
		fields = append(fields, "url")
	}
	if before.Name != after.Name {
		fields = append(fields, "name")
	}
	if p.SetToken && (p.Token != nil || before.TokenSource == core.TokenFromRepo) {
		fields = append(fields, "token")
	}
	if before.TokenLogin != after.TokenLogin {
		fields = append(fields, "tokenLogin")
	}
	return fields
}

// DeleteRepo removes repo hash for good, with its cards, their activity and dependencies, its
// run reports, rules and token, in one transaction; only a human may. NotFound when it is gone.
func (s *SQL) DeleteRepo(ctx context.Context, hash string, by core.Actor) error {
	if by.Kind != "human" {
		return core.Errorf(core.Forbidden, "only a human can delete a repository")
	}
	return s.writeAlways(ctx, reposLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, hash); err != nil {
			return err
		}
		if err := s.foundRepo(ctx, tx, hash); err != nil {
			return err
		}
		var workspace int64
		var name string
		if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id, name FROM repos WHERE hash = ?"), hash).Scan(&workspace, &name); err != nil {
			return err
		}
		if err := s.deleteRepo(ctx, tx, hash); err != nil {
			return err
		}
		by.Member = cmp.Or(by.Member, store.TokenMember(ctx))
		if err := s.auditBy(ctx, tx, workspace, by, core.AuditRepoDelete, map[string]string{"repo": hash, "name": name}); err != nil {
			return err
		}
		_, err := s.settle(ctx, tx, workspace)
		return err
	})
}

// linkLogin links the GitHub account login to repo cur; see RepoPatch.SetTokenLogin.
func (s *SQL) linkLogin(ctx context.Context, tx *sql.Tx, cur core.Repo, login string) error {
	if cur.URL == nil {
		return core.Errorf(core.Invalid, "add the repository URL before linking a GitHub account")
	}
	u, err := core.ParseRepoURL(*cur.URL)
	if err != nil {
		return err
	}
	if !u.GitHub {
		return core.Errorf(core.Invalid, "a GitHub account is only linked to github.com repositories")
	}
	switch {
	case cur.TokenSource == core.TokenFromRepo:
		return core.Errorf(core.Conflict, "repository %s has its own token; remove it before using a GitHub sign-in", cur.Hash)
	case cur.TokenLogin == login:
		return nil
	case cur.TokenLogin != "" && !cur.LinkDeactivated:
		return core.Errorf(core.Conflict, "repository %s already reads with another GitHub sign-in", cur.Hash)
	}
	if err := s.mustAccount(ctx, tx, login); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.q("UPDATE repos SET token_login = ?"+resetRead+" WHERE hash = ? AND token_cipher IS NULL"), login, cur.Hash)
	return err
}

// borrowable is the condition under which repo r may read with the token of account a, which
// linked itself to it: a lends to it and is not deactivated.
var borrowable = "NOT " + deactivated("a.user_id") + " AND " + lends

// lends is the condition that account a, deactivated or not, may lend repo r its token: a is a
// member of r's workspace by user id, or r is in a default workspace without members, which
// everyone the server lets in owns. A member of another workspace lends nothing, nor does a
// member row without a user id.
var lends = "(EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = r.workspace_id AND m.user_id = a.user_id) OR " +
	"(r.workspace_id = " + strconv.FormatInt(core.DefaultWorkspace, 10) + " AND NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = r.workspace_id)))"

func (s *SQL) RepoToken(ctx context.Context, hash string) (string, error) {
	var own, linked sealedToken
	var login sql.NullString
	var workspace int64
	var version int
	var wrapped []byte
	err := s.db.QueryRowContext(ctx, s.q("SELECT r.workspace_id, r.token_version, w.key_cipher, r.token_cipher, r.token_salt, r.token_nonce, "+
		"a.login, a.token_ct, a.token_salt, a.token_nonce FROM repos r JOIN workspaces w ON w.id = r.workspace_id "+
		"LEFT JOIN github_accounts a ON a.login = r.token_login AND "+borrowable+" WHERE r.hash = ?"+repoScope(ctx, "r.")), hash).
		Scan(&workspace, &version, &wrapped, &own.cipher, &own.salt, &own.nonce, &login, &linked.cipher, &linked.salt, &linked.nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return "", core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	if err != nil {
		return "", err
	}
	switch {
	case own.cipher != nil:
		return s.openRepoToken(workspace, hash, version, wrapped, own)
	case login.Valid:
		return s.openAccount(login.String, linked)
	}
	return "", nil
}

func (s *SQL) SetRepoRead(ctx context.Context, hash string, st core.RepoRead) error {
	if st.Status != core.ReadUnknown && st.Status != core.ReadOK && st.Status != core.ReadUnreadable {
		return core.Errorf(core.Invalid, "bad read status %s", st.Status)
	}
	if (st.CursorSHA == "") != (st.CursorAt == nil) {
		return core.Errorf(core.Invalid, "a cursor needs both its SHA and its time")
	}
	if st.RulesFile != "" && st.RulesFile != core.RulesFilePresent && st.RulesFile != core.RulesFileMissing {
		return core.Errorf(core.Invalid, "bad rules file state %s", st.RulesFile)
	}
	var cursorAt *string
	if st.CursorAt != nil {
		cursorAt = new(st.CursorAt.UTC().Format(core.TimeLayout))
	}
	return s.write(ctx, hash, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			s.q("UPDATE repos SET read_status = ?1, last_read_error = ?2, last_read_at = ?3, last_check_at = ?3, "+
				"default_branch = coalesce(?4, default_branch), cursor_sha = coalesce(?5, cursor_sha), "+
				"cursor_at = coalesce(?6, cursor_at), rules_file = coalesce(?7, rules_file), "+
				"needs_relink = (needs_relink AND ?1 <> 'ok') WHERE hash = ?8"),
			st.Status, core.NonEmpty(st.Error), s.stamp(), core.NonEmpty(st.DefaultBranch), core.NonEmpty(st.CursorSHA), cursorAt,
			core.NonEmpty(st.RulesFile), hash)
		return mustAffect(res, err, "repository %s not found", hash)
	})
}
