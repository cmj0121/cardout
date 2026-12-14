package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Agent token limits.
const (
	AgentTokenPrefix = "cot_"              // every agent token starts with it, so it reads as one
	MaxTokenName     = 100                 // runes
	MaxTokenRepos    = 100                 // repositories named by one token
	MaxMemberTokens  = 50                  // live tokens one member holds in one workspace
	DefaultTokenTTL  = 90 * 24 * time.Hour // when the creator names none
	MaxTokenTTL      = 365 * 24 * time.Hour
)

const (
	tokenTouchEvery   = time.Minute // last_used_at is written at most this often
	tokensLock        = "agent_tokens"
	tokenSecretLength = 32
)

// AgentToken is a member's bearer credential for MCP and the API. Its value is shown once, when
// it is created; the database keeps only its hash.
type AgentToken struct {
	ID         int64    `json:"id"`
	Workspace  int64    `json:"-"`
	UserID     int64    `json:"userId"`
	Login      string   `json:"login"`
	Name       string   `json:"name"`
	Access     string   `json:"access"`   // AccessRead | AccessWrite
	AllRepos   bool     `json:"allRepos"` // every repository the member may reach, else Repos
	Repos      []string `json:"repos"`
	CreatedAt  string   `json:"createdAt"`
	ExpiresAt  string   `json:"expiresAt"`
	LastUsedAt *string  `json:"lastUsedAt"`
}

// NewAgentToken is what a member asks for when creating a token: either AllRepos or 1..MaxTokenRepos
// Repos, and a lifetime of TTL (0 = DefaultTokenTTL, at most MaxTokenTTL).
type NewAgentToken struct {
	UserID   int64
	Name     string
	Access   string
	AllRepos bool
	Repos    []string
	TTL      time.Duration
	Via      string // how it was issued, for the audit log: "" on the board or API, "oauth"
}

// TokenAuth is a live agent token with its member's current role in the token's workspace.
type TokenAuth struct {
	AgentToken
	Role string
}

// agentTokenHash is what the database keys a token by: the hex SHA-256 of its value.
func agentTokenHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// IsAgentToken reports whether value has the form of an agent token.
func IsAgentToken(value string) bool { return strings.HasPrefix(value, AgentTokenPrefix) }

func newAgentTokenValue() (string, error) {
	b := make([]byte, tokenSecretLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return AgentTokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// limitedRole reports whether role reaches a repository only through a grant.
func limitedRole(role string) bool { return role != RoleOwner && role != RoleAdmin }

// checkNewToken validates in and returns its name, repos (sorted, without repeats) and lifetime.
func checkNewToken(in NewAgentToken) (string, []string, time.Duration, error) {
	name, err := requireText(in.Name, "name", MaxTokenName)
	if err != nil {
		return "", nil, 0, err
	}
	if in.Access != AccessRead && in.Access != AccessWrite {
		return "", nil, 0, fail(Invalid, "access must be read or write")
	}
	ttl := in.TTL
	if ttl == 0 {
		ttl = DefaultTokenTTL
	}
	if ttl < 0 || ttl > MaxTokenTTL {
		return "", nil, 0, fail(Invalid, "a token lasts 1 to %d days", int(MaxTokenTTL/(24*time.Hour)))
	}
	repos := slices.Clone(in.Repos)
	slices.Sort(repos)
	repos = slices.Compact(repos)
	switch {
	case in.AllRepos && len(repos) > 0:
		return "", nil, 0, fail(Invalid, "name repos or allRepos, not both")
	case !in.AllRepos && len(repos) == 0:
		return "", nil, 0, fail(Invalid, "name the token's repos, or allRepos")
	case len(repos) > MaxTokenRepos:
		return "", nil, 0, fail(Invalid, "a token names at most %d repos", MaxTokenRepos)
	}
	return name, repos, ttl, nil
}

func (s *SQL) CreateAgentToken(ctx context.Context, workspace int64, in NewAgentToken) (AgentToken, string, error) {
	name, repos, ttl, err := checkNewToken(in)
	if err != nil {
		return AgentToken{}, "", err
	}
	value, err := newAgentTokenValue()
	if err != nil {
		return AgentToken{}, "", err
	}
	now := s.now().UTC()
	out := AgentToken{
		Workspace: workspace, UserID: in.UserID, Name: name, Access: in.Access, AllRepos: in.AllRepos, Repos: repos,
		CreatedAt: now.Format(timeLayout), ExpiresAt: now.Add(ttl).Format(timeLayout),
	}
	// workspacesLock first, as RemoveMember takes it: a member removed meanwhile keeps no token
	err = s.writeIn(ctx, workspace, workspacesLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, tokensLock); err != nil {
			return err
		}
		m, err := s.memberRow(ctx, tx, workspace, in.UserID)
		if err != nil {
			return err
		}
		out.Login = m.Login
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM agent_tokens WHERE workspace_id = ? AND user_id = ? AND expires_at <= ?"),
			workspace, in.UserID, out.CreatedAt); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM agent_tokens WHERE workspace_id = ? AND user_id = ?"),
			workspace, in.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxMemberTokens {
			return fail(Quota, "a member holds at most %d agent tokens in a workspace: revoke one first", MaxMemberTokens)
		}
		for _, r := range repos {
			if err := s.tokenRepoIn(ctx, tx, workspace, m, r); err != nil {
				return err
			}
		}
		if err := tx.QueryRowContext(ctx, s.q("INSERT INTO agent_tokens (workspace_id, user_id, login, name, token_hash, access, all_repos, created_at, expires_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id"),
			workspace, in.UserID, m.Login, name, agentTokenHash(value), in.Access, in.AllRepos, out.CreatedAt, out.ExpiresAt).Scan(&out.ID); err != nil {
			return err
		}
		for _, r := range repos {
			if _, err := tx.ExecContext(ctx, s.q("INSERT INTO repo_grants (workspace_id, subject_kind, subject, repo, access) VALUES (?, ?, ?, ?, ?)"),
				workspace, GrantToken, strconv.FormatInt(out.ID, 10), r, in.Access); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, workspace, AuditTokenCreate, tokenAudit{
			ID: out.ID, Name: name, UserID: in.UserID, Login: m.Login, Access: in.Access, AllRepos: in.AllRepos, Repos: repos,
			ExpiresAt: out.ExpiresAt, Via: in.Via,
		})
	})
	if err != nil {
		return AgentToken{}, "", err
	}
	if out.Repos == nil {
		out.Repos = []string{}
	}
	return out, value, nil
}

// tokenRepoIn fails with NotFound unless repo is in workspace and member m may reach it.
func (s *SQL) tokenRepoIn(ctx context.Context, tx *sql.Tx, workspace int64, m Member, repo string) error {
	q := "SELECT COUNT(*) FROM repos WHERE hash = ? AND workspace_id = ?"
	args := []any{repo, workspace}
	if limitedRole(m.Role) {
		q += " AND hash IN (SELECT repo FROM repo_grants WHERE workspace_id = ? AND subject_kind = ? AND subject = ?)"
		args = append(args, workspace, GrantMember, strconv.FormatInt(m.UserID, 10))
	}
	var n int
	if err := tx.QueryRowContext(ctx, s.q(q), args...).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fail(NotFound, "repository %s not found", repo)
	}
	return nil
}

func (s *SQL) ListAgentTokens(ctx context.Context, workspace, user int64) ([]AgentToken, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT id, login, name, access, all_repos, created_at, expires_at, last_used_at FROM agent_tokens "+
		"WHERE workspace_id = ? AND user_id = ? ORDER BY created_at DESC, id DESC"), workspace, user)
	if err != nil {
		return nil, err
	}
	out := []AgentToken{}
	for rows.Next() {
		t := AgentToken{Workspace: workspace, UserID: user, Repos: []string{}}
		var used sql.NullString
		if err := rows.Scan(&t.ID, &t.Login, &t.Name, &t.Access, &t.AllRepos, &t.CreatedAt, &t.ExpiresAt, &used); err != nil {
			closeQuietly(rows)
			return nil, err
		}
		t.LastUsedAt = nullStr(used)
		out = append(out, t)
	}
	closeQuietly(rows)
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].AllRepos {
			continue
		}
		if out[i].Repos, err = s.tokenRepos(ctx, workspace, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// tokenRepos lists the repositories granted to token id, by hash.
func (s *SQL) tokenRepos(ctx context.Context, workspace, id int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT repo FROM repo_grants WHERE workspace_id = ? AND subject_kind = ? AND subject = ? ORDER BY repo"),
		workspace, GrantToken, strconv.FormatInt(id, 10))
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []string{}
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQL) RevokeAgentToken(ctx context.Context, workspace, user, id int64) error {
	return s.writeAlways(ctx, tokensLock, func(tx *sql.Tx) error {
		t := tokenAudit{ID: id, UserID: user}
		err := tx.QueryRowContext(ctx, s.q("SELECT name, login FROM agent_tokens WHERE workspace_id = ? AND user_id = ? AND id = ?"),
			workspace, user, id).Scan(&t.Name, &t.Login)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(NotFound, "agent token %d not found", id)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM agent_tokens WHERE workspace_id = ? AND user_id = ? AND id = ?"), workspace, user, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.q("DELETE FROM repo_grants WHERE workspace_id = ? AND subject_kind = ? AND subject = ?"),
			workspace, GrantToken, strconv.FormatInt(id, 10)); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, AuditTokenRevoke, t)
	})
}

// tokenAudit is the audit detail of an agent token: what it is, never its value.
type tokenAudit struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	UserID    int64    `json:"userId"`
	Login     string   `json:"login"`
	Access    string   `json:"access,omitempty"`
	AllRepos  bool     `json:"allRepos,omitempty"`
	Repos     []string `json:"repos,omitempty"`
	ExpiresAt string   `json:"expiresAt,omitempty"`
	Via       string   `json:"via,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

// revokeMemberTokens revokes the agent tokens user holds in workspace, with their grants, in the
// member's removal's transaction.
func (s *SQL) revokeMemberTokens(ctx context.Context, tx *sql.Tx, workspace, user int64) error {
	var revoked []tokenAudit
	err := eachRow(ctx, tx, s.q("SELECT id, name, login FROM agent_tokens WHERE workspace_id = ? AND user_id = ? ORDER BY id"),
		func(scan func(...any) error) error {
			t := tokenAudit{UserID: user, Reason: "member removed"}
			err := scan(&t.ID, &t.Name, &t.Login)
			revoked = append(revoked, t)
			return err
		}, workspace, user)
	if err != nil {
		return err
	}
	for _, t := range revoked {
		if err := s.audit(ctx, tx, workspace, AuditTokenRevoke, t); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, s.q("DELETE FROM repo_grants WHERE workspace_id = ? AND subject_kind = ? AND subject IN "+
		"(SELECT CAST(id AS TEXT) FROM agent_tokens WHERE workspace_id = ? AND user_id = ?)"),
		workspace, GrantToken, workspace, user); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.q("DELETE FROM agent_tokens WHERE workspace_id = ? AND user_id = ?"), workspace, user)
	return err
}

func (s *SQL) AgentTokenAuth(ctx context.Context, value string) (TokenAuth, error) {
	none := fail(NotFound, "no agent token")
	if !IsAgentToken(value) {
		return TokenAuth{}, none
	}
	want := agentTokenHash(value)
	var out TokenAuth
	var stored string
	var used sql.NullString
	err := s.db.QueryRowContext(ctx, s.q("SELECT t.id, t.workspace_id, t.user_id, m.login, t.name, t.access, t.all_repos, t.created_at, t.expires_at, "+
		"t.last_used_at, t.token_hash, m.role FROM agent_tokens t JOIN members m ON m.workspace_id = t.workspace_id AND m.user_id = t.user_id "+
		"WHERE t.token_hash = ? AND t.expires_at > ?"), want, s.stamp()).
		Scan(&out.ID, &out.Workspace, &out.UserID, &out.Login, &out.Name, &out.Access, &out.AllRepos, &out.CreatedAt, &out.ExpiresAt,
			&used, &stored, &out.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenAuth{}, none
	}
	if err != nil {
		return TokenAuth{}, err
	}
	if subtle.ConstantTimeCompare([]byte(stored), []byte(want)) != 1 {
		return TokenAuth{}, none
	}
	out.LastUsedAt = nullStr(used)
	// last_used_at is a hint: failing to record it must not refuse a valid token
	if err := s.touchToken(ctx, out.ID, used); err != nil {
		s.logger.Warn().Err(err).Int64("token", out.ID).Msg("agent token: last use not recorded")
	}
	if !out.AllRepos {
		if out.Repos, err = s.tokenRepos(ctx, out.Workspace, out.ID); err != nil {
			return TokenAuth{}, err
		}
	}
	return out, nil
}

// touchToken records that token id was used now, unless it already was within tokenTouchEvery.
func (s *SQL) touchToken(ctx context.Context, id int64, used sql.NullString) error {
	now := s.now().UTC()
	if used.Valid {
		if at, err := time.Parse(timeLayout, used.String); err == nil && now.Sub(at) < tokenTouchEvery {
			return nil
		}
	}
	return s.writeAlways(ctx, tokensLock, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.q("UPDATE agent_tokens SET last_used_at = ? WHERE id = ?"), now.Format(timeLayout), id)
		return err
	})
}

// tokenMemberKey carries, in a context, the login of the member whose agent token makes the request.
type tokenMemberKey struct{}

// ByTokenOf marks ctx as a request of an agent token of member login: the events it writes record
// the member beside the agent.
func ByTokenOf(ctx context.Context, login string) context.Context {
	return context.WithValue(ctx, tokenMemberKey{}, login)
}

// tokenMember is the member ByTokenOf recorded in ctx; "" for none.
func tokenMember(ctx context.Context) string {
	login, _ := ctx.Value(tokenMemberKey{}).(string)
	return login
}
